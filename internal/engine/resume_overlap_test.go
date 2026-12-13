package engine

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/store"
)

// implementCalls records each Implementer run's resume id and prompt; the
// first run stops at a usage limit, then second answers the resumed run.
type implementCalls struct {
	mu      sync.Mutex
	resumes []string
	prompts []string
}

func (ic *implementCalls) handler(second func(backend.RunSpec) *backend.Result) func(backend.RunSpec) *backend.Result {
	return func(s backend.RunSpec) *backend.Result {
		if s.Skill != "factory-implement" {
			return nil
		}
		ic.mu.Lock()
		ic.resumes = append(ic.resumes, s.ResumeSession)
		ic.prompts = append(ic.prompts, s.Prompt)
		n := len(ic.resumes)
		ic.mu.Unlock()
		switch n {
		case 1:
			return &backend.Result{Error: "Claude AI usage limit reached", RateLimited: true, SessionID: "sess-1", NumTurns: 3}
		case 2:
			return second(s)
		}
		return nil
	}
}

func (ic *implementCalls) got() ([]string, []string) {
	ic.mu.Lock()
	defer ic.mu.Unlock()
	return slices.Clone(ic.resumes), slices.Clone(ic.prompts)
}

// waitRateLimitedThenClear waits for the card's Implementer to stop at the
// limit, checks the backend paused, and lifts the pause as a reset would.
func (h *harness) waitRateLimitedThenClear(cardID int64) {
	h.t.Helper()
	h.waitFor("rate-limited run", func() bool {
		r, err := h.e.Store.LatestRun(h.ctx, cardID, RoleImplementer)
		return err == nil && r.Status == "rate_limited"
	})
	if h.e.backendReady("claude") {
		h.t.Fatal("claude not paused after a usage limit in the result")
	}
	if col := h.card(cardID).Column; col != board.Building {
		h.t.Fatalf("card left Building on a rate limit: %s", col)
	}
	h.e.mu.Lock()
	h.e.bstate["claude"].rateLimitUntil = time.Time{}
	h.e.mu.Unlock()
	h.e.Wake()
}

func (h *harness) waitDone(cardID int64) {
	h.t.Helper()
	h.waitFor("card done", func() bool {
		c := h.card(cardID)
		if c.Column == board.NeedsYou {
			g, _ := h.e.Store.OpenGateForCard(h.ctx, cardID)
			h.t.Fatalf("card escalated: %+v", g)
		}
		return c.Column == board.Done
	})
}

func TestRateLimitResumesSession(t *testing.T) {
	var ic implementCalls
	h := newHarness(t, ic.handler(func(backend.RunSpec) *backend.Result { return nil }))
	p := h.project()
	c := h.newCard(p, "Add feature")
	h.waitRateLimitedThenClear(c.ID)
	h.waitDone(c.ID)
	resumes, prompts := ic.got()
	if !slices.Equal(resumes, []string{"", "sess-1"}) {
		t.Fatalf("resume ids %q", resumes)
	}
	if !strings.Contains(prompts[1], "stopped at a usage limit") {
		t.Fatalf("resumed prompt %q", prompts[1])
	}
}

func TestRateLimitResumeFallsBackToFresh(t *testing.T) {
	var ic implementCalls
	h := newHarness(t, ic.handler(func(backend.RunSpec) *backend.Result {
		return &backend.Result{Error: "No conversation found with session ID: sess-1"}
	}))
	p := h.project()
	c := h.newCard(p, "Add feature")
	h.waitRateLimitedThenClear(c.ID)
	h.waitDone(c.ID)
	resumes, prompts := ic.got()
	if !slices.Equal(resumes, []string{"", "sess-1", ""}) {
		t.Fatalf("resume ids %q", resumes)
	}
	if strings.Contains(prompts[2], "usage limit") {
		t.Fatalf("fresh run told it resumes: %q", prompts[2])
	}
	thread, _ := h.e.Store.ListThread(h.ctx, c.ID)
	if !slices.ContainsFunc(thread, func(m store.ThreadMessage) bool { return strings.Contains(m.Body, "starting a fresh session") }) {
		t.Fatal("no note about the fresh fallback")
	}
}

// Two cards whose plans touch the same file: the later one waits for the
// earlier one to be Done and merged before it builds. A squash merge counts.
func TestOverlappingPlansWait(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	a := h.newCard(p, "First")
	h.waitFor("first plan", func() bool {
		_, err := h.e.Store.LatestArtifact(h.ctx, a.ID, "plan_json")
		return err == nil
	})
	b := h.newCard(p, "Second")
	h.waitDone(a.ID)
	A := h.card(a.ID)
	// Pushed but not merged: the second card must not build yet.
	time.Sleep(500 * time.Millisecond)
	early, _ := h.e.Store.ListRuns(h.ctx, b.ID)
	if slices.ContainsFunc(early, func(r *store.Run) bool { return r.Role == RoleImplementer }) {
		t.Fatal("second card started building before the first was merged")
	}
	if r, err := h.e.CheckMergesNow(h.ctx, p.ID); err != nil || !slices.Equal(r.Waiting, []string{A.Key}) {
		t.Fatalf("check before merge: %+v, %v", r, err)
	}
	mergedAt := time.Now().UnixMilli()
	for _, args := range [][]string{{"merge", "-q", "--squash", "factory/" + A.Key}, {"commit", "-q", "-m", A.Key + " (#1)"}} {
		if err := backend.FakeGit(h.src, args...); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := h.e.CheckMergesNow(h.ctx, p.ID); err != nil || !slices.Equal(r.Merged, []string{A.Key}) {
		t.Fatalf("check after merge: %+v, %v", r, err)
	}
	h.waitDone(b.ID)
	A, B := h.card(a.ID), h.card(b.ID)
	if !slices.Contains(B.BlockedBy, a.ID) || slices.Contains(A.BlockedBy, b.ID) {
		t.Fatalf("blocked_by: first %v, second %v", A.BlockedBy, B.BlockedBy)
	}
	runs, _ := h.e.Store.ListRuns(h.ctx, b.ID)
	for _, r := range runs {
		if r.Role == RoleImplementer && r.StartedAt < mergedAt {
			t.Fatalf("second card built (run %d at %d) before the first was merged (%d)", r.ID, r.StartedAt, mergedAt)
		}
	}
	thread, _ := h.e.Store.ListThread(h.ctx, b.ID)
	if !slices.ContainsFunc(thread, func(m store.ThreadMessage) bool {
		return strings.Contains(m.Body, A.Key+" (src/feature.txt)")
	}) {
		t.Fatal("no note naming the overlapping card and file")
	}
}

func TestSharedPathsAndWaitingOn(t *testing.T) {
	got := sharedPaths([]string{"./src/a.go", "src/b.go", "docs/x.md", "", "src/a.go"}, []string{"src/a.go", "docs", "web/"})
	if !slices.Equal(got, []string{"docs/x.md", "src/a.go"}) {
		t.Fatalf("shared %v", got)
	}
	if got := sharedPaths([]string{"src/ab.go"}, []string{"src/a"}); len(got) != 0 {
		t.Fatalf("prefix without a slash matched: %v", got)
	}
	cards := []*store.Card{{ID: 1}, {ID: 2, BlockedBy: []int64{1}}, {ID: 3, BlockedBy: []int64{2, 9}}, {ID: 4, BlockedBy: []int64{1}, Column: board.Done}}
	if w := waitingOn(cards, 1); !w[2] || !w[3] || w[4] || w[1] {
		t.Fatalf("waiting on 1: %v", w)
	}
	if w := waitingOn(cards, 3); len(w) != 0 {
		t.Fatalf("waiting on 3: %v", w)
	}
}

// A merge the check cannot see would hold a gated project forever: marking
// the initializer merged by hand lets the other cards start. A merge check
// does not start while the project is being removed.
func TestMarkMergedByHand(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	init := &store.Card{ProjectID: p.ID, Title: "Initialize the project", Kind: store.KindInitializer, Type: "chore",
		Column: board.Done, PushedSHA: "abc123"}
	other := &store.Card{ProjectID: p.ID, Title: "Feature", Type: "feature", Column: board.Ready}
	for _, c := range []*store.Card{init, other} {
		col, sha := c.Column, c.PushedSHA
		if err := h.e.CreateCard(h.ctx, c); err != nil {
			t.Fatal(err)
		}
		c = h.card(c.ID)
		c.Column, c.PushedSHA = col, sha
		if err := h.e.Store.UpdateCard(h.ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	var inv *ErrInvalid
	if err := h.e.MarkMergedByHand(h.ctx, other.ID); !errors.As(err, &inv) {
		t.Fatalf("marking a card that is not Done: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	if got := h.card(other.ID); got.Column != board.Ready || got.RunState == "running" {
		t.Fatalf("card started while the initializer was unmerged: %s/%s", got.Column, got.RunState)
	}

	h.e.mu.Lock()
	h.e.projectWorkLocked(p.ID).removing = true
	h.e.mu.Unlock()
	if _, err := h.e.CheckMergesNow(h.ctx, p.ID); !errors.As(err, &inv) {
		t.Fatalf("merge check during removal: %v", err)
	}
	h.e.mu.Lock()
	h.e.projectWorkLocked(p.ID).removing = false
	h.e.mu.Unlock()

	if err := h.e.MarkMergedByHand(h.ctx, init.ID); err != nil {
		t.Fatal(err)
	}
	if !h.card(init.ID).Merged {
		t.Fatal("initializer not marked merged")
	}
	if err := h.e.MarkMergedByHand(h.ctx, init.ID); !errors.As(err, &inv) {
		t.Fatalf("marking twice: %v", err)
	}
	h.waitFor("gated card starts", func() bool { return h.card(other.ID).Column != board.Ready })
}
