package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"thefactory/internal/board"
	"thefactory/internal/ci"
	"thefactory/internal/config"
	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/memory"
	"thefactory/internal/preview"
	"thefactory/internal/risk"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

// stageEnv bundles what most stages load first.
type stageEnv struct {
	card       *store.Card
	proj       *store.Project
	wp         workspace.Project
	cfg        config.Project
	wt         string
	hasCommits bool // origin/<default> exists; set by sync
}

func (se *stageEnv) base() string { return workspace.BaseRef(se.wp) }

func (e *Engine) load(ctx context.Context, cardID int64) (*stageEnv, error) {
	c, p, err := e.cardAndProject(ctx, cardID)
	if err != nil {
		return nil, err
	}
	return &stageEnv{card: c, proj: p, wp: e.wsProject(p), wt: c.WorktreePath}, nil
}

// sync refreshes the mirror and the clone, serialized per project, and
// reports whether the default branch has commits yet.
func (e *Engine) sync(ctx context.Context, p *store.Project) (bool, error) {
	unlock := e.lockProject(p.ID)
	defer unlock()
	wp := e.wsProject(p)
	if err := e.WS.Sync(ctx, wp); err != nil {
		return false, err
	}
	has, err := e.WS.HasCommits(ctx, wp)
	if err != nil {
		return false, err
	}
	if has {
		// Keep the clone's checkout at the default branch for read-only roles.
		e.Runner.Git(ctx, e.WS.RepoPath(p.Name), "checkout", "-q", "-f", "-B", p.DefaultBranch, "origin/"+p.DefaultBranch)
	}
	return has, nil
}

// ensureWorktree syncs, creates the card's worktree (running after_create)
// if needed, records it on the card and loads factory.yaml from it.
func (e *Engine) ensureWorktree(ctx context.Context, se *stageEnv, gen int64) error {
	has, err := e.sync(ctx, se.proj)
	if err != nil {
		return err
	}
	se.hasCommits = has
	unlock := e.lockProject(se.proj.ID)
	wt, created, err := e.WS.CreateWorktree(ctx, se.wp, se.card.Key)
	unlock()
	if err != nil {
		return err
	}
	se.wt = wt
	if se.cfg, err = e.loadProjectConfig(se.proj, wt); err != nil {
		return err
	}
	if created {
		if out, err := e.WS.RunHook(ctx, wt, "after_create", se.cfg.Hooks.AfterCreate, 10*time.Minute); err != nil {
			e.artifact(ctx, se.card.ID, 0, "ci_log", "after_create hook", []byte(out), "")
			return err
		}
	}
	if se.card.WorktreePath != wt {
		se.card.WorktreePath, se.card.Branch = wt, workspace.Branch(se.card.Key)
		return e.updateCard(ctx, se.card.ID, gen, func(c *store.Card) { c.WorktreePath, c.Branch = se.card.WorktreePath, se.card.Branch })
	}
	return nil
}

func (e *Engine) memorySection(dir string, texts ...string) section {
	secs := memory.Load(dir)
	return section{Title: "Project memory (.factory/memory, excerpts)", Body: memory.Select(secs, memory.Keywords(texts...), 12000), Data: true}
}

func hintSection(c *store.Card) section {
	return section{Title: "Hint from the human", Body: c.Hint, Data: true}
}

func cardText(c *store.Card) string {
	var b strings.Builder
	b.WriteString(c.Title + "\n" + c.Description + "\n")
	for _, a := range c.AC {
		b.WriteString(a.Given + " " + a.When + " " + a.Then + "\n")
	}
	return b.String()
}

// threadSection is the card's questions and answers. A failed read is an
// error: without it an agent would ask the human the same questions again.
func (e *Engine) threadSection(ctx context.Context, cardID int64) (section, error) {
	msgs, err := e.Store.ListThread(ctx, cardID)
	if err != nil {
		return section{}, fmt.Errorf("card thread: %w", err)
	}
	var b strings.Builder
	for _, m := range msgs {
		if m.Kind == "note" && m.Author == "system" {
			continue
		}
		fmt.Fprintf(&b, "- [%s, %s] %s\n", m.Author, m.Kind, strings.ReplaceAll(m.Body, "\n", "\n  "))
	}
	body := b.String()
	if body != "" {
		// The card may have been edited since a message was written, so a
		// stale question must not outrank the card it asked about.
		body = "Oldest first. Earlier messages may describe an earlier version of the card. Where a message disagrees with the Card section above (description, criteria, protected paths), the Card section is current.\n\n" + body
	}
	return section{Title: "Card thread: questions and answers", Body: body, Data: true}, nil
}

// blockersSection lists the unfinished cards this one waits on. A spec check
// can run before they are done, so without it the Spec Checker reads the repo
// as it is now and asks about code a blocker is about to write.
func (e *Engine) blockersSection(ctx context.Context, c *store.Card) (section, error) {
	const maxDesc = 2000
	// The store owns what counts as unfinished; the scheduler waits on the same set.
	pending, err := e.Store.PendingAmong(ctx, c.BlockedBy)
	if err != nil {
		return section{}, fmt.Errorf("blocking cards: %w", err)
	}
	var b strings.Builder
	for _, id := range c.BlockedBy {
		if !pending[id] {
			continue
		}
		bc, err := e.Store.GetCard(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted since the check above
		}
		if err != nil {
			return section{}, fmt.Errorf("blocking card %d: %w", id, err)
		}
		where := "now in " + bc.Column
		if bc.Column == board.Done {
			where = "pushed, not merged yet"
		}
		desc := strings.TrimSpace(bc.Description)
		if r := []rune(desc); len(r) > maxDesc {
			desc = string(r[:maxDesc]) + "…"
		}
		fmt.Fprintf(&b, "### %s: %s (%s)\n\n%s\n\n", bc.Key, bc.Title, where, fence(desc))
	}
	return section{Title: "Cards this one waits on", Body: b.String(), Data: true}, nil
}

func (e *Engine) repoSummary(ctx context.Context, dir string) section {
	out, _ := e.Runner.Git(ctx, dir, "ls-files")
	files := strings.Split(out, "\n")
	top := map[string]int{}
	for _, f := range files {
		if f != "" {
			top[strings.SplitN(f, "/", 2)[0]]++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d tracked files. Top-level entries:\n", len(files))
	for _, k := range slices.Sorted(maps.Keys(top)) {
		fmt.Fprintf(&b, "- %s (%d)\n", k, top[k])
	}
	return section{Title: "Repo summary", Body: b.String()}
}

// askHuman posts questions to the thread and moves the card to Needs you.
func (e *Engine) askHuman(ctx context.Context, cardID, gen int64, role, returnCol string, qs []string) error {
	e.postQuestions(ctx, cardID, role, qs)
	return e.toNeedsYou(ctx, cardID, gen, role, returnCol, qs)
}

// askOrAnswer is askHuman for an agent's questions: in dark factory mode
// the Answerer takes those of the darkFactoryAnswers roles first. askHuman
// stays for issues fixed code finds (card lint).
func (e *Engine) askOrAnswer(ctx context.Context, cardID, gen int64, role, returnCol string, qs []string) error {
	e.postQuestions(ctx, cardID, role, qs)
	if slices.Contains(darkFactoryAnswers, role) {
		handled, err := e.tryAnswerer(ctx, cardID, gen, role, returnCol, qs)
		if err != nil {
			return err
		}
		if handled {
			return errHandled
		}
	}
	return e.toNeedsYou(ctx, cardID, gen, role, returnCol, qs)
}

func (e *Engine) postQuestions(ctx context.Context, cardID int64, role string, qs []string) {
	for _, q := range qs {
		e.note(ctx, cardID, role, "question", q)
	}
}

// questionGate is the kind of gate a role's questions open.
func questionGate(role string) string {
	if role == RoleSpecChecker {
		return "spec_questions"
	}
	return "escalation"
}

func (e *Engine) toNeedsYou(ctx context.Context, cardID, gen int64, role, returnCol string, qs []string) error {
	return e.stop(ctx, cardID, gen, questionGate(role), returnCol, fmt.Sprintf("%s has %d question(s)", role, len(qs)), map[string]any{"questions": qs, "role": role})
}

// guardStop escalates a failed guard (protected paths, locked tests, services).
func (e *Engine) guardStop(ctx context.Context, cardID, gen int64, col string, err error) error {
	return e.stop(ctx, cardID, gen, "escalation", col, err.Error(), map[string]string{"guard": err.Error()})
}

// ---------------------------------------------------------------- To do

func lintCard(c *store.Card) []string {
	var issues []string
	if len(c.AC) == 0 {
		issues = append(issues, "The card has no acceptance criteria. Add at least one Given/When/Then line.")
	}
	if c.Type == "" {
		issues = append(issues, "The card has no type (feature, bug, chore or spike).")
	}
	for _, a := range c.AC {
		if strings.TrimSpace(a.Then) == "" {
			issues = append(issues, a.Key+" has no Then clause.")
		}
	}
	return issues
}

func (e *Engine) stageSpecCheck(ctx context.Context, cardID, gen int64) error {
	se, err := e.load(ctx, cardID)
	if err != nil {
		return err
	}
	if issues := lintCard(se.card); len(issues) > 0 {
		return e.askHuman(ctx, cardID, gen, RoleSpecChecker, board.ToDo, issues)
	}
	if _, err := e.sync(ctx, se.proj); err != nil {
		return err
	}
	repo := e.WS.RepoPath(se.proj.Name)
	if se.cfg, err = e.loadProjectConfig(se.proj, repo); err != nil {
		return err
	}
	thread, err := e.threadSection(ctx, cardID)
	if err != nil {
		return err
	}
	blockers, err := e.blockersSection(ctx, se.card)
	if err != nil {
		return err
	}
	sections := []section{thread, blockers, e.repoSummary(ctx, repo), e.memorySection(repo, cardText(se.card))}
	if se.card.Kind == store.KindInitializer {
		sections = append(sections, initializerSection())
	}
	prompt := "Check whether this card is ready to plan and build. Return pass, or the questions a human must answer first."
	if blockers.Body != "" {
		prompt += " This card is planned and built only after the cards under \"Cards this one waits on\" are done: treat what they will create as already there, and do not ask about it."
	}
	res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleSpecChecker, Dir: repo,
		Prompt: prompt, Sections: sections})
	if err != nil {
		return err
	}
	var out specOut
	if err := res.decode(&out); err != nil {
		return err
	}
	e.artifact(ctx, cardID, res.RunID, "spec", "spec.json", res.Result.Structured, "")
	qs := res.Questions
	if out.Status != "pass" || len(qs) > 0 {
		if len(qs) == 0 {
			qs = []string{out.Summary}
		}
		return e.askOrAnswer(ctx, cardID, gen, RoleSpecChecker, board.ToDo, qs)
	}
	return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		c.SpecRequested = false
		return e.move(ctx, c, board.Ready, RoleSpecChecker, "spec check passed")
	})
}

// ---------------------------------------------------------------- Ready

func (e *Engine) stageDispatchReady(ctx context.Context, cardID, gen int64) error {
	var held bool
	err := e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		if err := e.advance(ctx, p, c, board.Planning, "scheduler", "dependencies done and a slot is free"); err != nil {
			return err
		}
		held = c.HeldFor != ""
		return nil
	})
	if err != nil || held {
		return err
	}
	return e.stagePlanning(ctx, cardID, gen)
}

// ---------------------------------------------------------------- Planning

// baseTopLevel lists the base branch's top-level entries for the
// "adds top-level module" risk rule: nil for a repo without commits, an
// error when git fails (the rule must not silently switch off).
func (e *Engine) baseTopLevel(ctx context.Context, se *stageEnv) (map[string]bool, error) {
	if !se.hasCommits {
		return nil, nil
	}
	out, err := e.Runner.Git(ctx, e.WS.RepoPath(se.proj.Name), "ls-tree", "--name-only", se.base())
	if err != nil {
		return nil, err
	}
	m := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if l != "" {
			m[l] = true
		}
	}
	return m, nil
}

func renderPlan(c *store.Card, p planOut, tier string, reasons []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Plan for %s: %s\n\n%s\n\n## Approach\n\n%s\n\n## Steps\n\n", c.Key, c.Title, p.Summary, p.Approach)
	for i, s := range p.Steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s)
	}
	b.WriteString("\n## Files touched\n\n")
	for _, f := range p.Files {
		fmt.Fprintf(&b, "- `%s`\n", f)
	}
	b.WriteString("\n## Test plan\n\n")
	for _, t := range p.TestPlan {
		fmt.Fprintf(&b, "- %s\n", t)
	}
	b.WriteString("\n## Acceptance criteria coverage\n\n")
	for _, a := range p.ACCoverage {
		fmt.Fprintf(&b, "- %s: %s\n", a.AC, a.How)
	}
	fmt.Fprintf(&b, "\n## Risk\n\nPlanner said **%s**. Final tier: **%s**.\n\n", p.RiskTier, tier)
	for _, r := range append(p.RiskReasons, reasons...) {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	return b.String()
}

func (e *Engine) stagePlanning(ctx context.Context, cardID, gen int64) error {
	se, err := e.load(ctx, cardID)
	if err != nil {
		return err
	}
	if err := e.ensureWorktree(ctx, se, gen); err != nil {
		return err
	}
	thread, err := e.threadSection(ctx, cardID)
	if err != nil {
		return err
	}
	sections := []section{thread, e.repoSummary(ctx, se.wt), e.memorySection(se.wt, cardText(se.card))}
	if prev, err := e.Store.LatestArtifact(ctx, cardID, "plan"); err == nil {
		sections = append(sections, section{Title: "Previous plan (rejected or being revised)", Body: string(prev.Blob), Data: true})
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	sections = append(sections, hintSection(se.card))
	if se.card.Kind == store.KindInitializer {
		sections = append(sections, initializerSection())
	}
	res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RolePlanner, Dir: se.wt,
		Prompt: "Write the implementation plan for this card.", Sections: sections})
	if err != nil {
		return err
	}
	var plan planOut
	if err := res.decode(&plan); err != nil {
		return err
	}
	if len(res.Questions) > 0 {
		return e.askOrAnswer(ctx, cardID, gen, RolePlanner, board.Planning, res.Questions)
	}
	// The card's own tier is a floor (set at creation for setup cards, or
	// raised by a human); nothing the Planner says can lower it.
	baseTop, err := e.baseTopLevel(ctx, se)
	if err != nil {
		return err
	}
	ruleTier, reasons := risk.EvaluatePlan(se.cfg, plan.Files, baseTop)
	tier := board.MaxTier(plan.RiskTier, ruleTier, se.card.RiskTier)
	md := renderPlan(se.card, plan, tier, reasons)
	if _, err := e.saveArtifact(ctx, cardID, res.RunID, "plan", "plan.md", []byte(md), ""); err != nil {
		return err
	}
	if _, err := e.saveArtifact(ctx, cardID, res.RunID, "plan_json", "plan.json", res.Result.Structured, ""); err != nil {
		return err
	}
	err = e.updateCard(ctx, cardID, gen, func(c *store.Card) {
		c.PlannerTier, c.RuleTier, c.RiskTier = plan.RiskTier, ruleTier, tier
		c.RiskReasons = mergeReasons(c.RiskReasons, plan.RiskReasons, reasons)
		c.Hint = ""
	})
	if err != nil {
		return err
	}
	se.card.RiskTier = tier
	if err := e.holdForOverlap(ctx, se, gen, plan.Files); err != nil {
		return err
	}
	if testAuthorOn(se.cfg, se.card) {
		if err := e.runTestAuthor(ctx, se, gen, md); err != nil {
			return err
		}
	} else {
		// Record the skip so later stages can tell "no contract tests" from
		// a lost or unreadable record (lockedTests).
		b, err := json.Marshal(contractTests{Mode: se.cfg.Roles.TestAuthor.Mode, Skipped: true, Files: map[string]string{}})
		if err != nil {
			return err
		}
		if _, err := e.saveArtifact(ctx, cardID, res.RunID, "contract_tests", "contract-tests.json (test author skipped)", b, ""); err != nil {
			return err
		}
	}
	if tier == board.TierHigh {
		return e.stop(ctx, cardID, gen, "plan_approval", board.Building, "high-risk plan needs approval", map[string]any{"tier": tier})
	}
	return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		return e.advance(ctx, p, c, board.Building, RolePlanner, "plan ready ("+tier+" risk)")
	})
}

// mergeReasons appends reasons, dropping duplicates (re-planning repeats them).
func mergeReasons(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		for _, r := range l {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

func initializerSection() section {
	return section{Title: "Initializer card", Body: `This card sets up a new project from nothing, so the repo is empty and .factory/memory/ does not exist yet: this card creates it. It may edit protected paths (.factory/). The result must include:
- the chosen stack scaffolded and building,
- a unit test runner with at least one passing test,
- Playwright with one E2E test against the running app,
- .factory/factory.yaml with commands (setup, lint, typecheck, test, test_related, build, e2e) and preview (start with {port}, ready_url, smoke),
- an init.sh that installs dependencies and starts the app,
- CLAUDE.md and AGENTS.md that point to .factory/memory/,
- .factory/memory/project.md (use the draft below if present), architecture.md and conventions.md.`}
}

// ---------------------------------------------------------------- Test Author

func (e *Engine) runTestAuthor(ctx context.Context, se *stageEnv, gen int64, planMD string) error {
	holdout := se.cfg.Roles.TestAuthor.Mode == "holdout"
	dir := se.wt
	key := se.card.Key
	if holdout {
		// Write tests in a throwaway worktree so the card branch never sees them.
		unlock := e.lockProject(se.proj.ID)
		hd, _, err := e.WS.CreateWorktree(ctx, se.wp, key+"-holdout")
		unlock()
		if err != nil {
			return err
		}
		dir = hd
		defer func() {
			unlock := e.lockProject(se.proj.ID)
			e.WS.RemoveWorktree(context.Background(), se.wp, key+"-holdout")
			e.Runner.Git(context.Background(), e.WS.RepoPath(se.proj.Name), "branch", "-D", workspace.Branch(key+"-holdout"))
			unlock()
		}()
	}
	before, _ := gitx.Head(ctx, e.Runner, dir)
	feedback := ""
	for attempt := 1; attempt <= 2; attempt++ {
		sections := []section{{Title: "Plan", Body: planMD, Data: true}, e.memorySection(dir, cardText(se.card))}
		if feedback != "" {
			sections = append(sections, section{Title: "Problem with your previous tests", Body: feedback})
		}
		res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleTestAuthor, Dir: dir,
			Prompt:   "Write Playwright E2E tests mapped to the acceptance criteria. They must fail now, before the feature exists. Commit them.",
			Sections: sections, Attempt: attempt})
		if err != nil {
			return err
		}
		if len(res.Questions) > 0 {
			return e.askOrAnswer(ctx, se.card.ID, gen, RoleTestAuthor, board.Planning, res.Questions)
		}
		if _, err := gitx.CommitAll(ctx, e.Runner, dir, fmt.Sprintf("%s: contract tests", key)); err != nil {
			return fmt.Errorf("commit contract tests: %w", err)
		}
		files, err := e.filesSince(ctx, dir, before)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			feedback = "You did not add any test files."
			continue
		}
		hashes := map[string]string{}
		for _, f := range files {
			b, err := sandbox.ReadFile(dir, filepath.Join(dir, f))
			if err != nil {
				return fmt.Errorf("hash contract test %s: %w", f, err)
			}
			hashes[f] = sha(b)
		}
		// The tests must fail before code exists. A run that could not
		// complete proves nothing either way.
		passed, log, err := e.quickTestRun(ctx, se, dir)
		if err != nil {
			feedback = "The test run could not complete, so the tests were not checked: " + err.Error() + "\n" + ci.Tail(log, 3000)
			continue
		}
		if passed {
			feedback = "The tests passed before any implementation exists, so they do not test the new behavior. Make them fail now:\n" + ci.Tail(log, 3000)
			continue
		}
		hb, _ := json.Marshal(contractTests{Mode: se.cfg.Roles.TestAuthor.Mode, Files: hashes})
		if _, err := e.saveArtifact(ctx, se.card.ID, res.RunID, "contract_tests", "contract-tests.json", hb, ""); err != nil {
			return err
		}
		if holdout {
			hdir := e.WS.HoldoutDir(se.proj.Name, key)
			if err := e.Runner.RemoveAll(ctx, hdir); err != nil {
				return err
			}
			for f := range hashes {
				b, err := sandbox.ReadFile(dir, filepath.Join(dir, f))
				if err != nil {
					return fmt.Errorf("copy holdout test %s: %w", f, err)
				}
				if err := e.Runner.WriteFile(ctx, filepath.Join(hdir, f), b); err != nil {
					return fmt.Errorf("copy holdout test %s: %w", f, err)
				}
			}
		}
		return nil
	}
	return e.stop(ctx, se.card.ID, gen, "escalation", board.Planning, "Test Author could not produce failing contract tests: "+feedback, nil)
}

// filesSince lists files changed by commits after base (or all tracked files
// for an orphan branch with no base).
func (e *Engine) filesSince(ctx context.Context, dir, base string) ([]string, error) {
	var out string
	var err error
	if base == "" {
		out, err = e.Runner.Git(ctx, dir, "ls-files")
	} else {
		out, err = e.Runner.Git(ctx, dir, "diff", "--name-only", "--diff-filter=AM", base, "HEAD")
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, risk.HandoffDir) {
			files = append(files, l)
		}
	}
	return files, nil
}

// quickTestRun runs the E2E command (against a preview when configured) or
// the test command and reports whether it passed. err means the run could
// not complete (setup failed, the preview did not start, a timeout): the
// result says nothing about the tests.
func (e *Engine) quickTestRun(ctx context.Context, se *stageEnv, dir string) (passed bool, log string, err error) {
	cmds := se.cfg.Commands
	if cmds.Setup != "" {
		out, code, err := e.Runner.Shell(ctx, dir, nil, 10*time.Minute, cmds.Setup)
		if err != nil {
			return false, out, fmt.Errorf("setup command: %w", err)
		}
		if code != 0 {
			return false, out, fmt.Errorf("setup command exited %d", code)
		}
	}
	if svcs, _ := se.cfg.AppServices(); cmds.E2E != "" && len(svcs) > 0 {
		key := previewKey("tests", se.card.ID)
		port, plog, err := e.startApp(ctx, key, dir, se.cfg)
		defer e.Previews.Stop(key)
		if err != nil {
			return false, plog, fmt.Errorf("preview did not start: %w", err)
		}
		base := fmt.Sprintf("http://localhost:%d", port)
		out, code, err := e.Runner.Shell(ctx, dir, []string{"BASE_URL=" + base, "PLAYWRIGHT_BASE_URL=" + base, "CI=1"}, 10*time.Minute, cmds.E2E)
		if err != nil {
			return false, out, fmt.Errorf("e2e command: %w", err)
		}
		return code == 0, out, nil
	}
	cmd := cmds.E2E
	if cmd == "" {
		cmd = cmds.Test
	}
	if cmd == "" {
		return false, "", errors.New("no test command configured")
	}
	out, code, err := e.Runner.Shell(ctx, dir, []string{"CI=1"}, 10*time.Minute, cmd)
	if err != nil {
		return false, out, fmt.Errorf("test command: %w", err)
	}
	return code == 0, out, nil
}

// ---------------------------------------------------------------- Building

// guardChecks fails the run if protected paths or locked contract tests
// changed.
func (e *Engine) guardChecks(ctx context.Context, se *stageEnv) error {
	files, err := e.changedFiles(ctx, se)
	if err != nil {
		return err
	}
	if !se.card.AllowProtected {
		if v := risk.ProtectedViolations(se.cfg, files); len(v) > 0 {
			return fmt.Errorf("changed protected paths without permission: %s", strings.Join(v, ", "))
		}
	}
	locked, err := e.lockedTests(ctx, se.card.ID)
	if err != nil {
		return err
	}
	for f, h := range locked {
		b, err := sandbox.ReadFile(se.wt, filepath.Join(se.wt, f))
		if err != nil || sha(b) != h {
			return fmt.Errorf("locked contract test changed or removed: %s. Only a human can unlock it", f)
		}
	}
	return nil
}

func (e *Engine) changedFiles(ctx context.Context, se *stageEnv) ([]string, error) {
	if !se.hasCommits {
		return e.filesSince(ctx, se.wt, "")
	}
	return gitx.ChangedFiles(ctx, e.Runner, se.wt, se.base(), "HEAD")
}

// ciSummary is the log of the card's latest CI run. Review starts only
// after ciAndFix ends green, and every CI run saves its log, so the newest
// CI log is the passing one. Other ci_log artifacts (hooks, services,
// preview) are failures and are skipped.
func (e *Engine) ciSummary(ctx context.Context, cardID int64) (string, error) {
	arts, err := e.Store.ListArtifacts(ctx, cardID)
	if err != nil {
		return "", err
	}
	for _, a := range arts { // newest first
		if a.Kind != "ci_log" || (a.Name != "CI" && !strings.HasPrefix(a.Name, "CI after fix")) {
			continue
		}
		full, err := e.Store.GetArtifact(ctx, a.ID)
		if err != nil {
			return "", err
		}
		return full.Name + ": passed.\n" + ci.Tail(string(full.Blob), 1500), nil
	}
	return "", errors.New("no CI log for this card, although Review runs only after green CI")
}

// planSection is the approved plan. Every card that builds was planned, so a
// missing plan is an error, not an empty section.
func (e *Engine) planSection(ctx context.Context, cardID int64) (section, error) {
	a, err := e.Store.LatestArtifact(ctx, cardID, "plan")
	if err != nil {
		return section{}, fmt.Errorf("plan: %w", err)
	}
	return section{Title: "Plan (plan.md)", Body: string(a.Blob), Data: true}, nil
}

// lastReviewSection is the latest failed review's findings, or an empty
// section before the first review or after a passing one.
func (e *Engine) lastReviewSection(ctx context.Context, cardID int64) (section, error) {
	a, err := e.Store.LatestArtifact(ctx, cardID, "review")
	if errors.Is(err, store.ErrNotFound) {
		return section{}, nil
	}
	if err != nil {
		return section{}, fmt.Errorf("review: %w", err)
	}
	var r reviewOut
	if err := json.Unmarshal(a.Blob, &r); err != nil {
		return section{}, fmt.Errorf("review record: %w", err)
	}
	if r.Passed() {
		return section{}, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", r.Summary)
	for _, f := range r.Findings {
		fmt.Fprintf(&b, "- [%s] %s:%d %s (%s): %s\n", f.Severity, f.File, f.Line, f.Title, f.AC, f.Detail)
	}
	for _, a := range r.ACResults {
		if a.Status != "met" {
			fmt.Fprintf(&b, "- %s is %s: %s\n", a.AC, a.Status, a.Evidence)
		}
	}
	return section{Title: "Review findings to address", Body: b.String(), Data: true}, nil
}

func (e *Engine) stageBuilding(ctx context.Context, cardID, gen int64) error {
	se, err := e.load(ctx, cardID)
	if err != nil {
		return err
	}
	if err := e.ensureWorktree(ctx, se, gen); err != nil {
		return err
	}
	if se.card.Kind == store.KindLibrarian {
		return e.stageLibrarian(ctx, se, gen)
	}
	if out, err := e.WS.RunHook(ctx, se.wt, "before_run", se.cfg.Hooks.BeforeRun, time.Minute); err != nil {
		return fmt.Errorf("%v: %s", err, ci.Tail(out, 2000))
	}
	plan, err := e.planSection(ctx, cardID)
	if err != nil {
		return err
	}
	review, err := e.lastReviewSection(ctx, cardID)
	if err != nil {
		return err
	}
	locked, err := e.lockedTestsSection(ctx, cardID)
	if err != nil {
		return e.guardStop(ctx, cardID, gen, board.Building, err)
	}
	thread, err := e.threadSection(ctx, cardID)
	if err != nil {
		return err
	}
	sections := []section{plan, review, thread,
		e.memorySection(se.wt, cardText(se.card)), hintSection(se.card)}
	if se.card.Kind == store.KindInitializer {
		sections = append(sections, initializerSection())
		if a, err := e.Store.LatestArtifact(ctx, cardID, "project_md"); err == nil {
			sections = append(sections, section{Title: "Draft project.md", Body: string(a.Blob), Data: true})
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	sections = append(sections, locked)
	res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleImplementer, Dir: se.wt,
		Prompt: "Implement the card following the plan. Commit your work on the current branch.", Sections: sections})
	if err != nil {
		return err
	}
	var out implementOut
	res.decode(&out)
	if out.NotesForFixer != "" {
		e.Store.AddCardNote(ctx, cardID, res.RunID, out.NotesForFixer)
	}
	if len(res.Questions) > 0 {
		return e.askOrAnswer(ctx, cardID, gen, RoleImplementer, board.Building, res.Questions)
	}
	if _, err := gitx.CommitAll(ctx, e.Runner, se.wt, fmt.Sprintf("%s: %s", se.card.Key, se.card.Title)); err != nil {
		return e.guardStop(ctx, cardID, gen, board.Building, fmt.Errorf("commit the Implementer's work: %w", err))
	}
	if out, err := e.WS.RunHook(ctx, se.wt, "after_run", se.cfg.Hooks.AfterRun, time.Minute); err != nil {
		e.note(ctx, cardID, "system", "note", fmt.Sprintf("after_run hook failed (the run continues): %v\n%s", err, ci.Tail(out, 1500)))
	}
	cfg, err := e.loadProjectConfig(se.proj, se.wt) // the initializer may have just written factory.yaml
	if err != nil {
		return e.guardStop(ctx, cardID, gen, board.Building, err)
	}
	se.cfg = cfg
	if err := e.guardChecks(ctx, se); err != nil {
		return e.guardStop(ctx, cardID, gen, board.Building, err)
	}
	e.updateCard(ctx, cardID, gen, func(c *store.Card) { c.Hint = "" })
	if err := e.ciAndFix(ctx, se, gen, true, board.Building); err != nil {
		return err
	}
	return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		return e.advance(ctx, p, c, board.Review, "ci", "CI green")
	})
}

// ciAndFix runs CI, then the Fixer loop (max tries, early stop on a repeated
// signature). A nil error means CI is green; on exhaustion the card goes to
// Needs you and errHandled is returned.
func (e *Engine) ciAndFix(ctx context.Context, se *stageEnv, gen int64, fast bool, col string) error {
	if err := e.startServices(ctx, se); err != nil {
		return e.guardStop(ctx, se.card.ID, gen, col, err)
	}
	runCI := func(label string) (ci.Result, error) {
		files, _ := e.changedFiles(ctx, se)
		return e.runCI(ctx, se, label, ci.Options{Fast: fast, ChangedFiles: files})
	}
	res, err := runCI("CI")
	if err != nil || res.OK {
		return err
	}
	maxTries := se.cfg.Roles.Fixer.MaxTries
	prevSig, _ := res.Signature()
	var tries []string
	for try := 1; try <= maxTries; try++ {
		sig, sample := res.Signature()
		e.Store.RecordSignature(ctx, se.proj.ID, se.card.ID, 0, sig, sample)
		notes, _ := e.Store.ListCardNotes(ctx, se.card.ID)
		diff, err := e.diffText(ctx, se)
		if err != nil {
			return err
		}
		plan, err := e.planSection(ctx, se.card.ID)
		if err != nil {
			return err
		}
		locked, err := e.lockedTestsSection(ctx, se.card.ID)
		if err != nil {
			return e.guardStop(ctx, se.card.ID, gen, col, err)
		}
		sections := []section{
			{Title: "CI failure (trimmed)", Body: "```text\n" + res.TrimmedLog(8000) + "\n```"},
			plan,
			{Title: "Diff vs base (trimmed)", Body: "```diff\n" + packDiff(diff, 20000) + "\n```"},
			{Title: "Implementer's notes for you", Body: strings.Join(notes, "\n\n"), Data: true},
			locked,
		}
		if len(tries) > 0 {
			sections = append(sections, section{Title: "Earlier fix attempts", Body: strings.Join(tries, "\n")})
		}
		ar, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleFixer, Dir: se.wt, Attempt: try,
			Prompt: fmt.Sprintf("CI is failing (try %d of %d). Find the root cause, fix it, and make one commit.", try, maxTries), Sections: sections})
		if err != nil {
			return err
		}
		var fo fixOut
		ar.decode(&fo)
		if len(ar.Questions) > 0 {
			return e.askOrAnswer(ctx, se.card.ID, gen, RoleFixer, col, ar.Questions)
		}
		tries = append(tries, fmt.Sprintf("- Try %d: %s (root cause: %s)", try, fo.Summary, fo.RootCause))
		committed, err := gitx.CommitAll(ctx, e.Runner, se.wt, fmt.Sprintf("%s: fix CI (try %d)", se.card.Key, try))
		if err != nil {
			return e.guardStop(ctx, se.card.ID, gen, col, fmt.Errorf("commit the Fixer's work: %w", err))
		}
		if committed {
			e.flagFixerTestsOnly(ctx, se, gen, try)
		}
		if err := e.guardChecks(ctx, se); err != nil {
			return e.guardStop(ctx, se.card.ID, gen, col, err)
		}
		res, err = runCI(fmt.Sprintf("CI after fix %d", try))
		if err != nil || res.OK {
			return err
		}
		sig, _ = res.Signature()
		if sig == prevSig {
			tries = append(tries, "- Stopped early: the same failure signature repeated.")
			break
		}
		prevSig = sig
	}
	return e.stop(ctx, se.card.ID, gen, "fixer_exhausted", col, "CI still failing after the Fixer's tries",
		map[string]any{"tries": tries, "failing_step": res.FailedStep, "log": res.TrimmedLog(4000)})
}

// runCI runs the project's CI in the card's worktree, saves the log as a
// ci_log artifact (the Reviewer's CI summary reads the latest) and records
// flaky tests.
func (e *Engine) runCI(ctx context.Context, se *stageEnv, label string, opts ci.Options) (ci.Result, error) {
	res := ci.Run(ctx, e.Runner, se.wt, se.cfg.Commands, opts)
	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if _, err := e.saveArtifact(ctx, se.card.ID, 0, "ci_log", label, []byte(res.Log()), ""); err != nil {
		return res, err
	}
	for _, f := range res.Flaky {
		e.Store.RecordFlaky(ctx, se.proj.ID, se.card.ID, "test", f)
	}
	return res, nil
}

func (e *Engine) diffText(ctx context.Context, se *stageEnv) (string, error) {
	return gitx.Diff(ctx, e.Runner, se.wt, se.baseOrEmpty(), "HEAD")
}

// baseOrEmpty is the base ref, or "" for a greenfield repo with no commits.
func (se *stageEnv) baseOrEmpty() string {
	if !se.hasCommits {
		return ""
	}
	return se.base()
}

// ---------------------------------------------------------------- Review

func findingKey(f Finding) string {
	t := strings.ToLower(f.Title)
	t = ci.Normalize("error " + t)
	return sha([]byte(f.Severity + "|" + t))[:16]
}

func (e *Engine) stageReview(ctx context.Context, cardID, gen int64) error {
	se, err := e.load(ctx, cardID)
	if err != nil {
		return err
	}
	if err := e.ensureWorktree(ctx, se, gen); err != nil {
		return err
	}
	// The rule check runs again on the real diff; it can only raise the tier.
	stats, err := gitx.DiffStats(ctx, e.Runner, se.wt, se.baseOrEmpty(), "HEAD")
	if err != nil {
		return err
	}
	baseTop, err := e.baseTopLevel(ctx, se)
	if err != nil {
		return err
	}
	ruleTier, reasons := risk.Evaluate(se.cfg, risk.DiffInput{Files: stats, BaseTopLevel: baseTop, BaseHasCommits: se.hasCommits})
	diff, err := e.diffText(ctx, se)
	if err != nil {
		return err
	}
	var signals []risk.Signal
	if se.cfg.Risk.Gaming != config.GamingOff {
		signals = risk.Gaming(diff)
	}
	if se.cfg.Risk.Gaming == config.GamingRaise {
		for _, s := range signals {
			if s.Strong {
				ruleTier = board.MaxTier(ruleTier, board.TierMedium)
				reasons = append(reasons, s.Reason())
			}
		}
	}
	e.updateCard(ctx, cardID, gen, func(c *store.Card) {
		nt := board.MaxTier(c.RiskTier, ruleTier)
		if nt != c.RiskTier {
			c.RiskReasons = mergeReasons(c.RiskReasons, reasons)
			e.note(ctx, c.ID, "system", "note", fmt.Sprintf("Risk tier raised from %s to %s by the diff rules.", c.RiskTier, nt))
		}
		c.RuleTier = board.MaxTier(c.RuleTier, ruleTier)
		c.RiskTier = nt
		se.card.RiskTier = nt
	})
	// The Reviewer sees the diff's signals and any Fixer try the commit
	// check flagged (recorded as a risk reason).
	checks := signalList(signals)
	if checks != "" {
		e.note(ctx, cardID, "system", "note", "The diff checks flagged patterns that can mean tests were gamed (the Reviewer judges them):\n"+checks)
	}
	for _, r := range se.card.RiskReasons {
		if strings.HasPrefix(r, risk.GamingReasonPrefix+risk.KindLabel(risk.SigFixerTestsOnly)) {
			checks += "- (strong) " + strings.TrimPrefix(r, risk.GamingReasonPrefix) + "\n"
		}
	}
	ciSummary, err := e.ciSummary(ctx, cardID)
	if err != nil {
		return err
	}
	var allow []string
	for _, c := range []string{se.cfg.Commands.Test, se.cfg.Commands.Lint, se.cfg.Commands.Typecheck} {
		if strings.TrimSpace(c) != "" {
			allow = append(allow, c)
		}
	}
	plan, err := e.planSection(ctx, cardID)
	if err != nil {
		return err
	}
	// Reviewer independence: card, AC, plan, diff, CI summary and the
	// factory's own diff checks only.
	sections := []section{plan, {Title: "Diff vs base", Body: "```diff\n" + packDiff(diff, 60000) + "\n```", Data: true},
		{Title: "CI summary", Body: "```text\n" + ciSummary + "\n```"}}
	if checks != "" {
		sections = append(sections, section{Title: "Diff checks (fixed code; may be false alarms)", Data: true,
			Body: "These lines match patterns that often mean tests were made to pass instead of the code being made right. " +
				"Look at each one. Report it as a finding only if it is a real problem in this change.\n\n" + checks})
	}
	sections = append(sections, e.memorySection(se.wt, cardText(se.card)))
	res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleReviewer, Dir: se.wt, BashAllow: allow,
		Prompt:   "Review this change against the card and its acceptance criteria. Be skeptical; you did not write it.",
		Sections: sections})
	if err != nil {
		return err
	}
	var rv reviewOut
	if err := res.decode(&rv); err != nil {
		return err
	}
	if _, err := e.saveArtifact(ctx, cardID, res.RunID, "review", "review.json", res.Result.Structured, ""); err != nil {
		return err
	}
	for _, f := range rv.Findings {
		if f.Severity == "blocker" || f.Severity == "major" {
			e.Store.RecordFinding(ctx, se.proj.ID, cardID, res.RunID, findingKey(f), f.Title+": "+f.Detail)
		}
	}
	if rv.Passed() {
		return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
			c.ReviewRound = 0
			return e.advance(ctx, p, c, board.Verifying, RoleReviewer, "review passed")
		})
	}
	return e.sendBack(ctx, cardID, gen, se.cfg, board.Review, "Reviewer: "+rv.Summary)
}

// flagFixerTestsOnly checks a Fixer try just committed: one that changed
// only test files is a strong test-gaming signal. In raise mode it raises
// the tier to at least medium with the signal as the reason (the Reviewer,
// if one runs after, sees it); in both modes it is posted on the thread.
func (e *Engine) flagFixerTestsOnly(ctx context.Context, se *stageEnv, gen int64, try int) {
	if se.cfg.Risk.Gaming == config.GamingOff {
		return
	}
	files, err := gitx.ChangedFiles(ctx, e.Runner, se.wt, "HEAD^", "HEAD")
	if err != nil || !risk.TestsOnly(files) {
		return
	}
	sig := risk.Signal{Kind: risk.SigFixerTestsOnly, Strong: true, File: strings.Join(files, ", "), Detail: fmt.Sprintf("fix CI (try %d) changed only tests", try)}
	e.note(ctx, se.card.ID, "system", "note", "The commit check flagged a pattern that can mean tests were gamed:\n"+signalList([]risk.Signal{sig}))
	if se.cfg.Risk.Gaming == config.GamingRaise {
		e.updateCard(ctx, se.card.ID, gen, func(c *store.Card) {
			c.RiskReasons = mergeReasons(c.RiskReasons, []string{sig.Reason()})
			c.RuleTier = board.MaxTier(c.RuleTier, board.TierMedium)
			c.RiskTier = board.MaxTier(c.RiskTier, board.TierMedium)
			se.card.RiskTier, se.card.RiskReasons = c.RiskTier, c.RiskReasons
		})
	}
}

func signalList(signals []risk.Signal) string {
	var b strings.Builder
	for _, s := range signals {
		w := "hint"
		if s.Strong {
			w = "strong"
		}
		fmt.Fprintf(&b, "- (%s) %s\n", w, s)
	}
	return b.String()
}

// sendBack returns a card to Building from Review or Verifying, counting
// rounds per source (review_round, stage_attempt) so a passing review cannot
// reset Verifying's count. Past the limit the card goes to Needs you.
func (e *Engine) sendBack(ctx context.Context, cardID, gen int64, cfg config.Project, from, why string) error {
	err := e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		counter, label, kind := &c.ReviewRound, "review round", "review_exhausted"
		if from == board.Verifying {
			counter, label, kind = &c.StageAttempt, "verify round", "escalation"
		}
		if *counter >= cfg.Roles.Reviewer.MaxRounds {
			if err := e.escalate(ctx, c, kind, board.Building, fmt.Sprintf("%ss used up (%d): %s", label, *counter, why), map[string]string{"why": why}); err != nil {
				return err
			}
			return errHandled
		}
		*counter++
		c.Hint = why
		return e.move(ctx, c, board.Building, "system", fmt.Sprintf("%s %d: %s", label, *counter, ci.Tail(why, 300)))
	})
	if errors.Is(err, ErrStale) {
		return errHandled
	}
	return err
}

// ---------------------------------------------------------------- Verifying

// rebase puts the branch on the latest default branch (the caller has just
// synced). On conflict the Implementer gets one try; resolved reports that
// it succeeded. If it fails, the card goes to Needs you.
func (e *Engine) rebase(ctx context.Context, se *stageEnv, gen int64) (resolved bool, err error) {
	if !se.hasCommits {
		return false, nil
	}
	base := se.base()
	if _, err := e.Runner.Git(ctx, se.wt, "rebase", "-q", base); err == nil || e.settleChangelogConflicts(ctx, se.wt) {
		return false, nil
	}
	e.Runner.Git(ctx, se.wt, "rebase", "--abort")
	plan, err := e.planSection(ctx, se.card.ID)
	if err != nil {
		return false, err
	}
	_, err = e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleImplementer, Dir: se.wt,
		Prompt:   fmt.Sprintf("Rebase this branch onto %s with `git rebase %s`, resolve every conflict keeping both sides' intent, and finish the rebase. Do not push.", base, base),
		Sections: []section{plan}})
	if err != nil {
		return false, err
	}
	_, statErr := os.Stat(filepath.Join(e.WS.RepoPath(se.proj.Name), ".git", "worktrees", se.card.Key, "rebase-merge"))
	if _, err := e.Runner.Git(ctx, se.wt, "merge-base", "--is-ancestor", base, "HEAD"); err == nil && statErr != nil {
		return true, nil
	}
	e.Runner.Git(ctx, se.wt, "rebase", "--abort")
	return false, e.stop(ctx, se.card.ID, gen, "escalation", board.Verifying, "rebase onto "+base+" has conflicts the Implementer could not resolve", nil)
}

func (e *Engine) reportsDir(se *stageEnv, label string) string {
	return filepath.Join(e.WS.ProjectDir(se.proj.Name), "reports", se.card.Key, label)
}

func (e *Engine) stageVerifying(ctx context.Context, cardID, gen int64) error {
	se, err := e.load(ctx, cardID)
	if err != nil {
		return err
	}
	if err := e.ensureWorktree(ctx, se, gen); err != nil {
		return err
	}
	// 1. Rebase on the latest default branch (ensureWorktree just synced).
	// Conflicts the Implementer resolved are new code nobody reviewed: the
	// card goes back through Review, and the next Verifying rebase is a no-op.
	resolved, err := e.rebase(ctx, se, gen)
	if err != nil {
		return err
	}
	if resolved {
		return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
			c.ReviewRound = 0
			e.note(ctx, c.ID, "system", "note", "The Implementer resolved rebase conflicts with "+se.base()+": the Reviewer looks at the change again.")
			return e.move(ctx, c, board.Review, "system", "rebase conflicts resolved; reviewing again")
		})
	}
	cfg, err := e.loadProjectConfig(se.proj, se.wt)
	if err != nil {
		return e.guardStop(ctx, cardID, gen, board.Verifying, err)
	}
	se.cfg = cfg
	if err := e.guardChecks(ctx, se); err != nil {
		return e.guardStop(ctx, cardID, gen, board.Verifying, err)
	}
	// 2. Full CI suite (the Fixer loop handles failures here too).
	if err := e.ciAndFix(ctx, se, gen, false, board.Verifying); err != nil {
		return err
	}
	// 3. Preview and 4. Playwright.
	stamp := time.Now().Format("20060102-150405")
	if svcs, _ := se.cfg.AppServices(); len(svcs) > 0 {
		port, plog, err := e.startApp(ctx, previewKey("card", cardID), se.wt, se.cfg)
		if err != nil {
			e.artifact(ctx, cardID, 0, "ci_log", "preview", []byte(plog), "")
			return e.sendBack(ctx, cardID, gen, se.cfg, board.Verifying, "preview did not start: "+err.Error())
		}
		e.updateCard(ctx, cardID, gen, func(c *store.Card) { c.PreviewPort = port })
		base := fmt.Sprintf("http://localhost:%d", port)
		rdir := e.reportsDir(se, stamp)
		if passed, why, err := e.runE2E(ctx, se, base, rdir); err != nil {
			return e.guardStop(ctx, cardID, gen, board.Verifying, err)
		} else if !passed {
			return e.sendBack(ctx, cardID, gen, se.cfg, board.Verifying, "E2E tests failed: "+why)
		}
		if e.SmokeScript != "" {
			e.Runner.MkdirAll(ctx, rdir)
			sm := preview.Smoke(ctx, e.Runner, e.SmokeScript, base, rdir, se.cfg.Preview.Smoke)
			sb, _ := json.MarshalIndent(sm, "", "  ")
			e.artifact(ctx, cardID, 0, "smoke", "smoke.json", sb, rdir)
			if sm.Error != "" && len(sm.Pages) == 0 {
				// The smoke harness itself broke: a factory problem, not the code's.
				return e.guardStop(ctx, cardID, gen, board.Verifying, fmt.Errorf("smoke check could not run: %s", ci.Tail(sm.Error, 1500)))
			}
			if !sm.OK {
				return e.sendBack(ctx, cardID, gen, se.cfg, board.Verifying, "smoke check failed: "+string(sb))
			}
		}
	} else if se.cfg.Commands.E2E != "" {
		rdir := e.reportsDir(se, stamp)
		if passed, why, err := e.runE2E(ctx, se, "", rdir); err != nil {
			return e.guardStop(ctx, cardID, gen, board.Verifying, err)
		} else if !passed {
			return e.sendBack(ctx, cardID, gen, se.cfg, board.Verifying, "E2E tests failed: "+why)
		}
	}
	// 5. Release: changelog entry, written by fixed code.
	if err := e.release(ctx, se); err != nil {
		return err
	}
	// 6. Push or ask.
	return e.apply(ctx, cardID, gen, func(c *store.Card, p *store.Project) error {
		if c.RiskTier == board.TierLow {
			return e.pushCard(ctx, c, p, "auto-push (low risk)")
		}
		return e.escalateOrSkip(ctx, c, p, "push_approval", board.Done, c.RiskTier+"-risk change ready to push", map[string]any{"tier": c.RiskTier, "preview_port": c.PreviewPort})
	})
}

// settleChangelogConflicts finishes a stopped rebase whose only conflicts
// are in CHANGELOG.md, by keeping the default branch's version: every card
// adds an entry there, so any two cards in flight conflict on it once one
// merges, and Verifying's release step writes this card's entry again after
// the rebase. It reports whether the rebase finished; on any other conflict
// it leaves the rebase stopped for the caller.
func (e *Engine) settleChangelogConflicts(ctx context.Context, wt string) bool {
	git := func(args ...string) error {
		_, err := e.Runner.Git(ctx, wt, append([]string{"-c", "core.editor=true", "-c", "user.name=" + gitx.UserName, "-c", "user.email=" + gitx.UserEmail}, args...)...)
		return err
	}
	for range 100 { // one round per replayed commit at most
		if git("rev-parse", "-q", "--verify", "REBASE_HEAD") != nil {
			return false // not stopped on a commit
		}
		out, err := e.Runner.Git(ctx, wt, "diff", "--name-only", "--diff-filter=U")
		if err != nil {
			return false
		}
		step := "--continue"
		switch strings.TrimSpace(out) {
		case "CHANGELOG.md":
			// During a rebase "ours" is the branch being rebased onto.
			if git("checkout", "--ours", "--", "CHANGELOG.md") != nil || git("add", "--", "CHANGELOG.md") != nil {
				return false
			}
			if git("diff", "--cached", "--quiet") == nil {
				step = "--skip" // the commit only touched the changelog: now empty
			}
		case "":
			if git("diff", "--cached", "--quiet") != nil {
				return false
			}
			step = "--skip" // stopped on a commit that became empty
		default:
			return false
		}
		if git("rebase", step) == nil {
			return true
		}
	}
	return false
}

// runE2E runs the E2E command. passed/why report the tests; err means the
// factory could not run them faithfully (holdout tests missing or left
// behind), which is not the Implementer's fault.
func (e *Engine) runE2E(ctx context.Context, se *stageEnv, baseURL, rdir string) (passed bool, why string, err error) {
	cmd := se.cfg.Commands.E2E
	if cmd == "" {
		return true, "", nil
	}
	// Holdout tests are copied in only for this run, then removed.
	copied, err := e.copyHoldout(ctx, se)
	defer func() {
		if rerr := e.removeHoldout(se, copied); rerr != nil && err == nil {
			passed, err = false, rerr
		}
	}()
	if err != nil {
		return false, "", err
	}
	if err := e.Runner.MkdirAll(ctx, rdir); err != nil {
		return false, "", err
	}
	if len(se.cfg.Preview.Browsers) > 0 {
		// Extra browsers install into the shared, cached browsers volume.
		args := "npx -y playwright install " + strings.Join(se.cfg.Preview.Browsers, " ")
		if out, code, err := e.Runner.Shell(ctx, se.wt, nil, 15*time.Minute, args); err != nil || code != 0 {
			return false, "installing browsers failed: " + ci.Tail(out, 2000), nil
		}
	}
	env := []string{"CI=1", "PLAYWRIGHT_HTML_REPORT=" + filepath.Join(rdir, "html"), "PLAYWRIGHT_HTML_OPEN=never"}
	if baseURL != "" {
		env = append(env, "BASE_URL="+baseURL, "PLAYWRIGHT_BASE_URL="+baseURL)
	}
	out, code, serr := e.Runner.Shell(ctx, se.wt, env, 20*time.Minute, cmd)
	e.artifact(ctx, se.card.ID, 0, "playwright_report", "e2e", []byte(out), filepath.Join(rdir, "html"))
	if serr != nil || code != 0 {
		return false, ci.Excerpt(out, 3000), nil
	}
	return true, "", nil
}

// copyHoldout copies the card's holdout tests into the worktree and returns
// the paths copied. When the contract-test record is in holdout mode, every
// recorded file must arrive: a partial copy would let E2E pass without them.
func (e *Engine) copyHoldout(ctx context.Context, se *stageEnv) ([]string, error) {
	var copied []string
	hdir := e.WS.HoldoutDir(se.proj.Name, se.card.Key)
	err := filepath.WalkDir(hdir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if p == hdir && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(hdir, p)
		if err != nil {
			return err
		}
		b, err := sandbox.ReadFile(hdir, p)
		if err != nil {
			return err
		}
		if err := e.Runner.WriteFile(ctx, filepath.Join(se.wt, rel), b); err != nil {
			return err
		}
		copied = append(copied, rel)
		return nil
	})
	if err != nil {
		return copied, fmt.Errorf("copy holdout tests: %w", err)
	}
	ct, err := e.contractRecord(ctx, se.card.ID)
	if err != nil {
		return copied, err
	}
	if ct.Mode == "holdout" && !ct.Skipped {
		for f := range ct.Files {
			if !slices.Contains(copied, f) {
				return copied, fmt.Errorf("holdout test %s is missing from %s", f, hdir)
			}
		}
	}
	return copied, nil
}

// removeHoldout restores or deletes the copied holdout files so the release
// commit cannot pick them up, and reports any that remain.
func (e *Engine) removeHoldout(se *stageEnv, copied []string) error {
	bg := context.Background()
	for _, f := range copied {
		tracked, err := e.Runner.Git(bg, se.wt, "ls-files", "--", f)
		if err != nil {
			return fmt.Errorf("remove holdout test %s: %w", f, err)
		}
		if tracked != "" {
			// The branch has its own file at this path: restore it.
			if _, err := e.Runner.Git(bg, se.wt, "checkout", "-q", "--", f); err != nil {
				return fmt.Errorf("restore %s after holdout run: %w", f, err)
			}
			continue
		}
		if err := e.Runner.RemoveAll(bg, filepath.Join(se.wt, f)); err != nil {
			return fmt.Errorf("remove holdout test %s: %w", f, err)
		}
		if _, err := os.Lstat(filepath.Join(se.wt, f)); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("holdout test %s is still in the worktree", f)
		}
	}
	return nil
}

func (e *Engine) release(ctx context.Context, se *stageEnv) error {
	diff, err := e.diffText(ctx, se)
	if err != nil {
		return err
	}
	res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleRelease, Dir: se.wt,
		Prompt:   "Write one changelog entry (Keep a Changelog style) for this change.",
		Sections: []section{{Title: "Diff vs base (trimmed)", Body: "```diff\n" + packDiff(diff, 15000) + "\n```", Data: true}}})
	if err != nil {
		return err
	}
	var ro releaseOut
	if err := res.decode(&ro); err != nil {
		return err
	}
	path := filepath.Join(se.wt, "CHANGELOG.md")
	cur, err := sandbox.ReadFile(se.wt, path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	updated := AddChangelogEntry(RemoveChangelogEntry(string(cur), se.card.Key), ro.Category, fmt.Sprintf("%s (%s)", strings.TrimSpace(strings.TrimPrefix(ro.Entry, "- ")), se.card.Key))
	if err := e.Runner.WriteFile(ctx, path, []byte(updated)); err != nil {
		return err
	}
	if _, err := gitx.CommitAll(ctx, e.Runner, se.wt, fmt.Sprintf("%s: changelog", se.card.Key)); err != nil {
		return fmt.Errorf("commit the changelog: %w", err)
	}
	e.artifact(ctx, se.card.ID, res.RunID, "changelog", "changelog entry", []byte("### "+ro.Category+"\n- "+ro.Entry), "")
	return nil
}

// RemoveChangelogEntry drops earlier entries for a card (a retried Verifying
// writes the entry again), and any category heading left empty.
func RemoveChangelogEntry(doc, key string) string {
	if doc == "" {
		return doc
	}
	suffix := "(" + key + ")"
	var out []string
	for _, l := range strings.Split(doc, "\n") {
		if strings.HasPrefix(l, "- ") && strings.HasSuffix(strings.TrimSpace(l), suffix) {
			continue
		}
		out = append(out, l)
	}
	// Drop "### X" headings with no items before the next heading.
	var clean []string
	for i, l := range out {
		if strings.HasPrefix(l, "### ") {
			j := i + 1
			for j < len(out) && strings.TrimSpace(out[j]) == "" {
				j++
			}
			if j >= len(out) || strings.HasPrefix(out[j], "#") {
				continue
			}
		}
		clean = append(clean, l)
	}
	return strings.Join(clean, "\n")
}

// AddChangelogEntry inserts "- entry" under ## [Unreleased] / ### category,
// creating the file structure when missing.
func AddChangelogEntry(doc, category, entry string) string {
	if strings.TrimSpace(doc) == "" {
		doc = "# Changelog\n\nAll notable changes to this project are documented in this file.\nThe format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).\n\n## [Unreleased]\n"
	}
	lines := strings.Split(doc, "\n")
	ui := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(l)), "## [unreleased]") {
			ui = i
			break
		}
	}
	if ui < 0 {
		// Insert Unreleased before the first release heading, or at the end.
		at := len(lines)
		for i, l := range lines {
			if strings.HasPrefix(l, "## ") {
				at = i
				break
			}
		}
		lines = slices.Insert(lines, at, "## [Unreleased]", "")
		ui = at
	}
	end := len(lines)
	for i := ui + 1; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "## ") {
			end = i
			break
		}
	}
	cat := -1
	for i := ui + 1; i < end; i++ {
		if strings.TrimSpace(lines[i]) == "### "+category {
			cat = i
			break
		}
	}
	item := "- " + entry
	if cat >= 0 {
		lines = slices.Insert(lines, cat+1, item)
	} else {
		lines = slices.Insert(lines, ui+1, "", "### "+category, item)
	}
	return strings.Join(lines, "\n")
}

// pushCard pushes the card branch through gitd and moves the card to Done.
// Caller holds the card lock.
func (e *Engine) pushCard(ctx context.Context, c *store.Card, p *store.Project, reason string) error {
	wp := e.wsProject(p)
	branch := workspace.Branch(c.Key)
	sha, err := e.Pusher.Push(ctx, p.Name, wp.Upstream, e.WS.RepoPath(p.Name), branch)
	if err != nil {
		return errors.Join(err, e.escalate(ctx, c, "escalation", board.Verifying, "push failed: "+err.Error(), nil))
	}
	c.PushedSHA = sha
	e.Previews.Stop(previewKey("card", c.ID))
	c.PreviewPort = 0
	c.Branch = branch
	if remoteKind(p) == "github" {
		e.openPR(ctx, c, p, fmt.Sprintf("Pushed %s (%s) to %s.", branch, short(sha), wp.Upstream))
		return e.move(ctx, c, board.Done, "git", reason)
	}
	msg := fmt.Sprintf("Pushed %s (%s) to %s. Open and merge the pull request yourself.", branch, short(sha), wp.Upstream)
	if p.RepoURL == "" {
		// A project added from the source folder pushes into that local
		// checkout, never to its remote: the user publishes it from there.
		msg = fmt.Sprintf("Pushed %s (%s) into your local checkout (%s), not to its remote. To open a pull request, run `git push origin %s` in that checkout. After merging, update main in the checkout (merge locally, or `git pull` after merging on the remote) so the factory sees the merge.", branch, short(sha), wp.Upstream, branch)
	}
	if why := autoMergeReason(p, c); why != "" {
		msg += "\n" + upperFirst(why) + " is on, but nothing was merged: " + cantMerge(remoteKind(p), gitd.TokenStatus{}) + "."
	}
	e.note(ctx, c.ID, "system", "note", msg)
	return e.move(ctx, c, board.Done, "git", reason)
}

// startServices runs factory.yaml's `services` command (for example the
// project's own docker compose file). It needs the Docker socket, which is
// off by default because it gives agents control of the host's Docker.
func (e *Engine) startServices(ctx context.Context, se *stageEnv) error {
	if strings.TrimSpace(se.cfg.Services) == "" {
		return nil
	}
	if _, err := os.Stat("/var/run/docker.sock"); err != nil && !e.Settings.DockerSocket {
		return errors.New("factory.yaml sets `services`, but the Docker socket is not mounted (it is off by default; see compose.yaml)")
	}
	out, code, err := e.Runner.Shell(ctx, se.wt, nil, 10*time.Minute, se.cfg.Services)
	if err != nil || code != 0 {
		e.artifact(ctx, se.card.ID, 0, "ci_log", "services", []byte(out), "")
		return fmt.Errorf("services command failed (exit %d): %s", code, ci.Tail(out, 1500))
	}
	return nil
}

// contractTests is the contract_tests artifact: hashes of the Test Author's
// files, locked against edits by the Implementer and Fixer.
type contractTests struct {
	Mode     string            `json:"mode"` // visible | holdout
	Files    map[string]string `json:"files"`
	Unlocked bool              `json:"unlocked,omitempty"`
	Skipped  bool              `json:"skipped,omitempty"` // the Test Author did not run for this card
}

// lockedTests returns the contract-test files and hashes the Implementer and
// Fixer must not change: none when the Test Author was skipped, ran in
// holdout mode, or a human unlocked the tests. Planning always records the
// outcome, so a missing, unreadable or corrupt record is an error and the
// lock never silently disappears.
func (e *Engine) lockedTests(ctx context.Context, cardID int64) (map[string]string, error) {
	ct, err := e.contractRecord(ctx, cardID)
	if err != nil {
		return nil, err
	}
	if ct.Skipped || ct.Unlocked || ct.Mode == "holdout" {
		return nil, nil
	}
	return ct.Files, nil
}

// contractRecord reads the card's latest contract-test record, which
// Planning always writes. A missing, unreadable or corrupt record is an error.
func (e *Engine) contractRecord(ctx context.Context, cardID int64) (contractTests, error) {
	var ct contractTests
	a, err := e.Store.LatestArtifact(ctx, cardID, "contract_tests")
	if errors.Is(err, store.ErrNotFound) {
		return ct, errors.New("this card has no contract-test record (it was planned before the factory kept one); move it to To do and back to Ready to re-plan it")
	}
	if err != nil {
		return ct, fmt.Errorf("contract-test record: %w", err)
	}
	if err := json.Unmarshal(a.Blob, &ct); err != nil {
		return ct, fmt.Errorf("contract-test record: %w", err)
	}
	return ct, nil
}

// lockedTestsSection lists contract tests agents must not change.
func (e *Engine) lockedTestsSection(ctx context.Context, cardID int64) (section, error) {
	files, err := e.lockedTests(ctx, cardID)
	if err != nil || len(files) == 0 {
		return section{}, err
	}
	var b strings.Builder
	for _, f := range slices.Sorted(maps.Keys(files)) {
		b.WriteString("- " + f + "\n")
	}
	return section{Title: "Locked contract tests (do not edit; changing one fails the run)", Body: b.String()}, nil
}

func previewKey(purpose string, cardID int64) string { return fmt.Sprintf("%s:%d", purpose, cardID) }
