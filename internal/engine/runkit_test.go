package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"thefactory/internal/preview"
)

func kitLog(t *testing.T, h *harness, pid int64, svc string) string {
	t.Helper()
	l, err := h.e.RunKitLog(h.ctx, pid, svc)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, ln := range l.Lines {
		b.WriteString(ln.Text + "\n")
	}
	return b.String()
}

// The Run page runs the latest default branch in its own worktree: it
// fetches, runs setup, starts every service in order and stops them.
func TestRunKitDefaultBranch(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()

	// A commit after the project was added: the run must fetch it.
	os.MkdirAll(filepath.Join(h.src, ".factory"), 0o755)
	os.WriteFile(filepath.Join(h.src, ".factory", "factory.yaml"), []byte(`version: 1
commands:
  setup: echo installing deps
run:
  services:
    - { name: api, command: "echo api on $PORT; exec sleep 60" }
    - { name: web, command: "echo web sees api at {port.api}; exec sleep 60" }
`), 0o644)
	git(t, h.src, "add", ".")
	git(t, h.src, "commit", "-q", "-m", "run config")

	v, err := h.e.StartRunKit(h.ctx, p.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.Label != "main" || v.CardID != nil || v.RunID == 0 {
		t.Fatalf("view %+v", v)
	}
	var cur *RunKitView
	h.waitFor("run kit running", func() bool {
		cur, _ = h.e.GetRunKit(h.ctx, p.ID)
		if cur.State == KitFailed {
			t.Fatalf("run failed: %s\n%s", cur.Error, kitLog(t, h, p.ID, SetupLog))
		}
		return cur.State == KitRunning
	})
	if cur.App != "web" || len(cur.Services) != 2 || cur.Services[0].State != preview.Ready || cur.Services[1].State != preview.Ready {
		t.Fatalf("view %+v", cur)
	}
	if !strings.HasSuffix(cur.Dir, filepath.Join("worktrees", "_run")) || cur.Commit == "" {
		t.Fatalf("dir %q commit %q", cur.Dir, cur.Commit)
	}
	if s := kitLog(t, h, p.ID, SetupLog); !strings.Contains(s, "installing deps") {
		t.Fatalf("setup log %q", s)
	}
	api := cur.Services[0].Port
	h.waitFor("web log", func() bool {
		return strings.Contains(kitLog(t, h, p.ID, "web"), "web sees api at "+strconv.Itoa(api))
	})

	// Starting again replaces the run.
	v2, err := h.e.StartRunKit(h.ctx, p.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v2.RunID == v.RunID {
		t.Fatal("a new start must get a new run id")
	}
	h.waitFor("second run running", func() bool {
		cur, _ = h.e.GetRunKit(h.ctx, p.ID)
		return cur.State == KitRunning
	})
	if err := h.e.StopRunKit(h.ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	cur, _ = h.e.GetRunKit(h.ctx, p.ID)
	if cur.State != KitStopped || cur.Services[0].State != preview.Stopped || cur.Services[1].State != preview.Stopped {
		t.Fatalf("after stop %+v", cur)
	}
	if kitLog(t, h, p.ID, "api") == "" {
		t.Fatal("logs stay readable after stop")
	}
}

func TestRunKitRefusesCardWithoutWorktree(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	cards, _ := h.e.Store.ListCards(h.ctx, p.ID)
	var inv *ErrInvalid
	if _, err := h.e.StartRunKit(h.ctx, p.ID, &cards[0].ID); !errors.As(err, &inv) || !strings.Contains(inv.Msg, "no worktree") {
		t.Fatalf("got %v", err)
	}
	other := int64(1 << 40)
	if _, err := h.e.StartRunKit(h.ctx, p.ID, &other); !errors.As(err, &inv) {
		t.Fatalf("no such card: %v", err)
	}
}

// A run whose service never comes up fails with the reason and stops.
func TestRunKitFailure(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	os.MkdirAll(filepath.Join(h.src, ".factory"), 0o755)
	os.WriteFile(filepath.Join(h.src, ".factory", "factory.yaml"), []byte("version: 1\nrun:\n  services:\n    - { name: api, command: \"echo cannot bind; exit 1\" }\n"), 0o644)
	git(t, h.src, "add", ".")
	git(t, h.src, "commit", "-q", "-m", "broken run")
	if _, err := h.e.StartRunKit(h.ctx, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	var cur *RunKitView
	h.waitFor("run failed", func() bool {
		cur, _ = h.e.GetRunKit(h.ctx, p.ID)
		return cur.State == KitFailed
	})
	if !strings.Contains(cur.Error, "api exited before it was ready") || cur.Services[0].State != preview.Failed {
		t.Fatalf("view %+v", cur)
	}
	if !strings.Contains(kitLog(t, h, p.ID, "api"), "cannot bind") {
		t.Fatal("service output kept")
	}
}

// Run requests that arrive together (two tabs) leave one run: after Stop no
// service process from any of them is still alive.
func TestRunKitConcurrentStarts(t *testing.T) {
	h := newHarness(t, nil)
	p := h.project()
	pids := filepath.Join(t.TempDir(), "pids")
	os.MkdirAll(filepath.Join(h.src, ".factory"), 0o755)
	os.WriteFile(filepath.Join(h.src, ".factory", "factory.yaml"), []byte(`version: 1
commands:
  setup: sleep 0.3
run:
  services:
    - { name: app, command: "echo $$ >> `+pids+`; exec sleep 60" }
`), 0o644)
	git(t, h.src, "add", ".")
	git(t, h.src, "commit", "-q", "-m", "run config")

	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.e.StartRunKit(h.ctx, p.ID, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	h.waitFor("run kit running", func() bool {
		cur, _ := h.e.GetRunKit(h.ctx, p.ID)
		if cur.State == KitFailed {
			t.Fatalf("run failed: %s\n%s", cur.Error, kitLog(t, h, p.ID, SetupLog))
		}
		return cur.State == KitRunning
	})
	if err := h.e.StopRunKit(h.ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(pids)
	deadline := time.Now().Add(10 * time.Second)
	for _, f := range strings.Fields(string(b)) {
		pid, _ := strconv.Atoi(f)
		for syscall.Kill(pid, 0) == nil {
			if time.Now().After(deadline) {
				syscall.Kill(pid, syscall.SIGKILL)
				t.Fatalf("service process %d outlived Stop", pid)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}
