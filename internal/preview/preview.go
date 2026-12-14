// Package preview starts a project's app (one or more services) on ports
// from a pool and runs Playwright against it (docs/verification.md ›
// Verifying). Card checks and the board's Run page share it.
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"thefactory/internal/ci"
	"thefactory/internal/config"
	"thefactory/internal/sandbox"
)

// Service is one process of the app: an entry of factory.yaml's
// run.services, or preview.start as a single service named "app"
// (config.Project.AppServices).
type Service = config.RunService

// Service states.
const (
	Waiting  = "waiting"  // not started yet: an earlier service is starting
	Starting = "starting" // running, not ready yet
	Ready    = "ready"
	Exited   = "exited"  // ended by itself after it was ready
	Failed   = "failed"  // could not start or did not become ready
	Stopped  = "stopped" // stopped by the factory
)

// ServiceStatus is a service's state as the board shows it.
type ServiceStatus struct {
	Name     string `json:"name"`
	Port     int    `json:"port"`
	URL      string `json:"url,omitempty"` // only for services with a ready_url
	State    string `json:"state"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ReadyTimeout bounds how long one service may take to answer its
// ready_url. LogLines is how many lines each service's log keeps.
var (
	ReadyTimeout = 3 * time.Minute
	LogLines     = 5000
	pollEvery    = time.Second
	upFor        = time.Second // a service without ready_url is ready once up this long
)

// ErrStopped is returned by StartGroup when the app was stopped while starting.
var ErrStopped = errors.New("stopped while starting")

type svc struct {
	Service
	port  int
	cmd   *exec.Cmd
	done  chan struct{}
	log   *LineLog
	state string
	exit  *int
	err   string
}

// Group is a set of services started together under one key, in order:
// each waits for the one before it to be ready.
type Group struct {
	m        *Manager
	key      string
	onChange func()
	mu       sync.Mutex
	svcs     []*svc
	stopped  bool
}

type Manager struct {
	Runner   *sandbox.Runner
	From, To int
	mu       sync.Mutex
	procs    map[string]*Group // key ("card:12", "tests:12", "run:3") -> app
}

func New(rn *sandbox.Runner, from, to int) *Manager {
	return &Manager{Runner: rn, From: from, To: to, procs: map[string]*Group{}}
}

func portFree(p int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

func (m *Manager) allocateLocked(n int) ([]int, error) {
	used := map[int]bool{}
	for _, g := range m.procs {
		for _, s := range g.svcs {
			used[s.port] = true
		}
	}
	var ports []int
	for p := m.From; p <= m.To && len(ports) < n; p++ {
		if !used[p] && portFree(p) {
			ports = append(ports, p)
		}
	}
	if len(ports) < n {
		return nil, fmt.Errorf("not enough free preview ports in %d-%d (need %d)", m.From, m.To, n)
	}
	return ports, nil
}

// EnvName is the variable that carries a service's port to every service
// of the group, e.g. PORT_API for "api".
func EnvName(service string) string {
	b := []byte(strings.ToUpper(service))
	for i, c := range b {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b[i] = '_'
		}
	}
	return "PORT_" + string(b)
}

// NewGroup stops any app under key and registers a group for services,
// each with its own port from the pool; Start then runs them. onChange, if
// set, is called whenever a service's state changes.
func (m *Manager) NewGroup(key string, services []Service, onChange func()) (*Group, error) {
	if len(services) == 0 {
		return nil, errors.New("no services to start")
	}
	g := &Group{m: m, key: key, onChange: onChange}
	for {
		m.Stop(key)
		m.mu.Lock()
		if _, taken := m.procs[key]; !taken {
			break // m.mu stays locked
		}
		// Another NewGroup registered under key while this one stopped the
		// app before it: stop that one too, never leave it untracked.
		m.mu.Unlock()
	}
	defer m.mu.Unlock()
	ports, err := m.allocateLocked(len(services))
	if err != nil {
		return nil, err
	}
	for i, s := range services {
		g.svcs = append(g.svcs, &svc{Service: s, port: ports[i], log: NewLineLog(LogLines), state: Waiting})
	}
	m.procs[key] = g
	return g, nil
}

// StartGroup is NewGroup then Start.
func (m *Manager) StartGroup(ctx context.Context, key, dir string, services []Service, onChange func()) (*Group, error) {
	g, err := m.NewGroup(key, services, onChange)
	if err != nil {
		return nil, err
	}
	return g, g.Start(ctx, dir)
}

// Start runs the services in dir in order, each after the one before it is
// ready. Every service sees PORT (its own), PORT_<NAME> for each service,
// HOST, BROWSER=none and PYTHONUNBUFFERED=1. On failure, or when ctx ends, the services already
// started are stopped; the group keeps their states and logs. If the group
// is stopped while starting, Start returns ErrStopped.
func (g *Group) Start(ctx context.Context, dir string) error {
	g.changed()
	for _, s := range g.svcs {
		if err := g.start(ctx, s, dir); err != nil {
			byStop := errors.Is(err, ErrStopped) || g.isStopped()
			g.m.mu.Lock()
			if g.m.procs[g.key] == g {
				delete(g.m.procs, g.key)
			}
			g.m.mu.Unlock()
			g.stop()
			if byStop {
				return ErrStopped
			}
			return err
		}
	}
	return nil
}

func (g *Group) changed() {
	if g.onChange != nil {
		g.onChange()
	}
}

// sub replaces {port.<name>} and {port} in s.
func (g *Group) sub(s string, own int) string {
	for _, o := range g.svcs {
		s = strings.ReplaceAll(s, "{port."+o.Name+"}", fmt.Sprint(o.port))
	}
	return strings.ReplaceAll(s, "{port}", fmt.Sprint(own))
}

func (g *Group) start(ctx context.Context, s *svc, dir string) error {
	// PYTHONUNBUFFERED: output reaches the log as it is written, not at exit.
	full := append([]string{}, fmt.Sprintf("PORT=%d", s.port), "HOST=0.0.0.0", "BROWSER=none", "PYTHONUNBUFFERED=1")
	for _, o := range g.svcs {
		full = append(full, fmt.Sprintf("%s=%d", EnvName(o.Name), o.port))
	}
	for _, k := range slices.Sorted(maps.Keys(s.Env)) {
		full = append(full, k+"="+g.sub(s.Env[k], s.port))
	}
	cmd := g.m.Runner.Command(dir, full, "sh", "-c", g.sub(s.Command, s.port))
	cmd.Stdout, cmd.Stderr = s.log, s.log
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return ErrStopped
	}
	if err := cmd.Start(); err != nil {
		s.state, s.err = Failed, err.Error()
		g.mu.Unlock()
		g.changed()
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	s.cmd, s.done, s.state = cmd, make(chan struct{}), Starting
	g.mu.Unlock()
	g.changed()
	go func() {
		err := cmd.Wait()
		s.log.Flush()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			code = -1
		}
		g.mu.Lock()
		s.exit = &code
		switch {
		case s.state == Failed:
		case g.stopped:
			s.state = Stopped
		case s.state == Ready:
			s.state = Exited
		default:
			s.state, s.err = Failed, fmt.Sprintf("exited (code %d) before it was ready", code)
		}
		g.mu.Unlock()
		close(s.done)
		g.changed()
	}()
	return g.waitReady(ctx, s, g.sub(s.ReadyURL, s.port))
}

func (g *Group) waitReady(ctx context.Context, s *svc, url string) error {
	exited := func() error {
		if g.isStopped() {
			return ErrStopped
		}
		return fmt.Errorf("%s exited before it was ready", s.Name)
	}
	if url == "" {
		select {
		case <-s.done:
			return exited()
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(upFor):
		}
		return g.markReady(s)
	}
	deadline := time.Now().Add(ReadyTimeout)
	client := &http.Client{Timeout: 5 * time.Second}
	for time.Now().Before(deadline) {
		select {
		case <-s.done:
			return exited()
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pollEvery):
		}
		if g.isStopped() {
			return ErrStopped
		}
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return g.markReady(s)
			}
		}
	}
	msg := fmt.Sprintf("not ready at %s after %s", url, ReadyTimeout)
	g.mu.Lock()
	s.state, s.err = Failed, msg
	g.mu.Unlock()
	g.changed()
	return fmt.Errorf("%s %s", s.Name, msg)
}

func (g *Group) markReady(s *svc) error {
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return ErrStopped
	}
	if s.state == Starting {
		s.state = Ready
	}
	g.mu.Unlock()
	g.changed()
	return nil
}

func (g *Group) isStopped() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stopped
}

// stop ends the group's services, the last started first.
func (g *Group) stop() {
	g.mu.Lock()
	if g.stopped {
		g.mu.Unlock()
		return
	}
	g.stopped = true
	svcs := slices.Clone(g.svcs)
	for _, s := range svcs {
		if s.state == Waiting {
			s.state = Stopped
		}
	}
	g.mu.Unlock()
	g.changed()
	for _, s := range slices.Backward(svcs) {
		if s.cmd != nil {
			g.m.Runner.Stop(s.cmd, s.done, 3*time.Second)
			<-s.done
		}
	}
}

// Port is the port of the named service (0 if there is none).
func (g *Group) Port(name string) int {
	for _, s := range g.svcs {
		if s.Name == name {
			return s.port
		}
	}
	return 0
}

// Status reports every service, in start order.
func (g *Group) Status() []ServiceStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]ServiceStatus, 0, len(g.svcs))
	for _, s := range g.svcs {
		st := ServiceStatus{Name: s.Name, Port: s.port, State: s.state, Error: s.err}
		if s.exit != nil {
			c := *s.exit
			st.ExitCode = &c
		}
		if s.ReadyURL != "" {
			st.URL = fmt.Sprintf("http://localhost:%d/", s.port)
		}
		out = append(out, st)
	}
	return out
}

// Log is the named service's output (nil if there is no such service).
func (g *Group) Log(name string) *LineLog {
	for _, s := range g.svcs {
		if s.Name == name {
			return s.log
		}
	}
	return nil
}

// Text is every service's kept output, one section per service when the
// group has more than one.
func (g *Group) Text() string {
	if len(g.svcs) == 1 {
		return g.svcs[0].log.String()
	}
	var b strings.Builder
	for _, s := range g.svcs {
		fmt.Fprintf(&b, "==> %s <==\n%s\n", s.Name, s.log.String())
	}
	return b.String()
}

// Stop ends the app under key, if any.
func (m *Manager) Stop(key string) {
	m.mu.Lock()
	g, ok := m.procs[key]
	delete(m.procs, key)
	m.mu.Unlock()
	if ok {
		g.stop()
	}
}

// StopAll ends every app (shutdown).
func (m *Manager) StopAll() {
	m.mu.Lock()
	keys := slices.Collect(maps.Keys(m.procs))
	m.mu.Unlock()
	for _, k := range keys {
		m.Stop(k)
	}
}

// SmokePage is one smoke-check result from smoke.cjs.
type SmokePage struct {
	Path          string   `json:"path"`
	Status        int      `json:"status"`
	ConsoleErrors []string `json:"console_errors"`
	Error         string   `json:"error"`
	Screenshot    string   `json:"screenshot"`
}

type SmokeResult struct {
	OK    bool        `json:"ok"`
	Pages []SmokePage `json:"pages"`
	Error string      `json:"error,omitempty"`
}

// Smoke runs the factory's own Playwright smoke script: each path must load
// with a status below 400 and no console errors.
func Smoke(ctx context.Context, rn *sandbox.Runner, script, baseURL, outDir string, paths []string) SmokeResult {
	if len(paths) == 0 {
		paths = []string{"/"}
	}
	b, _ := json.Marshal(paths)
	out, code, err := rn.Run(ctx, outDir, nil, 5*time.Minute, nil, "node", script, baseURL, string(b), outDir)
	var res SmokeResult
	i := strings.LastIndex(out, "\n{")
	js := out
	if i >= 0 {
		js = out[i+1:]
	}
	if jerr := json.Unmarshal([]byte(strings.TrimSpace(js)), &res); jerr != nil {
		res = SmokeResult{Error: fmt.Sprintf("smoke script failed (exit %d, %v): %s", code, err, ci.Tail(out, 2000))}
	}
	if err != nil && res.Error == "" {
		res.Error = err.Error()
	}
	res.OK = res.Error == "" && code == 0 && res.OK
	return res
}
