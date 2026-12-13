package ci

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thefactory/internal/config"
	"thefactory/internal/sandbox"
)

func TestRunStopsAtFailureAndSignatures(t *testing.T) {
	dir := t.TempDir()
	cmds := config.Commands{Lint: "echo lint ok", Test: "echo 'Error: expected 3 got 4 at /a/b/c.ts:12:5'; exit 1", Build: "echo build"}
	r := Run(context.Background(), &sandbox.Runner{}, dir, cmds, Options{})
	if r.OK || r.FailedStep != "test" || len(r.Steps) != 2 {
		t.Fatalf("%+v", r)
	}
	h1, _ := r.Signature()
	cmds.Test = "echo 'Error: expected 3 got 4 at /x/y/z.ts:99:1'; exit 1"
	r2 := Run(context.Background(), &sandbox.Runner{}, dir, cmds, Options{})
	h2, _ := r2.Signature()
	if h1 == "" || h1 != h2 {
		t.Fatalf("signatures should match: %s %s", h1, h2)
	}
	cmds.Test = "echo 'TypeError: foo is not a function'; exit 1"
	h3, _ := Run(context.Background(), &sandbox.Runner{}, dir, cmds, Options{}).Signature()
	if h3 == h1 {
		t.Fatal("different failures share a signature")
	}
	if !strings.Contains(r.TrimmedLog(1000), "Failing step: test") {
		t.Fatal(r.TrimmedLog(1000))
	}
}

func TestFlakyDetection(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	cmds := config.Commands{Test: "if [ -f " + marker + " ]; then echo pass; else touch " + marker + "; echo FAIL; exit 1; fi"}
	r := Run(context.Background(), &sandbox.Runner{}, dir, cmds, Options{})
	if !r.OK || len(r.Flaky) != 1 || !r.Steps[0].Flaky {
		t.Fatalf("%+v", r)
	}
	os.Remove(marker)
}

func TestFastModeUsesRelated(t *testing.T) {
	st := Steps(config.Commands{Test: "full", TestRelated: "rel {files}"}, Options{Fast: true, ChangedFiles: []string{"a b.ts", "c.ts"}})
	if st[0][1] != "rel 'a b.ts' 'c.ts'" {
		t.Fatal(st)
	}
	st = Steps(config.Commands{Test: "full", TestRelated: "rel {files}"}, Options{})
	if st[0][1] != "full" {
		t.Fatal(st)
	}
}
