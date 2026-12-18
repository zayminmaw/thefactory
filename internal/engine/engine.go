// Package engine is the factory's deterministic core: it moves cards,
// schedules stages, runs blueprints (fixed steps around one agent step) and
// resolves gates. Agents fill only the judgment steps.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/gitd"
	"thefactory/internal/preview"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

type Engine struct {
	Store        *store.Store
	Bus          *bus.Bus
	Settings     config.Settings
	SettingsPath string
	Backends     map[string]backend.Backend
	WS           *workspace.Manager
	Runner       *sandbox.Runner
	Pusher       gitd.Pusher
	Previews     *preview.Manager
	SmokeScript  string // path of smoke.cjs
	SourceRoot   string // where the user's repos are mounted (default /mnt/source)
	Log          *slog.Logger

	mu         sync.Mutex
	settingsMu sync.Mutex // project settings read-modify-write
	cardMu     keyedMutex
	projMu     keyedMutex                   // serializes git operations on a project's clone
	kitMu      keyedMutex                   // serializes starting a project's run (runkit.go)
	overlapMu  keyedMutex                   // per project: one plan-overlap check at a time (overlap.go)
	gen        map[int64]int64              // bumped when a human interrupts a card
	cancels    map[int64]context.CancelFunc // running stage per card
	bg         sync.WaitGroup               // stages, janitor, setup and idea runs; Run waits for them
	closing    bool                         // set when Run stops; no new background work starts
	life       context.Context              // cancelled when Run stops; parent of background work
	stopLife   context.CancelFunc           // cancels life
	running    map[jobKey]stageSlot         // slots held by card stages and other agent jobs
	bstate     map[string]*backendState
	wake       chan struct{}
	ideaBusy   map[int64]bool
	refreshing map[int64]bool         // cards being rebased after their push (prfeedback.go)
	pwork      map[int64]*projectWork // per project, see remove.go
	kits       map[int64]*runKit      // per project: the Run page's run (runkit.go)
}

// jobKey names a job that holds backend slots: "card:12", "onboard:3", "idea:5".
type jobKey string

func cardJob(id int64) jobKey               { return jobKey(fmt.Sprintf("card:%d", id)) }
func otherJob(kind string, id int64) jobKey { return jobKey(fmt.Sprintf("%s:%d", kind, id)) }

// keyedMutex hands out one mutex per id.
type keyedMutex struct {
	mu sync.Mutex
	m  map[int64]*sync.Mutex
}

func (k *keyedMutex) lock(id int64) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[int64]*sync.Mutex{}
	}
	m, ok := k.m[id]
	if !ok {
		m = &sync.Mutex{}
		k.m[id] = m
	}
	k.mu.Unlock()
	m.Lock()
	return m.Unlock
}

type backendState struct {
	status         backend.Status
	rateLimitUntil time.Time
	checkedAt      time.Time
}

type stageSlot struct {
	backends []string
	build    bool
}

func New(st *store.Store, b *bus.Bus, s config.Settings, backends map[string]backend.Backend, ws *workspace.Manager, rn *sandbox.Runner, p gitd.Pusher, pv *preview.Manager) *Engine {
	e := &Engine{Store: st, Bus: b, Settings: s, Backends: backends, WS: ws, Runner: rn, Pusher: p, Previews: pv,
		Log: slog.Default(), gen: map[int64]int64{}, cancels: map[int64]context.CancelFunc{},
		running: map[jobKey]stageSlot{}, bstate: map[string]*backendState{}, wake: make(chan struct{}, 1), ideaBusy: map[int64]bool{}, refreshing: map[int64]bool{}, pwork: map[int64]*projectWork{}, kits: map[int64]*runKit{}}
	e.life, e.stopLife = context.WithCancel(context.Background())
	for name := range backends {
		e.bstate[name] = &backendState{}
	}
	e.applyAccounts(nil)
	return e
}

// applyAccounts hands each backend its active account from settings. A
// backend whose account changed from prev is marked unchecked until the
// next status check, and its rate limit (which belonged to the old
// account) is cleared. Callers hold e.mu, or own e exclusively.
func (e *Engine) applyAccounts(prev map[string]string) []string {
	var changed []string
	for name, b := range e.Backends {
		acct := e.Settings.Account(name)
		if u, ok := b.(backend.AccountUser); ok {
			u.SetAccount(acct)
		}
		if old, ok := prev[name]; ok && old != acct {
			changed = append(changed, name)
			if st := e.bstate[name]; st != nil {
				st.status = backend.Status{Name: name, Account: acct, Installed: st.status.Installed, Version: st.status.Version,
					Detail: "checking sign-in for account " + acct}
				st.rateLimitUntil = time.Time{}
			}
		}
	}
	return changed
}

// Wake nudges the scheduler.
func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) lockCard(id int64) func() { return e.cardMu.lock(id) }

func (e *Engine) lockProject(id int64) func() { return e.projMu.lock(id) }

func (e *Engine) generation(id int64) int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.gen[id]
}

// interrupt bumps a card's generation and cancels its running stage, so the
// stage's outcome is discarded.
func (e *Engine) interrupt(id int64) {
	e.mu.Lock()
	e.gen[id]++
	cancel := e.cancels[id]
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// goBG runs fn in a goroutine that Run waits for when it stops. Once Run has
// begun stopping it returns an error instead of running fn.
func (e *Engine) goBG(fn func()) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closing {
		return errors.New("the factory is shutting down")
	}
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		fn()
	}()
	return nil
}

// ---- publishing

// saveCard saves and publishes a card; the caller holds its lock.
func (e *Engine) saveCard(ctx context.Context, c *store.Card) error {
	if err := e.Store.UpdateCard(ctx, c); err != nil {
		return err
	}
	e.publishCard(c)
	return nil
}

func (e *Engine) publishCard(c *store.Card) {
	e.Bus.Publish(bus.Event{Type: "card.updated", ProjectID: c.ProjectID, Data: c})
}

func (e *Engine) publishGate(g *store.Gate) {
	e.Bus.Publish(bus.Event{Type: "gate.updated", ProjectID: g.ProjectID, Data: g})
}

// ---- project helpers

func (e *Engine) wsProject(p *store.Project) workspace.Project {
	up := p.RepoURL
	if up == "" {
		up = p.SourcePath
	}
	return workspace.Project{Name: p.Name, Upstream: up, DefaultBranch: p.DefaultBranch}
}

// loadProjectConfig loads factory.yaml from dir (a worktree or the clone).
// When the repo has none yet, the draft saved during setup is used, and
// without a draft the defaults. A file that exists but cannot be read or
// parsed is an error.
func (e *Engine) loadProjectConfig(p *store.Project, dir string) (config.Project, error) {
	if dir != "" {
		cfg, ok, err := config.LoadProject(dir)
		if err != nil {
			return config.DefaultProject(), err
		}
		if ok {
			return cfg, nil
		}
	}
	b, err := os.ReadFile(e.draftConfigPath(p))
	if errors.Is(err, fs.ErrNotExist) {
		return config.DefaultProject(), nil
	}
	if err != nil {
		return config.DefaultProject(), fmt.Errorf("setup draft of factory.yaml: %w", err)
	}
	cfg, err := config.ParseProject(b)
	if err != nil {
		return config.DefaultProject(), fmt.Errorf("setup draft of %w", err)
	}
	return cfg, nil
}

// projectConfig is loadProjectConfig for background callers that have no
// card or request to report to: an invalid config is logged and the defaults
// are used. Stages call loadProjectConfig and stop instead.
func (e *Engine) projectConfig(p *store.Project, dir string) config.Project {
	cfg, err := e.loadProjectConfig(p, dir)
	if err != nil {
		e.Log.Warn("project config invalid; using defaults", "project", p.Name, "err", err)
	}
	return cfg
}

func (e *Engine) draftDir(p *store.Project) string {
	return filepath.Join(e.Settings.DataDir, "drafts", p.Name)
}

func (e *Engine) draftConfigPath(p *store.Project) string {
	return filepath.Join(e.draftDir(p), "factory.yaml")
}

// ---- moves (all card moves go through here and are recorded)

// move sets a card's column and records the event. Caller holds the card lock.
func (e *Engine) move(ctx context.Context, c *store.Card, to, actor, reason string) error {
	from := c.Column
	c.Column = to
	c.HeldFor = ""
	if to != board.NeedsYou {
		c.ReturnColumn = ""
	}
	if to == board.Done {
		now := store.Now()
		c.DoneAt = &now
	} else if to != board.NeedsYou && c.DoneAt != nil {
		// A card that was Done goes back to work (directly, or through a
		// gate): whether the factory merges it is decided again at its next
		// push. Gates on a Done card (Needs you, then back) keep the state.
		c.DoneAt, c.AutoMerge, c.MergeWaitSince = nil, false, 0
	}
	if err := e.Store.UpdateCard(ctx, c); err != nil {
		return err
	}
	if from != to {
		e.Store.AddCardEvent(ctx, &store.CardEvent{CardID: c.ID, From: from, To: to, Actor: actor, Reason: reason})
	}
	e.publishCard(c)
	e.Wake()
	return nil
}

// advance moves a card to the next column, or holds it if that column is in
// manual mode (a human drag then releases it). A card held from Needs you
// waits in the column before the manual one.
func (e *Engine) advance(ctx context.Context, p *store.Project, c *store.Card, to, actor, reason string) error {
	if board.Mode(p.Settings.ColumnModes, to) != "manual" {
		return e.move(ctx, c, to, actor, reason)
	}
	if prev := board.Prev(to); c.Column != prev {
		if err := e.move(ctx, c, prev, actor, reason); err != nil {
			return err
		}
	}
	c.HeldFor = to
	if err := e.Store.UpdateCard(ctx, c); err != nil {
		return err
	}
	e.Store.AddCardEvent(ctx, &store.CardEvent{CardID: c.ID, From: c.Column, To: c.Column, Actor: actor, Reason: "held: " + to + " is manual"})
	e.publishCard(c)
	return nil
}

// escalate opens a gate and moves the card into Needs you. Caller holds the
// card lock.
func (e *Engine) escalate(ctx context.Context, c *store.Card, kind, returnCol, summary string, payload any) error {
	pl := []byte(`{}`)
	if payload != nil {
		pl, _ = json.Marshal(payload)
	}
	id := c.ID
	g := &store.Gate{ProjectID: c.ProjectID, CardID: &id, Kind: kind, ReturnColumn: returnCol, Summary: summary, Payload: pl}
	if err := e.Store.CreateGate(ctx, g); err != nil {
		return err
	}
	c.ReturnColumn = returnCol // move keeps it when the target is Needs you
	if err := e.move(ctx, c, board.NeedsYou, "system", kind+": "+summary); err != nil {
		return err
	}
	e.publishGate(g)
	return nil
}

// darkFactorySkips are the gates dark factory mode passes, approved, with
// this note instead of opening them (docs/github.md › Dark factory mode).
var darkFactorySkips = map[string]string{
	"plan_approval": "Dark factory mode: the high-risk plan was not sent to you for approval.",
	"push_approval": "Dark factory mode: the change was pushed without your approval.",
}

// darkFactoryAnswers are the roles whose questions the Answerer takes first
// in dark factory mode. Other roles' questions, and every other gate, come
// to the human as usual.
var darkFactoryAnswers = []string{RoleSpecChecker, RoleTestAuthor, RoleImplementer, RoleFixer}

// escalateOrSkip is escalate, except that a gate dark factory mode skips is
// approved at once instead. The caller holds the card lock.
func (e *Engine) escalateOrSkip(ctx context.Context, c *store.Card, p *store.Project, kind, returnCol, summary string, payload any) error {
	if note, ok := darkFactorySkips[kind]; ok && p.Settings.DarkFactory {
		e.note(ctx, c.ID, "system", "note", note)
		// The actor shows in the card history: "plan approved · dark factory".
		return e.applyDecision(ctx, c, p, kind, returnCol, "dark factory", true, GateDecision{})
	}
	return e.escalate(ctx, c, kind, returnCol, summary, payload)
}

// errHandled means a stage already placed the card (usually in Needs you);
// the scheduler treats it as a clean end.
var errHandled = errors.New("handled")

// stop ends a stage by escalating the card (or skipping the gate in dark
// factory mode), unless a human interrupted it. It always returns
// errHandled (or the escalation's own error).
func (e *Engine) stop(ctx context.Context, cardID, gen int64, kind, returnCol, summary string, payload any) error {
	err := e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		return e.escalateOrSkip(ctx, c, p, kind, returnCol, summary, payload)
	})
	if err != nil && !errors.Is(err, ErrStale) {
		return err
	}
	return errHandled
}

// updateCard applies fn to the card under its lock and saves it, unless a
// human interrupted the stage.
func (e *Engine) updateCard(ctx context.Context, cardID, gen int64, fn func(c *store.Card)) error {
	return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		fn(c)
		return e.Store.UpdateCard(ctx, c)
	})
}

// note posts a system note on the card thread.
func (e *Engine) note(ctx context.Context, cardID int64, author, kind, body string) {
	m := &store.ThreadMessage{CardID: cardID, Author: author, Kind: kind, Body: body}
	if err := e.Store.AddThreadMessage(ctx, m); err == nil {
		e.Bus.Publish(bus.Event{Type: "thread.message", ProjectID: e.cardProject(ctx, cardID), Data: m})
	}
}

// artifact stores a text artifact for a card.
// artifact stores a display-only record (CI logs, smoke output, reports).
// A failed save is logged; nothing later depends on the record.
func (e *Engine) artifact(ctx context.Context, cardID, runID int64, kind, name string, blob []byte, path string) {
	if _, err := e.saveArtifact(ctx, cardID, runID, kind, name, blob, path); err != nil {
		e.Log.Error("artifact", "kind", kind, "card", cardID, "err", err)
	}
}

// saveArtifact stores an artifact that later steps or the human depend on
// (plan, contract tests, review, onboarding, memory diff) and returns the
// store error so the caller can stop instead of going on without it.
func (e *Engine) saveArtifact(ctx context.Context, cardID, runID int64, kind, name string, blob []byte, path string) (*store.Artifact, error) {
	cid := cardID
	a := &store.Artifact{CardID: &cid, Kind: kind, Name: name, Blob: blob, Path: path, SHA256: sha(blob)}
	if runID != 0 {
		r := runID
		a.RunID = &r
	}
	if err := e.Store.AddArtifact(ctx, a); err != nil {
		return nil, fmt.Errorf("save %s artifact: %w", kind, err)
	}
	e.Bus.Publish(bus.Event{Type: "artifact.created", ProjectID: e.cardProject(ctx, cardID), Data: a})
	return a, nil
}

var ErrStale = errors.New("card changed while the stage ran")

func (e *Engine) apply(ctx context.Context, cardID, gen int64, fn func(c *store.Card, p *store.Project) error) error {
	unlock := e.lockCard(cardID)
	defer unlock()
	if e.generation(cardID) != gen {
		return ErrStale
	}
	c, p, err := e.cardAndProject(ctx, cardID)
	if err != nil {
		return err
	}
	return fn(c, p)
}

// cardAndProject loads a card and its project.
func (e *Engine) cardAndProject(ctx context.Context, cardID int64) (*store.Card, *store.Project, error) {
	c, err := e.Store.GetCard(ctx, cardID)
	if err != nil {
		return nil, nil, err
	}
	p, err := e.Store.GetProject(ctx, c.ProjectID)
	return c, p, err
}

func (e *Engine) cardProject(ctx context.Context, cardID int64) int64 {
	pid, _ := e.Store.CardProjectID(ctx, cardID)
	return pid
}
