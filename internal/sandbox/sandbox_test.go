package sandbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunTimeoutAndExitCode(t *testing.T) {
	r := &Runner{}
	out, code, err := r.Shell(context.Background(), t.TempDir(), nil, 5*time.Second, "echo hi; exit 3")
	if err != nil || code != 3 || out != "hi\n" {
		t.Fatalf("out=%q code=%d err=%v", out, code, err)
	}
	start := time.Now()
	_, _, err = r.Shell(context.Background(), t.TempDir(), nil, 300*time.Millisecond, "sleep 30")
	if err == nil || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout not enforced: %v", err)
	}
}

func TestReadFileRefusesEscape(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(outside, []byte("s"), 0o600)
	os.WriteFile(filepath.Join(root, "ok.json"), []byte("{}"), 0o644)
	os.Symlink(outside, filepath.Join(root, "link.json"))
	os.Symlink(filepath.Dir(outside), filepath.Join(root, "dir"))
	if b, err := ReadFile(root, filepath.Join(root, "ok.json")); err != nil || string(b) != "{}" {
		t.Fatalf("ok: %v", err)
	}
	if _, err := ReadFile(root, filepath.Join(root, "link.json")); err == nil {
		t.Fatal("symlink file should be refused")
	}
	if _, err := ReadFile(root, filepath.Join(root, "dir", "secret")); err == nil {
		t.Fatal("symlinked dir should be refused")
	}
}
