package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thefactory/internal/sandbox"
)

// Two cards in flight both add a changelog entry; once one merges, the
// other's rebase conflicts only on CHANGELOG.md, which fixed code settles.
func TestSettleChangelogConflicts(t *testing.T) {
	e := &Engine{Runner: &sandbox.Runner{}}
	ctx := context.Background()
	write := func(dir, name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	setup := func(t *testing.T, branchCommits func(dir string), mainChange func(dir string)) string {
		dir := t.TempDir()
		git(t, dir, "init", "-q", "-b", "main")
		write(dir, "CHANGELOG.md", "# Changelog\n\n## Unreleased\n")
		write(dir, "a.txt", "a\n")
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "init")
		git(t, dir, "checkout", "-q", "-b", "factory/X-2")
		branchCommits(dir)
		git(t, dir, "checkout", "-q", "main")
		mainChange(dir)
		git(t, dir, "checkout", "-q", "factory/X-2")
		return dir
	}
	mainMerged := func(dir string) {
		write(dir, "CHANGELOG.md", "# Changelog\n\n## Unreleased\n\n### Added\n- Other card (X-1)\n")
		write(dir, "other.txt", "o\n")
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", "X-1 (#1)")
	}

	t.Run("feature and changelog commits", func(t *testing.T) {
		dir := setup(t, func(dir string) {
			write(dir, "feature.txt", "f\n")
			git(t, dir, "add", "-A")
			git(t, dir, "commit", "-q", "-m", "implement")
			write(dir, "CHANGELOG.md", "# Changelog\n\n## Unreleased\n\n### Added\n- This card (X-2)\n")
			git(t, dir, "add", "-A")
			git(t, dir, "commit", "-q", "-m", "X-2: changelog")
		}, mainMerged)
		if _, err := e.Runner.Git(ctx, dir, "rebase", "-q", "main"); err == nil {
			t.Fatal("expected a conflict")
		}
		if !e.settleChangelogConflicts(ctx, dir) {
			t.Fatal("not settled")
		}
		git(t, dir, "merge-base", "--is-ancestor", "main", "HEAD")
		if b, _ := os.ReadFile(filepath.Join(dir, "feature.txt")); string(b) != "f\n" {
			t.Fatal("lost the card's work")
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "CHANGELOG.md")); !strings.Contains(string(b), "(X-1)") || strings.Contains(string(b), "(X-2)") {
			t.Fatalf("changelog: %s", b) // main's; the release step adds X-2 again
		}
	})

	t.Run("a real conflict is left for the Implementer", func(t *testing.T) {
		dir := setup(t, func(dir string) {
			write(dir, "a.txt", "card\n")
			write(dir, "CHANGELOG.md", "# Changelog\n\n## Unreleased\n\n### Added\n- This card (X-2)\n")
			git(t, dir, "add", "-A")
			git(t, dir, "commit", "-q", "-m", "implement")
		}, func(dir string) {
			mainMerged(dir)
			write(dir, "a.txt", "main\n")
			git(t, dir, "commit", "-qam", "main edits a")
		})
		if _, err := e.Runner.Git(ctx, dir, "rebase", "-q", "main"); err == nil {
			t.Fatal("expected a conflict")
		}
		if e.settleChangelogConflicts(ctx, dir) {
			t.Fatal("settled a conflict in a.txt")
		}
		git(t, dir, "rebase", "--abort")
	})
}
