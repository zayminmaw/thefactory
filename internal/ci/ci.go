// Package ci runs a project's own lint, typecheck, test and build commands
// from factory.yaml inside a worktree (docs/verification.md › Local CI).
package ci

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"thefactory/internal/config"
	"thefactory/internal/sandbox"
)

type StepResult struct {
	Name     string        `json:"name"`
	Cmd      string        `json:"cmd"`
	ExitCode int           `json:"exit_code"`
	Output   string        `json:"output"`
	Duration time.Duration `json:"duration_ns"`
	TimedOut bool          `json:"timed_out"`
	Flaky    bool          `json:"flaky"`
}

type Result struct {
	OK         bool         `json:"ok"`
	Steps      []StepResult `json:"steps"`
	FailedStep string       `json:"failed_step"`
	Flaky      []string     `json:"flaky"`
}

type Options struct {
	Fast         bool     // Building: only tests related to ChangedFiles
	ChangedFiles []string // for test_related
	SkipSetup    bool
	Env          []string
	Timeouts     map[string]time.Duration
	// OnStep is called as each step finishes (for live logs).
	OnStep func(StepResult)
}

var DefaultTimeouts = map[string]time.Duration{
	"setup": 10 * time.Minute, "lint": 10 * time.Minute, "typecheck": 10 * time.Minute,
	"test": 20 * time.Minute, "build": 15 * time.Minute,
}

// ShellQuote quotes s as one POSIX shell word.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Steps returns the commands to run in order, skipping empty ones.
func Steps(c config.Commands, o Options) [][2]string {
	test := c.Test
	if o.Fast && c.TestRelated != "" && len(o.ChangedFiles) > 0 {
		var q []string
		for _, f := range o.ChangedFiles {
			q = append(q, ShellQuote(f))
		}
		test = strings.ReplaceAll(c.TestRelated, "{files}", strings.Join(q, " "))
	}
	all := [][2]string{{"setup", c.Setup}, {"lint", c.Lint}, {"typecheck", c.Typecheck}, {"test", test}, {"build", c.Build}}
	var out [][2]string
	for _, s := range all {
		if strings.TrimSpace(s[1]) == "" || (o.SkipSetup && s[0] == "setup") {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Run executes the steps, stopping at the first failure. A failing test step
// is re-run once unchanged; if it then passes it is marked flaky.
func Run(ctx context.Context, rn *sandbox.Runner, dir string, cmds config.Commands, o Options) Result {
	res := Result{OK: true}
	for _, st := range Steps(cmds, o) {
		sr := runStep(ctx, rn, dir, st[0], st[1], o)
		if sr.ExitCode != 0 && st[0] == "test" && !sr.TimedOut && ctx.Err() == nil {
			again := runStep(ctx, rn, dir, st[0], st[1], o)
			if again.ExitCode == 0 {
				again.Flaky = true
				again.Output = "first run failed, re-run passed (flaky):\n" + Tail(sr.Output, 20000) + "\n--- re-run ---\n" + again.Output
				res.Flaky = append(res.Flaky, Excerpt(sr.Output, 2000))
				sr = again
			}
		}
		res.Steps = append(res.Steps, sr)
		if o.OnStep != nil {
			o.OnStep(sr)
		}
		if sr.ExitCode != 0 {
			res.OK = false
			res.FailedStep = sr.Name
			break
		}
	}
	return res
}

func runStep(ctx context.Context, rn *sandbox.Runner, dir, name, cmd string, o Options) StepResult {
	timeout := DefaultTimeouts[name]
	if t, ok := o.Timeouts[name]; ok {
		timeout = t
	}
	start := time.Now()
	env := append([]string{"CI=1", "FORCE_COLOR=0", "NO_COLOR=1"}, o.Env...)
	out, code, err := rn.Shell(ctx, dir, env, timeout, cmd)
	sr := StepResult{Name: name, Cmd: cmd, ExitCode: code, Output: out, Duration: time.Since(start)}
	if err != nil {
		if code == 0 {
			sr.ExitCode = -1
		}
		sr.TimedOut = strings.Contains(err.Error(), "timed out")
		sr.Output += "\n[factory] " + err.Error()
	}
	return sr
}

// Log renders the full result as text.
func (r Result) Log() string {
	var b strings.Builder
	for _, s := range r.Steps {
		fmt.Fprintf(&b, "=== %s: %s (exit %d, %s)\n%s\n", s.Name, s.Cmd, s.ExitCode, s.Duration.Round(time.Millisecond), s.Output)
	}
	return b.String()
}

// Failed returns the failing step, if any.
func (r Result) Failed() *StepResult {
	for i := range r.Steps {
		if r.Steps[i].ExitCode != 0 {
			return &r.Steps[i]
		}
	}
	return nil
}

var errLine = regexp.MustCompile(`(?i)(error|fail|failed|failure|panic|exception|traceback|assert|expected|✗|×|✕|cannot|undefined|not found|TS\d{4})`)

// Excerpt picks the error lines (with 2 lines of context) up to limit bytes,
// falling back to the tail of the output.
func Excerpt(out string, limit int) string {
	lines := strings.Split(out, "\n")
	keep := make([]bool, len(lines))
	hits := 0
	for i, l := range lines {
		if errLine.MatchString(l) {
			hits++
			for j := max(i-2, 0); j <= i+2 && j < len(lines); j++ {
				keep[j] = true
			}
		}
	}
	if hits == 0 {
		return Tail(out, limit)
	}
	var b strings.Builder
	prev := -2
	for i, l := range lines {
		if !keep[i] {
			continue
		}
		if i != prev+1 {
			b.WriteString("...\n")
		}
		b.WriteString(l + "\n")
		prev = i
		if b.Len() > limit {
			break
		}
	}
	s := b.String()
	if len(s) > limit {
		s = s[:limit] + "\n…[trimmed]"
	}
	return s
}

// Tail returns the last max bytes.
func Tail(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return "…[trimmed]\n" + s[len(s)-max:]
}

// TrimmedLog is what the Fixer sees: the failing step and its first errors.
func (r Result) TrimmedLog(max int) string {
	f := r.Failed()
	if f == nil {
		return ""
	}
	return fmt.Sprintf("Failing step: %s\nCommand: %s\nExit code: %d\n\n%s", f.Name, f.Cmd, f.ExitCode, Excerpt(f.Output, max))
}

var (
	reANSI  = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	rePath  = regexp.MustCompile(`(?:[A-Za-z]:)?(?:/[\w.@+-]+)+/?`)
	reLoc   = regexp.MustCompile(`:\d+(?::\d+)?`)
	reTime  = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ][\d:.]+Z?|\d+(?:\.\d+)?\s?(?:ms|s|sec|seconds|m)\b`)
	reHex   = regexp.MustCompile(`\b[0-9a-f]{7,64}\b`)
	reNum   = regexp.MustCompile(`\d+`)
	reSpace = regexp.MustCompile(`\s+`)
)

// Normalize strips paths, line numbers, timestamps and other noise so the
// same failure on different cards hashes the same.
func Normalize(text string) string {
	var out []string
	for _, l := range strings.Split(reANSI.ReplaceAllString(text, ""), "\n") {
		if !errLine.MatchString(l) {
			continue
		}
		l = reTime.ReplaceAllString(l, "<t>")
		l = rePath.ReplaceAllString(l, "<p>")
		l = reLoc.ReplaceAllString(l, "")
		l = reHex.ReplaceAllString(l, "<h>")
		l = reNum.ReplaceAllString(l, "N")
		l = strings.TrimSpace(reSpace.ReplaceAllString(l, " "))
		if l != "" {
			out = append(out, l)
		}
		if len(out) >= 20 {
			break
		}
	}
	return strings.Join(out, "\n")
}

// Signature hashes the normalized failure of the failing step.
func (r Result) Signature() (hash, sample string) {
	f := r.Failed()
	if f == nil {
		return "", ""
	}
	n := f.Name + "\n" + Normalize(f.Output)
	sum := sha256.Sum256([]byte(n))
	return hex.EncodeToString(sum[:])[:16], Excerpt(f.Output, 1500)
}
