package engine

import (
	"fmt"
	"strings"
	"testing"
)

func fileDiff(p string, lines int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\nindex 1..2 100644\n--- a/%s\n+++ b/%s\n@@ -1,0 +1,%d @@\n", p, p, p, p, lines)
	for i := range lines {
		fmt.Fprintf(&b, "+line %d of %s\n", i, p)
	}
	return b.String()
}

func TestPackDiffUnderLimitUnchanged(t *testing.T) {
	d := fileDiff("src/a.ts", 3) + fileDiff("src/b.ts", 2)
	if got := packDiff(d, 10000); got != d {
		t.Fatalf("changed:\n%s", got)
	}
	if got := packDiff("", 100); got != "" {
		t.Fatalf("empty: %q", got)
	}
}

func TestPackDiffDropsLockfileHunks(t *testing.T) {
	d := fileDiff("pnpm-lock.yaml", 500) + fileDiff("apps/api/src/main.ts", 4) + fileDiff("packages/db/go.sum", 30)
	got := packDiff(d, 1<<20)
	if strings.Contains(got, "line 0 of pnpm-lock.yaml") || strings.Contains(got, "line 0 of packages/db/go.sum") {
		t.Fatalf("lockfile hunks kept:\n%s", got)
	}
	for _, want := range []string{
		"diff --git a/pnpm-lock.yaml b/pnpm-lock.yaml\n… lockfile: +500 −0 lines, hunks left out\n",
		"diff --git a/packages/db/go.sum b/packages/db/go.sum\n… lockfile: +30 −0 lines",
		"+line 3 of apps/api/src/main.ts\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

// The old tail cut kept only the end of the diff. Here a big file comes last
// and would have pushed every other file out.
func TestPackDiffKeepsEveryFileWhenCut(t *testing.T) {
	d := fileDiff("src/small.ts", 5) + fileDiff("src/mid.ts", 60) + fileDiff("src/zbig.ts", 3000)
	limit := 4000
	got := packDiff(d, limit)
	if len(got) > limit+500 {
		t.Fatalf("len %d over limit %d", len(got), limit)
	}
	for _, want := range []string{"line 4 of src/small.ts\n", "diff --git a/src/mid.ts", "line 0 of src/zbig.ts\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "line 2999 of src/zbig.ts") || !strings.Contains(got, "more lines of this file's diff cut to fit") {
		t.Fatalf("big file not cut:\n%s", got)
	}
	// Whole lines only.
	for _, l := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
		if strings.HasPrefix(l, "+line") && !strings.Contains(l, " of src/") {
			t.Fatalf("partial line %q", l)
		}
	}
}

func TestPackDiffTinyLimitKeepsHeaders(t *testing.T) {
	d := fileDiff("a.go", 50) + fileDiff("b.go", 50)
	got := packDiff(d, 10)
	if !strings.Contains(got, "diff --git a/a.go b/a.go\n") || !strings.Contains(got, "diff --git a/b.go b/b.go\n") {
		t.Fatalf("headers lost:\n%s", got)
	}
}
