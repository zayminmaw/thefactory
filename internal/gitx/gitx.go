// Package gitx runs the git CLI. It never talks to a hosting API.
package gitx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Identity used for commits the factory or its agents make.
const (
	UserName  = "thefactory"
	UserEmail = "factory@localhost"
)

// Runner runs git somewhere: as the current user (Plain) or as the agent
// user (sandbox.Runner).
type Runner interface {
	Git(ctx context.Context, dir string, args ...string) (string, error)
	GitRaw(ctx context.Context, dir string, args ...string) (string, error)
}

// Plain runs git as the current user.
type Plain struct{ Env []string }

func (p Plain) Git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := p.GitRaw(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

func (p Plain) GitRaw(ctx context.Context, dir string, args ...string) (string, error) {
	return GitEnv(ctx, dir, p.Env, args...)
}

// GitEnv runs git with extra env and returns untrimmed stdout.
func GitEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// diffRange is base...head, or empty-tree..head when base is "" (a
// greenfield branch with nothing to compare against).
func diffRange(ctx context.Context, g Runner, dir, base, head string) []string {
	if base != "" {
		return []string{base + "..." + head}
	}
	empty, err := g.Git(ctx, dir, "hash-object", "-t", "tree", "/dev/null")
	if err != nil {
		empty = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	}
	return []string{empty, head}
}

// ChangedFiles lists files that differ between base and head.
func ChangedFiles(ctx context.Context, g Runner, dir, base, head string) ([]string, error) {
	out, err := g.Git(ctx, dir, append([]string{"diff", "--name-only"}, diffRange(ctx, g, dir, base, head)...)...)
	if err != nil {
		return nil, err
	}
	return splitLines(out), nil
}

// FileStat is one file of a diff.
type FileStat struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Status  string `json:"status"` // A, M, D...
}

// DiffStats returns per-file stats and statuses between base and head.
func DiffStats(ctx context.Context, g Runner, dir, base, head string) ([]FileStat, error) {
	rng := diffRange(ctx, g, dir, base, head)
	num, err := g.Git(ctx, dir, append([]string{"diff", "--numstat", "--no-renames"}, rng...)...)
	if err != nil {
		return nil, err
	}
	st, err := g.Git(ctx, dir, append([]string{"diff", "--name-status", "--no-renames"}, rng...)...)
	if err != nil {
		return nil, err
	}
	status := map[string]string{}
	for _, l := range splitLines(st) {
		if f := strings.SplitN(l, "\t", 2); len(f) == 2 {
			status[f[1]] = f[0]
		}
	}
	out := []FileStat{}
	for _, l := range splitLines(num) {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		var a, d int
		fmt.Sscanf(f[0], "%d", &a) // "-" for binary stays 0
		fmt.Sscanf(f[1], "%d", &d)
		out = append(out, FileStat{Path: f[2], Added: a, Deleted: d, Status: status[f[2]]})
	}
	return out, nil
}

// Diff returns the unified diff between base and head.
func Diff(ctx context.Context, g Runner, dir, base, head string) (string, error) {
	return g.GitRaw(ctx, dir, append([]string{"diff", "--no-color"}, diffRange(ctx, g, dir, base, head)...)...)
}

// Dirty reports whether the worktree has uncommitted changes (excluded files ignored).
func Dirty(ctx context.Context, g Runner, dir string) (bool, error) {
	out, err := g.Git(ctx, dir, "status", "--porcelain")
	return out != "", err
}

// CommitAll stages everything and commits if anything changed.
func CommitAll(ctx context.Context, g Runner, dir, msg string) (bool, error) {
	dirty, err := Dirty(ctx, g, dir)
	if err != nil || !dirty {
		return false, err
	}
	if _, err := g.Git(ctx, dir, "add", "-A"); err != nil {
		return false, err
	}
	_, err = g.Git(ctx, dir, "-c", "user.name="+UserName, "-c", "user.email="+UserEmail, "commit", "-q", "--no-verify", "-m", msg)
	return err == nil, err
}

func Head(ctx context.Context, g Runner, dir string) (string, error) {
	return g.Git(ctx, dir, "rev-parse", "HEAD")
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}
