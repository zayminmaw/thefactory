package backend

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"thefactory/internal/sandbox"
)

// fakeBin writes a script that replays a fixture as the CLI's stdout.
func fakeBin(t *testing.T, fixture string, extra string) string {
	t.Helper()
	abs, _ := filepath.Abs(filepath.Join("testdata", fixture))
	p := filepath.Join(t.TempDir(), "cli")
	os.WriteFile(p, []byte("#!/bin/sh\ncat "+abs+"\n"+extra), 0o755)
	return p
}

func collect(t *testing.T, ch <-chan Event) ([]Event, *Result) {
	t.Helper()
	var evs []Event
	var res *Result
	timeout := time.After(20 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return evs, res
			}
			evs = append(evs, ev)
			if ev.Kind == EvResult {
				res = ev.Result
			}
		case <-timeout:
			t.Fatal("timeout")
		}
	}
}

func TestClaudeReplay(t *testing.T) {
	c := &Claude{Bin: fakeBin(t, "claude-stream.jsonl", ""), Runner: &sandbox.Runner{}}
	ch, err := c.Run(context.Background(), RunSpec{Worktree: t.TempDir(), Tools: ToolsReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	evs, res := collect(t, ch)
	var got struct{ Words int }
	if res != nil {
		json.Unmarshal(res.Structured, &got)
	}
	if res == nil || !res.OK || got.Words != 1 || res.CostUSD <= 0 || res.SessionID == "" {
		t.Fatalf("result %+v", res)
	}
	if evs[0].Kind != EvInit || !slices.Contains(evs[0].Skills, "factory-implement") {
		t.Fatalf("init %+v", evs[0])
	}
	var tools []string
	for _, e := range evs {
		if e.Kind == EvTool {
			tools = append(tools, e.Tool)
		}
	}
	if !slices.Equal(tools, []string{"Read", "StructuredOutput"}) {
		t.Fatalf("tools %v", tools)
	}
}

func TestClaudeTurnLimit(t *testing.T) {
	c := &Claude{Bin: fakeBin(t, "claude-stream.jsonl", "sleep 30\n"), Runner: &sandbox.Runner{}}
	old := Grace
	Grace = 200 * time.Millisecond
	defer func() { Grace = old }()
	ch, _ := c.Run(context.Background(), RunSpec{Worktree: t.TempDir(), MaxTurns: 1})
	_, res := collect(t, ch)
	if res == nil || res.OK || !res.TurnLimit {
		t.Fatalf("want turn limit, got %+v", res)
	}
}

func TestClaudeCancel(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cli")
	os.WriteFile(p, []byte("#!/bin/sh\necho '{\"type\":\"system\",\"subtype\":\"init\"}'\nsleep 30\n"), 0o755)
	c := &Claude{Bin: p, Runner: &sandbox.Runner{}}
	old := Grace
	Grace = 200 * time.Millisecond
	defer func() { Grace = old }()
	ctx, cancel := context.WithCancel(context.Background())
	ch, _ := c.Run(ctx, RunSpec{Worktree: t.TempDir()})
	<-ch // init
	cancel()
	_, res := collect(t, ch)
	if res == nil || !res.Cancelled {
		t.Fatalf("want cancelled, got %+v", res)
	}
}

func TestClaudeRateLimitEvents(t *testing.T) {
	p := &claudeParser{msgIDs: map[string]bool{}}
	evs := p.Parse([]byte(`{"type":"system","subtype":"api_retry","attempt":2,"error":"rate_limit"}`))
	if len(evs) != 1 || evs[0].Kind != EvRateLimit {
		t.Fatalf("%+v", evs)
	}
	evs = p.Parse([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":123}}`))
	if len(evs) != 1 || evs[0].Kind != EvRateLimit || evs[0].ResetAt != 123 {
		t.Fatalf("%+v", evs)
	}
	if evs := p.Parse([]byte(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed"}}`)); len(evs) != 0 {
		t.Fatalf("allowed should be quiet: %+v", evs)
	}
}

func TestClaudeArgs(t *testing.T) {
	c := &Claude{}
	a := strings.Join(c.Args(RunSpec{Skill: "factory-review", Prompt: "go", Model: "opus", Effort: "high", Tools: ToolsReadOnly, BashAllow: []string{"pnpm test"}, OutputSchema: json.RawMessage(`{}`)}), " ")
	for _, want := range []string{"-p /factory-review go", "--permission-prompts none", "--permission-mode dontAsk", "Bash(pnpm test:*)", "--json-schema {}", "--model opus", "--effort high", "--disallowedTools AskUserQuestion"} {
		if !strings.Contains(a, want) {
			t.Errorf("missing %q in %s", want, a)
		}
	}
	if strings.Contains(a, "--bare") || strings.Contains(a, "--max-budget-usd") {
		t.Errorf("subscription runs must not use --bare or budgets: %s", a)
	}
	b := strings.Join((&Claude{Bypass: true, APIKey: true}).Args(RunSpec{Tools: ToolsEditBash, BudgetUSD: 2}), " ")
	if !strings.Contains(b, "--permission-mode bypassPermissions") || !strings.Contains(b, "--max-budget-usd 2.00") {
		t.Errorf("bypass args: %s", b)
	}
}

func TestCodexReplay(t *testing.T) {
	c := &Codex{Bin: fakeBin(t, "codex-stream.jsonl", ""), Runner: &sandbox.Runner{}}
	wt := t.TempDir()
	ch, err := c.Run(context.Background(), RunSpec{RunID: 5, Worktree: wt, OutputSchema: json.RawMessage(`{"type":"object","properties":{"words":{"type":"integer"}}}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, res := collect(t, ch)
	if res == nil || !res.OK || string(res.Structured) != `{"words":1}` || res.SessionID == "" {
		t.Fatalf("result %+v", res)
	}
	b, err := os.ReadFile(filepath.Join(wt, ".factory/run/5/output-schema.json"))
	if err != nil || !strings.Contains(string(b), `"additionalProperties":false`) {
		t.Fatalf("schema file %s %v", b, err)
	}
}

func TestCodexArgsAndFailures(t *testing.T) {
	a := strings.Join((&Codex{}).Args(RunSpec{Skill: "factory-review", Prompt: "go", Worktree: "/w", Tools: ToolsReadOnly, Effort: "xhigh"}, "/s.json", ""), " ")
	for _, want := range []string{"exec --json", "-C /w", "-s read-only", "--output-schema /s.json", "$factory-review", `approval_policy="never"`, `-c model_reasoning_effort="xhigh"`} {
		if !strings.Contains(a, want) {
			t.Errorf("missing %q in %s", want, a)
		}
	}
	// exec resume rejects --color, -C and -s; the session id and prompt come last.
	r := (&Codex{}).Args(RunSpec{Skill: "factory-implement", Prompt: "go", Worktree: "/w", Tools: ToolsEditBash, ResumeSession: "th-1"}, "", "")
	a = strings.Join(r, " ")
	for _, bad := range []string{"--color", "-C ", "-s "} {
		if strings.Contains(a, bad) {
			t.Errorf("resume args carry %q: %s", bad, a)
		}
	}
	if !strings.HasPrefix(a, "exec resume --json") || !strings.Contains(a, `sandbox_mode="workspace-write"`) || r[len(r)-2] != "th-1" || !strings.HasSuffix(r[len(r)-1], "go") {
		t.Errorf("resume args %s", a)
	}
	p := &codexParser{}
	evs := p.Parse([]byte(`{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}`))
	if len(evs) != 1 || evs[0].Kind != EvRateLimit {
		t.Fatalf("%+v", evs)
	}
	if r := p.Finish(1, ""); r.OK || !r.RateLimited {
		t.Fatalf("%+v", r)
	}
}

func TestClaudeErrorDropsSuccessSubtype(t *testing.T) {
	p := &claudeParser{msgIDs: map[string]bool{}}
	p.Parse([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"Not logged in · Please run /login"}`))
	if r := p.Finish(1, ""); r.OK || r.Error != "Not logged in · Please run /login" {
		t.Fatalf("%+v", r)
	}
	p = &claudeParser{msgIDs: map[string]bool{}}
	p.Parse([]byte(`{"type":"result","subtype":"error_max_turns","is_error":true}`))
	if r := p.Finish(1, ""); r.Error != "error_max_turns" {
		t.Fatalf("%+v", r)
	}
}

// A usage limit that arrives only as result text still counts as a rate
// limit, and a run that ends without a result keeps the session id from
// init so the engine can resume it.
func TestClaudeLimitTextAndInitSession(t *testing.T) {
	p := &claudeParser{msgIDs: map[string]bool{}}
	p.Parse([]byte(`{"type":"system","subtype":"init","session_id":"s-1","model":"m"}`))
	evs := p.Parse([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1765000000"}`))
	if len(evs) != 1 || evs[0].Kind != EvRateLimit || evs[0].ResetAt != 1765000000 {
		t.Fatalf("%+v", evs)
	}
	if r := p.Finish(1, ""); !r.RateLimited || r.SessionID != "s-1" {
		t.Fatalf("%+v", r)
	}
	p = &claudeParser{msgIDs: map[string]bool{}}
	p.Parse([]byte(`{"type":"system","subtype":"init","session_id":"s-2"}`))
	if r := p.Finish(1, "killed"); r.SessionID != "s-2" || r.RateLimited {
		t.Fatalf("%+v", r)
	}
	p = &claudeParser{msgIDs: map[string]bool{}}
	p.Parse([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"Not logged in"}`))
	if r := p.Finish(1, ""); r.RateLimited {
		t.Fatalf("not a limit: %+v", r)
	}
}
