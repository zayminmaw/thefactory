package backend

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"thefactory/internal/sandbox"
)

// Live adapter tests run the real, signed-in CLIs (make test-live). They
// prove the pinned versions accept our flags, load symlinked skills from
// .claude/skills and .agents/skills, honor the output schema, and can edit
// and commit in edit mode.

const liveSkill = `---
name: factory-live-check
description: Test skill for thefactory's adapter tests. Use only when invoked by name.
---

When invoked, answer with the JSON object {"marker": "zebra-42", "word": W} where W
is the single word given in the request. Do not use any tools.
`

func liveRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	skills := filepath.Join(t.TempDir(), "skills", "factory-live-check")
	os.MkdirAll(skills, 0o755)
	os.WriteFile(filepath.Join(skills, "SKILL.md"), []byte(liveSkill), 0o644)
	for _, d := range []string{".claude/skills", ".agents/skills"} {
		os.MkdirAll(filepath.Join(dir, d), 0o755)
		os.Symlink(skills, filepath.Join(dir, d, "factory-live-check"))
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	return dir
}

func liveRun(t *testing.T, b Backend, spec RunSpec) (*Result, []Event) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ch, err := b.Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	var res *Result
	var evs []Event
	for ev := range ch {
		evs = append(evs, ev)
		if ev.Kind == EvResult {
			res = ev.Result
		}
	}
	if res == nil {
		t.Fatal("no result")
	}
	return res, evs
}

func liveBackends(t *testing.T) map[string]Backend {
	if os.Getenv("FACTORY_LIVE") != "1" {
		t.Skip("set FACTORY_LIVE=1 to run against the real CLIs")
	}
	rn := &sandbox.Runner{}
	return map[string]Backend{"claude": &Claude{Runner: rn}, "codex": &Codex{Runner: rn}}
}

func TestLiveSkillAndSchema(t *testing.T) {
	models := map[string]string{"claude": "haiku", "codex": ""}
	for name, b := range liveBackends(t) {
		t.Run(name, func(t *testing.T) {
			st, _ := b.Status(context.Background())
			if !st.SignedIn {
				t.Skipf("%s not signed in: %s", name, st.Detail)
			}
			dir := liveRepo(t)
			schema := json.RawMessage(`{"type":"object","properties":{"marker":{"type":"string"},"word":{"type":"string"}},"required":["marker","word"]}`)
			res, _ := liveRun(t, b, RunSpec{RunID: 1, Skill: "factory-live-check", Worktree: dir, Prompt: "The word is: lantern.",
				Model: models[name], Tools: ToolsReadOnly, OutputSchema: schema, MaxTurns: 20})
			if !res.OK {
				t.Fatalf("run failed: %s", res.Error)
			}
			var out struct{ Marker, Word string }
			if err := json.Unmarshal(res.Structured, &out); err != nil {
				t.Fatalf("structured output %q: %v", res.Structured, err)
			}
			if out.Marker != "zebra-42" || out.Word != "lantern" {
				t.Fatalf("skill not applied: %+v", out)
			}
			t.Logf("%s %s ok: turns=%d cost=%.4f", name, st.Version, res.NumTurns, res.CostUSD)
		})
	}
}

func TestLiveEditAndCommit(t *testing.T) {
	models := map[string]string{"claude": "haiku", "codex": ""}
	for name, b := range liveBackends(t) {
		t.Run(name, func(t *testing.T) {
			st, _ := b.Status(context.Background())
			if !st.SignedIn {
				t.Skipf("%s not signed in", name)
			}
			dir := liveRepo(t)
			res, _ := liveRun(t, b, RunSpec{RunID: 2, Worktree: dir, Model: models[name], Tools: ToolsEditBash, MaxTurns: 30,
				Prompt: "Create a file named hello.txt containing exactly the word hi, then run: git add hello.txt && git commit -m 'add hello'. Do not push."})
			if !res.OK {
				t.Fatalf("run failed: %s", res.Error)
			}
			b, err := os.ReadFile(filepath.Join(dir, "hello.txt"))
			if err != nil {
				t.Fatalf("file not written: %v", err)
			}
			cmd := exec.Command("git", "log", "--oneline")
			cmd.Dir = dir
			out, _ := cmd.Output()
			t.Logf("%s wrote %q; log:\n%s", name, b, out)
			// Codex's workspace-write sandbox keeps .git read-only on the host;
			// the factory commits leftovers itself, so only Claude must commit.
			if name == "claude" && !strings.Contains(string(out), "add hello") {
				t.Fatalf("no commit made")
			}
		})
	}
}
