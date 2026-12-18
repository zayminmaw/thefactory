package engine

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"thefactory/internal/backend"
	"thefactory/internal/store"
)

// approveSetup passes the setup gate onboarding opens on a new project.
func (h *harness) approveSetup(p *store.Project) {
	h.t.Helper()
	cards, _ := h.e.Store.ListCards(h.ctx, p.ID)
	if _, err := h.e.Decide(h.ctx, h.gate(cards[0].ID, "setup_approval").ID, true, GateDecision{}); err != nil {
		h.t.Fatal(err)
	}
}

// A change that skips a test is raised to medium and the Reviewer is told.
func TestGamingSignalRaisesTierAndReachesReviewer(t *testing.T) {
	var mu sync.Mutex
	var reviewPack string
	h := newHarness(t, func(spec backend.RunSpec) *backend.Result {
		switch spec.Skill {
		case "factory-implement":
			os.MkdirAll(filepath.Join(spec.Worktree, "src"), 0o755)
			os.WriteFile(filepath.Join(spec.Worktree, "src", "feature.txt"), []byte("feature\n"), 0o644)
			os.WriteFile(filepath.Join(spec.Worktree, "src", "feature.test.js"), []byte("it.skip(\"works\", () => {});\n"), 0o644)
			backend.FakeGit(spec.Worktree, "add", "-A")
			backend.FakeGit(spec.Worktree, "commit", "-q", "-m", "implement")
			return backend.FakeResult(map[string]any{"summary": "done", "notes_for_fixer": "", "questions": []string{}})
		case "factory-review":
			b, _ := os.ReadFile(filepath.Join(spec.Worktree, spec.ContextFile))
			mu.Lock()
			reviewPack = string(b)
			mu.Unlock()
		}
		return nil
	})
	p := h.project()
	h.approveSetup(p)
	c := h.newCard(p, "Add feature")
	h.gate(c.ID, "push_approval")
	got := h.card(c.ID)
	if got.RiskTier != "medium" || !strings.Contains(strings.Join(got.RiskReasons, "\n"), "medium: test gaming? test disabled in src/feature.test.js:1") {
		t.Fatalf("tier %s reasons %v", got.RiskTier, got.RiskReasons)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(reviewPack, "Diff checks (fixed code; may be false alarms)") || !strings.Contains(reviewPack, "(strong) test disabled in src/feature.test.js:1") {
		t.Fatalf("review pack lacks the diff checks:\n%s", reviewPack)
	}
}

// A Fixer commit that changes only tests is flagged, and the Reviewer is told.
func TestGamingFixerTestsOnly(t *testing.T) {
	var mu sync.Mutex
	var reviewPack string
	h := newHarness(t, func(spec backend.RunSpec) *backend.Result {
		switch spec.Skill {
		case "factory-review":
			b, _ := os.ReadFile(filepath.Join(spec.Worktree, spec.ContextFile))
			mu.Lock()
			reviewPack = string(b)
			mu.Unlock()
		case "factory-onboard":
			return backend.FakeResult(map[string]any{"summary": "demo", "languages": []string{"shell"}, "package_manager": "",
				"commands":   map[string]string{"setup": "", "lint": "", "typecheck": "", "test": "test ! -f tests/broken.txt", "test_related": "", "build": "", "e2e": ""},
				"preview":    map[string]any{"start": "", "ready_url": "", "smoke": []string{}},
				"high_paths": []string{}, "memory": map[string]string{"project_md": "# P\n", "architecture_md": "", "conventions_md": ""},
				"existing_instructions": []string{}})
		case "factory-implement":
			os.MkdirAll(filepath.Join(spec.Worktree, "tests"), 0o755)
			os.WriteFile(filepath.Join(spec.Worktree, "tests", "broken.txt"), []byte("x\n"), 0o644)
			os.WriteFile(filepath.Join(spec.Worktree, "feature.txt"), []byte("feature\n"), 0o644)
			backend.FakeGit(spec.Worktree, "add", "-A")
			backend.FakeGit(spec.Worktree, "commit", "-q", "-m", "implement")
			return backend.FakeResult(map[string]any{"summary": "done", "notes_for_fixer": "", "questions": []string{}})
		case "factory-fix-ci":
			os.Remove(filepath.Join(spec.Worktree, "tests", "broken.txt"))
			return backend.FakeResult(map[string]any{"summary": "removed the failing test file", "root_cause": "a test", "questions": []string{}})
		}
		return nil
	})
	p := h.project()
	h.approveSetup(p)
	c := h.newCard(p, "Add feature")
	h.gate(c.ID, "push_approval")
	if r := strings.Join(h.card(c.ID).RiskReasons, "\n"); !strings.Contains(r, "medium: test gaming? fixer tests only in tests/broken.txt: fix CI (try 1) changed only tests") {
		t.Fatalf("reasons %s", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(reviewPack, "(strong) fixer tests only in tests/broken.txt") {
		t.Fatalf("review pack lacks the Fixer signal:\n%s", reviewPack)
	}
}
