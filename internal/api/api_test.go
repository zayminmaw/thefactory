package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"

	"thefactory/internal/backend"
	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/engine"
	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/preview"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

type contract struct {
	t      *testing.T
	srv    *httptest.Server
	router routers.Router
}

func newContract(t *testing.T) (*contract, string) {
	ctx := context.Background()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(ctx); err != nil {
		t.Fatalf("openapi.yaml invalid: %v", err)
	}
	doc.Servers = nil
	router, err := gorillamux.NewRouter(doc)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	src := filepath.Join(root, "src")
	os.MkdirAll(filepath.Join(src, "src"), 0o755)
	g := gitx.Plain{Env: []string{"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t"}}
	g.Git(ctx, src, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(src, "src", ".keep"), nil, 0o644)
	os.WriteFile(filepath.Join(src, "e2e.keep"), nil, 0o644)
	g.Git(ctx, src, "add", ".")
	g.Git(ctx, src, "commit", "-q", "-m", "init")

	st, err := store.Open(filepath.Join(root, "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := config.DefaultSettings()
	s.DataDir = filepath.Join(root, "data")
	skills := filepath.Join(root, "skills")
	os.MkdirAll(filepath.Join(skills, "factory-implement"), 0o755)
	os.WriteFile(filepath.Join(skills, "factory-implement", "SKILL.md"), []byte("---\nname: factory-implement\n---\n"), 0o644)
	rn := &sandbox.Runner{}
	pusher := &gitd.Service{Dir: filepath.Join(s.DataDir, "gitd")}
	ws := &workspace.Manager{DataDir: s.DataDir, SkillsDir: skills, Run: rn, Git: pusher}
	backs := map[string]backend.Backend{"claude": &backend.Fake{BackendName: "claude"}, "codex": &backend.Fake{BackendName: "codex"}}
	e := engine.New(st, bus.New(), s, backs, ws, rn, pusher, preview.New(rn, 4100, 4199))
	ectx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go e.Run(ectx)
	server := &Server{E: e, Version: "test"}
	ts := httptest.NewServer(server.Router())
	t.Cleanup(ts.Close)
	return &contract{t: t, srv: ts, router: router}, src
}

// do sends a request and validates request and response against the spec.
func (c *contract) do(method, path string, body any, wantStatus int) []byte {
	c.t.Helper()
	var rd io.Reader
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, c.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("%s %s: status %d, want %d: %s", method, path, resp.StatusCode, wantStatus, out)
	}
	// Validate against the OpenAPI document.
	vreq, _ := http.NewRequest(method, "http://localhost"+path, bytes.NewReader(raw))
	if body != nil {
		vreq.Header.Set("Content-Type", "application/json")
	}
	route, params, err := c.router.FindRoute(vreq)
	if err != nil {
		c.t.Fatalf("%s %s not in openapi.yaml: %v", method, path, err)
	}
	in := &openapi3filter.RequestValidationInput{Request: vreq, PathParams: params, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: openapi3filter.NoopAuthenticationFunc}}
	if err := openapi3filter.ValidateRequest(context.Background(), in); err != nil && wantStatus < 400 {
		c.t.Fatalf("%s %s request violates spec: %v", method, path, err)
	}
	rv := &openapi3filter.ResponseValidationInput{RequestValidationInput: in, Status: resp.StatusCode, Header: resp.Header,
		Options: &openapi3filter.Options{IncludeResponseStatus: true}}
	rv.SetBodyBytes(out)
	if err := openapi3filter.ValidateResponse(context.Background(), rv); err != nil {
		c.t.Fatalf("%s %s response violates spec: %v\n%s", method, path, err, out)
	}
	return out
}

func TestAPIMatchesOpenAPI(t *testing.T) {
	c, src := newContract(t)
	c.do("GET", "/api/health", nil, 200)
	c.do("GET", "/api/projects", nil, 200)
	c.do("GET", "/api/sources", nil, 200)
	c.do("POST", "/api/projects", map[string]any{"name": "Bad Name!", "source_path": src}, 400)
	var p struct{ ID int64 }
	json.Unmarshal(c.do("POST", "/api/projects", map[string]any{"name": "demo", "source_path": src}, 201), &p)
	pid := itoa(p.ID)
	deadline := time.Now().Add(30 * time.Second)
	for {
		var pp struct{ Status string }
		json.Unmarshal(c.do("GET", "/api/projects/"+pid, nil, 200), &pp)
		if pp.Status == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("project not ready: %s", pp.Status)
		}
		time.Sleep(200 * time.Millisecond)
	}
	c.do("GET", "/api/projects/"+pid+"/setup", nil, 200)
	c.do("PUT", "/api/projects/"+pid+"/setup", map[string]any{"files": map[string]string{"factory.yaml": "version: 1\ncommands:\n  test: \"true\"\n"}}, 200)
	c.do("PUT", "/api/projects/"+pid+"/setup", map[string]any{"files": map[string]string{"../etc/passwd": "x"}}, 400)
	c.do("PUT", "/api/projects/"+pid+"/columns/review/mode", map[string]any{"mode": "manual"}, 200)
	c.do("PUT", "/api/projects/"+pid+"/columns/review/mode", map[string]any{"mode": "auto"}, 200)
	c.do("PATCH", "/api/projects/"+pid, map[string]any{"hooks_confirmed": true}, 200)

	var card struct {
		ID  int64
		Key string
	}
	json.Unmarshal(c.do("POST", "/api/projects/"+pid+"/cards", map[string]any{"title": "Add thing", "type": "feature",
		"acceptance_criteria": []map[string]string{{"given": "a", "when": "b", "then": "c"}}}, 201), &card)
	cid := itoa(card.ID)
	c.do("GET", "/api/projects/"+pid+"/cards", nil, 200)
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)
	var att struct{ ID int64 }
	json.Unmarshal(c.do("POST", "/api/cards/"+cid+"/attachments", map[string]any{"name": "shot.png", "data": png}, 201), &att)
	c.do("POST", "/api/cards/"+cid+"/attachments", map[string]any{"name": "x.svg", "data": []byte("<svg/>")}, 400)
	c.do("GET", "/api/cards/"+cid+"/attachments", nil, 200)
	c.do("GET", "/api/attachments/"+itoa(att.ID), nil, 200)
	c.do("DELETE", "/api/attachments/"+itoa(att.ID), nil, 200)
	c.do("GET", "/api/attachments/"+itoa(att.ID), nil, 404)
	c.do("PATCH", "/api/cards/"+cid, map[string]any{"priority": 1, "labels": []string{"ui"}, "risk_tier": "medium"}, 200)
	c.do("PATCH", "/api/cards/"+cid, map[string]any{"risk_tier": "low"}, 400)
	c.do("POST", "/api/cards/"+cid+"/move", map[string]any{"to_column": "done"}, 400)
	c.do("POST", "/api/cards/"+cid+"/thread", map[string]any{"body": "note"}, 201)
	c.do("POST", "/api/cards/"+cid+"/move", map[string]any{"to_column": "ready"}, 200)
	// Wait for the card to reach the push gate (medium risk) or Done.
	deadline = time.Now().Add(60 * time.Second)
	for {
		var cc struct{ Column string }
		json.Unmarshal(c.do("GET", "/api/cards/"+cid, nil, 200), &cc)
		if cc.Column == "needs_you" || cc.Column == "done" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("card stuck in %s", cc.Column)
		}
		time.Sleep(200 * time.Millisecond)
	}
	c.do("GET", "/api/cards/"+cid+"/thread", nil, 200)
	c.do("GET", "/api/cards/"+cid+"/events", nil, 200)
	var runs []struct{ ID int64 }
	json.Unmarshal(c.do("GET", "/api/cards/"+cid+"/runs", nil, 200), &runs)
	if len(runs) == 0 {
		t.Fatal("no runs")
	}
	c.do("GET", "/api/runs/"+itoa(runs[0].ID), nil, 200)
	c.do("GET", "/api/runs/"+itoa(runs[0].ID)+"/events?after=0&limit=10", nil, 200)
	var arts []struct{ ID int64 }
	json.Unmarshal(c.do("GET", "/api/cards/"+cid+"/artifacts", nil, 200), &arts)
	if len(arts) == 0 {
		t.Fatal("no artifacts")
	}
	c.do("GET", "/api/artifacts/"+itoa(arts[0].ID), nil, 200)
	c.do("GET", "/api/cards/"+cid+"/diff", nil, 200)
	var gates []struct {
		ID     int64
		Kind   string
		CardID *int64 `json:"card_id"`
	}
	json.Unmarshal(c.do("GET", "/api/gates?project_id="+pid, nil, 200), &gates)
	for _, g := range gates {
		if g.CardID != nil && *g.CardID == card.ID {
			c.do("POST", "/api/gates/"+itoa(g.ID)+"/approve", map[string]any{"note": "ship it"}, 200)
		}
	}
	c.do("GET", "/api/backends", nil, 200)
	c.do("POST", "/api/backends/claude/check", nil, 200)
	c.do("GET", "/api/settings", nil, 200)
	c.do("PATCH", "/api/settings", map[string]any{"concurrency": map[string]int{"per_backend": 3, "build": 2}}, 200)
	c.do("PATCH", "/api/settings", map[string]any{"concurrency": map[string]int{"per_backend": 99, "build": 2}}, 400)
	c.do("PATCH", "/api/settings", map[string]any{"accounts": map[string]any{"claude": map[string]any{"names": []string{"work"}, "active": "work"}}}, 200)
	c.do("PATCH", "/api/settings", map[string]any{"accounts": map[string]any{"claude": map[string]any{"names": []string{"Bad Name"}, "active": "default"}}}, 400)
	c.do("GET", "/api/backends", nil, 200)
	c.do("GET", "/api/projects/"+pid+"/metrics", nil, 200)
	c.do("GET", "/api/projects/"+pid+"/run", nil, 200)
	c.do("POST", "/api/projects/"+pid+"/run", map[string]any{"card_id": nil}, 202)
	c.do("POST", "/api/projects/"+pid+"/run", map[string]any{"card_id": 999999}, 400)
	c.do("GET", "/api/projects/"+pid+"/run", nil, 200)
	c.do("GET", "/api/projects/"+pid+"/run/logs?service=setup", nil, 200)
	c.do("GET", "/api/projects/"+pid+"/run/logs?service=", nil, 400)
	c.do("DELETE", "/api/projects/"+pid+"/run", nil, 200)
	var idea struct{ ID int64 }
	json.Unmarshal(c.do("POST", "/api/projects/"+pid+"/attachments", map[string]any{"name": "sketch.png", "data": png}, 201), &att)
	json.Unmarshal(c.do("POST", "/api/ideas", map[string]any{"project_id": p.ID, "message": "a todo app", "image_ids": []int64{att.ID}}, 202), &idea)
	time.Sleep(500 * time.Millisecond)
	c.do("GET", "/api/ideas/"+itoa(idea.ID), nil, 200)
	c.do("POST", "/api/projects/"+pid+"/librarian", nil, 201)
	c.do("DELETE", "/api/cards/"+cid, nil, 200)
	c.do("DELETE", "/api/projects/"+pid+"?force=1", nil, 204)
	c.do("GET", "/api/projects/"+pid, nil, 404)
	c.do("DELETE", "/api/projects/"+pid, nil, 404)
	c.do("POST", "/api/projects/"+pid+"/baseline", nil, 404)
}

func TestGuard(t *testing.T) {
	c, _ := newContract(t)
	// Cross-site POST is refused.
	req, _ := http.NewRequest("POST", c.srv.URL+"/api/projects", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 403 {
		t.Fatalf("cross-origin: %d", resp.StatusCode)
	}
	// Form posts (no preflight) are refused.
	req, _ = http.NewRequest("POST", c.srv.URL+"/api/projects", strings.NewReader(`name=x`))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 415 {
		t.Fatalf("form post: %d", resp.StatusCode)
	}
	// DNS rebinding: unknown Host is refused.
	req, _ = http.NewRequest("GET", c.srv.URL+"/api/health", nil)
	req.Host = "attacker.example"
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != 403 {
		t.Fatalf("host: %d", resp.StatusCode)
	}
}

func itoa(i int64) string { b, _ := json.Marshal(i); return string(b) }
