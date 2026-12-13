package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListSourcesAndDerivedProject(t *testing.T) {
	h := newHarness(t, nil)
	root := t.TempDir()
	h.e.SourceRoot = root

	// A repo with main, checked out on a feature branch.
	app := filepath.Join(root, "My App")
	os.MkdirAll(app, 0o755)
	git(t, app, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(app, "a.txt"), []byte("a"), 0o644)
	git(t, app, "add", ".")
	git(t, app, "commit", "-q", "-m", "init")
	git(t, app, "checkout", "-q", "-b", "feature")
	git(t, app, "pack-refs", "--all") // main now lives only in packed-refs
	// An empty repo, one level down.
	empty := filepath.Join(root, "org", "fresh")
	os.MkdirAll(empty, 0o755)
	git(t, empty, "init", "-q", "-b", "trunk")
	// Not repos: a plain folder and a hidden one.
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	os.MkdirAll(filepath.Join(root, ".cache", "x", ".git"), 0o755)

	src, err := h.e.ListSources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(src) != 2 {
		t.Fatalf("want 2 repos, got %+v", src)
	}
	a, f := src[0], src[1]
	if a.Name != "my-app" || a.Rel != "My App" || a.Branch != "main" || a.CurrentBranch != "feature" || a.Head == "" || a.Empty || a.KeyPrefix != "MYAP" {
		t.Fatalf("app = %+v", a)
	}
	if f.Name != "fresh" || f.Rel != filepath.Join("org", "fresh") || !f.Empty || f.Branch != "trunk" || f.ProjectID != nil {
		t.Fatalf("fresh = %+v", f)
	}

	// Only the source is needed: name, branch and greenfield come from the repo.
	p, err := h.e.CreateProject(context.Background(), NewProject{SourcePath: f.Path})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "fresh" || p.DefaultBranch != "trunk" || !p.Settings.Greenfield || p.KeyPrefix != "FRES" {
		t.Fatalf("project = %+v", p)
	}
	src, _ = h.e.ListSources(context.Background())
	if src[1].ProjectID == nil || *src[1].ProjectID != p.ID {
		t.Fatalf("fresh should be marked added: %+v", src[1])
	}
}

func TestProjectName(t *testing.T) {
	for in, want := range map[string]string{"My App": "my-app", "repo.git": "repo.git", "__x__": "x", "Ünïcode Repo!": "n-code-repo"} {
		if got := projectName(in); got != want {
			t.Errorf("projectName(%q) = %q, want %q", in, got, want)
		}
	}
}

// A repo the factory can't fully read must never be taken for an empty one,
// or setup would scaffold a new stack over existing code.
func TestSourcesNotMistakenForEmpty(t *testing.T) {
	h := newHarness(t, nil)
	root := t.TempDir()
	h.e.SourceRoot = root
	ctx := context.Background()

	// History on main, but HEAD on a branch with no commits yet.
	orphan := filepath.Join(root, "orphan")
	os.MkdirAll(orphan, 0o755)
	git(t, orphan, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(orphan, "a.txt"), []byte("a"), 0o644)
	git(t, orphan, "add", ".")
	git(t, orphan, "commit", "-q", "-m", "init")
	git(t, orphan, "checkout", "-q", "--orphan", "next")
	// A reftable repo: HEAD is a placeholder and refs live in reftable/.
	tables := filepath.Join(root, "tables")
	os.MkdirAll(filepath.Join(tables, ".git", "reftable"), 0o755)
	os.MkdirAll(filepath.Join(tables, ".git", "refs", "heads"), 0o755)
	os.WriteFile(filepath.Join(tables, ".git", "HEAD"), []byte("ref: refs/heads/.invalid\n"), 0o644)
	// A worktree whose git directory is a host path the container can't see.
	wt := filepath.Join(root, "wt")
	os.MkdirAll(wt, 0o755)
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /no/such/host/repo/.git/worktrees/wt\n"), 0o644)

	src, err := h.e.ListSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(src) != 2 {
		t.Fatalf("want orphan and tables only, got %+v", src)
	}
	for _, s := range src {
		if s.Empty {
			t.Fatalf("%s marked empty: %+v", s.Rel, s)
		}
	}
	if src[0].Branch != "main" || src[0].CurrentBranch != "next" || src[0].Head != "" {
		t.Fatalf("orphan = %+v", src[0])
	}
	if src[1].CurrentBranch != "" {
		t.Fatalf("tables should not show the .invalid placeholder: %+v", src[1])
	}

	p, err := h.e.CreateProject(ctx, NewProject{SourcePath: orphan})
	if err != nil {
		t.Fatal(err)
	}
	if p.Settings.Greenfield || p.DefaultBranch != "main" {
		t.Fatalf("orphan project = %+v", p)
	}
	if _, err := h.e.CreateProject(ctx, NewProject{SourcePath: wt}); err == nil || !strings.Contains(err.Error(), "worktree or submodule") {
		t.Fatalf("dangling worktree: %v", err)
	}
}
