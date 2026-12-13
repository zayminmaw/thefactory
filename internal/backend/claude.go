package backend

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"thefactory/internal/sandbox"
)

// Claude runs the `claude` CLI headless (claude -p ... --output-format
// stream-json). Flags were checked against Claude Code 2.1.346.
type Claude struct {
	Bin    string // default "claude"
	Runner *sandbox.Runner
	// Bypass uses --permission-mode bypassPermissions for edit roles. Only
	// set it inside the container (non-root, sandboxed user).
	Bypass bool
	// APIKey reports that ANTHROPIC_API_KEY is configured; only then may
	// --bare and --max-budget-usd be used.
	APIKey bool
	accountHolder
}

func (c *Claude) Name() string { return "claude" }

func (c *Claude) bin() string { return cmp.Or(c.Bin, "claude") }

func (c *Claude) accountEnv() []string { return AccountEnv("claude", c.account(), c.Runner.Home()) }

func (c *Claude) SignIn() (SignIn, bool) {
	return SignIn{Key: "claude-login", Argv: []string{c.bin(), "auth", "login"}, Env: c.accountEnv()}, true
}

// Read-only tools (no writes, no shell).
var claudeReadTools = []string{"Read", "Glob", "Grep"}

// Args builds the command line. Exported for adapter tests.
func (c *Claude) Args(spec RunSpec) []string {
	prompt := spec.Prompt
	if spec.Skill != "" {
		prompt = "/" + spec.Skill + " " + prompt
	}
	args := []string{"-p", prompt, "--output-format", "stream-json", "--verbose",
		"--permission-prompts", "none", "--disallowedTools", "AskUserQuestion"}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "--effort", spec.Effort)
	}
	switch spec.Tools {
	case ToolsEdit, ToolsEditBash:
		if c.Bypass && spec.Tools == ToolsEditBash {
			args = append(args, "--permission-mode", "bypassPermissions")
		} else {
			allow := append([]string{}, claudeReadTools...)
			allow = append(allow, "Edit", "Write", "MultiEdit", "NotebookEdit", "TodoWrite")
			if spec.Tools == ToolsEditBash {
				allow = append(allow, "Bash(git status:*)", "Bash(git diff:*)", "Bash(git log:*)", "Bash(git add:*)", "Bash(git commit:*)", "Bash(git show:*)", "Bash(git rebase:*)", "Bash(git checkout:*)", "Bash(ls:*)", "Bash(cat:*)", "Bash(mkdir:*)")
			}
			for _, b := range spec.BashAllow {
				allow = append(allow, "Bash("+b+":*)")
			}
			args = append(args, "--permission-mode", "acceptEdits", "--allowedTools", strings.Join(allow, ","))
		}
	default:
		allow := append([]string{}, claudeReadTools...)
		for _, b := range spec.BashAllow {
			allow = append(allow, "Bash("+b+":*)")
		}
		args = append(args, "--permission-mode", "dontAsk", "--allowedTools", strings.Join(allow, ","))
	}
	if len(spec.OutputSchema) > 0 {
		args = append(args, "--json-schema", string(spec.OutputSchema))
	}
	if c.APIKey && spec.BudgetUSD > 0 {
		args = append(args, "--max-budget-usd", fmt.Sprintf("%.2f", spec.BudgetUSD))
	}
	if spec.ResumeSession != "" {
		args = append(args, "--resume", spec.ResumeSession)
	}
	return args
}

func (c *Claude) Run(ctx context.Context, spec RunSpec) (<-chan Event, error) {
	env := append(append([]string{"DISABLE_AUTOUPDATER=1"}, c.accountEnv()...), spec.Env...)
	return runProcess(ctx, c.Runner, spec.Worktree, env, nil, spec.MaxTurns, &claudeParser{msgIDs: map[string]bool{}}, c.bin(), c.Args(spec)...)
}

// claudeParser reads stream-json lines: system/init, system/api_retry,
// rate_limit_event, assistant, user, result.
type claudeParser struct {
	msgIDs    map[string]bool
	result    *Result
	sessionID string // from system/init, kept for a run that ends without a result
}

type claudeLine struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	Model     string          `json:"model"`
	Skills    []string        `json:"skills"`
	Error     json.RawMessage `json:"error"`
	Attempt   int             `json:"attempt"`
	SessionID string          `json:"session_id"`
	Message   struct {
		ID      string `json:"id"`
		Content []struct {
			Type    string          `json:"type"`
			Text    string          `json:"text"`
			Name    string          `json:"name"`
			Input   json.RawMessage `json:"input"`
			Content json.RawMessage `json:"content"`
		} `json:"content"`
	} `json:"message"`
	RateLimitInfo struct {
		Status   string `json:"status"`
		ResetsAt int64  `json:"resetsAt"`
	} `json:"rate_limit_info"`
	// result fields
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	NumTurns         int             `json:"num_turns"`
	Errors           []string        `json:"errors"`
}

func (p *claudeParser) turns() int { return len(p.msgIDs) }

func (p *claudeParser) Parse(line []byte) []Event {
	var l claudeLine
	if err := json.Unmarshal(line, &l); err != nil {
		return []Event{{Kind: EvOther, Text: truncate(string(line), 500)}}
	}
	raw := json.RawMessage(line)
	switch l.Type {
	case "system":
		switch l.Subtype {
		case "init":
			p.sessionID = l.SessionID
			return []Event{{Kind: EvInit, Model: l.Model, Skills: l.Skills, Raw: raw}}
		case "api_retry":
			ev := Event{Kind: EvRetry, Text: fmt.Sprintf("API retry %d: %s", l.Attempt, strings.Trim(string(l.Error), `"`)), Raw: raw}
			if strings.Contains(string(l.Error), "rate_limit") {
				ev.Kind = EvRateLimit
			}
			return []Event{ev}
		}
		return []Event{{Kind: EvOther, Text: "system/" + l.Subtype, Raw: raw}}
	case "rate_limit_event":
		if l.RateLimitInfo.Status == "rejected" {
			return []Event{{Kind: EvRateLimit, ResetAt: l.RateLimitInfo.ResetsAt, Text: "rate limited", Raw: raw}}
		}
		return nil
	case "assistant":
		if l.Message.ID != "" {
			p.msgIDs[l.Message.ID] = true
		}
		var evs []Event
		for _, b := range l.Message.Content {
			switch b.Type {
			case "text":
				if strings.TrimSpace(b.Text) != "" {
					evs = append(evs, Event{Kind: EvText, Text: b.Text, TurnCount: p.turns()})
				}
			case "tool_use":
				evs = append(evs, Event{Kind: EvTool, Tool: b.Name, Text: summarizeInput(b.Input), TurnCount: p.turns()})
			}
		}
		return evs
	case "user":
		var evs []Event
		for _, b := range l.Message.Content {
			if b.Type == "tool_result" {
				evs = append(evs, Event{Kind: EvToolOut, Text: truncate(contentText(b.Content), 2000)})
			}
		}
		return evs
	case "result":
		r := Result{
			OK:         l.Subtype == "success" && !l.IsError,
			Text:       l.Result,
			Structured: l.StructuredOutput,
			CostUSD:    l.TotalCostUSD,
			SessionID:  l.SessionID,
			NumTurns:   l.NumTurns,
		}
		if !r.OK {
			// The subtype says why the run ended (error_max_turns, ...). Claude reports some
			// failures, such as "Not logged in", as subtype "success" with is_error set; that
			// subtype explains nothing, so only the message is kept.
			var parts []string
			if l.Subtype != "" && l.Subtype != "success" {
				parts = append(parts, l.Subtype)
			}
			if len(l.Errors) > 0 {
				parts = append(parts, strings.Join(l.Errors, "; "))
			} else if l.Result != "" {
				parts = append(parts, truncate(l.Result, 500))
			}
			r.Error = cmp.Or(strings.Join(parts, ": "), "failed")
		}
		p.result = &r
		// A plan's usage limit can arrive only as the result text, sometimes
		// with its reset time: "Claude AI usage limit reached|1765000000".
		if !r.OK && isRateLimit(l.Result) {
			r.RateLimited = true
			ev := Event{Kind: EvRateLimit, Text: truncate(l.Result, 300), Raw: raw}
			if _, at, ok := strings.Cut(l.Result, "|"); ok {
				ev.ResetAt, _ = strconv.ParseInt(strings.TrimSpace(at), 10, 64)
			}
			return []Event{ev}
		}
		return nil
	}
	return nil
}

func (p *claudeParser) Finish(exitCode int, stderr string) Result {
	if p.result == nil {
		msg := "no result event"
		if stderr != "" {
			msg += ": " + truncate(stderr, 1000)
		}
		return Result{Error: msg, NumTurns: p.turns(), SessionID: p.sessionID}
	}
	r := *p.result
	r.SessionID = cmp.Or(r.SessionID, p.sessionID)
	if exitCode != 0 && r.OK {
		r.OK = false
		r.Error = fmt.Sprintf("exit code %d", exitCode)
	}
	return r
}

func summarizeInput(in json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(in, &m) != nil {
		return truncate(string(in), 300)
	}
	for _, k := range []string{"command", "file_path", "pattern", "path", "description", "url", "query"} {
		if v, ok := m[k].(string); ok {
			return truncate(v, 300)
		}
	}
	return truncate(string(in), 300)
}

func contentText(c json.RawMessage) string {
	var s string
	if json.Unmarshal(c, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(c, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return string(c)
}

// Status runs `claude --version` and `claude auth status`. Only the
// loggedIn and authMethod fields are read; nothing else is kept.
func (c *Claude) Status(ctx context.Context) (Status, error) {
	st := Status{Name: "claude", Account: c.account()}
	env := AccountEnv("claude", st.Account, c.Runner.Home())
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, code, err := c.Runner.Run(ctx, "/", nil, 30*time.Second, nil, c.bin(), "--version")
	if err != nil || code != 0 {
		if errors.Is(err, exec.ErrNotFound) || strings.Contains(out, "not found") {
			st.Detail = "claude CLI not installed"
			return st, nil
		}
		st.Detail = strings.TrimSpace(out)
		return st, nil
	}
	st.Installed = true
	st.Version = strings.TrimSpace(strings.Split(out, "(")[0])
	out, _, serr := c.Runner.Run(ctx, "/", env, 30*time.Second, nil, c.bin(), "auth", "status")
	if serr != nil {
		st.Detail = "could not check sign-in: " + serr.Error()
		return st, nil
	}
	var a struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if i := strings.Index(out, "{"); i >= 0 && json.Unmarshal([]byte(out[i:]), &a) == nil {
		st.SignedIn = a.LoggedIn
		if a.LoggedIn {
			st.Detail = "signed in (" + a.AuthMethod + ")"
		} else {
			st.Detail = "signed out"
		}
	} else {
		st.Detail = "could not read auth status"
	}
	return st, nil
}

// Check runs a tiny prompt with no tools.
func (c *Claude) Check(ctx context.Context, model string) error {
	return checkRun(ctx, c, c.Runner, model)
}

func checkRun(ctx context.Context, b Backend, rn *sandbox.Runner, model string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)
	// An empty working dir the agent user owns (0700): the CLI runs as that
	// user, and nothing else on the host can write into it.
	dir, err := rn.MkdirTemp(ctx, "factory-check-")
	if err != nil {
		return err
	}
	defer func() {
		if rerr := rn.RemoveAll(context.Background(), dir); rerr != nil && err == nil {
			err = rerr
		}
	}()
	ch, err := b.Run(ctx, RunSpec{Role: "check", Worktree: dir, Prompt: `Reply with {"ok": true}. Do not use any tools.`, Model: model, Tools: ToolsReadOnly, OutputSchema: schema, MaxTurns: 5})
	if err != nil {
		return err
	}
	var res *Result
	for ev := range ch {
		if ev.Kind == EvResult {
			res = ev.Result
		}
	}
	if res == nil || !res.OK {
		if res != nil {
			return errors.New(res.Error)
		}
		return errors.New("no result")
	}
	return nil
}
