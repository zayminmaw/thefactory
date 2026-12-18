package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"thefactory/internal/board"
	"thefactory/internal/bus"
	"thefactory/internal/gitx"
	"thefactory/internal/store"
)

// ErrInvalid wraps errors caused by the request (HTTP 400/409).
type ErrInvalid struct{ Msg string }

func (e *ErrInvalid) Error() string { return e.Msg }

func invalid(f string, a ...any) error { return &ErrInvalid{Msg: fmt.Sprintf(f, a...)} }

// CreateCard adds a card in To do (or as a draft).
func (e *Engine) CreateCard(ctx context.Context, c *store.Card) error {
	if strings.TrimSpace(c.Title) == "" {
		return invalid("title is required")
	}
	if c.Type == "" {
		c.Type = "feature"
	}
	if !slices.Contains(board.CardTypes, c.Type) {
		return invalid("type must be feature, bug, chore or spike")
	}
	c.Column = board.ToDo
	if err := e.Store.CreateCard(ctx, c); err != nil {
		return err
	}
	got, err := e.Store.GetCard(ctx, c.ID)
	if err == nil {
		*c = *got
	}
	e.Store.AddCardEvent(ctx, &store.CardEvent{CardID: c.ID, From: "", To: board.ToDo, Actor: "human", Reason: "created"})
	e.publishCard(c)
	return nil
}

// CardPatch lists the fields a human may edit. Risk can only be raised.
type CardPatch struct {
	Title            *string           `json:"title"`
	Description      *string           `json:"description"`
	Type             *string           `json:"type"`
	Priority         *int              `json:"priority"`
	Labels           []string          `json:"labels"`
	BlockedBy        []int64           `json:"blocked_by"`
	BackendOverrides map[string]string `json:"backend_overrides"`
	RiskTier         *string           `json:"risk_tier"`
	TestAuthor       *bool             `json:"test_author"`
	AllowProtected   *bool             `json:"allow_protected"`
	IsDraft          *bool             `json:"is_draft"`
	AC               *[]store.AC       `json:"acceptance_criteria"`
}

func (e *Engine) PatchCard(ctx context.Context, id int64, p CardPatch) (*store.Card, error) {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.Title != nil {
		c.Title = *p.Title
	}
	if p.Description != nil {
		c.Description = *p.Description
	}
	if p.Type != nil {
		if !slices.Contains(board.CardTypes, *p.Type) {
			return nil, invalid("bad type")
		}
		c.Type = *p.Type
	}
	if p.Priority != nil {
		c.Priority = *p.Priority
	}
	if p.Labels != nil {
		c.Labels = p.Labels
	}
	if p.BlockedBy != nil {
		for _, b := range p.BlockedBy {
			if b == c.ID {
				return nil, invalid("a card cannot block itself")
			}
		}
		c.BlockedBy = p.BlockedBy
	}
	if p.BackendOverrides != nil {
		for role, b := range p.BackendOverrides {
			if _, ok := e.Backends[b]; !ok && b != "" {
				return nil, invalid("unknown backend %q for %s", b, role)
			}
		}
		c.BackendOverrides = p.BackendOverrides
	}
	if p.RiskTier != nil {
		if board.MaxTier(c.RiskTier, *p.RiskTier) != *p.RiskTier && c.RiskTier != "" {
			return nil, invalid("risk tier can only be raised")
		}
		c.RiskTier = board.MaxTier(c.RiskTier, *p.RiskTier)
		c.RiskReasons = append(c.RiskReasons, "raised by human to "+c.RiskTier)
	}
	if p.TestAuthor != nil {
		c.TestAuthor = p.TestAuthor
	}
	if p.AllowProtected != nil {
		c.AllowProtected = *p.AllowProtected
	}
	if p.IsDraft != nil {
		c.IsDraft = *p.IsDraft
	}
	if p.AC != nil {
		c.AC = keepACSources(c.AC, *p.AC)
	}
	if err := e.Store.UpdateCard(ctx, c); err != nil {
		return nil, err
	}
	if p.AC != nil {
		if err := e.Store.SetAC(ctx, id, c.AC); err != nil {
			return nil, err
		}
	}
	c, err = e.Store.GetCard(ctx, id)
	if err != nil {
		return nil, err
	}
	e.publishCard(c)
	return c, nil
}

// keepACSources returns the human's new criteria, each keeping the source of
// an old criterion with exactly the same text. A criterion the human wrote
// or edited has no source, so the idea chat never rewrites it.
func keepACSources(old, next []store.AC) []store.AC {
	src := map[[3]string]string{}
	for _, a := range old {
		if a.Source != "" {
			src[[3]string{a.Given, a.When, a.Then}] = a.Source
		}
	}
	out := make([]store.AC, len(next))
	for i, a := range next {
		a.Source = src[[3]string{a.Given, a.When, a.Then}]
		out[i] = a
	}
	return out
}

// MoveCard applies a human drag.
func (e *Engine) MoveCard(ctx context.Context, id int64, to string, position *float64) (*store.Card, error) {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil {
		return nil, err
	}
	kind, err := board.HumanMove(board.CardState{Column: c.Column, HeldFor: c.HeldFor, IsDraft: c.IsDraft}, to)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if position != nil {
		c.Position = *position
	}
	switch kind {
	case board.MoveReorder:
		if err := e.saveCard(ctx, c); err != nil {
			return nil, err
		}
	case board.MoveRequestReady:
		c.SpecRequested = true
		if err := e.Store.UpdateCard(ctx, c); err != nil {
			return nil, err
		}
		e.Store.AddCardEvent(ctx, &store.CardEvent{CardID: c.ID, From: c.Column, To: c.Column, Actor: "human", Reason: "sent to Ready: spec check requested"})
		e.publishCard(c)
		e.Wake()
	case board.MoveRelease:
		if err := e.move(ctx, c, to, "human", "released into manual column"); err != nil {
			return nil, err
		}
	case board.MoveReset:
		e.interrupt(c.ID)
		e.closeGatesForCard(ctx, c.ID, "card moved to To do by hand")
		e.Previews.Stop(previewKey("card", c.ID))
		c.SpecRequested, c.ReviewRound, c.Hint, c.ReturnColumn, c.StageAttempt, c.PreviewPort = false, 0, "", "", 0, 0
		if err := e.move(ctx, c, board.ToDo, "human", "moved back to To do (run cancelled)"); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// DeleteCard cancels any run, removes the worktree and deletes the card.
func (e *Engine) DeleteCard(ctx context.Context, id int64) error {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil {
		return err
	}
	e.interrupt(id)
	e.Previews.Stop(previewKey("card", id))
	e.stopRunKitForCard(ctx, c.ProjectID, id)
	if c.WorktreePath != "" {
		if p, err := e.Store.GetProject(ctx, c.ProjectID); err == nil {
			unlockP := e.lockProject(p.ID)
			e.WS.RemoveWorktree(ctx, e.wsProject(p), c.Key)
			unlockP()
		}
	}
	if err := e.Store.DeleteCard(ctx, id); err != nil {
		return err
	}
	e.Bus.Publish(bus.Event{Type: "card.deleted", ProjectID: c.ProjectID, Data: map[string]int64{"id": id}})
	return nil
}

// PostThread adds a human message. An answer to an open spec gate re-runs
// the Spec Checker. A Done card's thread is closed unless a gate is open on
// it: no agent reads it again.
func (e *Engine) PostThread(ctx context.Context, cardID int64, body, kind string) (*store.ThreadMessage, error) {
	if strings.TrimSpace(body) == "" {
		return nil, invalid("empty message")
	}
	c, err := e.Store.GetCard(ctx, cardID)
	if err != nil {
		return nil, err
	}
	if c.Column == board.Done {
		if _, err := e.Store.OpenGateForCard(ctx, cardID); errors.Is(err, store.ErrNotFound) {
			return nil, invalid("card is done: no agent reads its thread; open a new card for follow-up work")
		} else if err != nil {
			return nil, err
		}
	}
	if kind == "" {
		kind = "answer"
	}
	m := &store.ThreadMessage{CardID: cardID, Author: "human", Body: body, Kind: kind}
	if err := e.Store.AddThreadMessage(ctx, m); err != nil {
		return nil, err
	}
	e.Bus.Publish(bus.Event{Type: "thread.message", ProjectID: c.ProjectID, Data: m})
	return m, nil
}

// RetryCard clears a stuck card so the scheduler dispatches it again.
func (e *Engine) RetryCard(ctx context.Context, id int64) error {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil {
		return err
	}
	if c.RunState == "running" {
		return invalid("card is running")
	}
	if g, err := e.Store.OpenGateForCard(ctx, id); err == nil {
		return invalid("card waits on gate %d; answer it instead", g.ID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	c.StageAttempt = 0
	if err := e.Store.UpdateCard(ctx, c); err != nil {
		return err
	}
	e.Wake()
	return nil
}

// UnlockTests removes the lock on a card's contract tests.
func (e *Engine) UnlockTests(ctx context.Context, id int64) error {
	a, err := e.Store.LatestArtifact(ctx, id, "contract_tests")
	if errors.Is(err, store.ErrNotFound) {
		return invalid("card has no locked contract tests")
	}
	if err != nil {
		return err
	}
	var ct contractTests
	if err := json.Unmarshal(a.Blob, &ct); err != nil {
		return fmt.Errorf("contract tests record: %w", err)
	}
	if ct.Skipped {
		return invalid("card has no locked contract tests")
	}
	ct.Files, ct.Unlocked = map[string]string{}, true
	b, err := json.Marshal(ct)
	if err != nil {
		return err
	}
	if _, err := e.saveArtifact(ctx, id, 0, "contract_tests", "contract-tests.json (unlocked)", b, ""); err != nil {
		return err
	}
	e.note(ctx, id, "human", "note", "Contract tests unlocked.")
	return nil
}

// EditPlan replaces the plan before approval.
func (e *Engine) EditPlan(ctx context.Context, id int64, md string) error {
	if strings.TrimSpace(md) == "" {
		return invalid("plan is empty")
	}
	_, err := e.saveArtifact(ctx, id, 0, "plan", "plan.md (edited by human)", []byte(md), "")
	return err
}

// SetColumnMode switches a column between auto and manual.
func (e *Engine) SetColumnMode(ctx context.Context, projectID int64, col, mode string) (*store.Project, error) {
	if !slices.Contains(board.Modal, col) {
		return nil, invalid("column %s has no auto/manual switch", col)
	}
	if mode != "auto" && mode != "manual" {
		return nil, invalid("mode must be auto or manual")
	}
	p, err := e.updateProject(ctx, projectID, func(p *store.Project) {
		if p.Settings.ColumnModes == nil {
			p.Settings.ColumnModes = map[string]string{}
		}
		p.Settings.ColumnModes[col] = mode
	})
	if err != nil {
		return nil, err
	}
	if mode == "auto" {
		// Release cards held for this column.
		cards, err := e.Store.ListCards(ctx, projectID)
		if err != nil {
			return nil, err
		}
		for _, c := range cards {
			if c.HeldFor == col {
				if _, err := e.MoveCard(ctx, c.ID, col, nil); err != nil {
					return nil, fmt.Errorf("release %s: %w", c.Key, err)
				}
			}
		}
	}
	e.Wake()
	return p, nil
}

// ---------------------------------------------------------------- gates

// GateDecision is the body of approve and reject.
type GateDecision struct {
	Action string `json:"action"` // see Decide
	Note   string `json:"note"`
}

// Decide resolves a gate. approve=true for /approve, false for /reject.
//
//	spec_questions:   approve (re-check) | approve action=allow_protected (re-check; the card may edit protected paths) | reject (back to To do for edits)
//	plan_approval:    approve | reject (re-plan with the note)
//	push_approval:    approve (push) | reject action=request_changes (Building with note) | reject action=close
//	fixer_exhausted:  approve (retry with the note as hint) | approve action=take_over | reject (close)
//	review_exhausted: approve action=overrule (to Verifying) | approve (retry with hint) | reject (close)
//	escalation:       approve (retry with hint) | approve action=take_over | reject (close)
//	memory_proposal:  approve (push branch) | reject action=revise (re-run with note) | reject (close)
//	setup_approval:   approve (push setup branch) | reject (close)
//	merge_blocked:    approve (back to Done; the factory tries the merge again) | reject (back to Done; the human merges)
func (e *Engine) Decide(ctx context.Context, gateID int64, approve bool, d GateDecision) (*store.Gate, error) {
	g, err := e.Store.GetGate(ctx, gateID)
	if err != nil {
		return nil, err
	}
	if g.Status != "open" {
		return nil, invalid("gate is %s", g.Status)
	}
	if g.CardID == nil {
		return nil, invalid("gate has no card")
	}
	cardID := *g.CardID
	unlock := e.lockCard(cardID)
	defer unlock()
	c, p, err := e.cardAndProject(ctx, cardID)
	if err != nil {
		return nil, err
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	if err := e.Store.DecideGate(ctx, gateID, status, "human", d.Note); err != nil {
		return nil, invalid("%v", err)
	}
	if d.Note != "" {
		e.note(ctx, cardID, "human", "answer", d.Note)
	}
	err = e.applyDecision(ctx, c, p, g.Kind, g.ReturnColumn, "human", approve, d)
	if fresh, gerr := e.Store.GetGate(ctx, gateID); gerr == nil {
		g = fresh
	} else if err == nil {
		err = gerr
	}
	e.publishGate(g)
	return g, err
}

// takeOver pushes the branch as it is so the human can continue by hand.
func (e *Engine) takeOver(ctx context.Context, c *store.Card, p *store.Project) error {
	c.Labels = append(c.Labels, "taken-over")
	if c.WorktreePath != "" {
		if _, err := gitx.CommitAll(ctx, e.Runner, c.WorktreePath, c.Key+": work in progress (taken over)"); err != nil {
			return fmt.Errorf("commit work in progress before take-over: %w", err)
		}
	}
	return e.pushCard(ctx, c, p, "taken over by human")
}

// closeGatesForCard rejects the card's open gates and publishes each change,
// so open boards drop them from Needs you without a reload.
func (e *Engine) closeGatesForCard(ctx context.Context, cardID int64, note string) {
	closed, err := e.Store.CloseOpenGatesForCard(ctx, cardID, note)
	if err != nil {
		e.Log.Error("close gates", "card", cardID, "err", err)
	}
	for _, g := range closed {
		e.publishGate(g)
	}
}

// retryWithHint sends a card back to col with an answer as its hint; a
// return to Building starts its review and stage counts over. The caller
// holds the card lock.
func (e *Engine) retryWithHint(ctx context.Context, c *store.Card, col, actor, hint, reason string) error {
	c.Hint = hint
	if col == board.Building {
		c.ReviewRound, c.StageAttempt = 0, 0
	}
	return e.move(ctx, c, col, actor, reason)
}

// applyDecision carries out a decision on card c's gate of kind, whose
// return column is ret. Decide uses it for the human; the Answerer and dark
// factory mode use it so their decisions take the same paths. The caller
// holds the card lock.
func (e *Engine) applyDecision(ctx context.Context, c *store.Card, p *store.Project, kind, ret, actor string, approve bool, d GateDecision) error {
	closeCard := func(label string) error {
		c.Labels = append(c.Labels, label)
		e.Previews.Stop(previewKey("card", c.ID))
		return e.move(ctx, c, board.Done, actor, label)
	}
	retry := func(col string) error { return e.retryWithHint(ctx, c, col, actor, d.Note, kind+": retry") }
	var err error
	switch kind {
	case "spec_questions":
		if approve {
			// Only a human grants protected paths; no agent can.
			c.AllowProtected = c.AllowProtected || (d.Action == "allow_protected" && actor == "human")
			err = e.recheckSpec(ctx, c, actor, "answered; re-checking spec")
		} else {
			c.SpecRequested = false
			err = e.move(ctx, c, board.ToDo, actor, "returned to To do for edits")
		}
	case "plan_approval":
		if approve {
			err = e.advance(ctx, p, c, board.Building, actor, "plan approved")
		} else {
			c.Hint = d.Note
			err = e.move(ctx, c, board.Planning, actor, "plan rejected; re-planning")
		}
	case "push_approval":
		switch {
		case approve:
			reason := "push approved"
			if actor != "human" {
				reason += " (" + actor + ")" // pushCard records git as the actor
			}
			err = e.pushCard(ctx, c, p, reason)
		case d.Action == "close":
			err = closeCard("closed")
		default:
			c.Hint = d.Note
			c.ReviewRound, c.StageAttempt = 0, 0
			err = e.move(ctx, c, board.Building, actor, "changes requested")
		}
	case "fixer_exhausted", "escalation", "review_exhausted":
		switch {
		case approve && d.Action == "take_over":
			err = e.takeOver(ctx, c, p)
		case approve && d.Action == "overrule" && kind == "review_exhausted":
			c.ReviewRound = 0
			err = e.move(ctx, c, board.Verifying, actor, "reviewer overruled")
		case approve:
			col := ret
			if col == "" || col == board.NeedsYou {
				col = board.Building
			}
			err = retry(col)
		default:
			err = closeCard("closed")
		}
	case "memory_proposal":
		switch {
		case approve:
			err = e.pushCard(ctx, c, p, "memory proposal accepted")
		case d.Action == "revise":
			c.Hint = d.Note
			err = e.move(ctx, c, board.Building, actor, "revise proposal")
		default:
			err = closeCard("rejected")
		}
	case "merge_blocked":
		c.MergeWaitSince, c.AutoMerge = 0, approve
		c.RefreshCount = 0 // try again: the factory may rebase it again
		reason := "merge taken over by you"
		if approve {
			reason = "merge: try again"
		}
		err = e.move(ctx, c, board.Done, actor, reason)
	case "pr_feedback":
		if approve {
			c.FeedbackRounds++
			if note := strings.TrimSpace(d.Note); note != "" {
				c.Hint += "\nFrom the human: " + note + "\n"
			}
			err = e.reopen(ctx, c, board.Building, actor, "pull request feedback sent to the factory")
		} else {
			c.Hint = ""
			err = e.move(ctx, c, board.Done, actor, "pull request feedback ignored")
		}
	case "setup_approval":
		if approve {
			err = e.approveSetup(ctx, c, p)
		} else {
			err = closeCard("rejected")
		}
	default:
		err = fmt.Errorf("unknown gate kind %s", kind)
	}
	return err
}

// recheckSpec sends an answered card back to To do for another spec check.
// The caller holds the card lock.
func (e *Engine) recheckSpec(ctx context.Context, c *store.Card, actor, reason string) error {
	c.SpecRequested = true
	return e.move(ctx, c, board.ToDo, actor, reason)
}
