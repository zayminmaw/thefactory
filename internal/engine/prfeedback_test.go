package engine

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/gitd"
	"thefactory/internal/store"
)

// commitOnMain adds a commit to the default branch of the fake GitHub repo.
func commitOnMain(t *testing.T, src, file, body string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(filepath.Join(src, file)), 0o755)
	os.WriteFile(filepath.Join(src, file), []byte(body), 0o644)
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "main moves: "+file)
}

func (h *harness) pushedWithPR(id int64) *store.Card {
	h.t.Helper()
	h.waitFor("pushed with a PR", func() bool { c := h.card(id); return c.Column == board.Done && c.PRNumber > 0 })
	return h.card(id)
}

func (h *harness) threadHas(id int64, text string) bool {
	msgs, _ := h.e.Store.ListThread(h.ctx, id)
	for _, m := range msgs {
		if strings.Contains(m.Body, text) {
			return true
		}
	}
	return false
}

// main moved after the push: before merging, the factory rebases the branch,
// runs CI and pushes again; the PR follows; then it merges.
func TestRefreshWhenBaseMovesThenMerges(t *testing.T) {
	h, hub := newHubHarness(t, nil)
	on := true
	p := h.connected(ProjectPatch{AutoMergeLow: &on})
	c := h.newCard(p, "Add feature")
	first := h.pushedWithPR(c.ID).PushedSHA

	commitOnMain(t, h.src, "other.txt", "other\n")
	h.e.watchMerges(h.ctx) // fetches before merging, sees main moved
	h.waitFor("rebased and pushed", func() bool { return h.card(c.ID).PushedSHA != first && !h.e.isRefreshing(c.ID) })
	got := h.card(c.ID)
	if got.RefreshCount != 1 || got.Column != board.Done || !got.AutoMerge || !h.threadHas(c.ID, "CI passed, pushed") {
		t.Fatalf("after refresh: %+v", got)
	}
	git(t, h.src, "merge-base", "--is-ancestor", "main", "factory/"+c.Key) // the branch has main's commit
	if len(hub.merges) != 0 {
		t.Fatal("merged before the rebase")
	}
	h.e.watchMerges(h.ctx)
	if got := h.card(c.ID); !got.Merged || len(hub.merges) != 1 {
		t.Fatalf("not merged after the rebase: %+v %v", got, hub.merges)
	}
}

// A conflicting PR goes back to Verifying; the Implementer resolves the
// conflict, the Reviewer looks again, and the card is pushed again.
func TestRefreshConflictGoesBackThroughReview(t *testing.T) {
	var mu sync.Mutex
	resolved := 0
	h, hub := newHubHarness(t, func(spec backend.RunSpec) *backend.Result {
		if spec.Skill == "factory-implement" && strings.Contains(spec.Prompt, "Rebase this branch") {
			mu.Lock()
			resolved++
			mu.Unlock()
			backend.FakeGit(spec.Worktree, "rebase", "origin/main") // stops on the conflict
			backend.FakeGit(spec.Worktree, "checkout", "--theirs", "src/feature.txt")
			backend.FakeGit(spec.Worktree, "add", "-A")
			backend.FakeGit(spec.Worktree, "-c", "core.editor=true", "rebase", "--continue")
			return backend.FakeResult(map[string]any{"summary": "resolved", "notes_for_fixer": "", "questions": []string{}})
		}
		return nil
	})
	on := true
	p := h.connected(ProjectPatch{AutoMergeLow: &on})
	c := h.newCard(p, "Add feature")
	first := h.pushedWithPR(c.ID).PushedSHA

	commitOnMain(t, h.src, "src/feature.txt", "main's version\n")
	hub.state = "dirty"
	h.e.checkMerged(h.ctx)
	h.e.watchMerges(h.ctx)
	t.Cleanup(func() {
		if t.Failed() {
			got := h.card(c.ID)
			t.Logf("card: %s %s held=%s", got.Column, got.RunState, got.HeldFor)
			evs, _ := h.e.Store.ListCardEvents(h.ctx, c.ID)
			for _, ev := range evs {
				t.Logf("event: %s -> %s (%s)", ev.From, ev.To, ev.Reason)
			}
			msgs, _ := h.e.Store.ListThread(h.ctx, c.ID)
			for _, m := range msgs {
				t.Logf("thread: %s", m.Body)
			}
		}
	})
	h.waitFor("pushed again after review", func() bool {
		got := h.card(c.ID)
		return got.Column == board.Done && got.PushedSHA != first
	})
	mu.Lock()
	if resolved != 1 {
		t.Fatalf("Implementer resolved %d times", resolved)
	}
	mu.Unlock()
	events, _ := h.e.Store.ListCardEvents(h.ctx, c.ID)
	var path []string
	for _, ev := range events {
		path = append(path, ev.To+" ("+ev.Reason+")")
	}
	joined := strings.Join(path, " > ")
	if !strings.Contains(joined, "verifying (rebase onto the latest default branch)") || !strings.Contains(joined, "review (rebase conflicts resolved; reviewing again)") {
		t.Fatalf("path: %s", joined)
	}
	got := h.card(c.ID)
	if got.RefreshCount != 1 || got.PRNumber != 1 {
		t.Fatalf("card %+v", got)
	}
	git(t, h.src, "merge-base", "--is-ancestor", "main", "factory/"+c.Key)
	hub.state = "clean"
	h.e.watchMerges(h.ctx)
	if !h.card(c.ID).Merged {
		t.Fatal("not merged")
	}
}

// Past the limit the factory stops rebasing on its own and asks.
func TestRefreshLimit(t *testing.T) {
	h, hub := newHubHarness(t, nil)
	on := true
	p := h.connected(ProjectPatch{AutoMergeLow: &on})
	c := h.newCard(p, "Add feature")
	h.pushedWithPR(c.ID)
	unlock := h.e.lockCard(c.ID)
	cc := h.card(c.ID)
	cc.RefreshCount = maxAutoRefresh
	h.e.Store.UpdateCard(h.ctx, cc)
	unlock()
	hub.state = "behind"
	h.e.watchMerges(h.ctx)
	g := h.gate(c.ID, "merge_blocked")
	if !strings.Contains(g.Summary, "already rebased it 2 times") {
		t.Fatalf("gate %s", g.Summary)
	}
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	if got := h.card(c.ID); got.RefreshCount != 0 || got.Column != board.Done {
		t.Fatalf("try again: %+v", got)
	}
}

// PR feedback: ask mode opens a gate; sending it reworks the card with the
// feedback as its hint and pushes to the same PR; ignoring it does nothing.
// Auto mode reworks at once, up to the limit.
func TestPRFeedbackAskAutoAndLimit(t *testing.T) {
	var mu sync.Mutex
	var packs []string
	h, hub := newHubHarness(t, func(spec backend.RunSpec) *backend.Result {
		if spec.Skill == "factory-implement" {
			b, _ := os.ReadFile(filepath.Join(spec.Worktree, spec.ContextFile))
			mu.Lock()
			packs = append(packs, string(b))
			mu.Unlock()
		}
		return nil
	})
	p := h.connected(ProjectPatch{})
	if p.Settings.PRFeedback != store.PRFeedbackAsk {
		t.Fatalf("default pr_feedback %q", p.Settings.PRFeedback)
	}
	c := h.newCard(p, "Add feature")
	got := h.pushedWithPR(c.ID)
	if got.FeedbackSeenAt == "" {
		t.Fatal("no feedback start time on the PR")
	}
	h.e.checkMerged(h.ctx)
	if h.card(c.ID).Column != board.Done {
		t.Fatal("no feedback yet, but the card moved")
	}

	hub.mu.Lock()
	hub.feedback = append(hub.feedback,
		gitd.FeedbackItem{Kind: "review", Author: "ana", State: "changes_requested", Body: "Rename the file.", At: "2999-01-01T00:00:00Z"},
		gitd.FeedbackItem{Kind: "inline", Author: "ana", Path: "src/feature.txt", Line: 1, Body: "Typo.", At: "2999-01-01T00:00:01Z"})
	hub.mu.Unlock()
	h.e.checkMerged(h.ctx)
	g := h.gate(c.ID, "pr_feedback")
	if !strings.Contains(g.Summary, "2 from @ana") || h.card(c.ID).FeedbackSeenAt != "2999-01-01T00:00:01Z" {
		t.Fatalf("gate %q, card %+v", g.Summary, h.card(c.ID))
	}
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{Note: "Keep it short."}); err != nil {
		t.Fatal(err)
	}
	h.waitFor("reworked and pushed", func() bool {
		got := h.card(c.ID)
		return got.Column == board.Done && got.FeedbackRounds == 1 && got.PRNumber == 1
	})
	mu.Lock()
	last := packs[len(packs)-1]
	mu.Unlock()
	for _, want := range []string{"Pull request #1 got feedback", "Review by @ana (changes requested): Rename the file.", "@ana on src/feature.txt:1: Typo.", "From the human: Keep it short."} {
		if !strings.Contains(last, want) {
			t.Fatalf("implementer pack lacks %q:\n%s", want, last)
		}
	}
	if len(hub.prs) != 1 || !h.threadHas(c.ID, "Updated pull request #1") {
		t.Fatalf("a second PR was opened (%d), or the re-push note is wrong", len(hub.prs))
	}

	// Ignore.
	hub.mu.Lock()
	hub.feedback = append(hub.feedback, gitd.FeedbackItem{Kind: "comment", Author: "bo", Body: "Nice.", At: "2999-01-02T00:00:00Z"})
	hub.mu.Unlock()
	h.e.checkMerged(h.ctx)
	g = h.gate(c.ID, "pr_feedback")
	if _, err := h.e.Decide(h.ctx, g.ID, false, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	if got := h.card(c.ID); got.Column != board.Done || got.Hint != "" || got.FeedbackRounds != 1 {
		t.Fatalf("ignored: %+v", got)
	}

	// Auto.
	auto := store.PRFeedbackAuto
	if _, err := h.e.PatchProject(h.ctx, p.ID, ProjectPatch{PRFeedback: &auto}); err != nil {
		t.Fatal(err)
	}
	bad := "sometimes"
	if _, err := h.e.PatchProject(h.ctx, p.ID, ProjectPatch{PRFeedback: &bad}); err == nil {
		t.Fatal("a bad pr_feedback value was accepted")
	}
	hub.mu.Lock()
	hub.feedback = append(hub.feedback, gitd.FeedbackItem{Kind: "comment", Author: "coderabbit", Bot: true, Body: "Consider a constant.", At: "2999-01-03T00:00:00Z"})
	hub.mu.Unlock()
	h.e.checkMerged(h.ctx)
	if got := h.card(c.ID); got.Column == board.Done || got.Column == board.NeedsYou {
		t.Fatalf("auto mode did not rework: %+v", got)
	}
	h.waitFor("auto rework pushed", func() bool { got := h.card(c.ID); return got.Column == board.Done && got.FeedbackRounds == 2 })
	if !h.threadHas(c.ID, "Reworking the card (round 2 of 3)") {
		t.Fatal("no rework note")
	}

	// Limit.
	unlock := h.e.lockCard(c.ID)
	cc := h.card(c.ID)
	cc.FeedbackRounds = maxFeedbackRounds
	h.e.Store.UpdateCard(h.ctx, cc)
	unlock()
	hub.mu.Lock()
	hub.feedback = append(hub.feedback, gitd.FeedbackItem{Kind: "comment", Author: "coderabbit", Bot: true, Body: "Again.", At: "2999-01-04T00:00:00Z"})
	hub.mu.Unlock()
	h.e.checkMerged(h.ctx)
	if g := h.gate(c.ID, "pr_feedback"); !strings.Contains(g.Summary, "already reworked it 3 times") {
		t.Fatalf("limit gate %q", g.Summary)
	}
}

// RefreshCard is the card's Rebase button.
func TestRefreshCardByHand(t *testing.T) {
	h, _ := newHubHarness(t, nil)
	p := h.connected(ProjectPatch{})
	c := h.newCard(p, "Add feature")
	first := h.pushedWithPR(c.ID).PushedSHA
	if err := h.e.RefreshCard(h.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	h.waitFor("noted up to date", func() bool { return h.threadHas(c.ID, "already contains the latest") && !h.e.isRefreshing(c.ID) })
	commitOnMain(t, h.src, "other.txt", "x\n")
	h.e.checkMerged(h.ctx)
	if err := h.e.RefreshCard(h.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	h.waitFor("rebased", func() bool { return h.card(c.ID).PushedSHA != first && !h.e.isRefreshing(c.ID) })
	if got := h.card(c.ID); got.RefreshCount != 0 {
		t.Fatalf("a rebase by hand counted against the limit: %+v", got)
	}
	todo := h.newCard(p, "Other")
	if err := h.e.RefreshCard(h.ctx, todo.ID); err == nil {
		t.Fatal("rebased a card that was never pushed")
	}
}

// A conflict only in CHANGELOG.md is settled by fixed code during a rebase:
// the card stays Done, is pushed again, and keeps its changelog entry.
func TestRefreshSettlesChangelogConflict(t *testing.T) {
	h, _ := newHubHarness(t, nil)
	p := h.connected(ProjectPatch{})
	c := h.newCard(p, "Add feature")
	first := h.pushedWithPR(c.ID).PushedSHA
	if !strings.Contains(git(t, h.src, "show", first+":CHANGELOG.md"), "("+c.Key+")") {
		t.Fatal("the card has no changelog entry to conflict on")
	}
	commitOnMain(t, h.src, "CHANGELOG.md", "# Changelog\n\n## [Unreleased]\n\n### Fixed\n- Another card (OTHER-1)\n")
	h.e.checkMerged(h.ctx)
	if err := h.e.RefreshCard(h.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	h.waitFor("rebased", func() bool { return h.card(c.ID).PushedSHA != first && !h.e.isRefreshing(c.ID) })
	got := h.card(c.ID)
	if got.Column != board.Done {
		t.Fatalf("card left Done: %s", got.Column)
	}
	log := git(t, h.src, "show", got.PushedSHA+":CHANGELOG.md")
	if !strings.Contains(log, "(OTHER-1)") || !strings.Contains(log, "("+c.Key+")") {
		t.Fatalf("changelog after the rebase:\n%s", log)
	}
}

// Two auto-merge PRs clean in the same pass: once the first merges, the
// second is not merged on the fetch taken before it, but rebased first.
func TestMergeWatcherFetchesAgainAfterAMerge(t *testing.T) {
	h, hub := newHubHarness(t, func(spec backend.RunSpec) *backend.Result {
		name := filepath.Base(spec.Worktree) + ".txt" // each card its own file, so plans do not overlap
		if spec.Skill == "factory-plan" {
			return backend.FakeResult(map[string]any{"summary": "s", "approach": "a", "steps": []string{}, "files": []string{name},
				"test_plan": []string{}, "ac_coverage": []any{}, "risk_tier": "low", "risk_reasons": []string{"small"}, "questions": []string{}})
		}
		if spec.Skill == "factory-implement" {
			os.WriteFile(filepath.Join(spec.Worktree, name), []byte("x\n"), 0o644)
			os.MkdirAll(filepath.Join(spec.Worktree, "src"), 0o755) // what the scripted Test Author's spec expects
			os.WriteFile(filepath.Join(spec.Worktree, "src", "feature.txt"), []byte("feature\n"), 0o644)
			backend.FakeGit(spec.Worktree, "add", "-A")
			backend.FakeGit(spec.Worktree, "commit", "-q", "-m", "implement")
			return backend.FakeResult(map[string]any{"summary": "done", "notes_for_fixer": "", "questions": []string{}})
		}
		return nil
	})
	on := true
	p := h.connected(ProjectPatch{AutoMergeLow: &on})
	a := h.newCard(p, "First")
	h.pushedWithPR(a.ID)
	b := h.newCard(p, "Second")
	h.pushedWithPR(b.ID)
	h.e.watchMerges(h.ctx)
	if !h.card(a.ID).Merged || h.card(b.ID).Merged || len(hub.merges) != 1 {
		t.Fatalf("after one pass: a merged=%v, b merged=%v, merges %v", h.card(a.ID).Merged, h.card(b.ID).Merged, hub.merges)
	}
	h.waitFor("b rebased", func() bool { return h.card(b.ID).RefreshCount == 1 && !h.e.isRefreshing(b.ID) })
}
