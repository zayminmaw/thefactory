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
	term := &Terminal{Runner: &sandbox.Runner{}, Commands: map[string][]string{
		"stubborn": {"sh", "-c", "trap '' INT; echo $$ > " + pidFile + "; echo ready; exec sleep 30"},
	}}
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
		active := term.active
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
