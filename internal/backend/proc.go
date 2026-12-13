package backend

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"thefactory/internal/sandbox"
)

// lineParser turns one stdout line into zero or more events. It keeps state
// (turn counts, the final result) across lines.
type lineParser interface {
	Parse(line []byte) []Event
	// Finish builds the final result once the process exits.
	Finish(exitCode int, stderr string) Result
}

// runProcess starts the CLI through the sandbox, streams parsed events and
// enforces the turn limit. Cancelling ctx sends SIGINT, then SIGTERM.
func runProcess(ctx context.Context, rn *sandbox.Runner, dir string, env []string, stdin []byte, maxTurns int, p lineParser, name string, args ...string) (<-chan Event, error) {
	cmd := rn.Command(ctx, dir, env, name, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &sandbox.TailBuffer{Max: 64 * 1024}
	cmd.Stderr = stderr
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	} // else nil: reads from /dev/null, so codex does not wait on stdin
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out := make(chan Event, 64)
	done := make(chan struct{})
	grace := Grace
	var once sync.Once
	var stopped, turnLimit atomic.Bool
	stop := func() {
		once.Do(func() {
			stopped.Store(true)
			go rn.Stop(cmd, done, grace)
		})
	}
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		}
	}()
	go func() {
		defer close(out)
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			for _, ev := range p.Parse(append([]byte(nil), line...)) {
				if maxTurns > 0 && ev.TurnCount > maxTurns && !turnLimit.Load() {
					turnLimit.Store(true)
					stop()
				}
				select {
				case out <- ev:
				case <-ctx.Done():
				}
			}
		}
		io.Copy(io.Discard, stdout)
		cmd.Wait()
		close(done)
		code := 0
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		res := p.Finish(code, strings.TrimSpace(stderr.String()))
		res.ExitCode = code
		if stopped.Load() {
			res.OK = false
			if turnLimit.Load() {
				res.TurnLimit = true
				res.Error = "turn limit reached"
			} else {
				res.Cancelled = true
				if res.Error == "" {
					res.Error = "cancelled"
				}
			}
		}
		out <- Event{Kind: EvResult, Result: &res}
	}()
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
