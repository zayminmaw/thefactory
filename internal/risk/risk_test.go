package risk

import (
	"testing"

	"github.com/bmatcuk/doublestar/v4"
	"thefactory/internal/config"
	"thefactory/internal/gitx"
)

func TestEvaluate(t *testing.T) {
	cfg := config.DefaultProject()
	cfg.Risk.HighPaths = []string{"src/billing2/**"}
	top := map[string]bool{"src": true, "README.md": true}
	cases := []struct {
		files []gitx.FileStat
		want  string
	}{
		{[]gitx.FileStat{{Path: "src/app.css", Added: 3}}, "low"},
		{[]gitx.FileStat{{Path: ".factory/run/12/plan.md", Added: 300}}, "low"},
		{[]gitx.FileStat{{Path: "package.json", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "apps/api/mix.lock", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "flake.nix", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "web/pnpm-lock.yaml", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "db/migrations/001.sql", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: ".factory/memory/gotchas.md", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "CLAUDE.md", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "src/billing2/x.ts", Added: 1}}, "high"},
		{[]gitx.FileStat{{Path: "src/a.test.ts", Status: "D", Deleted: 5}}, "medium"},
		{[]gitx.FileStat{{Path: "src/a.ts", Added: 301}}, "medium"},
		{[]gitx.FileStat{{Path: "newmod/a.ts", Added: 1}}, "medium"},
	}
	for _, c := range cases {
		got, reasons := Evaluate(cfg, DiffInput{Files: c.files, BaseTopLevel: top, BaseHasCommits: true})
		if got != c.want {
			t.Errorf("%v: got %s %v, want %s", c.files, got, reasons, c.want)
		}
	}
	var many []gitx.FileStat
	for i := 0; i < 11; i++ {
		many = append(many, gitx.FileStat{Path: "src/f" + string(rune('a'+i)) + ".ts", Added: 1})
	}
	if got, _ := Evaluate(cfg, DiffInput{Files: many}); got != "medium" {
		t.Errorf("11 files: %s", got)
	}
}

func TestProtected(t *testing.T) {
	cfg := config.DefaultProject()
	v := ProtectedViolations(cfg, []string{".factory/run/3/review.json", ".factory/factory.yaml", ".github/workflows/ci.yml", "src/a.ts"})
	if len(v) != 2 {
		t.Fatalf("%v", v)
	}
}

func TestBuiltinPatternsValid(t *testing.T) {
	lists := map[string][]string{"DefaultHighPaths": DefaultHighPaths, "testPatterns": testPatterns, "DefaultProject.ProtectedPaths": config.DefaultProject().ProtectedPaths}
	for name, pats := range lists {
		for _, p := range pats {
			if !doublestar.ValidatePattern(p) {
				t.Errorf("%s: invalid pattern %q", name, p)
			}
		}
	}
}

// A config built without ParseProject can still hold a bad pattern; it must
// flag files rather than silently never matching.
func TestBadPatternFailsClosed(t *testing.T) {
	cfg := config.DefaultProject()
	cfg.ProtectedPaths = []string{"secrets/[ab"}
	if v := ProtectedViolations(cfg, []string{"src/a.ts"}); len(v) != 1 {
		t.Fatalf("protected: want a violation from the invalid pattern, got %v", v)
	}
	cfg = config.DefaultProject()
	cfg.Risk.HighPaths = []string{"src/{a,b"}
	if tier, _ := Evaluate(cfg, DiffInput{Files: []gitx.FileStat{{Path: "src/a.ts", Status: "M", Added: 1}}}); tier != "high" {
		t.Fatalf("high_paths: want high from the invalid pattern, got %s", tier)
	}
}
