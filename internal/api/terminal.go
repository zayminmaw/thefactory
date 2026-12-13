package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"

	"thefactory/internal/sandbox"
)

// TerminalGrace is how long teardown waits after each signal before
// escalating. A variable so tests can shorten it.
var TerminalGrace = 5 * time.Second

// Terminal runs one of a fixed set of vendor sign-in commands in a PTY as
// the agent user and bridges it to xterm.js over a WebSocket. The factory
// only relays bytes: it never logs, stores or parses the session, so the
// credentials the CLI writes stay in the CLI's own folder.
type Terminal struct {
	Runner *sandbox.Runner
	// Commands maps the ?cmd= value to argv.
	Commands map[string][]string
	mu       sync.Mutex
	active   bool
}

func DefaultTerminalCommands(claudeBin, codexBin string) map[string][]string {
	return map[string][]string{
		"claude-login":       {claudeBin, "auth", "login"},
		"claude-setup-token": {claudeBin, "setup-token"},
		"codex-login":        {codexBin, "login", "--device-auth"},
	}
}

func (t *Terminal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	argv, ok := t.Commands[r.URL.Query().Get("cmd")]
	if !ok {
		writeErr(w, 400, "unknown cmd")
		return
	}
	t.mu.Lock()
	if t.active {
		t.mu.Unlock()
		writeErr(w, 409, "a sign-in terminal is already open")
		return
	}
	t.active = true
	t.mu.Unlock()
	defer func() { t.mu.Lock(); t.active = false; t.mu.Unlock() }()

	// Accept checks that Origin matches Host, refusing cross-site sockets.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	cmd := t.Runner.Command(os.TempDir(), []string{"TERM=xterm-256color", "COLORTERM=truecolor"}, argv[0], argv[1:]...)
	cmd.SysProcAttr = nil // pty.Start sets up the session itself
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 100, Rows: 30})
	if err != nil {
		c.Write(ctx, websocket.MessageBinary, []byte("could not start: "+err.Error()+"\r\n"))
		c.Close(websocket.StatusInternalError, "start failed")
		return
	}
	defer f.Close()
	slog.Info("terminal opened", "cmd", r.URL.Query().Get("cmd")) // never the output
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				if c.Write(ctx, websocket.MessageBinary, buf[:n]) != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		cancel()
	}()
	go func() {
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				cancel()
				return
			}
			if typ == websocket.MessageText {
				var msg struct {
					Type string `json:"type"`
					Cols uint16 `json:"cols"`
					Rows uint16 `json:"rows"`
				}
				if json.Unmarshal(data, &msg) == nil && msg.Type == "resize" && msg.Cols > 0 && msg.Rows > 0 {
					pty.Setsize(f, &pty.Winsize{Cols: msg.Cols, Rows: msg.Rows})
				}
				continue
			}
			f.Write(data)
		}
	}()
	<-ctx.Done()
	// The CLI may still be running (the socket closed first): stop its
	// process group with the same SIGINT, SIGTERM, SIGKILL escalation as runs.
	waitDone := make(chan struct{})
	go func() { cmd.Wait(); close(waitDone) }()
	t.Runner.Stop(cmd, waitDone, TerminalGrace)
	c.Close(websocket.StatusNormalClosure, "exited")
}
