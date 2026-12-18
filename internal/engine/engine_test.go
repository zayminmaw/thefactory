package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/preview"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

type harness struct {
	t   *testing.T
	e   *Engine
	src string
	ctx context.Context
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitx.Plain{Env: []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}}.Git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newHarness(t *testing.T, handler func(backend.RunSpec) *backend.Result) *harness {
	return newHarnessWith(t, handler, nil)
}

// newHarnessWith wraps the git service, for tests that fake GitHub.
func newHarnessWith(t *testing.T, handler func(backend.RunSpec) *backend.Result, wrap func(*gitd.Service, string) gitd.Pusher) *harness {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	os.MkdirAll(src, 0o755)
	git(t, src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "README.md"), []byte("# demo\n"), 0o644)
	for _, d := range []string{"src", "e2e"} {
		os.MkdirAll(filepath.Join(src, d), 0o755)
		os.WriteFile(filepath.Join(src, d, ".keep"), nil, 0o644)
	}
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "init")

	skills := filepath.Join(root, "skills")
	for _, def := range roles {
		s := def.Skill
		os.MkdirAll(filepath.Join(skills, s), 0o755)
		os.WriteFile(filepath.Join(skills, s, "SKILL.md"), []byte("---\nname: "+s+"\ndescription: x\n---\n"), 0o644)
	}
	st, err := store.Open(filepath.Join(root, "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := config.DefaultSettings()
	s.DataDir = filepath.Join(root, "data")
	s.SkillsDir = skills
	rn := &sandbox.Runner{}
	svc := &gitd.Service{Dir: filepath.Join(s.DataDir, "gitd")}
	var pusher gitd.Pusher = svc
	if wrap != nil {
		pusher = wrap(svc, src)
	}
	ws := &workspace.Manager{DataDir: s.DataDir, SkillsDir: skills, Run: rn, Git: pusher}
	backs := map[string]backend.Backend{
		"claude": &backend.Fake{BackendName: "claude", Handler: handler},
		"codex":  &backend.Fake{BackendName: "codex", Handler: handler},
	}
	e := New(st, bus.New(), s, backs, ws, rn, pusher, preview.New(rn, 4100, 4199))
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		if err := e.Run(ctx); err != nil {
			t.Errorf("engine: %v", err)
		}
		close(runDone)
	}()
	// Stop the engine and wait for its stages before TempDir cleanup.
	t.Cleanup(func() { cancel(); <-runDone })
	return &harness{t: t, e: e, src: src, ctx: context.Background()}
}

func (h *harness) waitFor(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

func (h *harness) card(id int64) *store.Card {
	c, err := h.e.Store.GetCard(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *harness) project() *store.Project {
	p, err := h.e.CreateProject(h.ctx, NewProject{Name: "demo", SourcePath: h.src})
	if err != nil {
		h.t.Fatal(err)
	}
	h.waitFor("project ready", func() bool {
		pp, _ := h.e.Store.GetProject(h.ctx, p.ID)
		if pp.Status == "error" {
			h.t.Fatalf("project error: %s", pp.StatusDetail)
		}
		return pp.Status == "ready"
	})
	p, _ = h.e.Store.GetProject(h.ctx, p.ID)
	return p
}

func (h *harness) newCard(p *store.Project, title string) *store.Card {
	c := &store.Card{ProjectID: p.ID, Title: title, Type: "feature", AC: []store.AC{{Given: "the repo", When: "CI runs", Then: "src/feature.txt exists"}}}
	if err := h.e.CreateCard(h.ctx, c); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.e.MoveCard(h.ctx, c.ID, board.Ready, nil); err != nil {
		h.t.Fatal(err)
	}
	return c
}

func (h *harness) gate(cardID int64, kind string) *store.Gate {
	var g *store.Gate
	h.waitFor("gate "+kind, func() bool {
		g, _ = h.e.Store.OpenGateForCard(h.ctx, cardID)
		return g != nil && g.Kind == kind
	})
	return g
}

func TestLowRiskCardFlowsToDoneAndPushes(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	// Onboarding opened a setup gate with drafts; approve it.
	cards, _ := h.e.Store.ListCards(h.ctx, p.ID)
	if len(cards) != 1 || cards[0].Kind != "setup" {
		t.Fatalf("want a setup card, got %+v", cards)
	}
	setup := cards[0]
	g := h.gate(setup.ID, "setup_approval")
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	if got := h.card(setup.ID); got.Column != board.Done {
		t.Fatalf("setup card in %s", got.Column)
	}
	yaml := git(t, h.src, "show", "factory/"+setup.Key+":.factory/factory.yaml")
	if !strings.Contains(yaml, "broken.txt") {
		t.Fatalf("setup branch factory.yaml: %s", yaml)
	}

	c := h.newCard(p, "Add feature")
	h.waitDone(c.ID)
	got := h.card(c.ID)
	if got.PushedSHA == "" || got.RiskTier != "low" {
		t.Fatalf("card %+v", got)
	}
	if out := git(t, h.src, "show", "factory/"+c.Key+":src/feature.txt"); out != "feature" {
		t.Fatalf("pushed branch content %q", out)
	}
	if out := git(t, h.src, "show", "factory/"+c.Key+":CHANGELOG.md"); !strings.Contains(out, "- Feature file ("+c.Key+")") {
		t.Fatalf("changelog: %s", out)
	}
	// The user's checked-out branch is untouched.
	if git(t, h.src, "rev-parse", "--abbrev-ref", "HEAD") != "main" {
		t.Fatal("user's checkout changed")
	}
	events, _ := h.e.Store.ListCardEvents(h.ctx, c.ID)
	var path []string
	for _, ev := range events {
		if ev.From != ev.To {
			path = append(path, ev.To)
		}
	}
	want := "todo ready planning building review verifying done"
	if strings.Join(path, " ") != want {
		t.Fatalf("path %v, want %s", path, want)
	}
	runs, _ := h.e.Store.ListRuns(h.ctx, c.ID)
	roles := map[string]string{}
	for _, r := range runs {
		roles[r.Role] = r.Backend
	}
	if roles[RoleReviewer] != "codex" || roles[RoleImplementer] != "claude" {
		t.Fatalf("cross-vendor review not applied: %v", roles)
	}
}

func TestFixerLoopAndMediumPushGate(t *testing.T) {
	h := newHarness(t, func(s backend.RunSpec) *backend.Result {
		switch s.Skill {
		case "factory-implement":
			os.MkdirAll(filepath.Join(s.Worktree, "src"), 0o755)
			os.WriteFile(filepath.Join(s.Worktree, "src", "feature.txt"), []byte("feature\n"), 0o644)
			os.WriteFile(filepath.Join(s.Worktree, "broken.txt"), []byte("x"), 0o644) // CI fails on this
			backend.FakeGit(s.Worktree, "add", "-A")
			backend.FakeGit(s.Worktree, "commit", "-q", "-m", "impl")
			return backend.FakeResult(map[string]any{"summary": "done", "notes_for_fixer": "I left broken.txt", "questions": []string{}})
		case "factory-plan":
			return backend.FakeResult(map[string]any{"summary": "s", "approach": "a", "steps": []string{}, "files": []string{"src/feature.txt"},
				"test_plan": []string{}, "ac_coverage": []any{}, "risk_tier": "medium", "risk_reasons": []string{"planner thinks medium"}, "questions": []string{}})
		}
		return nil
	})
	p := h.project()
	c := h.newCard(p, "Needs a fix")
	g := h.gate(c.ID, "push_approval")
	got := h.card(c.ID)
	if got.RiskTier != "medium" || got.ReturnColumn != board.Done {
		t.Fatalf("card %+v", got)
	}
	runs, _ := h.e.Store.ListRuns(h.ctx, c.ID)
	fixers := 0
	for _, r := range runs {
		if r.Role == RoleFixer {
			fixers++
		}
	}
	if fixers != 1 {
		t.Fatalf("want one fixer run, got %d", fixers)
	}
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	if h.card(c.ID).Column != board.Done {
		t.Fatal("not done after push approval")
	}
}

// A role whose skill the CLI did not load fails its run instead of
// improvising from the context pack.
func TestRunFailsWhenSkillNotLoaded(t *testing.T) {
	h := newHarness(t, nil)
	os.RemoveAll(filepath.Join(h.e.WS.SkillsDir, "factory-spec-check"))
	c := h.newCard(h.project(), "No skill")
	h.waitFor("failed spec check", func() bool {
		runs, _ := h.e.Store.ListRuns(h.ctx, c.ID)
		for _, r := range runs {
			if r.Role == RoleSpecChecker && r.Status == "failed" && strings.Contains(r.Error, "did not load the factory-spec-check skill") {
				return true
			}
		}
		return false
	})
	h.gate(c.ID, "escalation")
	runs, _ := h.e.Store.ListRuns(h.ctx, c.ID)
	for _, r := range runs {
		if r.Role != RoleSpecChecker {
			t.Fatalf("the card went on to %s after its spec check failed", r.Role)
		}
	}
}

func TestSpecQuestionsAndProtectedPaths(t *testing.T) {
	asked := false
	h := newHarness(t, func(s backend.RunSpec) *backend.Result {
		switch s.Skill {
		case "factory-spec-check":
			if !asked {
				asked = true
				return backend.FakeResult(map[string]any{"status": "questions", "summary": "unclear", "questions": []string{"Which color?"}})
			}
		case "factory-implement":
			os.MkdirAll(filepath.Join(s.Worktree, ".github"), 0o755)
			os.WriteFile(filepath.Join(s.Worktree, ".github", "ci.yml"), []byte("x"), 0o644)
			backend.FakeGit(s.Worktree, "add", "-A")
			backend.FakeGit(s.Worktree, "commit", "-q", "-m", "sneaky")
			return backend.FakeResult(map[string]any{"summary": "done", "notes_for_fixer": "", "questions": []string{}})
		}
		return nil
	})
	p := h.project()
	c := h.newCard(p, "Color it")
	g := h.gate(c.ID, "spec_questions")
	thread, _ := h.e.Store.ListThread(h.ctx, c.ID)
	if len(thread) == 0 || thread[0].Body != "Which color?" {
		t.Fatalf("thread %+v", thread)
	}
	h.e.PostThread(h.ctx, c.ID, "Blue.", "answer")
	h.e.Decide(h.ctx, g.ID, true, GateDecision{})
	g2 := h.gate(c.ID, "escalation")
	if !strings.Contains(g2.Summary, "protected paths") {
		t.Fatalf("want protected-path escalation, got %s", g2.Summary)
	}
	// Moving the card back to To do by hand closes the gate, and says so on the
	// bus so open boards drop it from Needs you.
	events, stop := h.e.Bus.Subscribe()
	defer stop()
	if _, err := h.e.MoveCard(h.ctx, c.ID, board.ToDo, nil); err != nil {
		t.Fatal(err)
	}
	if g3, _ := h.e.Store.GetGate(h.ctx, g2.ID); g3.Status != "rejected" {
		t.Fatalf("gate %s", g3.Status)
	}
	want := fmt.Sprintf(`"id":%d,`, g2.ID)
	timeout := time.After(5 * time.Second)
	for published := false; !published; {
		select {
		case msg := <-events:
			s := string(msg)
			published = strings.Contains(s, `"type":"gate.updated"`) && strings.Contains(s, want) && strings.Contains(s, `"status":"rejected"`)
		case <-timeout:
			t.Fatal("no gate.updated event for the closed gate")
		}
	}
}

// Only the human's allow_protected action grants protected paths, and the
// re-check runs with the grant in place.
func TestSpecQuestionsAllowProtected(t *testing.T) {
	asked := false
	h := newHarness(t, func(s backend.RunSpec) *backend.Result {
		if s.Skill == "factory-spec-check" && !asked {
			asked = true
			return backend.FakeResult(map[string]any{"status": "questions", "summary": "needs CI", "questions": []string{"Allow protected paths?"}})
		}
		return nil
	})
	c := h.newCard(h.project(), "Add CI")
	g := h.gate(c.ID, "spec_questions")
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{Action: "allow_protected", Note: "Yes."}); err != nil {
		t.Fatal(err)
	}
	if got := h.card(c.ID); !got.AllowProtected || !got.SpecRequested {
		t.Fatalf("card %+v", got)
	}
}

func TestChangelog(t *testing.T) {
	doc := AddChangelogEntry("", "Added", "One")
	doc = AddChangelogEntry(doc, "Added", "Two")
	doc = AddChangelogEntry(doc, "Fixed", "Three")
	doc += "\n## [1.0.0] - 2026-01-01\n### Added\n- Old\n"
	doc = AddChangelogEntry(doc, "Fixed", "Four")
	again := AddChangelogEntry(RemoveChangelogEntry(AddChangelogEntry("", "Added", "X (K-1)"), "K-1"), "Fixed", "Y (K-1)")
	if strings.Contains(again, "X (K-1)") || strings.Contains(again, "### Added") || !strings.Contains(again, "- Y (K-1)") {
		t.Fatal(again)
	}
	if strings.Count(doc, "### Added") != 2 || !strings.Contains(doc, "### Fixed\n- Four\n- Three") || !strings.Contains(doc, "- Two\n- One") {
		t.Fatal(doc)
	}
}

// A backend can be turned off after a job picked it: waiting jobs must move to
// the other backend, and running jobs must hold a slot on it before using it.
func TestBackendSwitchWhileWaitingOrRunning(t *testing.T) {
	h := newHarness(t, nil)
	h.waitFor("backends checked", func() bool { return h.e.backendUsable("claude") && h.e.backendUsable("codex") })
	cfg := config.DefaultProject()
	first := h.e.resolveBackend(nil, cfg, RoleImplementer)
	other := map[string]string{"claude": "codex", "codex": "claude"}[first]

	// acquire waits on a rate-limited backend; turning it off moves the job.
	h.e.markRateLimited(first, time.Now().Add(time.Hour))
	got := make(chan error, 1)
	ctx, cancel := context.WithTimeout(h.ctx, 20*time.Second)
	defer cancel()
	go func() {
		release, err := h.e.acquire(ctx, otherJob("idea", 1), cfg, []string{RoleImplementer})
		if err == nil {
			defer release()
			h.e.mu.Lock()
			if bs := h.e.running[otherJob("idea", 1)].backends; !slices.Equal(bs, []string{other}) {
				err = fmt.Errorf("claimed %v, want [%s]", bs, other)
			}
			h.e.mu.Unlock()
		}
		got <- err
	}()
	time.Sleep(300 * time.Millisecond)
	off := []string{first}
	if _, err := h.e.PatchSettings(SettingsPatch{DisabledBackends: &off}); err != nil {
		t.Fatal(err)
	}
	if err := <-got; err != nil {
		t.Fatalf("acquire after turning %s off: %v", first, err)
	}

	// A running job that switches backends waits for room on the new one.
	h.e.mu.Lock()
	h.e.Settings.Concurrency.PerBackend = 1
	h.e.running[cardJob(1)] = stageSlot{backends: []string{first}}
	h.e.running[cardJob(2)] = stageSlot{backends: []string{other}}
	h.e.mu.Unlock()
	if h.e.addBackend(cardJob(1), other) {
		t.Fatalf("card 1 took a %s slot past PerBackend", other)
	}
	h.e.releaseJob(cardJob(2))
	hctx, hcancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer hcancel()
	if err := h.e.holdBackend(hctx, cardJob(1), other); err != nil {
		t.Fatal(err)
	}
	h.e.mu.Lock()
	bs := h.e.running[cardJob(1)].backends
	h.e.mu.Unlock()
	if !slices.Equal(bs, []string{first, other}) {
		t.Fatalf("card 1 holds %v", bs)
	}
	if !h.e.addBackend(otherJob("untracked", 1), other) {
		t.Fatal("a job the scheduler doesn't track must not wait")
	}
	h.e.releaseJob(cardJob(1))
}

func TestDisabledBackendFallsBack(t *testing.T) {
	h := newHarness(t, nil)
	h.waitFor("backends checked", func() bool { return h.e.backendUsable("claude") && h.e.backendUsable("codex") })
	cfg := config.DefaultProject()
	if got := h.e.resolveBackend(nil, cfg, RoleReviewer); got != "codex" {
		t.Fatalf("reviewer = %s, want codex", got)
	}
	off := []string{"codex", "codex"}
	if _, err := h.e.PatchSettings(SettingsPatch{DisabledBackends: &off}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.e.Settings.DisabledBackends, []string{"codex"}) {
		t.Fatalf("disabled = %v", h.e.Settings.DisabledBackends)
	}
	if got := h.e.resolveBackend(nil, cfg, RoleReviewer); got != "claude" {
		t.Fatalf("reviewer with codex off = %s, want claude", got)
	}
	if h.e.backendReady("codex") {
		t.Fatal("a disabled backend must not be ready")
	}
	for _, v := range h.e.BackendStatuses() {
		if v.Name == "codex" && (v.State != "disabled" || v.Enabled) {
			t.Fatalf("codex view = %+v", v)
		}
	}
	bad := []string{"gpt"}
	if _, err := h.e.PatchSettings(SettingsPatch{DisabledBackends: &bad}); err == nil {
		t.Fatal("unknown backend accepted")
	}
	none := []string{}
	h.e.PatchSettings(SettingsPatch{DisabledBackends: &none})
	if !h.e.backendReady("codex") {
		t.Fatal("codex should be ready again")
	}
}

// An invalid factory.yaml in the repo is reported during setup and replaced
// by the onboarding draft, not silently ignored.
func TestInvalidRepoConfigGoesThroughOnboarding(t *testing.T) {
	h := newHarness(t, nil)
	os.MkdirAll(filepath.Join(h.src, ".factory"), 0o755)
	os.WriteFile(filepath.Join(h.src, ".factory", "factory.yaml"), []byte("version: 1\nprotected_paths: [\"secrets/[ab\"]\n"), 0o644)
	git(t, h.src, "add", ".")
	git(t, h.src, "commit", "-q", "-m", "bad config")
	p := h.project()
	cards, _ := h.e.Store.ListCards(h.ctx, p.ID)
	if len(cards) != 1 || cards[0].Kind != "setup" {
		t.Fatalf("want a setup card, got %+v", cards)
	}
	if d := cards[0].Description; !strings.Contains(d, "is invalid") || !strings.Contains(d, "invalid glob pattern") {
		t.Fatalf("setup card does not explain the invalid config: %q", d)
	}
	if g := h.gate(cards[0].ID, "setup_approval"); !strings.Contains(g.Summary, "invalid") {
		t.Fatalf("setup gate summary: %q", g.Summary)
	}
}

// A card whose worktree holds an invalid factory.yaml stops in Needs you
// with the parse error instead of running on the defaults.
func TestInvalidWorktreeConfigStopsCard(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	os.MkdirAll(filepath.Join(h.src, ".factory"), 0o755)
	os.WriteFile(filepath.Join(h.src, ".factory", "factory.yaml"), []byte("version: 1\nrisk:\n  high_paths: [\"src/{a,b\"]\n"), 0o644)
	git(t, h.src, "add", ".")
	git(t, h.src, "commit", "-q", "-m", "bad config")
	c := h.newCard(p, "Add feature")
	h.waitFor("card stopped", func() bool { return h.card(c.ID).Column == board.NeedsYou })
	g, err := h.e.Store.OpenGateForCard(h.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.Summary+string(g.Payload), "invalid glob pattern") {
		t.Fatalf("gate does not carry the parse error: %+v", g)
	}
}

// A CLAUDE.md that is a symlink to AGENTS.md must not be overwritten with a
// stub at setup approval: the write would follow the link and replace the
// real AGENTS.md.
func TestSetupKeepsSymlinkedInstructions(t *testing.T) {
	h := newHarness(t, nil)
	os.WriteFile(filepath.Join(h.src, "AGENTS.md"), []byte("# Agents\n\nkeep me\n"), 0o644)
	if err := os.Symlink("AGENTS.md", filepath.Join(h.src, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	git(t, h.src, "add", ".")
	git(t, h.src, "commit", "-q", "-m", "instructions")
	p := h.project()
	cards, _ := h.e.Store.ListCards(h.ctx, p.ID)
	if len(cards) != 1 || cards[0].Kind != "setup" {
		t.Fatalf("want a setup card, got %+v", cards)
	}
	g := h.gate(cards[0].ID, "setup_approval")
	if _, err := h.e.Decide(h.ctx, g.ID, true, GateDecision{}); err != nil {
		t.Fatal(err)
	}
	br := "factory/" + cards[0].Key
	agents := git(t, h.src, "show", br+":AGENTS.md")
	if !strings.Contains(agents, "keep me") || !strings.Contains(agents, ".factory/memory") {
		t.Fatalf("AGENTS.md on %s: %q", br, agents)
	}
	if mode := strings.Fields(git(t, h.src, "ls-tree", br, "CLAUDE.md")); len(mode) == 0 || mode[0] != "120000" {
		t.Fatalf("CLAUDE.md is no longer a symlink: %v", mode)
	}
}

// A human plan edit that fails to save must report the failure, not "saved".
func TestEditPlanReportsSaveFailure(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	c := &store.Card{ProjectID: p.ID, Title: "x", Type: "feature"}
	if err := h.e.CreateCard(h.ctx, c); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithCancel(h.ctx)
	cancel()
	if err := h.e.EditPlan(cctx, c.ID, "# plan\n"); err == nil {
		t.Fatal("EditPlan returned nil although the plan was not stored")
	}
	if err := h.e.EditPlan(h.ctx, c.ID, "# plan\n"); err != nil {
		t.Fatalf("EditPlan: %v", err)
	}
}

// The contract-test lock fails closed: a missing or corrupt record is an
// error, never "no locked tests".
func TestLockedTestsFailsClosed(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	mk := func() int64 {
		c := &store.Card{ProjectID: p.ID, Title: "x", Type: "feature"}
		if err := h.e.CreateCard(h.ctx, c); err != nil {
			t.Fatal(err)
		}
		return c.ID
	}
	save := func(id int64, blob string) {
		if _, err := h.e.saveArtifact(h.ctx, id, 0, "contract_tests", "contract-tests.json", []byte(blob), ""); err != nil {
			t.Fatal(err)
		}
	}
	missing := mk()
	if _, err := h.e.lockedTests(h.ctx, missing); err == nil {
		t.Error("missing record: want error")
	}
	corrupt := mk()
	save(corrupt, "{not json")
	if _, err := h.e.lockedTests(h.ctx, corrupt); err == nil {
		t.Error("corrupt record: want error")
	}
	skipped := mk()
	save(skipped, `{"mode":"visible","files":{},"skipped":true}`)
	if files, err := h.e.lockedTests(h.ctx, skipped); err != nil || len(files) != 0 {
		t.Errorf("skipped: files=%v err=%v", files, err)
	}
	visible := mk()
	save(visible, `{"mode":"visible","files":{"e2e/a.test.js":"abc"}}`)
	if files, err := h.e.lockedTests(h.ctx, visible); err != nil || files["e2e/a.test.js"] != "abc" {
		t.Errorf("visible: files=%v err=%v", files, err)
	}
	holdout := mk()
	save(holdout, `{"mode":"holdout","files":{"e2e/a.test.js":"abc"}}`)
	if files, err := h.e.lockedTests(h.ctx, holdout); err != nil || len(files) != 0 {
		t.Errorf("holdout: files=%v err=%v", files, err)
	}
}

// A test run that cannot complete must be an error, not "the tests fail"
// (which is what the Test Author is asked to produce).
func TestQuickTestRunReportsHarnessFailure(t *testing.T) {
	h := newHarness(t, nil)
	dir := t.TempDir()
	se := &stageEnv{card: &store.Card{ID: 1}, cfg: config.DefaultProject()}
	se.cfg.Commands.Setup, se.cfg.Commands.Test = "exit 3", "true"
	if _, _, err := h.e.quickTestRun(h.ctx, se, dir); err == nil {
		t.Error("failing setup: want error")
	}
	se.cfg.Commands.Setup, se.cfg.Commands.Test = "", "exit 1"
	if passed, _, err := h.e.quickTestRun(h.ctx, se, dir); err != nil || passed {
		t.Errorf("failing tests: passed=%v err=%v, want false, nil", passed, err)
	}
	cctx, cancel := context.WithCancel(h.ctx)
	cancel()
	if _, _, err := h.e.quickTestRun(cctx, se, dir); err == nil {
		t.Error("cancelled run: want error")
	}
}

// When git refuses to commit the agent's work, the card stops instead of
// carrying on with uncommitted changes (which skip the protected-path check
// and are missing from the pushed branch).
func TestCommitFailureStopsCard(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not found")
	}
	bin, flag := t.TempDir(), filepath.Join(t.TempDir(), "fail-commit")
	shim := "#!/bin/sh\nif [ -f '" + flag + "' ]; then for a in \"$@\"; do if [ \"$a\" = commit ]; then echo 'shim: commit refused' >&2; exit 1; fi; done; fi\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	h := newHarness(t, nil)
	p := h.project()
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := h.newCard(p, "Add feature")
	h.waitFor("card stopped", func() bool {
		col := h.card(c.ID).Column
		if col == board.Done || col == board.Review || col == board.Verifying {
			t.Fatalf("card reached %s although every commit failed", col)
		}
		return col == board.NeedsYou
	})
	g, err := h.e.Store.OpenGateForCard(h.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.Summary+string(g.Payload), "commit refused") {
		t.Fatalf("gate does not name the commit failure: %+v", g)
	}
}

// Run must not start when it cannot clear the "running" marks a crash left:
// the scheduler would skip those cards forever.
func TestRunFailsWhenResetFails(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	st.Close()
	s := config.DefaultSettings()
	s.DataDir = filepath.Join(root, "data")
	rn := &sandbox.Runner{}
	pusher := &gitd.Service{Dir: filepath.Join(s.DataDir, "gitd")}
	ws := &workspace.Manager{DataDir: s.DataDir, Run: rn, Git: pusher}
	e := New(st, bus.New(), s, map[string]backend.Backend{}, ws, rn, pusher, preview.New(rn, 4100, 4199))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Run(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("Run with a closed store: err=%v ctx=%v, want an immediate error", err, ctx.Err())
	}
}

// Switching a backend's account hands it to the adapter, marks the backend
// unchecked (so nothing starts on an account that may be signed out) until
// the re-check, and clears a rate limit that belonged to the old account.
func TestAccountSwitch(t *testing.T) {
	h := newHarness(t, nil)
	h.waitFor("backends checked", func() bool { return h.e.backendUsable("claude") })
	h.e.markRateLimited("claude", time.Now().Add(time.Hour))
	if _, err := h.e.PatchSettings(SettingsPatch{Accounts: map[string]config.BackendAccounts{"claude": {Names: []string{"work"}, Active: "work"}}}); err != nil {
		t.Fatal(err)
	}
	h.e.mu.Lock()
	rl := h.e.bstate["claude"].rateLimitUntil
	h.e.mu.Unlock()
	if !rl.IsZero() {
		t.Fatal("rate limit of the old account kept")
	}
	h.waitFor("re-checked on the new account", func() bool {
		for _, v := range h.e.BackendStatuses() {
			if v.Name == "claude" && v.Account == "work" && v.State == "ready" {
				return true
			}
		}
		return false
	})
	for _, bad := range []config.BackendAccounts{{Names: []string{"default"}}, {Names: []string{"a"}, Active: "b"}} {
		if _, err := h.e.PatchSettings(SettingsPatch{Accounts: map[string]config.BackendAccounts{"claude": bad}}); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if _, err := h.e.PatchSettings(SettingsPatch{Accounts: map[string]config.BackendAccounts{"gpt": {}}}); err == nil {
		t.Fatal("unknown backend accepted")
	}
	h.e.PatchSettings(SettingsPatch{Accounts: map[string]config.BackendAccounts{"claude": {Names: []string{"work"}, Active: "default"}}})
	if a := h.e.Settings.Account("claude"); a != "default" {
		t.Fatalf("account = %s", a)
	}
}

// The sign-in command goes through docker compose exec as the agent user in
// the container, and runs plain on the host.
func TestSignInView(t *testing.T) {
	c := &backend.Claude{Bin: "claude", Runner: &sandbox.Runner{AgentUser: "agent", AgentHome: "/home/agent"}}
	c.SetAccount("work")
	e := &Engine{Backends: map[string]backend.Backend{"claude": c, "fake": &backend.Fake{BackendName: "fake"}}, Runner: c.Runner}
	got := e.signInView("claude")
	want := "docker compose exec -u agent -e CLAUDE_CONFIG_DIR=/home/agent/.claude-work factory claude auth login"
	if got == nil || got.Command != want || got.Key != "claude-login" {
		t.Fatalf("container: %+v", got)
	}
	host := &backend.Codex{Bin: "/opt/my tools/codex", Runner: &sandbox.Runner{}}
	e = &Engine{Backends: map[string]backend.Backend{"codex": host}, Runner: host.Runner}
	if got := e.signInView("codex"); got == nil || got.Command != "'/opt/my tools/codex' login --device-auth" {
		t.Fatalf("host: %+v", got)
	}
	if e := (&Engine{Backends: map[string]backend.Backend{"fake": &backend.Fake{}}}); e.signInView("fake") != nil {
		t.Fatal("fake backend has no sign-in")
	}
}

// Removing a project refuses while its work runs, cancels it with force,
// deletes the factory's copies and records, and lets the same repo be added
// again from scratch.
func TestDeleteProject(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	fakes := []*backend.Fake{h.e.Backends["claude"].(*backend.Fake), h.e.Backends["codex"].(*backend.Fake)}
	for _, f := range fakes {
		f.Delay = time.Hour // the next agent step blocks until cancelled
	}
	c := h.newCard(p, "Slow card")
	h.waitFor("card running", func() bool { return h.card(c.ID).RunState == "running" })

	var busy *ErrBusy
	if err := h.e.DeleteProject(h.ctx, p.ID, false); !errors.As(err, &busy) {
		t.Fatalf("want ErrBusy while a run is going, got %v", err)
	}
	start := time.Now()
	if err := h.e.DeleteProject(h.ctx, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Fatalf("forced removal took %s", d)
	}
	if _, err := h.e.Store.GetProject(h.ctx, p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("project still stored: %v", err)
	}
	if _, err := h.e.Store.GetCard(h.ctx, c.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("card still stored: %v", err)
	}
	for _, dir := range []string{h.e.WS.ProjectDir(p.Name), h.e.draftDir(p), h.e.Pusher.MirrorPath(p.Name)} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s left behind (%v)", dir, err)
		}
	}
	if err := h.e.DeleteProject(h.ctx, p.ID, false); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second removal: %v", err)
	}

	for _, f := range fakes {
		f.Delay = 0
	}
	// SQLite may hand the same id out again; the new project must start clean.
	again := h.project()
	cards, _ := h.e.Store.ListCards(h.ctx, again.ID)
	if len(cards) != 1 || cards[0].Kind != store.KindSetup {
		t.Fatalf("re-added project cards: %+v", cards)
	}
}

// The Ticket Writer's stack lands in the initializer card on top of its fixed
// duties, extra criteria are capped and never repeat a fixed one, and a card
// that has left To do is left alone.
func TestApplyInitializerStack(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	c := &store.Card{ProjectID: p.ID, Title: "Initialize the project", Kind: store.KindInitializer, Type: "chore",
		AllowProtected: true, Description: initializerDescription, AC: initializerAC()}
	if err := h.e.CreateCard(h.ctx, c); err != nil {
		t.Fatal(err)
	}
	var out ticketsOut
	out.Initializer.Stack = "Next.js web app, NestJS API, Prisma with PostgreSQL."
	type ac = ticketAC
	// Restatements of the fixed criteria (case, spacing and a trailing stop
	// aside) and a repeated extra are dropped before the cap applies.
	out.Initializer.AC = []ac{
		{"A fresh  clone", "I run the setup and test commands from .factory/factory.yaml.", "they succeed without Docker"},
		{"the repo", "I read CLAUDE.md and AGENTS.md", "they point to .factory/memory/"},
		{"a fresh clone", "I run pnpm test", "it passes"},
		{"a fresh clone", "I run pnpm test", "it passes"},
	}
	for i := 0; i < maxInitializerExtraAC; i++ {
		out.Initializer.AC = append(out.Initializer.AC, ac{"the API", fmt.Sprintf("I call route %d", i), "it answers"})
	}
	note := h.e.applyInitializer(h.ctx, c.ID, out)
	got := h.card(c.ID)
	if !strings.Contains(got.Description, initializerDuties) || !strings.Contains(got.Description, "NestJS API") ||
		strings.Contains(got.Description, "chosen in the idea chat") {
		t.Fatalf("description = %q", got.Description)
	}
	if len(got.AC) != len(initializerAC())+maxInitializerExtraAC || !got.AllowProtected {
		t.Fatalf("ac = %d, allow_protected = %v", len(got.AC), got.AllowProtected)
	}
	if w := got.AC[len(initializerAC())].When; w != "I run pnpm test" {
		t.Fatalf("first extra criterion = %q, want the first non-repeat", w)
	}
	if n := got.AC[len(got.AC)-1].When; n != "I call route 1" {
		t.Fatalf("last criterion = %q, want the cap after dropping repeats", n)
	}
	if !strings.Contains(note, "now names this stack") {
		t.Fatalf("note = %q", note)
	}

	got.Column = board.Planning
	if err := h.e.Store.UpdateCard(h.ctx, got); err != nil {
		t.Fatal(err)
	}
	out.Initializer.Stack = "Rails"
	if note := h.e.applyInitializer(h.ctx, c.ID, out); !strings.Contains(note, "already started") {
		t.Fatalf("note = %q", note)
	}
	if strings.Contains(h.card(c.ID).Description, "Rails") {
		t.Fatal("a started initializer was rewritten")
	}
}

// A later idea-chat turn replaces the Ticket Writer's own stack and
// criteria but keeps what the human wrote: their criteria (an edited fixed
// one included) and their description text outside the Stack section.
func TestApplyInitializerKeepsHumanEdits(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	c := &store.Card{ProjectID: p.ID, Title: "Initialize the project", Kind: store.KindInitializer, Type: "chore",
		AllowProtected: true, Description: initializerDescription, AC: initializerAC()}
	if err := h.e.CreateCard(h.ctx, c); err != nil {
		t.Fatal(err)
	}
	var out ticketsOut
	out.Initializer.Stack = "Rails with SQLite."
	out.Initializer.AC = []ticketAC{{"a fresh clone", "I run bin/rails test", "it passes"}}
	h.e.applyInitializer(h.ctx, c.ID, out)

	// The human edits through the API: adds a criterion, rewords a fixed
	// one, and adds a note above the Stack section.
	got := h.card(c.ID)
	ac := got.AC
	ac[1].Then = "the page loads in under a second"
	ac = append(ac, store.AC{Given: "the repo", When: "I run docker compose up", Then: "the app starts"})
	desc := "Use pnpm, not npm.\n\n" + got.Description
	if _, err := h.e.PatchCard(h.ctx, c.ID, CardPatch{Description: &desc, AC: &ac}); err != nil {
		t.Fatal(err)
	}

	out.Initializer.Stack = "Next.js with Prisma."
	out.Initializer.AC = []ticketAC{{"a fresh clone", "I run pnpm test", "it passes"}}
	h.e.applyInitializer(h.ctx, c.ID, out)
	got = h.card(c.ID)
	if !strings.HasPrefix(got.Description, "Use pnpm, not npm.") || !strings.Contains(got.Description, "Next.js with Prisma.") ||
		strings.Contains(got.Description, "Rails") || strings.Count(got.Description, initializerStackHeading) != 1 {
		t.Fatalf("description = %q", got.Description)
	}
	var whens []string
	for _, a := range got.AC {
		whens = append(whens, a.When)
	}
	want := []string{"I run the setup and test commands from .factory/factory.yaml", "I open ready_url", "I read CLAUDE.md and AGENTS.md",
		"I run docker compose up", "I run pnpm test"}
	if !slices.Equal(whens, want) {
		t.Fatalf("criteria = %q, want %q", whens, want)
	}
	if got.AC[1].Then != "the page loads in under a second" {
		t.Fatalf("edited fixed criterion = %q", got.AC[1].Then)
	}
}

// The Spec Checker is told about the unfinished cards a card waits on, so it
// does not ask about code they will write. Done and deleted ones are left out.
func TestBlockersSection(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	open := &store.Card{ProjectID: p.ID, Title: "Initialize the project", Type: "chore", Description: "Scaffold a pnpm monorepo."}
	done := &store.Card{ProjectID: p.ID, Title: "Old work", Type: "chore", Column: board.Done}
	for _, c := range []*store.Card{open, done} {
		if err := h.e.CreateCard(h.ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	done.Column = board.Done
	if err := h.e.Store.UpdateCard(h.ctx, done); err != nil {
		t.Fatal(err)
	}
	c := &store.Card{ProjectID: p.ID, BlockedBy: []int64{open.ID, done.ID, 99999}}
	sec, err := h.e.blockersSection(h.ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sec.Body, "Initialize the project") || !strings.Contains(sec.Body, "pnpm monorepo") ||
		strings.Contains(sec.Body, "Old work") || !sec.Data {
		t.Fatalf("section = %+v", sec)
	}
	if sec, _ := h.e.blockersSection(h.ctx, &store.Card{BlockedBy: []int64{done.ID}}); sec.Body != "" {
		t.Fatalf("a card whose blockers are done got %q", sec.Body)
	}
}
