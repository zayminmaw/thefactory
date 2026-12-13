package backend

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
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

// Read-only tools (no writes, no shell). WebSearch is allowed in every role.
var claudeReadTools = []string{"Read", "Glob", "Grep", "WebSearch"}

// claudeEnv trims what every run loads at startup: the account's claude.ai
// connectors (repo .mcp.json servers still load), the bundled skills and
// auto memory. Factory roles use none of them, and each costs prompt tokens on
// every turn. Auto memory would also carry notes between roles, which the
// Reviewer must not see.
var claudeEnv = []string{"ENABLE_CLAUDEAI_MCP_SERVERS=false", "CLAUDE_CODE_DISABLE_BUNDLED_SKILLS=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1"}

// toolSet is the --tools list: the built-in tools a role can use. A tool the
// model can see but may not call costs prompt tokens and wasted turns.
// Skill keeps the repo's own skills usable; ToolSearch keeps repo MCP tools
// deferred instead of loaded upfront.
func (c *Claude) toolSet(spec RunSpec) []string {
	tools := append([]string{"Skill", "ToolSearch"}, claudeReadTools...)
	if spec.Tools == ToolsEdit || spec.Tools == ToolsEditBash {
		tools = append(tools, "Edit", "Write", "NotebookEdit")
	}
	if spec.Tools == ToolsEditBash || len(spec.BashAllow) > 0 {
		tools = append(tools, "Bash")
	}
	if c.Bypass && spec.Tools == ToolsEditBash {
		tools = append(tools, "WebFetch")
	}
	return tools
}

// Args builds the command line. Exported for adapter tests.
func (c *Claude) Args(spec RunSpec) []string {
	prompt := spec.Prompt
	if spec.Skill != "" {
		prompt = "/" + spec.Skill + " " + prompt
	}
	args := []string{"-p", prompt, "--output-format", "stream-json", "--verbose",
		"--permission-prompts", "none", "--disallowedTools", "AskUserQuestion",
		// User-level settings bring plugins and hooks no role uses. The repo's
		// own .claude/settings*.json still load.
		"--setting-sources", "project,local", "--tools", strings.Join(c.toolSet(spec), ",")}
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
	env := append(append(append([]string{"DISABLE_AUTOUPDATER=1"}, claudeEnv...), c.accountEnv()...), spec.Env...)
	return runProcess(ctx, c.Runner, spec.Worktree, env, nil, spec.MaxTurns, &claudeParser{msgIDs: map[string]bool{}}, c.bin(), c.Args(spec)...)
}

// claudeParser reads stream-json lines: system/init, system/api_retry,
// rate_limit_event, assistant, user, result.
type claudeParser struct {
	msgIDs    map[string]bool
	usage     map[string]claudeUsage // each message's latest usage, for a run that ends without a result
	peak      int64                  // largest single-turn prompt
	pending   int64                  // this turn's prompt size, until a visible event carries it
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
	Usage     claudeUsage     `json:"usage"`
	Message   struct {
		ID      string      `json:"id"`
		Usage   claudeUsage `json:"usage"`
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

// claudeUsage is the API's usage object, on each assistant message and,
// summed over the run, on the result.
type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

func (u claudeUsage) prompt() int64 { return u.Input + u.CacheWrite + u.CacheRead }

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
		// One message arrives as several lines (thinking, text, tool use),
		// each with the same prompt size: count it once, on the first line,
		// and put it on the turn's first visible event.
		if l.Message.ID != "" {
			if p.usage == nil {
				p.usage = map[string]claudeUsage{}
			}
			p.usage[l.Message.ID] = l.Message.Usage
		}
		if l.Message.ID != "" && !p.msgIDs[l.Message.ID] {
			p.msgIDs[l.Message.ID] = true
			p.pending = l.Message.Usage.prompt()
			p.peak = max(p.peak, p.pending)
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
		if len(evs) > 0 {
			evs[0].Tokens, p.pending = p.pending, 0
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
			Usage: Usage{Input: l.Usage.Input, CacheWrite: l.Usage.CacheWrite, CacheRead: l.Usage.CacheRead,
				Output: l.Usage.Output, PeakContext: p.peak},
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
		// A run stopped at the turn limit, cancelled or crashed prints no
		// result, yet its turns used tokens: add up each message's usage.
		// The prompt counts match what the result would have reported; the
		// output counts are the early values streamed with each message
		// (measured: 33 against a result's 163), so output is a lower bound.
		u := Usage{PeakContext: p.peak}
		for _, m := range p.usage {
			u.Input += m.Input
			u.CacheWrite += m.CacheWrite
			u.CacheRead += m.CacheRead
			u.Output += m.Output
		}
		return Result{Error: msg, NumTurns: p.turns(), SessionID: p.sessionID, Usage: u}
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
		LoggedIn    bool   `json:"loggedIn"`
		AuthMethod  string `json:"authMethod"`
		APIProvider string `json:"apiProvider"`
	}
	if i := strings.Index(out, "{"); i >= 0 && json.Unmarshal([]byte(out[i:]), &a) == nil {
		st.SignedIn = a.LoggedIn
		switch {
		case !a.LoggedIn:
			st.Detail = "signed out"
		case c.signInFromUserSettings(a.AuthMethod):
			// auth status loads user settings; runs do not (--setting-sources
			// project,local), so every run would fail to sign in.
			st.SignedIn = false
			st.Detail = fmt.Sprintf("signed in through user settings (%s, %s), which factory runs do not load: "+
				"sign in with `claude auth login` or set ANTHROPIC_API_KEY instead", a.AuthMethod, a.APIProvider)
		default:
			st.Detail = "signed in (" + a.AuthMethod + ")"
		}
	} else {
		st.Detail = "could not read auth status"
	}
	return st, nil
}

// signInFromUserSettings reports a sign-in that can only come from user
// settings.json, never read by runs: an apiKeyHelper, or a third-party
// provider (Bedrock, Vertex, ...) whose CLAUDE_CODE_USE_* switch is not in
// the environment runs get. A key from `claude auth login` or
// ANTHROPIC_API_KEY ("api_key") does not depend on settings.
func (c *Claude) signInFromUserSettings(method string) bool {
	switch method {
	case "api_key_helper":
		return true
	case "third_party":
		env := c.Runner.Env
		if !c.Runner.Sandboxed() {
			env = append(os.Environ(), env...)
		}
		return !slices.ContainsFunc(env, func(kv string) bool {
			k, v, _ := strings.Cut(kv, "=")
			return strings.HasPrefix(k, "CLAUDE_CODE_USE_") && v != "" && v != "0" && v != "false"
		})
	}
	return false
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
