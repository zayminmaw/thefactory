package api

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"

	"thefactory/internal/sandbox"
)

// Closing the browser socket must stop a CLI that ignores SIGINT, and free
// the single terminal slot.
func TestTerminalTeardownEscalates(t *testing.T) {
	old := TerminalGrace
	TerminalGrace = 200 * time.Millisecond
	t.Cleanup(func() { TerminalGrace = old })
	pidFile := filepath.Join(t.TempDir(), "pid")
	term := &Terminal{Runner: &sandbox.Runner{}, Lookup: lookup(map[string][]string{
		"stubborn": {"sh", "-c", "trap '' INT; echo $$ > " + pidFile + "; echo ready; exec sleep 30"},
	}, nil)}
	srv := httptest.NewServer(term)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/?cmd=stubborn", nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen strings.Builder
	for !strings.Contains(seen.String(), "ready") {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("before ready: %v (output %q)", err, seen.String())
		}
		seen.Write(b)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	c.Close(websocket.StatusNormalClosure, "bye")

	deadline := time.Now().Add(5 * time.Second)
	for {
		term.mu.Lock()
		active := term.active != nil
		term.mu.Unlock()
		gone := errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
		if !active && gone {
			return
		}
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("after socket close: terminal active=%v, process gone=%v", active, gone)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func lookup(cmds map[string][]string, env []string) func(string) ([]string, []string, bool) {
	return func(c string) ([]string, []string, bool) {
		argv, ok := cmds[c]
		return argv, env, ok
	}
}

// readUntil reads terminal output until it contains want.
func readUntil(ctx context.Context, t *testing.T, c *websocket.Conn, want string) string {
	t.Helper()
	var seen strings.Builder
	for !strings.Contains(seen.String(), want) {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %q: %v (output %q)", want, err, seen.String())
		}
		seen.Write(b)
	}
	return seen.String()
}

// Opening a second terminal while the first is still open (or still
// stopping) stops the first and starts the second, with the account's env;
// it is not refused. Each session end triggers OnExit.
func TestTerminalTakeOver(t *testing.T) {
	old := TerminalGrace
	TerminalGrace = 200 * time.Millisecond
	t.Cleanup(func() { TerminalGrace = old })
	pidFile := filepath.Join(t.TempDir(), "pid")
	exits := make(chan struct{}, 4)
	term := &Terminal{Runner: &sandbox.Runner{}, OnExit: func() { exits <- struct{}{} }, Lookup: lookup(map[string][]string{
		"first":  {"sh", "-c", "trap '' INT; echo $$ > " + pidFile + "; echo ready; exec sleep 30"},
		"second": {"sh", "-c", "echo dir=$CLAUDE_CONFIG_DIR; exec sleep 30"},
	}, []string{"CLAUDE_CONFIG_DIR=/x/.claude-work"})}
	srv := httptest.NewServer(term)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/?cmd="

	a, _, err := websocket.Dial(ctx, url+"first", nil)
	if err != nil {
		t.Fatal(err)
	}
	readUntil(ctx, t, a, "ready")
	b, _, err := websocket.Dial(ctx, url+"second", nil)
	if err != nil {
		t.Fatalf("second terminal refused: %v", err)
	}
	readUntil(ctx, t, b, "dir=/x/.claude-work")
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("first terminal's CLI still running after the second opened")
	}
	select {
	case <-exits:
	case <-ctx.Done():
		t.Fatal("OnExit not called for the first session")
	}
	// Let the second session stop before the test restores TerminalGrace.
	b.Close(websocket.StatusNormalClosure, "bye")
	select {
	case <-exits:
	case <-ctx.Done():
		t.Fatal("second session did not end")
	}
}
