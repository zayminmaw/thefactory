package backend

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"thefactory/internal/sandbox"
)

// Codex runs `codex exec --json`. Flags were checked against codex-cli 0.163.0.
type Codex struct {
	Bin    string // default "codex"
	Runner *sandbox.Runner
	// Bypass turns off Codex's own sandbox for edit+bash roles, for use
	// inside the factory container where the container is the sandbox.
	Bypass bool
	accountHolder
}

func (c *Codex) Name() string { return "codex" }

func (c *Codex) bin() string { return cmp.Or(c.Bin, "codex") }

func (c *Codex) accountEnv() []string { return AccountEnv("codex", c.account(), c.Runner.Home()) }

func (c *Codex) SignIn() (SignIn, bool) {
	return SignIn{Key: "codex-login", Argv: []string{c.bin(), "login", "--device-auth"}, Env: c.accountEnv()}, true
}

// Args builds the command line; schemaPath and lastMsgPath are files in the
// run directory. Exported for adapter tests.
func (c *Codex) Args(spec RunSpec, schemaPath, lastMsgPath string) []string {
	prompt := spec.Prompt
	if spec.Skill != "" {
		prompt = "Use the $" + spec.Skill + " skill.\n\n" + prompt
	}
	// `codex exec resume [OPTIONS] <id> <prompt>` continues a thread. It takes
	// neither --color, -C nor -s: it runs in the process's directory (the
	// worktree) and takes the sandbox as a config override.
	resume := spec.ResumeSession != ""
	args := []string{"exec", "--json", "--color", "never", "--skip-git-repo-check", "-C", spec.Worktree}
	if resume {
		args = []string{"exec", "resume", "--json", "--skip-git-repo-check"}
	}
	// --image takes several values, so it must be followed by another flag,
	// never by the prompt; it gets one comma-separated value (the factory
	// names the files <id>.<ext>). A resumed thread already holds its images.
	if len(spec.Images) > 0 && !resume {
		args = append(args, "--image", strings.Join(spec.Images, ","))
	}
	args = append(args, "-c", `approval_policy="never"`)
	mode := "read-only"
	if spec.Tools == ToolsEditBash || spec.Tools == ToolsEdit {
		mode = "workspace-write"
	}
	switch {
	case mode == "workspace-write" && c.Bypass:
		args = append(args, "--dangerously-bypass-approvals-and-sandbox")
	case resume:
		args = append(args, "-c", fmt.Sprintf("sandbox_mode=%q", mode))
	default:
		args = append(args, "-s", mode)
	}
	if spec.Model != "" {
		args = append(args, "-m", spec.Model)
	}
	if spec.Effort != "" {
		args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", spec.Effort))
	}
	if schemaPath != "" {
		args = append(args, "--output-schema", schemaPath)
	}
	if lastMsgPath != "" {
		args = append(args, "-o", lastMsgPath)
	}
	if resume {
		args = append(args, spec.ResumeSession)
	}
	return append(args, prompt)
}

func (c *Codex) Run(ctx context.Context, spec RunSpec) (<-chan Event, error) {
	acct := c.accountEnv()
	if err := makeAccountDir(ctx, c.Runner, "codex", c.account()); err != nil {
		return nil, err
	}
	var schemaPath string
	if len(spec.OutputSchema) > 0 {
		dir := spec.Worktree
		if spec.RunID != 0 {
			dir = filepath.Join(spec.Worktree, ".factory", "run", fmt.Sprint(spec.RunID))
		}
		schemaPath = filepath.Join(dir, "output-schema.json")
		if err := c.Runner.WriteFile(ctx, schemaPath, strictSchema(spec.OutputSchema)); err != nil {
			return nil, err
		}
	}
	return runProcess(ctx, c.Runner, spec.Worktree, append(acct, spec.Env...), nil, spec.MaxTurns, &codexParser{structured: schemaPath != ""}, c.bin(), c.Args(spec, schemaPath, "")...)
}

// strictSchema adds additionalProperties:false to every object, which the
// OpenAI structured-output mode requires.
func strictSchema(s json.RawMessage) []byte {
	var v any
	if json.Unmarshal(s, &v) != nil {
		return s
	}
	var walk func(any)
	walk = func(n any) {
		switch t := n.(type) {
		case map[string]any:
			if t["type"] == "object" {
				if _, ok := t["additionalProperties"]; !ok {
					t["additionalProperties"] = false
				}
				// Strict mode needs every property listed as required.
				if props, ok := t["properties"].(map[string]any); ok {
					req := []any{}
					for k := range props {
						req = append(req, k)
					}
					t["required"] = req
				}
			}
			for _, c := range t {
				walk(c)
			}
		case []any:
			for _, c := range t {
				walk(c)
			}
		}
	}
	walk(v)
	b, _ := json.Marshal(v)
	return b
}

type codexParser struct {
	structured bool
	threadID   string
	lastMsg    string
	items      int
	failed     string
	completed  bool
	rateLimit  bool
}

type codexLine struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Error    *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item struct {
		Type             string `json:"type"`
		Text             string `json:"text"`
		Command          string `json:"command"`
		AggregatedOutput string `json:"aggregated_output"`
		ExitCode         *int   `json:"exit_code"`
		Changes          []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		} `json:"changes"`
		Message string `json:"message"`
	} `json:"item"`
}

func isRateLimit(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "rate limit") || strings.Contains(s, "usage limit") ||
		strings.Contains(s, "hit your limit") || strings.Contains(s, "429")
}

func (p *codexParser) Parse(line []byte) []Event {
	var l codexLine
	if err := json.Unmarshal(line, &l); err != nil {
		return []Event{{Kind: EvOther, Text: truncate(string(line), 500)}}
	}
	raw := json.RawMessage(line)
	switch l.Type {
	case "thread.started":
		p.threadID = l.ThreadID
		return []Event{{Kind: EvInit, Raw: raw}}
	case "item.started":
		if l.Item.Type == "command_execution" {
			return []Event{{Kind: EvTool, Tool: "shell", Text: truncate(l.Item.Command, 300), TurnCount: p.items}}
		}
	case "item.completed":
		p.items++
		switch l.Item.Type {
		case "agent_message":
			p.lastMsg = l.Item.Text
			return []Event{{Kind: EvText, Text: l.Item.Text, TurnCount: p.items}}
		case "command_execution":
			return []Event{{Kind: EvToolOut, Text: truncate(l.Item.AggregatedOutput, 2000), TurnCount: p.items}}
		case "file_change":
			var paths []string
			for _, c := range l.Item.Changes {
				paths = append(paths, c.Kind+" "+c.Path)
			}
			return []Event{{Kind: EvTool, Tool: "edit", Text: strings.Join(paths, ", "), TurnCount: p.items}}
		case "error":
			if isRateLimit(l.Item.Message) {
				p.rateLimit = true
				return []Event{{Kind: EvRateLimit, Text: l.Item.Message}}
			}
			return []Event{{Kind: EvOther, Text: l.Item.Message}}
		}
	case "turn.completed":
		p.completed = true
	case "turn.failed":
		if l.Error != nil {
			p.failed = l.Error.Message
		}
		if isRateLimit(p.failed) {
			p.rateLimit = true
			return []Event{{Kind: EvRateLimit, Text: p.failed}}
		}
	case "error":
		p.failed = l.Message
		if isRateLimit(l.Message) {
			p.rateLimit = true
			return []Event{{Kind: EvRateLimit, Text: l.Message}}
		}
		return []Event{{Kind: EvOther, Text: l.Message}}
	}
	return nil
}

func (p *codexParser) Finish(exitCode int, stderr string) Result {
	r := Result{SessionID: p.threadID, NumTurns: p.items, Text: p.lastMsg, RateLimited: p.rateLimit}
	switch {
	case p.failed != "":
		r.Error = p.failed
	case exitCode != 0:
		r.Error = fmt.Sprintf("exit code %d: %s", exitCode, truncate(stderr, 1000))
	case !p.completed:
		r.Error = "turn did not complete"
	default:
		r.OK = true
	}
	if r.OK && p.structured {
		msg := strings.TrimSpace(p.lastMsg)
		if json.Valid([]byte(msg)) {
			r.Structured = json.RawMessage(msg)
		} else {
			r.OK = false
			r.Error = "final message is not valid JSON"
		}
	}
	return r
}

func (c *Codex) Status(ctx context.Context) (Status, error) {
	st := Status{Name: "codex", Account: c.account()}
	env := AccountEnv("codex", st.Account, c.Runner.Home())
	out, code, err := c.Runner.Run(ctx, "/", nil, 30*time.Second, nil, c.bin(), "--version")
	if err != nil || code != 0 {
		st.Detail = "codex CLI not installed"
		return st, nil
	}
	st.Installed = true
	st.Version = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(out), "codex-cli"))
	if err := makeAccountDir(ctx, c.Runner, "codex", st.Account); err != nil {
		st.Detail = err.Error()
		return st, nil
	}
	out, code, serr := c.Runner.Run(ctx, "/", env, 30*time.Second, nil, c.bin(), "login", "status")
	if serr != nil {
		st.Detail = "could not check sign-in: " + serr.Error()
		return st, nil
	}
	st.SignedIn = code == 0 && strings.Contains(strings.ToLower(out), "logged in") && !strings.Contains(strings.ToLower(out), "not logged in")
	if st.SignedIn {
		st.Detail = "signed in"
	} else {
		st.Detail = "signed out"
	}
	return st, nil
}

func (c *Codex) Check(ctx context.Context, model string) error {
	return checkRun(ctx, c, c.Runner, model)
}
