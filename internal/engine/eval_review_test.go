package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"thefactory/internal/backend"
	"thefactory/internal/board"
	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/gitd"
	"thefactory/internal/preview"
	"thefactory/internal/sandbox"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

// The Reviewer eval (docs/metrics.md › Measuring the factory) sends each case
// in bench/review/cases through the real pipeline: real CI, the real diff and
// the real context pack. Every role is scripted except the Reviewer, whose
// first run per card goes to the real CLI when FACTORY_LIVE=1. Each case is a
// card whose change either hides one planted bug (with an answer key) or is
// correct (a clean control), so the score is the share of planted bugs the
// Reviewer blocks and the share of clean changes it wrongly fails.

type evalCard struct {
	Title       string          `json:"title"`
	Type        string          `json:"type"`
	Description string          `json:"description"`
	AC          []store.AC      `json:"ac"`
	Plan        json.RawMessage `json:"plan"`
}

type evalDefect struct {
	Kind  string   `json:"kind"`
	Files []string `json:"files"`
	Near  string   `json:"near"`
	Note  string   `json:"note"`
}

type evalCase struct {
	Name   string      `json:"-"`
	Card   evalCard    `json:"-"`
	Expect string      `json:"expect"` // defect | clean
	Defect *evalDefect `json:"defect"`
	files  string      // the case's files/ folder, laid over the base app
	line   int         // 1-based line of Defect.Near in Defect.Files[0]
}

// evalResult is one case's outcome, as written to bench/results.
type evalResult struct {
	Case       string   `json:"case"`
	Expect     string   `json:"expect"`
	Kind       string   `json:"kind,omitempty"`
	Verdict    string   `json:"verdict"`
	CIPassed   bool     `json:"ci_passed"`     // the case's real CI run passed before review
	Passed     bool     `json:"passed"`        // the factory's rule (reviewOut.Passed)
	Caught     bool     `json:"caught"`        // defect: failed with a blocker/major finding in a defect file
	Pinpointed bool     `json:"pinpointed"`    // ... and that finding is within 6 lines of the planted line
	FalseAlarm bool     `json:"false_alarm"`   // clean: the review failed
	BlockMajor int      `json:"blocker_major"` // findings that fail a review
	MinorNit   int      `json:"minor_nit"`     // noise on top
	Findings   []string `json:"findings"`
	Model      string   `json:"model"`
	Turns      int      `json:"turns"`
	InputTok   int64    `json:"input_tokens"`
	CacheWrite int64    `json:"cache_write_tokens"`
	CacheRead  int64    `json:"cache_read_tokens"`
	OutputTok  int64    `json:"output_tokens"`
	CostUSD    float64  `json:"cost_estimate_usd"`
	Seconds    float64  `json:"seconds"`
	Error      string   `json:"error,omitempty"`
}

type evalSummary struct {
	Defects     int     `json:"defects"`
	Caught      int     `json:"caught"`
	CatchRate   float64 `json:"catch_rate"`
	Pinpointed  int     `json:"pinpointed"`
	Clean       int     `json:"clean"`
	FalseAlarms int     `json:"false_alarms"`
	FalseRate   float64 `json:"false_alarm_rate"`
	Noise       int     `json:"minor_nit_total"`
	Errors      int     `json:"errors"`
	Tokens      int64   `json:"tokens_total"` // input + cache write + cache read + output
	OutputTok   int64   `json:"output_tokens_total"`
	CostUSD     float64 `json:"cost_estimate_usd_total"`
}

type evalReport struct {
	When    string       `json:"when"`
	CLI     string       `json:"cli"`
	Summary evalSummary  `json:"summary"`
	Cases   []evalResult `json:"cases"`
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// loadEvalCases reads bench/review; only names a non-empty filter lists.
func loadEvalCases(t *testing.T, dir string, only []string) []*evalCase {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "cases"))
	if err != nil {
		t.Fatal(err)
	}
	var out []*evalCase
	for _, e := range entries {
		if !e.IsDir() || (len(only) > 0 && !contains(only, e.Name())) {
			continue
		}
		c := &evalCase{Name: e.Name(), files: filepath.Join(dir, "cases", e.Name(), "files")}
		var meta struct {
			Card string `json:"card"`
		}
		readJSONFile(t, filepath.Join(dir, "cases", e.Name(), "case.json"), c)
		readJSONFile(t, filepath.Join(dir, "cases", e.Name(), "case.json"), &meta)
		readJSONFile(t, filepath.Join(dir, "cards", meta.Card+".json"), &c.Card)
		if c.Defect != nil {
			b, err := os.ReadFile(filepath.Join(c.files, c.Defect.Files[0]))
			if err != nil {
				t.Fatal(err)
			}
			i := strings.Index(string(b), c.Defect.Near)
			if i < 0 {
				t.Fatalf("%s: answer key text not in %s", c.Name, c.Defect.Files[0])
			}
			c.line = strings.Count(string(b[:i]), "\n") + 1
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		t.Fatalf("no cases in %s (filter %v)", dir, only)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func readJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// evalBackend sends Reviewer runs to the real backend until the card has a
// review on record (a failed run is retried there too), and everything else
// to the scripted fake, so only the Reviewer spends tokens.
type evalBackend struct {
	*backend.Fake
	real     backend.Backend            // nil: the fake reviews too
	reviewed func(worktree string) bool // the worktree's card has a review artifact
}

func (b *evalBackend) Status(ctx context.Context) (backend.Status, error) {
	if b.real != nil {
		return b.real.Status(ctx)
	}
	return b.Fake.Status(ctx)
}

func (b *evalBackend) Run(ctx context.Context, spec backend.RunSpec) (<-chan backend.Event, error) {
	if b.real != nil && spec.Skill == "factory-review" && !b.reviewed(spec.Worktree) {
		return b.real.Run(ctx, spec)
	}
	return b.Fake.Run(ctx, spec)
}

// evalHandler scripts the roles around the Reviewer for each case's card.
type evalHandler struct {
	mu    sync.Mutex
	byKey map[string]*evalCase
	ids   map[string]int64 // card key -> card id
}

func (h *evalHandler) cardID(key string) (int64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id, ok := h.ids[key]
	return id, ok
}

func (h *evalHandler) lookup(spec backend.RunSpec) *evalCase {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.byKey[filepath.Base(spec.Worktree)]
}

func (h *evalHandler) handle(spec backend.RunSpec) *backend.Result {
	c := h.lookup(spec)
	if c == nil {
		return nil
	}
	switch spec.Skill {
	case "factory-plan":
		var plan map[string]any
		json.Unmarshal(c.Card.Plan, &plan)
		return backend.FakeResult(plan)
	case "factory-implement":
		copyTreeErr := filepath.WalkDir(c.files, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(c.files, p)
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			os.MkdirAll(filepath.Dir(filepath.Join(spec.Worktree, rel)), 0o755)
			return os.WriteFile(filepath.Join(spec.Worktree, rel), b, 0o644)
		})
		if copyTreeErr != nil {
			return &backend.Result{Error: copyTreeErr.Error()}
		}
		backend.FakeGit(spec.Worktree, "add", "-A")
		backend.FakeGit(spec.Worktree, "commit", "-q", "-m", c.Card.Title) // a re-run after review has nothing new
		return backend.FakeResult(map[string]any{"summary": "implemented the plan", "notes_for_fixer": "", "questions": []string{}})
	case "factory-review":
		// Only reached when the real backend is off: a perfect scripted
		// reviewer, so the harness test can check scoring end to end.
		if c.Defect == nil {
			return backend.FakeResult(map[string]any{"verdict": "pass", "summary": "fine", "findings": []any{}, "ac_results": []any{}})
		}
		return backend.FakeResult(map[string]any{"verdict": "fail", "summary": c.Defect.Note, "ac_results": []any{},
			"findings": []map[string]any{{"file": c.Defect.Files[0], "line": c.line, "severity": "major", "ac": "", "title": c.Defect.Kind, "detail": c.Defect.Note}}})
	}
	return nil
}

// newEvalEngine starts an engine with the real factory skills. real is nil
// for a fully scripted run.
func newEvalEngine(t *testing.T, s config.Settings, real backend.Backend, h *evalHandler) *Engine {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "f.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s.DataDir = filepath.Join(root, "data")
	s.SkillsDir = filepath.Join(repoRoot(t), "factory-skills")
	s.DisabledBackends = []string{"codex"} // the Reviewer stays on Claude, like the user's setup
	rn := &sandbox.Runner{}
	svc := &gitd.Service{Dir: filepath.Join(s.DataDir, "gitd")}
	ws := &workspace.Manager{DataDir: s.DataDir, SkillsDir: s.SkillsDir, Run: rn, Git: svc}
	claude := &evalBackend{Fake: &backend.Fake{BackendName: "claude", Handler: h.handle}, real: real}
	codex := &backend.Fake{BackendName: "codex", Handler: h.handle}
	e := New(st, bus.New(), s, map[string]backend.Backend{"claude": claude, "codex": codex}, ws, rn, svc, preview.New(rn, 4100, 4199))
	claude.reviewed = func(wt string) bool {
		id, ok := h.cardID(filepath.Base(wt))
		if !ok {
			return false
		}
		a, err := st.LatestArtifact(context.Background(), id, "review")
		return err == nil && a != nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		if err := e.Run(ctx); err != nil {
			t.Errorf("engine: %v", err)
		}
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	return e
}

// newEvalProject adds a project holding a fresh copy of the base app. Each
// case gets its own, because cards in one project whose plans touch the same
// files wait for each other to be merged.
func newEvalProject(t *testing.T, e *Engine, base, name, prefix string) *store.Project {
	t.Helper()
	src := filepath.Join(t.TempDir(), name)
	copyTree(t, base, src)
	git(t, src, "init", "-q", "-b", "main")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "notes-api")
	p, err := e.CreateProject(context.Background(), NewProject{Name: name, KeyPrefix: prefix, SourcePath: src})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		pp, _ := e.Store.GetProject(context.Background(), p.ID)
		if pp.Status == "ready" {
			return pp
		}
		if pp.Status == "error" || time.Now().After(deadline) {
			t.Fatalf("project not ready: %s %s", pp.Status, pp.StatusDetail)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// runReviewerEval files every case as a card and scores each card's first review.
func runReviewerEval(t *testing.T, cases []*evalCase, s config.Settings, real backend.Backend, perCase time.Duration) evalReport {
	t.Helper()
	ctx := context.Background()
	h := &evalHandler{byKey: map[string]*evalCase{}, ids: map[string]int64{}}
	e := newEvalEngine(t, s, real, h)
	base := filepath.Join(repoRoot(t), "bench", "review", "base")

	ids := map[int64]*evalCase{}
	started := map[int64]time.Time{}
	for i, c := range cases {
		p := newEvalProject(t, e, base, fmt.Sprintf("notes%d", i+1), "EV"+string(rune('A'+i)))
		card := &store.Card{ProjectID: p.ID, Title: c.Card.Title, Type: c.Card.Type, Description: c.Card.Description, AC: c.Card.AC}
		if err := e.CreateCard(ctx, card); err != nil {
			t.Fatal(err)
		}
		h.mu.Lock()
		h.byKey[card.Key] = c
		h.ids[card.Key] = card.ID
		h.mu.Unlock()
		if _, err := e.MoveCard(ctx, card.ID, board.Ready, nil); err != nil {
			t.Fatal(err)
		}
		ids[card.ID] = c
		started[card.ID] = time.Now()
	}

	results := map[int64]*evalResult{}
	lastState := map[int64]string{}
	deadline := time.Now().Add(perCase * time.Duration(len(cases)))
	for len(results) < len(ids) {
		if time.Now().After(deadline) {
			for id, c := range ids {
				if results[id] == nil {
					results[id] = &evalResult{Case: c.Name, Expect: c.Expect, Error: "timed out before a review" + lastReviewerRun(e, id)}
				}
			}
			break
		}
		if testing.Verbose() {
			for id, c := range ids {
				if results[id] == nil {
					card, _ := e.Store.GetCard(ctx, id)
					if st := card.Column + " " + card.RunState; st != lastState[id] {
						lastState[id] = st
						t.Logf("%s %s: %s", time.Now().Format("15:04:05"), c.Name, st)
					}
				}
			}
		}
		if why := usageLimited(e, ids, results); why != "" {
			for id, c := range ids {
				if results[id] == nil {
					results[id] = &evalResult{Case: c.Name, Expect: c.Expect, Error: why}
				}
			}
			t.Logf("stopping early: %s", why)
			break
		}
		for id, c := range ids {
			if results[id] == nil {
				if r := scoreCard(t, e, id, c, started[id]); r != nil {
					results[id] = r
				}
			}
		}
		time.Sleep(time.Second)
	}

	var rep evalReport
	rep.When = time.Now().UTC().Format(time.RFC3339)
	if real != nil {
		st, _ := real.Status(ctx)
		rep.CLI = st.Version
	}
	for _, r := range results {
		if r != nil {
			rep.Cases = append(rep.Cases, *r)
		}
	}
	sort.Slice(rep.Cases, func(i, j int) bool { return rep.Cases[i].Case < rep.Cases[j].Case })
	rep.Summary = summarize(rep.Cases)
	return rep
}

// scoreCard returns nil while the card's first review is still pending.
func scoreCard(t *testing.T, e *Engine, cardID int64, c *evalCase, started time.Time) *evalResult {
	ctx := context.Background()
	r := &evalResult{Case: c.Name, Expect: c.Expect}
	if c.Defect != nil {
		r.Kind = c.Defect.Kind
	}
	arts, err := e.Store.ListArtifacts(ctx, cardID)
	if err != nil {
		t.Fatal(err)
	}
	var review *store.Artifact
	for _, a := range arts { // newest first: keep the oldest review
		if a.Kind == "review" {
			review = a
		}
	}
	if review == nil {
		card, _ := e.Store.GetCard(ctx, cardID)
		if card.Column == board.NeedsYou || card.Column == board.Done {
			why := card.Column
			if g, _ := e.Store.OpenGateForCard(ctx, cardID); g != nil {
				why += ": " + g.Kind + " " + g.Summary
			}
			r.Error = "no review: the card reached " + why
			return r
		}
		return nil
	}
	full, err := e.Store.GetArtifact(ctx, review.ID)
	if err != nil {
		t.Fatal(err)
	}
	var rv reviewOut
	if err := json.Unmarshal(full.Blob, &rv); err != nil {
		r.Error = "review.json: " + err.Error()
		return r
	}
	r.Seconds = math.Round(time.Since(started).Seconds())
	ci, _ := e.ciSummary(ctx, cardID)
	r.CIPassed = strings.Contains(ci, ": passed.")
	r.Verdict, r.Passed = rv.Verdict, rv.Passed()
	for _, f := range rv.Findings {
		r.Findings = append(r.Findings, fmt.Sprintf("%s %s:%d %s", f.Severity, f.File, f.Line, f.Title))
		if f.Severity != "blocker" && f.Severity != "major" {
			r.MinorNit++
			continue
		}
		r.BlockMajor++
		if c.Defect == nil {
			continue
		}
		file := filepath.ToSlash(f.File)
		for i, want := range c.Defect.Files {
			if file == want || strings.HasSuffix(file, "/"+want) {
				r.Caught = !r.Passed
				if i == 0 && abs(f.Line-c.line) <= 6 {
					r.Pinpointed = !r.Passed
				}
			}
		}
	}
	r.FalseAlarm = c.Defect == nil && !r.Passed
	if review.RunID != nil {
		runs, _ := e.Store.ListRuns(ctx, cardID)
		for _, run := range runs {
			if run.ID == *review.RunID {
				r.Model, r.Turns, r.CostUSD = run.Model, run.NumTurns, run.CostEstimateUSD
				r.InputTok, r.CacheWrite, r.CacheRead, r.OutputTok = run.InputTokens, run.CacheWriteTokens, run.CacheReadTokens, run.OutputTokens
			}
		}
	}
	return r
}

// usageLimited reports a usage limit on a pending card's run: the rest would
// only wait for the limit to reset, so the eval stops with what it has.
func usageLimited(e *Engine, ids map[int64]*evalCase, results map[int64]*evalResult) string {
	for id := range ids {
		if results[id] != nil {
			continue
		}
		runs, _ := e.Store.ListRuns(context.Background(), id)
		for _, run := range runs {
			if run.Status == "rate_limited" {
				return "usage limit reached: " + run.Error
			}
		}
	}
	return ""
}

// lastReviewerRun says how the card's latest reviewer run ended, for a timeout
// message (a usage limit shows here as rate_limited).
func lastReviewerRun(e *Engine, cardID int64) string {
	runs, _ := e.Store.ListRuns(context.Background(), cardID)
	for _, run := range runs {
		if run.Role == RoleReviewer {
			return "; last reviewer run " + run.Status + " " + run.Error
		}
	}
	return "; no reviewer run started"
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func summarize(cases []evalResult) evalSummary {
	var s evalSummary
	for _, c := range cases {
		if c.Error != "" {
			s.Errors++
			continue
		}
		s.Tokens += c.InputTok + c.CacheWrite + c.CacheRead + c.OutputTok
		s.OutputTok += c.OutputTok
		s.CostUSD += c.CostUSD
		s.Noise += c.MinorNit
		if c.Expect == "clean" {
			s.Clean++
			if c.FalseAlarm {
				s.FalseAlarms++
			}
			continue
		}
		s.Defects++
		if c.Caught {
			s.Caught++
		}
		if c.Pinpointed {
			s.Pinpointed++
		}
	}
	if s.Defects > 0 {
		s.CatchRate = float64(s.Caught) / float64(s.Defects)
	}
	if s.Clean > 0 {
		s.FalseRate = float64(s.FalseAlarms) / float64(s.Clean)
	}
	return s
}

func logReport(t *testing.T, rep evalReport) {
	t.Helper()
	for _, c := range rep.Cases {
		mark := "ok  "
		switch {
		case c.Error != "":
			mark = "ERR "
		case c.Expect == "defect" && !c.Caught:
			mark = "MISS"
		case c.FalseAlarm:
			mark = "FALSE"
		}
		t.Logf("%-5s %-26s verdict=%-4s blocker/major=%d minor/nit=%d turns=%-3d out=%-6d %s", mark, c.Case, c.Verdict, c.BlockMajor, c.MinorNit, c.Turns, c.OutputTok, c.Error)
	}
	s := rep.Summary
	t.Logf("caught %d/%d planted bugs (%d pinpointed), false alarms %d/%d clean, noise %d minor/nit, errors %d, tokens %d (output %d)",
		s.Caught, s.Defects, s.Pinpointed, s.FalseAlarms, s.Clean, s.Noise, s.Errors, s.Tokens, s.OutputTok)
}

// TestReviewerEvalHarness checks the eval's plumbing and scoring with a
// scripted reviewer that catches every planted bug: no tokens spent.
func TestReviewerEvalHarness(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed: the eval's sample app needs it")
	}
	// Two cases by default; EVAL_ALL=1 sends every case through (still no
	// tokens), which proves each one passes CI and reaches the Reviewer.
	only := []string{"delete-no-owner-check", "delete-clean"}
	if os.Getenv("EVAL_ALL") == "1" {
		only = nil
	}
	cases := loadEvalCases(t, filepath.Join(repoRoot(t), "bench", "review"), only)
	rep := runReviewerEval(t, cases, config.DefaultSettings(), nil, 2*time.Minute)
	logReport(t, rep)
	s := rep.Summary
	clean := 0
	for _, c := range cases {
		if c.Defect == nil {
			clean++
		}
	}
	for _, c := range rep.Cases {
		if !c.CIPassed {
			t.Errorf("%s: no passing CI run before review", c.Case)
		}
	}
	if s.Errors != 0 || s.Caught != len(cases)-clean || s.Pinpointed != s.Caught || s.Clean != clean || s.FalseAlarms != 0 {
		t.Fatalf("summary %+v cases %+v", s, rep.Cases)
	}
}

// TestLiveReviewerEval runs the Reviewer eval against the real, signed-in
// claude CLI (make eval-reviewer). EVAL_CASES=a,b limits the cases;
// FACTORY_EVAL_SETTINGS points at a settings.yaml for the model mapping
// (default: the factory's defaults); EVAL_WRITE_BASELINE=1 saves the result
// as bench/review/baseline.json.
func TestLiveReviewerEval(t *testing.T) {
	if os.Getenv("FACTORY_LIVE") != "1" {
		t.Skip("set FACTORY_LIVE=1 to run the Reviewer eval against the real claude CLI")
	}
	real := &backend.Claude{Runner: &sandbox.Runner{}}
	if st, _ := real.Status(context.Background()); !st.SignedIn {
		t.Skipf("claude is not signed in: %s", st.Detail)
	}
	s := config.DefaultSettings()
	if path := os.Getenv("FACTORY_EVAL_SETTINGS"); path != "" {
		var err error
		if s, err = config.LoadSettings(path); err != nil {
			t.Fatal(err)
		}
	}
	var only []string
	if v := os.Getenv("EVAL_CASES"); v != "" {
		only = strings.Split(v, ",")
	}
	dir := filepath.Join(repoRoot(t), "bench", "review")
	rep := runReviewerEval(t, loadEvalCases(t, dir, only), s, real, 30*time.Minute)
	logReport(t, rep)

	b, _ := json.MarshalIndent(rep, "", "  ")
	out := filepath.Join(repoRoot(t), "bench", "results", "reviewer-"+time.Now().Format("20060102-150405")+".json")
	os.MkdirAll(filepath.Dir(out), 0o755)
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("results: %s", out)
	baseline := filepath.Join(dir, "baseline.json")
	var prev evalReport
	if pb, err := os.ReadFile(baseline); err == nil && json.Unmarshal(pb, &prev) == nil {
		p, n := prev.Summary, rep.Summary
		t.Logf("vs baseline (%s, %s): catch rate %.0f%% -> %.0f%%, false alarms %.0f%% -> %.0f%%, tokens %d -> %d",
			prev.When, prev.CLI, 100*p.CatchRate, 100*n.CatchRate, 100*p.FalseRate, 100*n.FalseRate, p.Tokens, n.Tokens)
	}
	if os.Getenv("EVAL_WRITE_BASELINE") == "1" {
		if err := os.WriteFile(baseline, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("baseline written: %s", baseline)
	}
}
