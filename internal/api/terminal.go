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

	"thefactory/internal/backend"
	"thefactory/internal/sandbox"
)

// TerminalGrace is how long teardown waits after each signal before
// escalating. A variable so tests can shorten it.
var TerminalGrace = 5 * time.Second

// Terminal runs a vendor sign-in command in a PTY as the agent user and
// bridges it to xterm.js over a WebSocket. The factory only relays bytes: it
// never logs, stores or parses the session, so the credentials the CLI
// writes stay in the CLI's own folder. One terminal runs at a time; opening
// another stops the first.
type Terminal struct {
	Runner *sandbox.Runner
	// Lookup maps the ?cmd= value to argv and env (the active account's
	// config folder), read when the terminal opens.
	Lookup func(cmd string) (argv, env []string, ok bool)
	// OnExit runs after a session ends, to re-check sign-in.
	OnExit func()
	mu     sync.Mutex
	active *termSession
}

type termSession struct {
	stop context.CancelFunc
	done chan struct{}
}

// BackendSignIns looks sign-in commands up from the backends' active accounts.
func BackendSignIns(backs map[string]backend.Backend) func(string) ([]string, []string, bool) {
	return func(cmd string) ([]string, []string, bool) {
		for _, b := range backs {
			if u, ok := b.(backend.AccountUser); ok {
				if si, ok := u.SignIn(); ok && si.Key == cmd {
					return si.Argv, si.Env, true
				}
			}
		}
		return nil, nil, false
	}
}

// takeOver stops the open session, if any, waits for its CLI to exit, and
// registers a new one. It fails only if the old session will not stop.
func (t *Terminal) takeOver(stop context.CancelFunc) (*termSession, bool) {
	deadline := time.After(3*TerminalGrace + 2*time.Second)
	for {
		t.mu.Lock()
		prev := t.active
		if prev == nil {
			s := &termSession{stop: stop, done: make(chan struct{})}
			t.active = s
			t.mu.Unlock()
			return s, true
		}
		t.mu.Unlock()
		prev.stop()
		select {
		case <-prev.done:
		case <-deadline:
			return nil, false
		}
	}
}

func (t *Terminal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	argv, env, ok := t.Lookup(r.URL.Query().Get("cmd"))
	if !ok {
		writeErr(w, 400, "unknown cmd")
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sess, ok := t.takeOver(cancel)
	if !ok {
		writeErr(w, 409, "the previous sign-in terminal did not stop")
		return
	}
	defer func() {
		t.mu.Lock()
		if t.active == sess {
			t.active = nil
		}
		t.mu.Unlock()
		close(sess.done)
		if t.OnExit != nil {
			t.OnExit()
		}
	}()

	// Accept checks that Origin matches Host, refusing cross-site sockets.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()

	cmd := t.Runner.Command(os.TempDir(), append([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}, env...), argv[0], argv[1:]...)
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
