package sandbox

import (
	"bufio"
	"context"
	"errors"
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

// Git must stop when its context ends, as Run does.
func TestGitHonoursContext(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := (&Runner{}).Git(ctx, t.TempDir(), "status")
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("git not stopped by ctx: err=%v after %v", err, time.Since(start))
	}
}

// Stop escalates past SIGINT for a process that ignores it.
func TestStopEscalatesPastSIGINT(t *testing.T) {
	r := &Runner{}
	cmd := r.Command(t.TempDir(), nil, "sh", "-c", "trap '' INT; echo ready; exec sleep 30")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "ready\n" {
		t.Fatalf("script did not start: %q", line)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	start := time.Now()
	r.Stop(cmd, done, 200*time.Millisecond)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("process survived Stop")
	}
	if el := time.Since(start); el < 150*time.Millisecond {
		t.Fatalf("exited after %v, so SIGINT was not ignored and the test proves nothing", el)
	}
}

// The check run's working dir must not be world-writable.
func TestMkdirTempIsPrivate(t *testing.T) {
	r := &Runner{}
	d, err := r.MkdirTemp(context.Background(), "factory-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer r.RemoveAll(context.Background(), d)
	fi, err := os.Stat(d)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		t.Fatalf("temp dir mode %v, want no group/other access", perm)
	}
}
