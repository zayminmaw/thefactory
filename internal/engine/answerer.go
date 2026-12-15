package engine

// The Answerer: in dark factory mode it answers the questions the Spec
// Checker, Test Author, Implementer and Fixer would otherwise send to the
// human (docs/github.md › Dark factory mode).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"thefactory/internal/store"
)

// maxAnswererRuns bounds the Answerer per card, so a card that keeps asking
// reaches the human.
const maxAnswererRuns = 3

type answerOut struct {
	Status  string `json:"status"` // answered | needs_human
	Summary string `json:"summary"`
	Answers []struct {
		Question string `json:"question"`
		Answer   string `json:"answer"`
	} `json:"answers"`
}

// tryAnswerer runs the Answerer on qs when the project is in dark factory
// mode. Only the Spec Checker, Test Author, Implementer and Fixer call it
// (through askOrAnswer). handled reports that the card moved on with the answers; otherwise
// the caller sends the questions to the human.
func (e *Engine) tryAnswerer(ctx context.Context, cardID, gen int64, role, returnCol string, qs []string) (handled bool, err error) {
	c, p, err := e.cardAndProject(ctx, cardID)
	if err != nil || !p.Settings.DarkFactory {
		return false, err
	}
	used, err := e.Store.CountRuns(ctx, cardID, RoleAnswerer)
	if err != nil {
		return false, err
	}
	if used >= maxAnswererRuns {
		e.note(ctx, cardID, "system", "note", fmt.Sprintf("The Answerer already ran %d times on this card, so these questions go to you.", used))
		return false, nil
	}
	dir := e.WS.RepoPath(p.Name)
	if c.WorktreePath != "" {
		if _, err := os.Stat(c.WorktreePath); err == nil {
			dir = c.WorktreePath
		}
	}
	cfg, err := e.loadProjectConfig(p, dir)
	if err != nil {
		return false, nil // the human gets the questions; the config error shows elsewhere
	}
	thread, err := e.threadSection(ctx, cardID)
	if err != nil {
		return false, err
	}
	var qb strings.Builder
	for i, q := range qs {
		fmt.Fprintf(&qb, "%d. %s\n", i+1, q)
	}
	sections := []section{{Title: "Questions from the " + roleTitle(role), Body: qb.String(), Data: true}, thread}
	if plan, err := e.planSection(ctx, cardID); err == nil {
		sections = append(sections, plan)
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	sections = append(sections, e.memorySection(dir, cardText(c)))
	res, err := e.runAgent(ctx, agentReq{Card: c, Project: p, Cfg: cfg, Role: RoleAnswerer, Dir: dir, Sections: sections,
		Prompt: fmt.Sprintf("Answer the %d question(s) from the %s, or hand them to the human.", len(qs), roleTitle(role))})
	if err != nil {
		if ctx.Err() != nil {
			return false, err
		}
		e.note(ctx, cardID, "system", "note", "The Answerer failed ("+err.Error()+"), so these questions go to you.")
		return false, nil
	}
	var out answerOut
	if err := res.decode(&out); err != nil || out.Status != "answered" || len(out.Answers) == 0 {
		why := strings.TrimSpace(out.Summary)
		if why == "" {
			why = "it could not answer them"
		}
		e.note(ctx, cardID, RoleAnswerer, "note", "Passed to you: "+why)
		return false, nil
	}
	var hint strings.Builder
	hint.WriteString("Answers from the Answerer (dark factory mode):\n")
	for _, a := range out.Answers {
		e.note(ctx, cardID, RoleAnswerer, "answer", "Q: "+a.Question+"\n\nA: "+a.Answer)
		fmt.Fprintf(&hint, "- %s\n  %s\n", a.Question, strings.ReplaceAll(a.Answer, "\n", "\n  "))
	}
	// The same paths a human answer takes (Decide).
	err = e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		if role == RoleSpecChecker {
			return e.recheckSpec(ctx, c, RoleAnswerer, "answered by the Answerer; re-checking spec")
		}
		return e.retryWithHint(ctx, c, returnCol, RoleAnswerer, hint.String(), "questions answered by the Answerer")
	})
	if err != nil && !errors.Is(err, ErrStale) {
		return false, err
	}
	return true, nil
}

func roleTitle(role string) string {
	switch role {
	case RoleSpecChecker:
		return "Spec Checker"
	case RoleTestAuthor:
		return "Test Author"
	case RoleImplementer:
		return "Implementer"
	case RoleFixer:
		return "Fixer"
	}
	return role
}
