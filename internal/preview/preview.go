// Package preview starts each card's app on a port from a pool and runs
// Playwright against it (docs/verification.md › Verifying).
package preview

import (
	"context"
	"encoding/json"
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
	"thefactory/internal/sandbox"
)

type proc struct {
	cmd  *exec.Cmd
	done chan struct{}
	port int
}

type Manager struct {
	Runner   *sandbox.Runner
	From, To int
	mu       sync.Mutex
	procs    map[string]*proc // key ("card:12", "tests:12") -> preview
}

func New(rn *sandbox.Runner, from, to int) *Manager {
	return &Manager{Runner: rn, From: from, To: to, procs: map[string]*proc{}}
}

func portFree(p int) bool {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
	if err != nil {
		return false
	}
	ln.Close()
	return true
}

func (m *Manager) allocate() (int, error) {
	used := map[int]bool{}
	for _, p := range m.procs {
		used[p.port] = true
	}
	for p := m.From; p <= m.To; p++ {
		if !used[p] && portFree(p) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free preview port in %d-%d", m.From, m.To)
}

// Start launches a preview under key and waits for readyURL to answer. Any
// earlier preview with the same key is stopped first.
func (m *Manager) Start(ctx context.Context, key, dir, startCmd, readyURL string, env []string) (int, string, error) {
	m.Stop(key)
	m.mu.Lock()
	port, err := m.allocate()
	if err != nil {
		m.mu.Unlock()
		return 0, "", err
	}
	sub := func(s string) string { return strings.ReplaceAll(s, "{port}", fmt.Sprint(port)) }
	env = append(env, fmt.Sprintf("PORT=%d", port), "HOST=0.0.0.0", "BROWSER=none")
	cmd := m.Runner.Command(context.Background(), dir, env, "sh", "-c", sub(startCmd))
	lb := &sandbox.TailBuffer{Max: 128 * 1024}
	cmd.Stdout, cmd.Stderr = lb, lb
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		return 0, "", err
	}
	p := &proc{cmd: cmd, done: make(chan struct{}), port: port}
	go func() { cmd.Wait(); close(p.done) }()
	m.procs[key] = p
	m.mu.Unlock()

	url := sub(readyURL)
	if url == "" {
		url = fmt.Sprintf("http://localhost:%d/", port)
	}
	deadline := time.Now().Add(3 * time.Minute)
	client := &http.Client{Timeout: 5 * time.Second}
	for time.Now().Before(deadline) {
		select {
		case <-p.done:
			return 0, lb.String(), fmt.Errorf("preview exited before it was ready")
		case <-ctx.Done():
			m.Stop(key)
			return 0, lb.String(), ctx.Err()
		case <-time.After(time.Second):
		}
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return port, lb.String(), nil
			}
		}
	}
	m.Stop(key)
	return 0, lb.String(), fmt.Errorf("preview not ready at %s after 3m", url)
}

// Stop ends a preview.
func (m *Manager) Stop(key string) {
	m.mu.Lock()
	p, ok := m.procs[key]
	delete(m.procs, key)
	m.mu.Unlock()
	if ok {
		m.Runner.Stop(p.cmd, p.done, 3*time.Second)
	}
}

// StopAll ends every preview (shutdown).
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
