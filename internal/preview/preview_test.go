package preview

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"thefactory/internal/sandbox"
)

func TestLineLog(t *testing.T) {
	l := NewLineLog(3)
	if lines, _ := l.Since(0, 0); lines == nil {
		t.Fatal("an empty log must give [] (JSON), not nil")
	}
	l.Write([]byte("one\ntw"))
	l.Write([]byte("o\r\n50%\r100%\nfour\n"))
	l.Write([]byte("tail"))
	lines, last := l.Since(0, 0)
	got := []string{}
	for _, ln := range lines {
		got = append(got, ln.Text)
	}
	if strings.Join(got, "|") != "two|100%|four" || last != 4 {
		t.Fatalf("lines %q last %d", got, last)
	}
	l.Flush()
	if lines, _ := l.Since(3, 0); len(lines) != 2 || lines[1].Text != "tail" || lines[1].Seq != 5 {
		t.Fatalf("since 3: %+v", lines)
	}
	if lines, _ := l.Since(0, 1); len(lines) != 1 || lines[0].Text != "tail" {
		t.Fatalf("max 1: %+v", lines)
	}
}

func fastPolls(t *testing.T) {
	op, ou, ot := pollEvery, upFor, ReadyTimeout
	pollEvery, upFor, ReadyTimeout = 50*time.Millisecond, 200*time.Millisecond, 20*time.Second
	t.Cleanup(func() { pollEvery, upFor, ReadyTimeout = op, ou, ot })
}

func states(g *Group) string {
	var s []string
	for _, st := range g.Status() {
		s = append(s, st.Name+"="+st.State)
	}
	return strings.Join(s, ",")
}

// Services start in order with their own ports, see each other's ports, and
// stop together.
func TestGroupStartsInOrder(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not installed")
	}
	fastPolls(t)
	m := New(&sandbox.Runner{}, 4100, 4199)
	svcs := []Service{
		{Name: "api", Command: "echo api up; exec python3 -m http.server {port} --bind 127.0.0.1", ReadyURL: "http://127.0.0.1:{port}/"},
		{Name: "web", Command: "echo web={port} api={port.api} env=$PORT_API url=$API_URL; exec sleep 60", Env: map[string]string{"API_URL": "http://localhost:{port.api}"}},
	}
	var changes atomic.Int32
	g, err := m.StartGroup(context.Background(), "run:1", t.TempDir(), svcs, func() { changes.Add(1) })
	if err != nil {
		t.Fatalf("start: %v\n%s", err, g.Text())
	}
	defer m.Stop("run:1")
	if s := states(g); s != "api=ready,web=ready" {
		t.Fatalf("states %s", s)
	}
	api, web := g.Port("api"), g.Port("web")
	if api == web || api == 0 {
		t.Fatalf("ports api %d web %d", api, web)
	}
	want := "web=" + strconv.Itoa(web) + " api=" + strconv.Itoa(api) + " env=" + strconv.Itoa(api) + " url=http://localhost:" + strconv.Itoa(api)
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(g.Log("web").String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("web log %q, want %q", g.Log("web").String(), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := g.Status()
	if st[0].URL == "" || st[1].URL != "" {
		t.Fatalf("URL only for services with a ready_url: %+v", st)
	}
	m.Stop("run:1")
	if s := states(g); s != "api=stopped,web=stopped" {
		t.Fatalf("after stop %s", s)
	}
	if changes.Load() == 0 {
		t.Fatal("onChange never called")
	}
}

// A service that dies before it is ready fails the group and stops the
// services already started; later ones never start.
func TestGroupFailureStopsStarted(t *testing.T) {
	fastPolls(t)
	m := New(&sandbox.Runner{}, 4100, 4199)
	svcs := []Service{
		{Name: "db", Command: "exec sleep 60"},
		{Name: "api", Command: "echo boom; exit 3"},
		{Name: "web", Command: "exec sleep 60"},
	}
	g, err := m.StartGroup(context.Background(), "card:1", t.TempDir(), svcs, nil)
	if err == nil || !strings.Contains(err.Error(), "api exited before it was ready") {
		t.Fatalf("err %v", err)
	}
	if s := states(g); s != "db=stopped,api=failed,web=stopped" {
		t.Fatalf("states %s", s)
	}
	st := g.Status()[1]
	if st.ExitCode == nil || *st.ExitCode != 3 || !strings.Contains(g.Log("api").String(), "boom") {
		t.Fatalf("api status %+v log %q", st, g.Log("api").String())
	}
	if !strings.Contains(g.Text(), "==> api <==\nboom") {
		t.Fatalf("text %q", g.Text())
	}
}

// Stopping a group while a service waits to be ready ends Start with
// ErrStopped.
func TestGroupStopWhileStarting(t *testing.T) {
	fastPolls(t)
	m := New(&sandbox.Runner{}, 4100, 4199)
	svcs := []Service{{Name: "app", Command: "exec sleep 60", ReadyURL: "http://127.0.0.1:1/"}}
	g, err := m.NewGroup("run:2", svcs, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { time.Sleep(300 * time.Millisecond); m.Stop("run:2") }()
	if err := g.Start(context.Background(), t.TempDir()); !errors.Is(err, ErrStopped) {
		t.Fatalf("want ErrStopped, got %v", err)
	}
	if s := states(g); s != "app=stopped" {
		t.Fatalf("states %s", s)
	}
}

// A service whose child left the process group keeps the log pipe open after
// the kill; stopping must still return.
func TestGroupStopEscapedChild(t *testing.T) {
	fastPolls(t)
	m := New(&sandbox.Runner{}, 4100, 4199)
	// set -m puts the background job in its own process group.
	svcs := []Service{{Name: "app", Command: "set -m; sleep 30 & echo child $!; exec sleep 60"}}
	g, err := m.StartGroup(context.Background(), "run:3", t.TempDir(), svcs, nil)
	if err != nil {
		t.Fatal(err)
	}
	var child int
	lines, _ := g.Log("app").Since(0, 0)
	for _, ln := range lines {
		if c, ok := strings.CutPrefix(ln.Text, "child "); ok {
			child, _ = strconv.Atoi(c)
		}
	}
	if child == 0 {
		t.Fatal("no child pid in the log")
	}
	t.Cleanup(func() { syscall.Kill(child, syscall.SIGKILL) })
	done := make(chan struct{})
	go func() { m.Stop("run:3"); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Stop hung on the escaped child's open pipe")
	}
}

// NewGroup calls racing on one key leave exactly one group registered and
// every other one stopped, never running untracked.
func TestNewGroupConcurrent(t *testing.T) {
	m := New(&sandbox.Runner{}, 4100, 4199)
	svcs := []Service{{Name: "app", Command: "exec sleep 60"}}
	groups := make([]*Group, 8)
	var wg sync.WaitGroup
	for i := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g, err := m.NewGroup("run:4", svcs, nil)
			if err != nil {
				t.Error(err)
			}
			groups[i] = g
		}()
	}
	wg.Wait()
	m.mu.Lock()
	live := m.procs["run:4"]
	m.mu.Unlock()
	for i, g := range groups {
		if g != live && !g.isStopped() {
			t.Fatalf("group %d is neither registered nor stopped", i)
		}
	}
	m.Stop("run:4")
}

func TestEnvName(t *testing.T) {
	if got := EnvName("my-api_2"); got != "PORT_MY_API_2" {
		t.Fatal(got)
	}
}
