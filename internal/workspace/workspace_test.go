package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/sandbox"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitx.Plain{Env: []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}}.Git(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func setup(t *testing.T, withCommit bool) (*Manager, Project, string) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	os.MkdirAll(src, 0o755)
	git(t, src, "init", "-q", "-b", "main")
	if withCommit {
		os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644)
		git(t, src, "add", ".")
		git(t, src, "commit", "-q", "-m", "init")
	}
	skills := filepath.Join(root, "skills")
	for _, s := range []string{"factory-implement", "factory-review", "other"} {
		os.MkdirAll(filepath.Join(skills, s), 0o755)
		os.WriteFile(filepath.Join(skills, s, "SKILL.md"), []byte("---\nname: "+s+"\n---\n"), 0o644)
	}
	m := &Manager{DataDir: filepath.Join(root, "data"), SkillsDir: skills, Run: &sandbox.Runner{},
		Git: &gitd.Service{Dir: filepath.Join(root, "data", "gitd")}}
	return m, Project{Name: "demo", Upstream: src, DefaultBranch: "main"}, src
}

func TestWorktreeLifecycle(t *testing.T) {
	ctx := context.Background()
	m, p, _ := setup(t, true)
	if err := m.Sync(ctx, p); err != nil {
		t.Fatal(err)
	}
	wt, created, err := m.CreateWorktree(ctx, p, "FAC-1")
	if err != nil || !created {
		t.Fatal(err)
	}
	if got := git(t, wt, "rev-parse", "--abbrev-ref", "HEAD"); got != "factory/FAC-1" {
		t.Fatalf("branch %s", got)
	}
	for _, d := range []string{".claude/skills/factory-review", ".agents/skills/factory-implement"} {
		if _, err := os.Stat(filepath.Join(wt, d, "SKILL.md")); err != nil {
			t.Fatalf("skill link %s: %v", d, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(wt, ".claude/skills/other")); err == nil {
		t.Fatal("non-factory skill linked")
	}
	os.MkdirAll(RunDir(wt, 7), 0o755)
	os.WriteFile(filepath.Join(RunDir(wt, 7), "context.md"), []byte("x"), 0o644)
	if st := git(t, wt, "status", "--porcelain"); st != "" {
		t.Fatalf("worktree not clean: %q", st)
	}
	// Reuse.
	if _, created, err := m.CreateWorktree(ctx, p, "FAC-1"); err != nil || created {
		t.Fatalf("reuse: %v %v", created, err)
	}
	if err := m.RemoveWorktree(ctx, p, "FAC-1"); err != nil {
		t.Fatal(err)
	}
	// Recreate from the kept branch.
	if _, created, err := m.CreateWorktree(ctx, p, "FAC-1"); err != nil || !created {
		t.Fatalf("recreate: %v %v", created, err)
	}
}

func TestGreenfieldOrphanWorktree(t *testing.T) {
	ctx := context.Background()
	m, p, _ := setup(t, false)
	if err := m.Sync(ctx, p); err != nil {
		t.Fatal(err)
	}
	if has, err := m.HasCommits(ctx, p); err != nil || has {
		t.Fatalf("empty repo: has=%v err=%v", has, err)
	}
	wt, _, err := m.CreateWorktree(ctx, p, "FAC-1")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(wt, "README.md"), []byte("hi"), 0o644)
	if ok, err := gitx.CommitAll(ctx, m.Run, wt, "init"); err != nil || !ok {
		t.Fatalf("commit: %v", err)
	}
}

func TestSkillOverride(t *testing.T) {
	ctx := context.Background()
	m, p, src := setup(t, true)
	os.MkdirAll(filepath.Join(src, ".factory/skills/factory-review"), 0o755)
	os.WriteFile(filepath.Join(src, ".factory/skills/factory-review/SKILL.md"), []byte("override"), 0o644)
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "override")
	m.Sync(ctx, p)
	wt, _, err := m.CreateWorktree(ctx, p, "FAC-2")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(wt, ".claude/skills/factory-review/SKILL.md"))
	if string(b) != "override" {
		t.Fatalf("override not linked: %q", b)
	}
}

// Runs in the clone link skills before each run, side by side: concurrent
// calls must not fail, a correct link is left as it is, and no temporary
// link is left behind.
func TestLinkSkillsConcurrentAndIdempotent(t *testing.T) {
	ctx := context.Background()
	m, _, _ := setup(t, false)
	dir := t.TempDir()
	if err := m.LinkSkills(ctx, dir); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".claude/skills/factory-review")
	before, _ := os.Lstat(link)
	errs := make(chan error, 8)
	for range 8 {
		go func() { errs <- m.LinkSkills(ctx, dir) }()
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	after, _ := os.Lstat(link)
	if !os.SameFile(before, after) {
		t.Fatal("a correct link was replaced")
	}
	// Stale links are replaced, by concurrent callers too.
	for range 20 {
		os.Remove(link)
		os.Symlink("/nowhere", link)
		for range 8 {
			go func() { errs <- m.LinkSkills(ctx, dir) }()
		}
		for range 8 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
	}
	if got, _ := os.Readlink(link); got != filepath.Join(m.SkillsDir, "factory-review") {
		t.Fatalf("stale link not replaced: %s", got)
	}
	for _, sub := range []string{".claude/skills", ".agents/skills"} {
		ents, _ := os.ReadDir(filepath.Join(dir, sub))
		for _, e := range ents {
			if filepath.Ext(e.Name()) == ".tmp" {
				t.Fatalf("temporary link left: %s/%s", sub, e.Name())
			}
		}
	}
}

// A broken clone must report an error, not "greenfield": the risk rules relax
// for a repo without commits.
func TestHasCommitsReportsGitFailure(t *testing.T) {
	ctx := context.Background()
	m, p, _ := setup(t, true)
	if err := m.Sync(ctx, p); err != nil {
		t.Fatal(err)
	}
	if has, err := m.HasCommits(ctx, p); err != nil || !has {
		t.Fatalf("seeded repo: has=%v err=%v", has, err)
	}
	if err := os.WriteFile(filepath.Join(m.RepoPath(p.Name), ".git", "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if has, err := m.HasCommits(ctx, p); err == nil {
		t.Fatalf("broken clone: has=%v with no error", has)
	}
}

// An exclude file that cannot be read must not be replaced with only the
// factory's lines.
func TestWriteExcludeKeepsUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads files regardless of mode")
	}
	ctx := context.Background()
	m, p, _ := setup(t, true)
	if err := m.Sync(ctx, p); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(m.RepoPath(p.Name), ".git", "info", "exclude")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte("user-line\n"), 0o200); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })
	if err := os.Chmod(path, 0o200); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.CreateWorktree(ctx, p, "FAC-1"); err == nil {
		t.Fatal("CreateWorktree succeeded with an unreadable exclude file")
	}
	os.Chmod(path, 0o644)
	if b, _ := os.ReadFile(path); string(b) != "user-line\n" {
		t.Fatalf("exclude rewritten: %q", b)
	}
}

// A card counts as merged after a squash or rebase merge too, not only a
// merge commit, since cards that wait on it start only once it does.
func TestMergedDetectsSquashAndRebase(t *testing.T) {
	ctx := context.Background()
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, style := range []string{"none", "squash", "rebase", "other"} {
		t.Run(style, func(t *testing.T) {
			m, p, src := setup(t, true)
			if err := m.Sync(ctx, p); err != nil {
				t.Fatal(err)
			}
			wt, _, err := m.CreateWorktree(ctx, p, "FAC-1")
			if err != nil {
				t.Fatal(err)
			}
			write(wt, "b.txt", "b")
			git(t, wt, "add", "b.txt")
			git(t, wt, "commit", "-q", "-m", "one")
			write(wt, "c.txt", "c")
			git(t, wt, "add", "c.txt")
			git(t, wt, "commit", "-q", "-m", "two")
			// Someone else lands work on main first, so no merge is a fast-forward.
			write(src, "z.txt", "z")
			git(t, src, "add", "z.txt")
			git(t, src, "commit", "-q", "-m", "elsewhere")
			switch style {
			case "squash":
				write(src, "b.txt", "b")
				write(src, "c.txt", "c")
				git(t, src, "add", ".")
				git(t, src, "commit", "-q", "-m", "FAC-1 (#1)")
			case "rebase":
				write(src, "b.txt", "b")
				git(t, src, "add", ".")
				git(t, src, "commit", "-q", "-m", "one")
				write(src, "c.txt", "c")
				git(t, src, "add", ".")
				git(t, src, "commit", "-q", "-m", "two")
			case "other":
				write(src, "b.txt", "different")
				git(t, src, "add", ".")
				git(t, src, "commit", "-q", "-m", "unrelated")
			}
			if err := m.Sync(ctx, p); err != nil {
				t.Fatal(err)
			}
			got, err := m.Merged(ctx, p, "FAC-1")
			if err != nil {
				t.Fatal(err)
			}
			if want := style == "squash" || style == "rebase"; got != want {
				t.Fatalf("merged = %v, want %v", got, want)
			}
		})
	}
}
