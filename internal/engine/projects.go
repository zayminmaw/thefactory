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
	"regexp"
	"slices"
	"strings"
	"time"

	"thefactory/internal/board"
	"thefactory/internal/ci"
	"thefactory/internal/config"
	"thefactory/internal/gitx"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

type NewProject struct {
	Name          string `json:"name"`
	RepoURL       string `json:"repo_url"`
	SourcePath    string `json:"source_path"`
	DefaultBranch string `json:"default_branch"`
	KeyPrefix     string `json:"key_prefix"`
	Greenfield    bool   `json:"greenfield"`
}

// CreateProject registers a project and starts cloning plus onboarding (or
// the greenfield flow) in the background.
//
// Only the source is required. A blank name comes from the folder or URL; a
// blank branch from the repo (main, master, else the checked-out branch); a
// source repo with no commits starts greenfield.
func (e *Engine) CreateProject(ctx context.Context, np NewProject) (*store.Project, error) {
	np.RepoURL, np.SourcePath = strings.TrimSpace(np.RepoURL), strings.TrimSpace(np.SourcePath)
	np.Name = strings.ToLower(strings.TrimSpace(np.Name))
	if np.Name == "" {
		switch {
		case np.SourcePath != "":
			np.Name = projectName(filepath.Base(np.SourcePath))
		case np.RepoURL != "":
			np.Name = projectName(strings.TrimSuffix(filepath.Base(strings.TrimRight(np.RepoURL, "/")), ".git"))
		}
	}
	if !nameRe.MatchString(np.Name) {
		return nil, invalid("name must be lowercase letters, digits, dot, dash or underscore")
	}
	if (np.RepoURL == "") == (np.SourcePath == "") {
		return nil, invalid("give either repo_url or source_path")
	}
	if np.SourcePath != "" {
		if fi, err := os.Stat(np.SourcePath); err != nil || !fi.IsDir() {
			return nil, invalid("source_path %s is not a mounted directory", np.SourcePath)
		}
		gitDir, ok := resolveGitDir(np.SourcePath)
		if !ok {
			if fi, err := os.Stat(filepath.Join(np.SourcePath, ".git")); err == nil && !fi.IsDir() {
				return nil, invalid("source_path %s is a worktree or submodule whose git directory is not visible to the factory; mount the main repo instead", np.SourcePath)
			}
			if !np.Greenfield {
				return nil, invalid("source_path %s is not a git repository", np.SourcePath)
			}
		}
		if ok {
			current, head, err := readHead(gitDir)
			if err != nil {
				return nil, invalid("can't read the git HEAD of %s: %v", np.SourcePath, err)
			}
			if head == "" && noCommits(gitDir) {
				np.Greenfield = true // nothing to clone or scan yet
			}
			if np.DefaultBranch == "" {
				np.DefaultBranch = suggestBranch(gitDir, current)
			}
		}
	}
	if np.DefaultBranch == "" {
		np.DefaultBranch = "main"
	}
	if np.KeyPrefix == "" {
		np.KeyPrefix = defaultKeyPrefix(np.Name)
	}
	p := &store.Project{Name: np.Name, KeyPrefix: strings.ToUpper(np.KeyPrefix), RepoURL: np.RepoURL, SourcePath: np.SourcePath,
		DefaultBranch: np.DefaultBranch, ClonePath: e.WS.RepoPath(np.Name), Status: "cloning",
		Settings: store.ProjectSettings{Greenfield: np.Greenfield, ColumnModes: map[string]string{}, PRFeedback: store.PRFeedbackAsk}}
	if err := e.Store.CreateProject(ctx, p); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, invalid("a project named %s exists", np.Name)
		}
		return nil, err
	}
	if err := e.ProjectBackground(p.ID, "setup", func(ctx context.Context) error { e.setupProject(ctx, p.ID); return nil }); err != nil {
		return nil, err
	}
	return p, nil
}

func (e *Engine) setStatus(ctx context.Context, id int64, status, detail string) {
	e.updateProject(ctx, id, func(p *store.Project) { p.Status, p.StatusDetail = status, detail })
}

// The initializer card's fixed duties. The Ticket Writer adds the stack and
// extra criteria on top (applyInitializer) but never replaces these.
const initializerDuties = "add a test runner and Playwright, write .factory/factory.yaml, init.sh, CLAUDE.md and AGENTS.md, create .factory/memory/, and make the first commit."

// initializerDescription is the card's text before the idea chat settles
// the stack; initializerStackDescription is its text after.
const initializerDescription = "Scaffold the stack chosen in the idea chat, " + initializerDuties

// initializerStackHeading starts the Stack section the idea chat owns.
const initializerStackHeading = "### Stack (from the idea chat)"

func initializerStackDescription(stack string) string {
	return "Scaffold the stack in the Stack section below, " + initializerDuties +
		"\n\n" + initializerStackHeading + "\n\n" + strings.TrimSpace(stack)
}

// withInitializerStack writes stack into an initializer card's description.
// The untouched default text becomes the full stack text. Otherwise only
// the Stack section is replaced (up to the next ### heading), or added at
// the end, so the human's own edits stay.
func withInitializerStack(desc, stack string) string {
	if strings.TrimSpace(desc) == initializerDescription {
		return initializerStackDescription(stack)
	}
	section := initializerStackHeading + "\n\n" + strings.TrimSpace(stack)
	i := strings.Index(desc, initializerStackHeading)
	if i < 0 {
		return strings.TrimRight(desc, "\n") + "\n\n" + section
	}
	rest := desc[i+len(initializerStackHeading):]
	tail := ""
	if j := strings.Index(rest, "\n### "); j >= 0 {
		tail = "\n" + rest[j:]
	}
	return desc[:i] + section + tail
}

func initializerAC() []store.AC {
	return []store.AC{
		{Given: "a fresh clone", When: "I run the setup and test commands from .factory/factory.yaml", Then: "they succeed", Source: store.ACFactory},
		{Given: "the app is started with preview.start", When: "I open ready_url", Then: "the page loads without console errors", Source: store.ACFactory},
		{Given: "the repo", When: "I read CLAUDE.md and AGENTS.md", Then: "they point to .factory/memory/", Source: store.ACFactory},
	}
}

func (e *Engine) setupProject(ctx context.Context, id int64) {
	p, err := e.Store.GetProject(ctx, id)
	if err != nil {
		return
	}
	if p.Settings.Greenfield && p.SourcePath != "" {
		if _, err := os.Stat(filepath.Join(p.SourcePath, ".git")); err != nil {
			e.setStatus(ctx, id, "error", "greenfield folder must be an empty git repository: run `git init` in it first")
			return
		}
	}
	if _, err := e.sync(ctx, p); err != nil {
		e.setStatus(ctx, id, "error", "clone failed: "+err.Error())
		return
	}
	if p.Settings.Greenfield {
		c := &store.Card{ProjectID: id, Title: "Initialize the project", Kind: store.KindInitializer, Type: "chore", Priority: 0,
			AllowProtected: true, RiskTier: board.TierHigh, RiskReasons: []string{"high: initializer card"},
			Description: initializerDescription, AC: initializerAC()}
		e.CreateCard(ctx, c)
		e.setStatus(ctx, id, "ready", "greenfield: describe your idea in New idea, then send the initializer card to Ready")
		return
	}
	// A repo that already has .factory/factory.yaml needs no onboarding scan:
	// check its hooks and baseline, then start. A file that cannot be loaded
	// goes through onboarding, which drafts a replacement for the human to
	// review; Onboard tells the scanner and the setup card why.
	_, ok, err := config.LoadProject(e.WS.RepoPath(p.Name))
	if err == nil && ok {
		hooks := FindRepoHooks(e.WS.RepoPath(p.Name))
		e.updateProject(ctx, id, func(p *store.Project) { p.Settings.HooksFound = hooks })
		e.setStatus(ctx, id, "ready", "")
		if err := e.Baseline(ctx, id); err != nil {
			e.Log.Error("baseline", "project", p.Name, "err", err)
		}
		return
	}
	if err != nil {
		e.setStatus(ctx, id, "onboarding", "the repo's .factory/factory.yaml is invalid ("+err.Error()+"); scanning the repo to draft a replacement")
	} else {
		e.setStatus(ctx, id, "onboarding", "scanning the repo")
	}
	if err := e.Onboard(ctx, id); err != nil {
		e.setStatus(ctx, id, "error", "onboarding failed: "+err.Error())
		return
	}
}

// Onboard runs the read-only onboarding scan, saves drafts, checks the
// baseline and opens the setup gate.
func (e *Engine) Onboard(ctx context.Context, id int64) error {
	p, err := e.Store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	repo := e.WS.RepoPath(p.Name)
	sections := []section{e.repoSummary(ctx, repo), {Title: "Existing agent instructions", Body: existingInstructions(repo)}}
	cfgDir, invalid := repo, ""
	if _, _, lerr := config.LoadProject(repo); lerr != nil {
		// The scan drafts the replacement, so the draft or the defaults
		// configure this run.
		cfgDir = ""
		invalid = "The repo's .factory/factory.yaml is invalid (" + lerr.Error() + "); the drafted factory.yaml replaces it. "
		sections = append(sections, section{Title: "Invalid .factory/factory.yaml",
			Body: "The repo's existing factory.yaml failed to load: " + lerr.Error() + "\nPropose a corrected factory.yaml that keeps its intent."})
	}
	cfg, err := e.loadProjectConfig(p, cfgDir)
	if err != nil {
		return err
	}
	// Wait for the planner's backend to have a slot.
	release, err := e.acquire(ctx, otherJob("onboard", id), cfg, []string{RoleOnboard})
	if err != nil {
		return err
	}
	res, err := e.runAgent(ctx, agentReq{Job: otherJob("onboard", id), Project: p, Cfg: cfg, Role: RoleOnboard, Dir: repo,
		Prompt:   "Scan this existing repository and propose thefactory's setup.",
		Sections: sections})
	release()
	if err != nil {
		return err
	}
	var ob OnboardOut
	if err := res.decode(&ob); err != nil {
		return err
	}
	if err := e.saveOnboardingDrafts(p, ob); err != nil {
		return err
	}
	hooks := FindRepoHooks(repo)
	_, err = e.updateProject(ctx, id, func(p *store.Project) { p.Settings.HooksFound = hooks })
	if err != nil {
		return err
	}
	c := &store.Card{ProjectID: id, Title: "Set up thefactory for " + p.Name, Kind: store.KindSetup, Type: "chore", Priority: 0, AllowProtected: true,
		RiskTier: board.TierHigh, RiskReasons: []string{"high: setup card (writes .factory/)"}, Description: invalid + "Review the onboarding scan in Project setup, edit factory.yaml and the memory files, then approve to commit them on this card's branch (shown under Details) and push it.",
		AC: []store.AC{{Given: "the setup branch", When: "it is merged", Then: ".factory/factory.yaml and .factory/memory/ exist"}}}
	if err := e.CreateCard(ctx, c); err != nil {
		return err
	}
	ob2, err := json.Marshal(ob)
	if err != nil {
		return err
	}
	if _, err := e.saveArtifact(ctx, c.ID, res.RunID, "onboarding", "onboarding.json", ob2, ""); err != nil {
		return err
	}
	unlock := e.lockCard(c.ID)
	msg := "review the onboarding scan and approve the setup files"
	if invalid != "" {
		msg = "the repo's .factory/factory.yaml is invalid: review the drafted replacement and approve the setup files"
	}
	err = e.escalate(ctx, c, "setup_approval", board.Done, msg, map[string]any{"hooks_found": hooks})
	unlock()
	if err != nil {
		return err
	}
	e.setStatus(ctx, id, "ready", "")
	return e.Baseline(ctx, id)
}

// FindRepoHooks lists repo hooks and MCP servers that `claude -p` would run
// without a prompt.
func FindRepoHooks(repo string) []string {
	var found []string
	for _, f := range []string{".claude/settings.json", ".claude/settings.local.json"} {
		b, err := os.ReadFile(filepath.Join(repo, f))
		if err != nil {
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(b, &m) == nil {
			if h, ok := m["hooks"]; ok && len(h) > 2 {
				found = append(found, f+": hooks")
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(repo, ".mcp.json")); err == nil {
		var m struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		json.Unmarshal(b, &m)
		found = append(found, ".mcp.json: "+strings.Join(slices.Sorted(maps.Keys(m.Servers)), ", "))
	}
	if _, err := os.Stat(filepath.Join(repo, ".codex")); err == nil {
		found = append(found, ".codex/: project Codex config")
	}
	return found
}

func existingInstructions(repo string) string {
	var b strings.Builder
	for _, f := range []string{"CLAUDE.md", "AGENTS.md", ".factory/factory.yaml"} {
		if data, err := os.ReadFile(filepath.Join(repo, f)); err == nil {
			fmt.Fprintf(&b, "### %s\n\n%s\n\n", f, ci.Tail(string(data), 4000))
		}
	}
	return b.String()
}

func (e *Engine) saveOnboardingDrafts(p *store.Project, ob OnboardOut) error {
	cfg := config.DefaultProject()
	cfg.Commands = config.Commands{Setup: ob.Commands.Setup, Lint: ob.Commands.Lint, Typecheck: ob.Commands.Typecheck, Test: ob.Commands.Test,
		TestRelated: ob.Commands.TestRelated, Build: ob.Commands.Build, E2E: ob.Commands.E2E}
	cfg.Preview = config.Preview{Start: ob.Preview.Start, ReadyURL: ob.Preview.ReadyURL, Smoke: ob.Preview.Smoke}
	cfg.Risk.HighPaths = ob.HighPaths
	y, err := config.MarshalProject(cfg)
	if err != nil {
		return err
	}
	files := map[string]string{"factory.yaml": string(y)}
	if ob.Memory.ProjectMD != "" {
		files["memory/project.md"] = ob.Memory.ProjectMD
	}
	if ob.Memory.ArchitectureMD != "" {
		files["memory/architecture.md"] = ob.Memory.ArchitectureMD
	}
	if ob.Memory.ConventionsMD != "" {
		files["memory/conventions.md"] = ob.Memory.ConventionsMD
	}
	files["memory/gotchas.md"] = "# Gotchas\n\nKnown traps. The Librarian proposes additions here.\n"
	return e.SaveDrafts(p, files)
}

// Drafts returns the setup drafts (paths relative to .factory/).
func (e *Engine) Drafts(p *store.Project) (map[string]string, error) {
	out := map[string]string{}
	dir := e.draftDir(p)
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if path == dir && errors.Is(err, fs.ErrNotExist) {
				return nil // no drafts saved yet
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = string(b)
		return nil
	})
	return out, err
}

var draftRe = regexp.MustCompile(`^(factory\.yaml|memory/[a-z0-9._-]+\.md|memory/decisions/[a-z0-9._-]+\.md)$`)

// SaveDrafts writes setup drafts after validating names and factory.yaml.
func (e *Engine) SaveDrafts(p *store.Project, files map[string]string) error {
	for name, content := range files {
		if !draftRe.MatchString(name) {
			return invalid("draft name %q is not allowed", name)
		}
		if name == "factory.yaml" {
			if _, err := config.ParseProject([]byte(content)); err != nil {
				return invalid("%v", err)
			}
		}
	}
	for name, content := range files {
		path := filepath.Join(e.draftDir(p), name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Baseline runs CI on the default branch. A red baseline creates a "Fix
// baseline" card that blocks everything else.
func (e *Engine) Baseline(ctx context.Context, id int64) error {
	p, err := e.Store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	has, err := e.sync(ctx, p)
	if err != nil || !has {
		return err
	}
	wp := e.wsProject(p)
	key := "baseline-check"
	unlock := e.lockProject(id)
	wt, _, err := e.WS.CreateWorktree(ctx, wp, key)
	if err == nil {
		e.Runner.Git(ctx, wt, "reset", "-q", "--hard", workspace.BaseRef(wp))
	}
	unlock()
	if err != nil {
		return err
	}
	defer func() {
		unlock := e.lockProject(id)
		e.WS.RemoveWorktree(context.Background(), wp, key)
		e.Runner.Git(context.Background(), e.WS.RepoPath(p.Name), "branch", "-D", workspace.Branch(key))
		unlock()
	}()
	cfg, err := e.loadProjectConfig(p, wt)
	if err != nil {
		// Baseline runs only during setup. When the repo's factory.yaml is
		// invalid, onboarding has drafted its replacement, so check the
		// commands that will be committed.
		if cfg, err = e.loadProjectConfig(p, ""); err != nil {
			return err
		}
	}
	res := ci.Run(ctx, e.Runner, wt, cfg.Commands, ci.Options{})
	_, err = e.updateProject(ctx, id, func(p *store.Project) {
		p.Settings.BaselineGreen = res.OK
		p.Settings.BaselineLog = ci.Tail(res.Log(), 60000)
		p.Settings.BaselineAt = store.Now()
	})
	if err != nil || res.OK {
		return err
	}
	if e.openCardOfKind(ctx, id, store.KindBaseline) != nil {
		return nil
	}
	c := &store.Card{ProjectID: id, Title: "Fix baseline: CI is red on " + p.DefaultBranch, Kind: store.KindBaseline, Type: "bug", Priority: 0,
		Description: "CI fails on the default branch before any factory change. Make it green so the Fixer can tell its failures from old ones.\n\nFailing step: " + res.FailedStep + "\n\n" + res.TrimmedLog(4000),
		AC:          []store.AC{{Given: "the default branch with this change", When: "CI runs every factory.yaml command", Then: "all steps pass"}}}
	if err := e.CreateCard(ctx, c); err != nil {
		return err
	}
	unlockC := e.lockCard(c.ID)
	defer unlockC()
	c.Position = -1
	return e.move(ctx, c, board.Ready, "system", "baseline is red")
}

// approveSetup commits the drafts on the setup card's branch and pushes it.
func (e *Engine) approveSetup(ctx context.Context, c *store.Card, p *store.Project) error {
	wp := e.wsProject(p)
	unlock := e.lockProject(p.ID)
	wt, _, err := e.WS.CreateWorktree(ctx, wp, c.Key)
	unlock()
	if err != nil {
		return err
	}
	c.WorktreePath, c.Branch = wt, workspace.Branch(c.Key)
	drafts, err := e.Drafts(p)
	if err != nil {
		return err
	}
	for name, content := range drafts {
		if err := e.Runner.WriteFile(ctx, filepath.Join(wt, ".factory", name), []byte(content)); err != nil {
			return err
		}
	}
	pointer := "\n\n## thefactory\n\nProject knowledge lives in `.factory/memory/` (project, architecture, conventions, decisions, gotchas). Read the relevant files before changing code.\n"
	for _, f := range []string{"CLAUDE.md", "AGENTS.md"} {
		path := filepath.Join(wt, f)
		// A symlink (often CLAUDE.md -> AGENTS.md) gets the pointer through
		// its target; writing through it would replace the target.
		if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
			continue
		}
		cur, err := sandbox.ReadFile(wt, path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !strings.Contains(string(cur), ".factory/memory") {
			text := strings.TrimRight(string(cur), "\n") + pointer
			if len(cur) == 0 {
				text = "# " + f + strings.TrimPrefix(pointer, "\n")
			}
			if err := e.Runner.WriteFile(ctx, path, []byte(text)); err != nil {
				return err
			}
		}
	}
	if _, err := gitx.CommitAll(ctx, e.Runner, wt, "chore: set up thefactory (.factory/)"); err != nil {
		return err
	}
	e.updateProject(ctx, p.ID, func(p *store.Project) { p.Settings.HooksConfirmed = true })
	return e.pushCard(ctx, c, p, "setup approved")
}

// ---------------------------------------------------------------- janitor

func (e *Engine) janitor(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	lastPrune := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		e.checkMerged(ctx)
		e.cleanWorktrees(ctx)
		e.maybeLibrarian(ctx)
		if time.Since(lastPrune) > 24*time.Hour {
			r := e.Settings.Retention
			if err := e.Store.Prune(ctx, r.RunsDays, r.EventsDays, r.SignaturesDays); err != nil {
				e.Log.Error("prune", "err", err)
			}
			lastPrune = time.Now()
		}
	}
}

func (e *Engine) checkMerged(ctx context.Context) {
	cards, err := e.Store.DoneUnmerged(ctx)
	if err != nil {
		e.Log.Error("merged check", "err", err)
		return
	}
	byProject := map[int64][]*store.Card{}
	var order []int64
	for _, c := range cards {
		if byProject[c.ProjectID] == nil {
			order = append(order, c.ProjectID)
		}
		byProject[c.ProjectID] = append(byProject[c.ProjectID], c)
	}
	for _, id := range order {
		_, err := e.projectMergeCheck(ctx, id, byProject[id])
		if err != nil && !errors.Is(err, errRemoving) {
			e.Log.Error("merged check: project skipped this pass", "project", id, "err", err)
		}
	}
}

// MergeCheck is what one merge check found among a project's pushed cards.
type MergeCheck struct {
	Merged  []string `json:"merged"`  // keys found merged by this check
	Waiting []string `json:"waiting"` // keys pushed and still not merged
}

// CheckMergesNow fetches and checks the project's pushed cards for merges
// at once, instead of waiting for the janitor's next pass. Cards waiting on
// a newly merged card start on the scheduler's next tick.
func (e *Engine) CheckMergesNow(ctx context.Context, projectID int64) (*MergeCheck, error) {
	if _, err := e.Store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	cards, err := e.Store.DoneUnmerged(ctx)
	if err != nil {
		return nil, err
	}
	mine := slices.DeleteFunc(cards, func(c *store.Card) bool { return c.ProjectID != projectID })
	res, err := e.projectMergeCheck(ctx, projectID, mine)
	if errors.Is(err, errRemoving) {
		return nil, invalid("the project is being removed")
	}
	return res, err
}

// errRemoving reports that a project is being removed, so no new work on it
// may start.
var errRemoving = errors.New("project is being removed")

// projectMergeCheck runs mergeCheck as work of the project, so removing the
// project waits for it instead of deleting the clone under its sync. It
// stops when ctx ends or the project is removed.
func (e *Engine) projectMergeCheck(ctx context.Context, projectID int64, cards []*store.Card) (*MergeCheck, error) {
	if len(cards) == 0 {
		return &MergeCheck{Merged: []string{}, Waiting: []string{}}, nil
	}
	pctx, done, ok := e.beginProjectWork(projectID)
	if !ok {
		return nil, errRemoving
	}
	defer done()
	wctx, cancel := context.WithCancel(pctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	// Read the project again under the registration: a removal that
	// finished first leaves nothing to check.
	p, err := e.Store.GetProject(wctx, projectID)
	if err != nil {
		return nil, err
	}
	return e.mergeCheck(wctx, p, cards)
}

// mergeCheck syncs the project once, then marks each of its pushed cards
// whose branch has landed in origin/<default> as merged.
func (e *Engine) mergeCheck(ctx context.Context, p *store.Project, cards []*store.Card) (*MergeCheck, error) {
	res := &MergeCheck{Merged: []string{}, Waiting: []string{}}
	if len(cards) == 0 {
		return res, nil
	}
	if _, err := e.sync(ctx, p); err != nil {
		return nil, err
	}
	onGitHub := e.mergedPRs(ctx, p, cards)
	for _, c := range cards {
		merged := c.PRNumber > 0 && onGitHub[c.PRNumber]
		var err error
		if !merged {
			merged, err = e.WS.Merged(ctx, e.wsProject(p), c.Key)
		}
		if merged && err == nil {
			err = e.markMerged(ctx, c.ID)
		}
		if err != nil {
			e.Log.Error("merged check", "card", c.Key, "err", err)
		}
		if merged && err == nil {
			res.Merged = append(res.Merged, c.Key)
		} else {
			res.Waiting = append(res.Waiting, c.Key)
			if err == nil && c.PRNumber > 0 && remoteKind(p) == "github" {
				if ferr := e.checkFeedback(ctx, p, c); ferr != nil && !errors.Is(ferr, context.Canceled) {
					e.Log.Warn("pull request feedback: read", "card", c.Key, "err", ferr)
				}
			}
		}
	}
	return res, nil
}

// markMerged records that a card's branch landed, under the card's lock.
func (e *Engine) markMerged(ctx context.Context, id int64) error {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil || c.Merged {
		return err
	}
	return e.setMerged(ctx, c)
}

// MarkMergedByHand records a pushed Done card as merged on the user's word.
// It is the way out when the merge check cannot see the merge (a squash of a
// pull request that changed on the host, conflicts resolved by hand) or the
// pull request was closed because the work is no longer needed. Cards
// waiting on it then start from origin/<default>, with or without its work.
func (e *Engine) MarkMergedByHand(ctx context.Context, id int64) error {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case c.Merged:
		return invalid("%s is already marked merged", c.Key)
	case c.Column != board.Done || c.PushedSHA == "":
		return invalid("only a Done card with a pushed branch can be marked merged")
	}
	if err := e.setMerged(ctx, c); err != nil {
		return err
	}
	e.note(ctx, id, "human", "note", "Marked merged by you. Cards waiting on it can start.")
	return nil
}

// setMerged saves c as merged; the caller holds the card's lock.
func (e *Engine) setMerged(ctx context.Context, c *store.Card) error {
	c.Merged, c.MergeWaitSince = true, 0
	return e.saveCard(ctx, c)
}

func (e *Engine) cleanWorktrees(ctx context.Context) {
	cards, err := e.Store.DoneWithWorktree(ctx)
	if err != nil {
		e.Log.Error("worktree cleanup", "err", err)
		return
	}
	maxAge := time.Duration(e.Settings.Retention.WorktreeHours) * time.Hour
	projects := map[int64]*store.Project{}
	for _, c := range cards {
		if c.DoneAt == nil || time.Since(time.UnixMilli(*c.DoneAt)) < maxAge {
			continue
		}
		p := projects[c.ProjectID]
		if p == nil {
			if p, err = e.Store.GetProject(ctx, c.ProjectID); err != nil {
				e.Log.Error("worktree cleanup", "card", c.Key, "err", err)
				continue
			}
			projects[c.ProjectID] = p
		}
		cfg := e.projectConfig(p, c.WorktreePath)
		if out, err := e.WS.RunHook(ctx, c.WorktreePath, "before_remove", cfg.Hooks.BeforeRemove, time.Minute); err != nil {
			e.Log.Warn("before_remove hook failed; removing the worktree anyway", "card", c.Key, "err", err, "out", ci.Tail(out, 500))
		}
		e.stopRunKitForCard(ctx, p.ID, c.ID)
		unlock := e.lockProject(p.ID)
		err := e.WS.RemoveWorktree(ctx, e.wsProject(p), c.Key)
		unlock()
		if err != nil {
			e.Log.Error("worktree cleanup: will retry next pass", "card", c.Key, "err", err)
			continue
		}
		unlockC := e.lockCard(c.ID)
		if cc, err := e.Store.GetCard(ctx, c.ID); err != nil {
			e.Log.Error("worktree cleanup", "card", c.Key, "err", err)
		} else {
			cc.WorktreePath = ""
			if err := e.Store.UpdateCard(ctx, cc); err != nil {
				e.Log.Error("worktree cleanup", "card", c.Key, "err", err)
			}
		}
		unlockC()
	}
}

// acquire waits for backend slots for a non-card job (onboarding, ideas).
func (e *Engine) acquire(ctx context.Context, key jobKey, cfg config.Project, rolesNeeded []string) (func(), error) {
	// Resolve the backends on every try: one turned off while we wait never
	// becomes ready, and its roles move to the other.
	for !e.tryClaim(key, e.slotsFor(nil, cfg, rolesNeeded, false)) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return func() { e.releaseJob(key) }, nil
}

// openCardOfKind returns the project's unfinished card of a kind, if any.
func (e *Engine) openCardOfKind(ctx context.Context, projectID int64, kind string) *store.Card {
	cards, _ := e.Store.ListCards(ctx, projectID)
	for _, c := range cards {
		if c.Kind == kind && c.Column != board.Done {
			return c
		}
	}
	return nil
}
