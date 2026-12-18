// Package risk computes the rule-based risk tier and checks protected paths
// (docs/risk-and-gates.md). Rules can only raise a tier.
package risk

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"thefactory/internal/board"
	"thefactory/internal/config"
	"thefactory/internal/gitx"
)

// HandoffDir is exempt from protected paths and the high-tier rule.
const HandoffDir = ".factory/run/"

// Lockfiles are dependency lockfiles, by file name. They are high risk, and
// context packs show only their line counts (engine/diffpack.go).
var Lockfiles = []string{
	"package-lock.json", "npm-shrinkwrap.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb",
	"go.sum", "Cargo.lock", "poetry.lock", "uv.lock", "Pipfile.lock", "Gemfile.lock", "composer.lock",
	"mix.lock", "pubspec.lock", "Podfile.lock", "packages.lock.json", "flake.lock", "gradle.lockfile",
}

// manifests are dependency manifests, by file name pattern.
var manifests = []string{
	"package.json", "go.mod", "Cargo.toml", "requirements*.txt", "pyproject.toml", "Pipfile", "Gemfile",
	"composer.json", "pom.xml", "build.gradle*", "*.csproj", "mix.exs", "flake.nix", "pubspec.yaml", "Podfile",
}

// DefaultHighPaths: migrations, auth and payments, Docker, CI config, env
// templates, dependency manifests and lockfiles, factory config and agent
// instructions.
var DefaultHighPaths = slices.Concat([]string{
	"**/migrations/**", "**/migrate/**", "**/*migration*",
	"**/auth/**", "**/*auth*.*", "**/payment*/**", "**/billing/**",
	"**/Dockerfile", "**/Dockerfile.*", "**/docker-compose*.yml", "**/compose*.yaml", "**/compose*.yml",
	".github/**", ".gitlab-ci.yml", ".circleci/**", "Jenkinsfile", ".buildkite/**", "azure-pipelines.yml",
	"**/.env*",
	".factory/**", "CLAUDE.md", "**/CLAUDE.md", "AGENTS.md", "**/AGENTS.md",
}, anyDir(manifests), anyDir(Lockfiles))

// anyDir turns file name patterns into globs that match in any folder.
func anyDir(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "**/" + n
	}
	return out
}

var testPatterns = []string{"**/*_test.*", "**/*.test.*", "**/*.spec.*", "**/test/**", "**/tests/**", "**/__tests__/**", "**/e2e/**", "**/spec/**"}

// match returns the first pattern that matches p. An invalid pattern counts
// as a match: rules may only raise a tier, so a broken rule must not pass
// silently. config.ParseProject rejects invalid patterns at load time.
func match(patterns []string, p string) (string, bool) {
	for _, pat := range patterns {
		if ok, err := doublestar.Match(pat, p); ok || err != nil {
			return pat, true
		}
		// "dir/**" should also match files directly at "dir".
		if ok, err := doublestar.Match(strings.TrimPrefix(pat, "**/"), p); ok || err != nil {
			return pat, true
		}
	}
	return "", false
}

func exempt(p string) bool { return strings.HasPrefix(p, HandoffDir) }

// IsTest reports whether a path looks like a test file.
func IsTest(p string) bool { _, ok := match(testPatterns, p); return ok }

// DiffInput describes a real diff.
type DiffInput struct {
	Files          []gitx.FileStat
	BaseTopLevel   map[string]bool // top-level entries on the base branch
	BaseHasCommits bool
}

// Evaluate returns the rule-based tier and the reasons for it.
func Evaluate(cfg config.Project, in DiffInput) (string, []string) {
	tier := board.TierLow
	var reasons []string
	high := append(append([]string{}, DefaultHighPaths...), cfg.Risk.HighPaths...)
	lines := 0
	newTop := map[string]bool{}
	var files []gitx.FileStat
	for _, f := range in.Files {
		if !exempt(f.Path) {
			files = append(files, f)
		}
	}
	for _, f := range files {
		lines += f.Added + f.Deleted
		if pat, ok := match(high, f.Path); ok {
			tier = board.TierHigh
			reasons = append(reasons, fmt.Sprintf("high: %s matches %s", f.Path, pat))
		}
		if f.Status == "D" && IsTest(f.Path) {
			tier = board.MaxTier(tier, board.TierMedium)
			reasons = append(reasons, "medium: deletes test "+f.Path)
		}
		if in.BaseHasCommits && in.BaseTopLevel != nil {
			top := strings.SplitN(f.Path, "/", 2)[0]
			if strings.Contains(f.Path, "/") && !in.BaseTopLevel[top] && !newTop[top] {
				newTop[top] = true
				tier = board.MaxTier(tier, board.TierMedium)
				reasons = append(reasons, "medium: adds top-level module "+top+"/")
			}
		}
	}
	if n := len(files); n > cfg.Risk.MediumIf.FilesOver {
		tier = board.MaxTier(tier, board.TierMedium)
		reasons = append(reasons, fmt.Sprintf("medium: %d files changed (> %d)", n, cfg.Risk.MediumIf.FilesOver))
	}
	if lines > cfg.Risk.MediumIf.LinesOver {
		tier = board.MaxTier(tier, board.TierMedium)
		reasons = append(reasons, fmt.Sprintf("medium: %d lines changed (> %d)", lines, cfg.Risk.MediumIf.LinesOver))
	}
	return tier, reasons
}

// CleanPath normalizes a repo-relative path from a plan; "" means none.
func CleanPath(f string) string {
	f = path.Clean(strings.TrimPrefix(strings.TrimSpace(f), "./"))
	if f == "." {
		return ""
	}
	return f
}

// EvaluatePlan applies the path and file-count rules to the files a plan
// says it will touch (line counts are unknown before code exists).
func EvaluatePlan(cfg config.Project, files []string, baseTop map[string]bool) (string, []string) {
	var fs []gitx.FileStat
	for _, f := range files {
		if f = CleanPath(f); f != "" {
			fs = append(fs, gitx.FileStat{Path: f, Status: "M"})
		}
	}
	return Evaluate(cfg, DiffInput{Files: fs, BaseTopLevel: baseTop, BaseHasCommits: baseTop != nil})
}

// ProtectedViolations lists changed files under protected paths. The
// handoff folder is exempt.
func ProtectedViolations(cfg config.Project, files []string) []string {
	var out []string
	for _, f := range files {
		if exempt(f) {
			continue
		}
		if _, ok := match(cfg.ProtectedPaths, f); ok {
			out = append(out, f)
		}
	}
	return out
}
