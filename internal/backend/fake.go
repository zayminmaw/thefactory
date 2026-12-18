package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"thefactory/internal/sandbox"
)

// Fake is a scripted backend for tests and for running the factory without
// real CLIs (FACTORY_FAKE_BACKENDS=1). It acts in the worktree like a very
// literal agent so the deterministic pipeline can be exercised end to end.
type Fake struct {
	BackendName string
	// Handler overrides the default behavior per skill. Return nil to fall
	// back to the default.
	Handler func(spec RunSpec) *Result
	Delay   time.Duration
	// Runner, when set, performs the fake agent's file and git changes as
	// the agent user (container mode).
	Runner *sandbox.Runner
	accountHolder
}

// SignIn: the fake backend has nothing to sign in to.
func (f *Fake) SignIn() (SignIn, bool) { return SignIn{}, false }

func (f *Fake) Name() string { return f.BackendName }

func (f *Fake) Status(ctx context.Context) (Status, error) {
	return Status{Name: f.BackendName, Account: f.account(), Installed: true, Version: "fake", SignedIn: true, Detail: "fake backend"}, nil
}

func (f *Fake) Check(ctx context.Context, model string) error { return nil }

func (f *Fake) Run(ctx context.Context, spec RunSpec) (<-chan Event, error) {
	ch := make(chan Event, 8)
	go func() {
		defer close(ch)
		ch <- Event{Kind: EvInit, Model: "fake-" + spec.Model, Skills: linkedSkills(spec.Worktree)}
		if f.Delay > 0 {
			select {
			case <-time.After(f.Delay):
			case <-ctx.Done():
				ch <- Event{Kind: EvResult, Result: &Result{Cancelled: true, Error: "cancelled"}}
				return
			}
		}
		var res *Result
		if f.Handler != nil {
			res = f.Handler(spec)
		}
		if res == nil {
			res = fakeDefault(spec, f.Runner)
		}
		ch <- Event{Kind: EvText, Text: fmt.Sprintf("[fake %s] %s", spec.Skill, res.Text), TurnCount: 1}
		if res.RateLimited {
			ch <- Event{Kind: EvRateLimit, Text: res.Error} // as the real adapters report it
		}
		ch <- Event{Kind: EvResult, Result: res}
	}()
	return ch, nil
}

// linkedSkills reports the skills linked in dir, as a real CLI lists what it
// found at startup. The bundled stand-in keeps the list non-empty, as it is
// for the real CLIs.
func linkedSkills(dir string) []string {
	out := []string{"fake-bundled"}
	ents, _ := os.ReadDir(filepath.Join(dir, ".claude", "skills"))
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func ok(v any) *Result {
	b, _ := json.Marshal(v)
	return &Result{OK: true, Structured: b, Text: string(b), NumTurns: 1, SessionID: "fake"}
}

// FakeGit runs git in the worktree (as the current user; tests only).
func FakeGit(dir string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-c", "user.name=fake", "-c", "user.email=fake@localhost"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, out)
	}
	return nil
}

// fakeSh runs a shell script in the worktree, as the agent user when a
// runner is set.
func fakeSh(rn *sandbox.Runner, wt, script string) {
	if rn == nil {
		rn = &sandbox.Runner{}
	}
	rn.Shell(context.Background(), wt, []string{"GIT_AUTHOR_NAME=fake", "GIT_AUTHOR_EMAIL=fake@localhost", "GIT_COMMITTER_NAME=fake", "GIT_COMMITTER_EMAIL=fake@localhost"}, time.Minute, script)
}

func fakeDefault(spec RunSpec, rn *sandbox.Runner) *Result {
	wt := spec.Worktree
	switch spec.Skill {
	case "factory-spec-check":
		return ok(map[string]any{"status": "pass", "summary": "ready", "questions": []string{}})
	case "factory-plan":
		return ok(map[string]any{"summary": "add the feature file", "approach": "Write src/feature.txt.", "steps": []string{"write the file"},
			"files": []string{"src/feature.txt"}, "test_plan": []string{"CI checks the file"}, "ac_coverage": []map[string]string{{"ac": "AC-1", "how": "file exists"}},
			"risk_tier": "low", "risk_reasons": []string{"one small file"}, "questions": []string{}})
	case "factory-implement":
		fakeSh(rn, wt, `mkdir -p src && printf 'feature\n' > src/feature.txt && git add -A && git commit -q -m implement`)
		return ok(map[string]any{"summary": "wrote src/feature.txt", "notes_for_fixer": "nothing special", "questions": []string{}})
	case "factory-fix-ci":
		fakeSh(rn, wt, `rm -f broken.txt && git add -A && git commit -q -m fix`)
		return ok(map[string]any{"summary": "removed broken.txt", "root_cause": "stray file", "questions": []string{}})
	case "factory-review":
		return ok(map[string]any{"verdict": "pass", "summary": "looks right", "findings": []any{}, "ac_results": []map[string]string{{"ac": "AC-1", "status": "met", "evidence": "file exists"}}})
	case "factory-release":
		return ok(map[string]any{"category": "Added", "entry": "Feature file"})
	case "factory-answer":
		return ok(map[string]any{"status": "answered", "summary": "from the card", "answers": []map[string]string{{"question": "the question", "answer": "Do what the card says."}}})
	case "factory-author-tests":
		fakeSh(rn, wt, `mkdir -p e2e && printf 'expects src/feature.txt\n' > e2e/feature.spec.txt && git add -A && git commit -q -m tests`)
		return ok(map[string]any{"summary": "one test", "tests": []map[string]any{{"path": "e2e/feature.spec.txt", "ac_ids": []string{"AC-1"}}}})
	case "factory-librarian":
		fakeSh(rn, wt, `mkdir -p .factory/memory && printf '\n- Remove stray broken.txt files before CI.\n' >> .factory/memory/gotchas.md`)
		return ok(map[string]any{"title": "Note the broken.txt trap", "rationale": "seen on 3 cards", "files_changed": []string{".factory/memory/gotchas.md"}})
	case "factory-write-tickets":
		// The draft carries every image the chat sent (files are <id>.<ext>).
		imageIDs := []int64{}
		for _, p := range spec.Images {
			if id, err := strconv.ParseInt(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)), 10, 64); err == nil {
				imageIDs = append(imageIDs, id)
			}
		}
		return ok(map[string]any{"reply": "Here is a first card.", "project_md": "# Project\n\nA demo.\n",
			"initializer": map[string]any{"stack": "Plain shell scripts.", "acceptance_criteria": []map[string]string{}}, "cards": []map[string]any{{
				"title": "Show a greeting", "description": "Greet the user.", "type": "feature", "priority": 2,
				"acceptance_criteria": []map[string]string{{"given": "the home page", "when": "it loads", "then": "it says hello"}}, "blocked_by_titles": []string{}, "image_ids": imageIDs}}})
	case "factory-onboard":
		return ok(map[string]any{"summary": "a demo repo", "languages": []string{"shell"}, "package_manager": "",
			"commands":   map[string]string{"setup": "", "lint": "", "typecheck": "", "test": "test ! -f broken.txt && { test ! -f e2e/feature.spec.txt || test -f src/feature.txt; }", "test_related": "", "build": "", "e2e": "test ! -f e2e/feature.spec.txt || test -f src/feature.txt"},
			"preview":    map[string]any{"start": "", "ready_url": "", "smoke": []string{}},
			"high_paths": []string{}, "memory": map[string]string{"project_md": "# Project\n\nDemo.\n", "architecture_md": "", "conventions_md": ""},
			"existing_instructions": []string{}})
	}
	if strings.Contains(spec.Prompt, `{"ok": true}`) {
		return ok(map[string]bool{"ok": true})
	}
	return &Result{Error: "fake backend has no behavior for " + spec.Skill}
}

// FakeResult builds a successful structured result (tests).
func FakeResult(v any) *Result { return ok(v) }
