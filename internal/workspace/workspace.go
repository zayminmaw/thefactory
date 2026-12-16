// Package workspace manages each project's clone and the per-card worktrees
// (docs/workspace.md). All git and file changes
// inside a project run as the agent user through sandbox.Runner.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/sandbox"
)

// ExcludeLines are written once per project to the clone's .git/info/exclude,
// which every worktree shares. The user's .gitignore is never changed.
var ExcludeLines = []string{
	".claude/skills/factory-*",
	".agents/skills/factory-*",
	".factory/run/",
	".factory/holdout/",
}

type Manager struct {
	DataDir   string // /data
	SkillsDir string // /opt/factory/factory-skills
	Run       *sandbox.Runner
	Git       gitd.Pusher
}

// Project is the subset of a project the manager needs.
type Project struct {
	Name          string
	Upstream      string // repo URL or mounted source path
	DefaultBranch string
}

func (m *Manager) ProjectDir(name string) string { return filepath.Join(m.DataDir, "projects", name) }
func (m *Manager) RepoPath(name string) string   { return filepath.Join(m.ProjectDir(name), "repo") }
func (m *Manager) WorktreePath(name, key string) string {
	return filepath.Join(m.ProjectDir(name), "worktrees", key)
}
func (m *Manager) HoldoutDir(name, key string) string {
	return filepath.Join(m.ProjectDir(name), "holdout", key)
}

// Branch is the card's branch name.
func Branch(key string) string { return "factory/" + key }

// RunDir is where a run's handoff files live inside a worktree.
func RunDir(worktree string, runID int64) string {
	return filepath.Join(worktree, ".factory", "run", fmt.Sprint(runID))
}

// Sync refreshes the gitd mirror from upstream and fetches it into the clone,
// cloning first if needed. It also links the skills into the clone, where
// the roles that run before a card has a worktree (Spec Checker, Answerer,
// onboarding, ticket writer) start.
func (m *Manager) Sync(ctx context.Context, p Project) error {
	if err := m.Git.Sync(ctx, p.Name, p.Upstream); err != nil {
		return fmt.Errorf("sync mirror: %w", err)
	}
	repo := m.RepoPath(p.Name)
	if _, err := os.Stat(filepath.Join(repo, ".git")); os.IsNotExist(err) {
		if err := m.Run.MkdirAll(ctx, filepath.Dir(repo)); err != nil {
			return err
		}
		if _, err := m.Run.Git(ctx, filepath.Dir(repo), "clone", "-q", m.Git.MirrorPath(p.Name), repo); err != nil {
			return err
		}
	} else if _, err := m.Run.Git(ctx, repo, "fetch", "-q", "--prune", "origin"); err != nil {
		return err
	}
	if err := m.writeExclude(ctx, repo); err != nil {
		return err
	}
	return m.LinkSkills(ctx, repo)
}

func (m *Manager) writeExclude(ctx context.Context, repo string) error {
	path := filepath.Join(repo, ".git", "info", "exclude")
	cur, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := string(cur)
	var add []string
	for _, l := range ExcludeLines {
		if !strings.Contains(text, l) {
			add = append(add, l)
		}
	}
	if len(add) == 0 {
		return nil
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text += "# thefactory\n" + strings.Join(add, "\n") + "\n"
	return m.Run.WriteFile(ctx, path, []byte(text))
}

// HasCommits reports whether origin/<default> exists (false for an empty
// greenfield repo). A git failure is returned as an error, never as false.
// for-each-ref exits 0 whether or not the ref exists, so a non-zero exit is
// always a real failure (rev-parse --verify exits 1 for both, as does sudo).
func (m *Manager) HasCommits(ctx context.Context, p Project) (bool, error) {
	ref := "refs/remotes/origin/" + p.DefaultBranch
	out, err := m.Run.Git(ctx, m.RepoPath(p.Name), "for-each-ref", "--format=%(refname)", "--", ref)
	if err != nil {
		return false, err
	}
	return slices.Contains(strings.Split(out, "\n"), ref), nil
}

// BaseRef is the ref card branches start from and rebase onto.
func BaseRef(p Project) string { return "origin/" + p.DefaultBranch }

// CreateWorktree makes (or reuses) the card's worktree and links skills. It
// returns the worktree path and whether it was newly created.
func (m *Manager) CreateWorktree(ctx context.Context, p Project, key string) (string, bool, error) {
	wt := m.WorktreePath(p.Name, key)
	repo := m.RepoPath(p.Name)
	if _, err := os.Stat(filepath.Join(wt, ".git")); err == nil {
		return wt, false, m.LinkSkills(ctx, wt)
	}
	if err := m.writeExclude(ctx, repo); err != nil {
		return "", false, err
	}
	m.Run.Git(ctx, repo, "worktree", "prune")
	if err := m.Run.MkdirAll(ctx, filepath.Dir(wt)); err != nil {
		return "", false, err
	}
	br := Branch(key)
	var err error
	if _, e := m.Run.Git(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+br); e == nil {
		_, err = m.Run.Git(ctx, repo, "worktree", "add", "-q", wt, br)
	} else if has, herr := m.HasCommits(ctx, p); herr != nil {
		return "", false, herr
	} else if has {
		_, err = m.Run.Git(ctx, repo, "worktree", "add", "-q", "--no-track", "-b", br, wt, BaseRef(p))
	} else {
		// Greenfield: the repo has no commits yet.
		_, err = m.Run.Git(ctx, repo, "worktree", "add", "-q", "--orphan", "-b", br, wt)
	}
	if err != nil {
		return "", false, err
	}
	for _, kv := range [][2]string{{"user.name", gitx.UserName}, {"user.email", gitx.UserEmail}} {
		m.Run.Git(ctx, repo, "config", kv[0], kv[1])
	}
	return wt, true, m.LinkSkills(ctx, wt)
}

// RunWorktreeKey names the worktree the board's Run page starts the
// default branch in. Card keys never start with "_".
const RunWorktreeKey = "_run"

// RunWorktree makes or refreshes the Run page's worktree, detached at
// origin/<default>. Tracked files are reset; untracked and ignored files
// (installed dependencies, build output) are kept so the next run starts
// fast. It never touches the clone's own checkout. Callers have synced.
func (m *Manager) RunWorktree(ctx context.Context, p Project) (string, error) {
	wt := m.WorktreePath(p.Name, RunWorktreeKey)
	if _, err := os.Stat(filepath.Join(wt, ".git")); err == nil {
		_, err := m.Run.Git(ctx, wt, "checkout", "-q", "--force", "--detach", BaseRef(p))
		return wt, err
	}
	repo := m.RepoPath(p.Name)
	m.Run.Git(ctx, repo, "worktree", "prune")
	if err := m.Run.MkdirAll(ctx, filepath.Dir(wt)); err != nil {
		return "", err
	}
	_, err := m.Run.Git(ctx, repo, "worktree", "add", "-q", "--detach", wt, BaseRef(p))
	return wt, err
}

// RemoveWorktree deletes a card's worktree; its branch is kept.
func (m *Manager) RemoveWorktree(ctx context.Context, p Project, key string) error {
	wt := m.WorktreePath(p.Name, key)
	repo := m.RepoPath(p.Name)
	if _, err := os.Stat(wt); os.IsNotExist(err) {
		return nil
	}
	if _, err := m.Run.Git(ctx, repo, "worktree", "remove", "--force", wt); err != nil {
		if err := m.Run.RemoveAll(ctx, wt); err != nil {
			return err
		}
	}
	_, err := m.Run.Git(ctx, repo, "worktree", "prune")
	return err
}

// FactorySkills lists the skill folder names shipped in the image.
func (m *Manager) FactorySkills() ([]string, error) {
	ents, err := os.ReadDir(m.SkillsDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && strings.HasPrefix(e.Name(), "factory-") {
			if _, err := os.Stat(filepath.Join(m.SkillsDir, e.Name(), "SKILL.md")); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// LinkSkills symlinks every factory skill into .claude/skills and
// .agents/skills. A project override in .factory/skills/<name> wins.
func (m *Manager) LinkSkills(ctx context.Context, wt string) error {
	skills, err := m.FactorySkills()
	if err != nil {
		return err
	}
	for _, dir := range []string{".claude/skills", ".agents/skills"} {
		// MkdirAll may spawn a process (sandboxed mode); Sync calls this often.
		if fi, err := os.Stat(filepath.Join(wt, dir)); err != nil || !fi.IsDir() {
			if err := m.Run.MkdirAll(ctx, filepath.Join(wt, dir)); err != nil {
				return err
			}
		}
		for _, s := range skills {
			target := filepath.Join(m.SkillsDir, s)
			if fi, err := os.Stat(filepath.Join(wt, ".factory", "skills", s, "SKILL.md")); err == nil && fi.Mode().IsRegular() {
				target = filepath.Join(wt, ".factory", "skills", s)
			}
			link := filepath.Join(wt, dir, s)
			if cur, err := os.Readlink(link); err == nil && cur == target {
				continue
			}
			if err := m.Run.Symlink(ctx, target, link); err != nil {
				return err
			}
		}
	}
	return nil
}

// RunHook runs a lifecycle hook command in the worktree with a timeout.
func (m *Manager) RunHook(ctx context.Context, wt, name, script string, timeout time.Duration) (string, error) {
	if strings.TrimSpace(script) == "" {
		return "", nil
	}
	out, code, err := m.Run.Shell(ctx, wt, nil, timeout, script)
	if err != nil {
		return out, fmt.Errorf("hook %s: %w", name, err)
	}
	if code != 0 {
		return out, fmt.Errorf("hook %s exited %d", name, code)
	}
	return out, nil
}

// Merged reports whether the card branch has landed in origin/<default>, by
// a merge commit, a fast-forward, a rebase merge or a squash merge. Cards
// that wait on this one start only once it reports true, so a merge style
// it misses would hold them forever.
func (m *Manager) Merged(ctx context.Context, p Project, key string) (bool, error) {
	repo := m.RepoPath(p.Name)
	ref := "refs/heads/" + Branch(key)
	// for-each-ref prints nothing, with exit 0, when the branch is gone.
	sha, err := m.Run.Git(ctx, repo, "for-each-ref", "--format=%(objectname)", "--", ref)
	if err != nil {
		return false, err
	}
	if sha == "" {
		return false, nil
	}
	// merge-base --is-ancestor exits 1 for "not an ancestor"; other codes
	// are failures.
	_, err = m.Run.Git(ctx, repo, "merge-base", "--is-ancestor", sha, BaseRef(p))
	var ee *exec.ExitError
	if err == nil {
		return true, nil
	}
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		return false, err
	}
	// Rebase merge: every branch commit has a patch-equivalent upstream
	// ("-" lines from git cherry; "+" marks one that has not landed).
	out, err := m.Run.Git(ctx, repo, "cherry", BaseRef(p), sha)
	if err != nil {
		return false, err
	}
	if out != "" && !strings.Contains("\n"+out, "\n+") {
		return true, nil
	}
	return m.squashMerged(ctx, repo, p, sha)
}

// squashMerged checks for a squash merge: it builds one commit holding the
// branch's whole change and asks git cherry whether upstream has a commit
// with the same patch. A squash whose conflicts were resolved by hand
// differs from the branch, so it is not detected.
func (m *Manager) squashMerged(ctx context.Context, repo string, p Project, sha string) (bool, error) {
	args := []string{"-c", "user.name=thefactory", "-c", "user.email=thefactory@localhost",
		"commit-tree", sha + "^{tree}", "-m", "thefactory squash-merge check"}
	base, err := m.Run.Git(ctx, repo, "merge-base", BaseRef(p), sha)
	var ee *exec.ExitError
	switch {
	case err == nil:
		args = append(args, "-p", base)
	case errors.As(err, &ee) && ee.ExitCode() == 1:
		// No common history (a greenfield branch starts as an orphan): the
		// check commit is a root commit holding the whole tree.
	default:
		return false, err
	}
	squash, err := m.Run.Git(ctx, repo, args...)
	if err != nil {
		return false, err
	}
	cherry := []string{"cherry", BaseRef(p), squash}
	if base != "" {
		cherry = append(cherry, base)
	}
	out, err := m.Run.Git(ctx, repo, cherry...)
	if err != nil {
		return false, err
	}
	return strings.HasPrefix(out, "-"), nil
}
