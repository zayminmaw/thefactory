package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/store"
)

const ghURL = "https://github.com/o/demo.git"

// fakeHub stands in for GitHub: git traffic to ghURL goes to the local source
// repo, and PRs live in memory.
type fakeHub struct {
	*gitd.Service
	local string

	mu       sync.Mutex
	prs      map[int]*gitd.PR
	checks   string
	state    string // mergeable_state
	merges   []string
	noToken  bool
	openErrs int
	hidden   bool                // the token cannot read check runs
	getErr   error               // GetPR fails with it
	listed   int                 // MergedPRs calls
	branches map[int]string      // PR number -> head branch
	feedback []gitd.FeedbackItem // returned by PRFeedback, filtered by since
}

func (f *fakeHub) up(u string) string {
	if u == ghURL {
		return f.local
	}
	return u
}

func (f *fakeHub) Sync(ctx context.Context, project, upstream string) error {
	return f.Service.Sync(ctx, project, f.up(upstream))
}

// Push pushes and, as GitHub does, moves an open PR's head with its branch.
func (f *fakeHub) Push(ctx context.Context, project, upstream, workRepo, branch string) (string, error) {
	sha, err := f.Service.Push(ctx, project, f.up(upstream), workRepo, branch)
	if err == nil {
		f.mu.Lock()
		for n, b := range f.branches {
			if pr := f.prs[n]; b == branch && pr.State == "open" {
				pr.HeadSHA = sha
			}
		}
		f.mu.Unlock()
	}
	return sha, err
}

func (f *fakeHub) PRFeedback(_ context.Context, _ string, _ int, since string) ([]gitd.FeedbackItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []gitd.FeedbackItem
	for _, it := range f.feedback {
		if it.At > since {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeHub) TokenStatus(context.Context) (gitd.TokenStatus, error) {
	if f.noToken {
		return gitd.TokenStatus{}, nil
	}
	return gitd.TokenStatus{Set: true, Login: "me"}, nil
}

func (f *fakeHub) CheckRemote(_ context.Context, u string) (gitd.RemoteCheck, error) {
	return gitd.RemoteCheck{Repo: "o/demo", CanPush: u == ghURL, Detail: "fake"}, nil
}

func (f *fakeHub) OpenPR(ctx context.Context, upstream, branch, base, title, body string) (gitd.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	head, err := gitx.Plain{}.Git(ctx, f.local, "rev-parse", branch)
	if err != nil {
		return gitd.PR{}, err
	}
	for n, b := range f.branches {
		if pr := f.prs[n]; b == branch && pr.State == "open" {
			return *pr, nil // GitHub refuses a second open PR for a branch
		}
	}
	n := len(f.prs) + 1
	f.branches[n] = branch
	pr := &gitd.PR{Number: n, URL: fmt.Sprintf("https://github.com/o/demo/pull/%d", n), State: "open", HeadSHA: strings.TrimSpace(head)}
	f.prs[n] = pr
	return *pr, nil
}

func (f *fakeHub) GetPR(_ context.Context, _ string, n int, _ bool) (gitd.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return gitd.PR{}, f.getErr
	}
	pr := *f.prs[n]
	t := true
	pr.Mergeable, pr.MergeableState, pr.Checks, pr.CheckRunsHidden = &t, f.state, f.checks, f.hidden
	return pr, nil
}

func (f *fakeHub) MergedPRs(_ context.Context, _ string, nums []int) ([]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed++
	var out []int
	for _, n := range nums {
		if pr := f.prs[n]; pr != nil && pr.Merged {
			out = append(out, n)
		}
	}
	return out, nil
}

func (f *fakeHub) MergePR(_ context.Context, _ string, n int, sha, method, title string) (gitd.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr := f.prs[n]
	if pr.HeadSHA != sha {
		return gitd.PR{}, os.ErrInvalid
	}
	// As GitHub does, the merge moves the default branch.
	g := gitx.Plain{Env: []string{"GIT_AUTHOR_NAME=hub", "GIT_AUTHOR_EMAIL=hub@hub", "GIT_COMMITTER_NAME=hub", "GIT_COMMITTER_EMAIL=hub@hub"}}
	if _, err := g.Git(context.Background(), f.local, "merge", "-q", "--no-ff", "-m", title, f.branches[n]); err != nil {
		return gitd.PR{}, err
	}
	pr.Merged, pr.State = true, "closed"
	f.merges = append(f.merges, method+" "+title)
	return *pr, nil
}

func newHubHarness(t *testing.T, handler func(backend.RunSpec) *backend.Result) (*harness, *fakeHub) {
	var hub *fakeHub
	h := newHarnessWith(t, handler, func(s *gitd.Service, src string) gitd.Pusher {
		hub = &fakeHub{Service: s, local: src, prs: map[int]*gitd.PR{}, branches: map[int]string{}, checks: "success", state: "clean"}
		return hub
	})
	return h, hub
}

// connected returns a project connected to the fake GitHub, setup approved.
func (h *harness) connected(pp ProjectPatch) *store.Project {
	p := h.project()
	h.approveSetup(p)
	u := ghURL
	pp.RepoURL = &u
	p, err := h.e.PatchProject(h.ctx, p.ID, pp)
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

func TestDarkFactoryAnswersQuestionsSkipsGatesAndMerges(t *testing.T) {
	var mu sync.Mutex
	asked := false
	h, hub := newHubHarness(t, func(s backend.RunSpec) *backend.Result {
		mu.Lock()
		defer mu.Unlock()
		switch s.Skill {
		case "factory-spec-check":
			if !asked {
				asked = true
				return backend.FakeResult(map[string]any{"status": "questions", "summary": "unclear", "questions": []string{"Which file name?"}})
			}
		case "factory-plan":
			return backend.FakeResult(map[string]any{"summary": "s", "approach": "a", "steps": []string{}, "files": []string{"src/feature.txt"},
				"test_plan": []string{}, "ac_coverage": []any{}, "risk_tier": "high", "risk_reasons": []string{"planner thinks high"}, "questions": []string{}})
		}
		return nil
	})
	on := true
	p := h.connected(ProjectPatch{DarkFactory: &on})
	if p.RepoURL != ghURL || !p.Settings.DarkFactory {
		t.Fatalf("project %+v", p)
	}
	c := h.newCard(p, "Add feature")
	h.waitFor("pushed with a PR", func() bool { got := h.card(c.ID); return got.Column == board.Done && got.PRNumber > 0 })
	got := h.card(c.ID)
	if got.RiskTier != "high" || !got.AutoMerge {
		t.Fatalf("card %+v", got)
	}
	events, _ := h.e.Store.ListCardEvents(h.ctx, c.ID)
	skipped := 0
	for _, ev := range events {
		if ev.To == board.NeedsYou {
			t.Fatalf("dark factory stopped in Needs you: %s", ev.Reason)
		}
		if ev.Actor == "dark factory" || strings.HasSuffix(ev.Reason, "(dark factory)") {
			skipped++
		}
	}
	if skipped != 2 {
		t.Fatalf("want the plan and push approvals in the history as dark factory's, got %d: %+v", skipped, events)
	}
	thread, _ := h.e.Store.ListThread(h.ctx, c.ID)
	answered := false
	for _, m := range thread {
		answered = answered || (m.Author == RoleAnswerer && m.Kind == "answer")
	}
	if !answered {
		t.Fatalf("no Answerer answer in the thread: %+v", thread)
	}

	hub.checks = "pending"
	h.e.watchMerges(h.ctx)
	if got := h.card(c.ID); got.Merged || got.MergeWaitSince == 0 {
		t.Fatalf("merged while checks run: %+v", got)
	}
	hub.checks = "success"
	h.e.watchMerges(h.ctx)
	if got := h.card(c.ID); !got.Merged || len(hub.merges) != 1 || !strings.HasPrefix(hub.merges[0], "squash "+c.Key) {
		t.Fatalf("not merged: %+v %v", got, hub.merges)
	}
}

func TestAutoMergeLowTierAndMergeBlocked(t *testing.T) {
	h, hub := newHubHarness(t, nil)
	on := true
	p := h.connected(ProjectPatch{AutoMergeLow: &on})
	c := h.newCard(p, "Add feature")
	h.waitFor("pushed with a PR", func() bool { got := h.card(c.ID); return got.Column == board.Done && got.PRNumber > 0 })
	if got := h.card(c.ID); got.RiskTier != board.TierLow || !got.AutoMerge {
		t.Fatalf("card %+v", got)
	}
	hub.checks = "failure"
	h.e.watchMerges(h.ctx)
	g := h.gate(c.ID, "merge_blocked")
	if !strings.Contains(g.Summary, "checks failed") || h.card(c.ID).Column != board.NeedsYou {
		t.Fatalf("gate %+v", g)
	}
	// Taking the merge over turns auto-merge off for the card.
	if _, err := h.e.Decide(h.ctx, g.ID, false, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	got := h.card(c.ID)
	if got.Column != board.Done || got.AutoMerge {
		t.Fatalf("after take over: %+v", got)
	}
	hub.checks = "success"
	h.e.watchMerges(h.ctx)
	if len(hub.merges) != 0 {
		t.Fatal("merged a card the human took over")
	}
	// The merge check sees the human's (squash) merge through GitHub.
	hub.prs[got.PRNumber].Merged = true
	if res, err := h.e.CheckMergesNow(h.ctx, p.ID); err != nil || len(res.Merged) != 1 || hub.listed != 1 {
		t.Fatalf("merge check: %+v %v (%d list calls)", res, err, hub.listed)
	}
}

// A token that cannot read check runs (fine-grained) merges on GitHub's
// merge state; an error retrying cannot fix goes to the human at once.
func TestAutoMergeHiddenChecksAndReadErrors(t *testing.T) {
	h, hub := newHubHarness(t, nil)
	on := true
	p := h.connected(ProjectPatch{AutoMergeLow: &on})
	c := h.newCard(p, "Add feature")
	h.waitFor("pushed with a PR", func() bool { got := h.card(c.ID); return got.Column == board.Done && got.PRNumber > 0 })

	// A temporary error waits.
	hub.getErr = errors.New("dial tcp: i/o timeout")
	h.e.watchMerges(h.ctx)
	if got := h.card(c.ID); got.Column != board.Done || got.MergeWaitSince == 0 {
		t.Fatalf("temporary error: %+v", got)
	}
	hub.getErr = nil

	// Check runs hidden and GitHub says a check is not green: wait.
	hub.hidden, hub.checks, hub.state = true, "none", "unstable"
	h.e.watchMerges(h.ctx)
	if got := h.card(c.ID); got.Column != board.Done || got.Merged || len(hub.merges) != 0 {
		t.Fatalf("merged while GitHub reports unstable: %+v", got)
	}

	// A permanent error goes to Needs you without waiting 6 hours.
	hub.getErr = fmt.Errorf("read commit statuses: %w", gitd.PermanentError{Msg: "GitHub answered 403: Resource not accessible by personal access token"})
	h.e.watchMerges(h.ctx)
	g := h.gate(c.ID, "merge_blocked")
	if !strings.Contains(g.Summary, "403") || h.card(c.ID).Column != board.NeedsYou {
		t.Fatalf("gate %+v", g)
	}
	// Try again once fixed: GitHub reports clean, so the factory merges.
	hub.getErr, hub.state = nil, "clean"
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	h.e.watchMerges(h.ctx)
	if got := h.card(c.ID); !got.Merged || len(hub.merges) != 1 {
		t.Fatalf("not merged with hidden check runs and a clean state: %+v %v", got, hub.merges)
	}
}

func TestOpenPRDecision(t *testing.T) {
	h, _ := newHubHarness(t, nil)
	p := &store.Project{Name: "demo", RepoURL: ghURL, DefaultBranch: "main", Settings: store.ProjectSettings{AutoMergeLow: true}}
	for tier, want := range map[string]bool{board.TierLow: true, board.TierMedium: false, board.TierHigh: false} {
		c := &store.Card{Key: "X-1", Title: "t", Branch: "main", RiskTier: tier}
		h.e.openPR(h.ctx, c, p, "Pushed.")
		if c.PRNumber == 0 || c.AutoMerge != want {
			t.Errorf("%s: pr %d auto %v, want auto %v", tier, c.PRNumber, c.AutoMerge, want)
		}
	}
}

func TestOriginURLAndCompareLink(t *testing.T) {
	h, _ := newHubHarness(t, nil)
	git(t, h.src, "remote", "add", "origin", "git@github.com:o/demo.git")
	if got := originURL(h.src); got != "git@github.com:o/demo.git" {
		t.Fatalf("origin %q", got)
	}
	// A linked worktree reads the common config.
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, h.src, "worktree", "add", "-q", wt)
	if got := originURL(wt); got != "git@github.com:o/demo.git" {
		t.Fatalf("worktree origin %q", got)
	}
	p := h.project()
	c := h.newCard(p, "Add feature")
	h.waitDone(c.ID)
	v, err := h.e.CardPRView(h.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v.CompareURL, "https://github.com/o/demo/compare/main...factory/"+c.Key+"?") ||
		!strings.Contains(v.CompareURL, "quick_pull=1") {
		t.Fatalf("view %+v", v)
	}
	rv, err := h.e.Remote(h.ctx, p.ID)
	if err != nil || rv.Kind != "folder" || rv.ConnectURL != "https://github.com/o/demo.git" || rv.CanMerge || rv.CantMerge == "" {
		t.Fatalf("remote %+v %v", rv, err)
	}
}

// A folder project cannot open or merge PRs: dark factory mode cannot be
// turned on; left on (from before the remote went away), the push note says
// nothing was merged, and the Done card's thread is closed.
func TestFolderPushWarnsAutoMergeAndClosesThread(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	cards, _ := h.e.Store.ListCards(h.ctx, p.ID)
	if _, err := h.e.Decide(h.ctx, h.gate(cards[0].ID, "setup_approval").ID, true, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	on := true
	var inv *ErrInvalid
	if _, err := h.e.PatchProject(h.ctx, p.ID, ProjectPatch{DarkFactory: &on}); !errors.As(err, &inv) {
		t.Fatalf("dark factory on a folder project: %v", err)
	}
	p, err := h.e.updateProject(h.ctx, p.ID, func(p *store.Project) { p.Settings.DarkFactory = true })
	if err != nil {
		t.Fatal(err)
	}
	c := h.newCard(p, "Add feature")
	h.waitFor("pushed", func() bool { return h.card(c.ID).Column == board.Done })
	thread, _ := h.e.Store.ListThread(h.ctx, c.ID)
	warned := false
	for _, m := range thread {
		warned = warned || strings.Contains(m.Body, "Dark factory mode is on, but nothing was merged: this project pushes to its local folder")
	}
	if !warned {
		t.Fatalf("no dark factory warning in the push note: %+v", thread)
	}
	if _, err := h.e.PostThread(h.ctx, c.ID, "can you merge it?", "answer"); !errors.As(err, &inv) {
		t.Fatalf("post to a Done card's thread: %v", err)
	}
}
