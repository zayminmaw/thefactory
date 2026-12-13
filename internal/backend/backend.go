// Package backend defines the agent adapter contract (docs/workspace.md › Adapter
// contract). Each adapter spawns the vendor's unmodified CLI as a child
// process and never touches its credentials.
package backend

import (
	"context"
	"encoding/json"
	"time"
)

// Tool policies.
const (
	ToolsReadOnly = "read-only"
	ToolsEdit     = "edit"
	ToolsEditBash = "edit+bash"
)

type RunSpec struct {
	RunID       int64
	Role        string
	Skill       string // e.g. factory-implement
	Worktree    string
	Prompt      string // task text appended after the skill invocation
	ContextFile string // path of the context pack, relative to Worktree
	Model       string // resolved model name; empty uses the CLI default
	Effort      string // reasoning effort; empty uses the CLI default
	Tools       string // ToolsReadOnly | ToolsEdit | ToolsEditBash
	BashAllow   []string
	MaxTurns    int
	BudgetUSD   float64
	// OutputSchema is a JSON Schema; when set the final result must match it.
	OutputSchema json.RawMessage
	// ResumeSession continues a previous session (Ticket Writer chat only).
	ResumeSession string
	Env           []string
}

// Event kinds the factory understands. Raw holds the original JSON line.
const (
	EvInit      = "init"     // session started; Model, Skills set
	EvText      = "text"     // assistant text
	EvTool      = "tool"     // tool call; Tool, Text (summary)
	EvToolOut   = "tool_out" // tool result (summarized)
	EvRateLimit = "rate_limit"
	EvRetry     = "retry"
	EvResult    = "result" // final; Result set
	EvStderr    = "stderr"
	EvOther     = "other"
)

type Event struct {
	Kind      string          `json:"kind"`
	Text      string          `json:"text,omitempty"`
	Tool      string          `json:"tool,omitempty"`
	Model     string          `json:"model,omitempty"`
	Skills    []string        `json:"skills,omitempty"`
	ResetAt   int64           `json:"reset_at,omitempty"` // unix seconds, for rate limits
	Result    *Result         `json:"result,omitempty"`
	Raw       json.RawMessage `json:"raw,omitempty"`
	TurnCount int             `json:"turn,omitempty"`
}

type Result struct {
	OK          bool            `json:"ok"`
	Error       string          `json:"error,omitempty"`
	Text        string          `json:"text,omitempty"`
	Structured  json.RawMessage `json:"structured,omitempty"`
	CostUSD     float64         `json:"cost_usd"`
	SessionID   string          `json:"session_id,omitempty"`
	NumTurns    int             `json:"num_turns"`
	ExitCode    int             `json:"exit_code"`
	RateLimited bool            `json:"rate_limited,omitempty"`
	Cancelled   bool            `json:"cancelled,omitempty"`
	TurnLimit   bool            `json:"turn_limit,omitempty"`
}

type Status struct {
	Name        string `json:"name"`
	Account     string `json:"account"` // the account checked (named, or "default")
	Installed   bool   `json:"installed"`
	Version     string `json:"version"`
	SignedIn    bool   `json:"signed_in"`
	Detail      string `json:"detail"`
	RateLimited bool   `json:"rate_limited"`
}

// Backend is implemented by each CLI adapter.
type Backend interface {
	Name() string
	// Status checks the CLI is installed and signed in, by running the CLI.
	Status(ctx context.Context) (Status, error)
	// Run starts one non-interactive session. The channel closes after the
	// EvResult event. Cancelling ctx stops the run (SIGINT, then SIGTERM).
	Run(ctx context.Context, spec RunSpec) (<-chan Event, error)
	// Check runs a tiny prompt to prove the backend works end to end.
	Check(ctx context.Context, model string) error
}

// Grace is how long a cancelled run gets after SIGINT before SIGTERM.
var Grace = 20 * time.Second
