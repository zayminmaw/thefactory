// Package sandbox runs anything that touches a project's repo (agent CLIs,
// CI commands, git in worktrees, previews) as the unprivileged agent user.
//
// In the container the server runs as OS user "factory" and agent work runs
// as "agent" through `sudo -n -u agent`. The agent user cannot read the
// database, the push key or the gitd socket. Outside the container (tests,
// local development) AgentUser is empty and commands run as the current user.
package sandbox

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Runner builds commands that run as the agent user.
type Runner struct {
	AgentUser string   // empty: run as the current user
	AgentHome string   // HOME for the agent user
	Env       []string // extra KEY=VALUE pairs passed to every command
}

// Sandboxed reports whether commands switch users.
func (r *Runner) Sandboxed() bool { return r != nil && r.AgentUser != "" }

// Command builds an exec.Cmd for name/args in dir. The child gets its own
// process group so Stop can signal the whole tree. Command does not watch a
// context: Run and Git stop the process on cancellation, and other callers
// must call Stop themselves.
func (r *Runner) Command(dir string, env []string, name string, args ...string) *exec.Cmd {
	full := append(baseEnv(r), r.Env...)
	full = append(full, env...)
	var cmd *exec.Cmd
	if r.Sandboxed() {
		// sudo -n: never prompt. env(1) sets the environment explicitly so
		// sudo's env_reset cannot drop what we pass, and nothing from the
		// server's own environment leaks through.
		sargs := []string{"-n", "-u", r.AgentUser, "--", "env", "-i"}
		sargs = append(sargs, full...)
		sargs = append(sargs, name)
		sargs = append(sargs, args...)
		cmd = exec.Command("sudo", sargs...)
	} else {
		cmd = exec.Command(name, args...)
		cmd.Env = append(os.Environ(), full...)
	}
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A child that left the process group (setsid, nohup, a daemonizing
	// server) can hold stdout open after the process exits; without a
	// limit Wait would block on it forever.
	cmd.WaitDelay = waitDelay
	return cmd
}

// Home is the HOME the agent CLIs run with: the agent user's home when
// sandboxed, else the current user's.
func (r *Runner) Home() string {
	if r.Sandboxed() {
		return cmp.Or(r.AgentHome, "/home/"+r.AgentUser)
	}
	h, _ := os.UserHomeDir()
	return h
}

func baseEnv(r *Runner) []string {
	// GIT_EDITOR=true keeps rebase/merge/commit from waiting on an editor.
	env := []string{"LANG=C.UTF-8", "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true"}
	if r.Sandboxed() {
		env = append(env, "HOME="+r.Home(), "USER="+r.AgentUser, "PATH="+os.Getenv("PATH"))
	}
	return env
}

// Stop ends a command started from Command: SIGINT to its process group,
// then SIGTERM after grace, then SIGKILL after another grace.
func (r *Runner) Stop(cmd *exec.Cmd, done <-chan struct{}, grace time.Duration) {
	if cmd.Process == nil {
		return
	}
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGKILL} {
		select {
		case <-done:
			return
		default:
		}
		r.signal(cmd, sig)
		select {
		case <-done:
			return
		case <-time.After(grace):
		}
	}
}

func (r *Runner) signal(cmd *exec.Cmd, sig syscall.Signal) {
	pgid := cmd.Process.Pid
	if !r.Sandboxed() {
		syscall.Kill(-pgid, sig)
		return
	}
	// sudo relays signals to its child, but grandchildren (tool commands)
	// belong to the agent user; signal the group as that user too.
	cmd.Process.Signal(sig)
	k := exec.Command("sudo", "-n", "-u", r.AgentUser, "--", "kill", "-"+strings.TrimPrefix(sigName(sig), "SIG"), "--", fmt.Sprintf("-%d", pgid))
	k.Run()
}

func sigName(s syscall.Signal) string {
	switch s {
	case syscall.SIGINT:
		return "INT"
	case syscall.SIGTERM:
		return "TERM"
	default:
		return "KILL"
	}
}

// TailBuffer is an io.Writer that keeps the last Max bytes written. It is
// safe for concurrent use.
type TailBuffer struct {
	Max int
	mu  sync.Mutex
	buf []byte
}

func (t *TailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.Max {
		t.buf = t.buf[len(t.buf)-t.Max:]
	}
	return len(p), nil
}

func (t *TailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// Run executes a command to completion with a timeout, returning combined
// output. On timeout the process group is stopped.
func (r *Runner) Run(ctx context.Context, dir string, env []string, timeout time.Duration, stdin []byte, name string, args ...string) (string, int, error) {
	var out bytes.Buffer
	var in io.Reader
	if stdin != nil {
		in = bytes.NewReader(stdin)
	}
	code, err := r.run(ctx, dir, env, timeout, in, &out, name, args...)
	return out.String(), code, err
}

// run is Run writing the combined output to w as it comes.
func (r *Runner) run(ctx context.Context, dir string, env []string, timeout time.Duration, stdin io.Reader, w io.Writer, name string, args ...string) (int, error) {
	cmd := r.Command(dir, env, name, args...)
	cmd.Stdout, cmd.Stderr = w, w
	if stdin != nil {
		cmd.Stdin = stdin
	}
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	werr, stopErr := r.waitOrStop(ctx, cmd, timeout)
	if stopErr != nil {
		return -1, stopErr
	}
	code := 0
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if _, ok := werr.(*exec.ExitError); ok {
		return code, nil
	}
	return code, werr
}

// Shell runs `sh -c script` in dir.
func (r *Runner) Shell(ctx context.Context, dir string, env []string, timeout time.Duration, script string) (string, int, error) {
	return r.Run(ctx, dir, env, timeout, nil, "sh", "-c", script)
}

// ShellTo is Shell writing the output to w as it comes.
func (r *Runner) ShellTo(ctx context.Context, dir string, env []string, timeout time.Duration, w io.Writer, script string) (int, error) {
	return r.run(ctx, dir, env, timeout, nil, w, "sh", "-c", script)
}

// Git runs git as the agent user and returns trimmed stdout (stderr is
// included in the error).
func (r *Runner) Git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := r.GitRaw(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// GitRaw is Git without trimming. Cancelling ctx stops git like Run does.
func (r *Runner) GitRaw(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := r.Command(dir, nil, "git", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Start()
	if err == nil {
		var stopErr error
		if err, stopErr = r.waitOrStop(ctx, cmd, 0); stopErr != nil {
			err = stopErr
		}
	}
	if err != nil {
		return stdout.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// waitDelay is how long Wait waits for output pipes after the process exits.
const waitDelay = 5 * time.Second

// stopGrace is how long Run and Git wait after each signal when stopping.
const stopGrace = 5 * time.Second

// waitOrStop waits for a started cmd. If ctx ends or timeout (when > 0)
// passes first, it stops the process group and returns the reason as
// stopErr; otherwise waitErr is cmd.Wait's result.
func (r *Runner) waitOrStop(ctx context.Context, cmd *exec.Cmd, timeout time.Duration) (waitErr, stopErr error) {
	done := make(chan struct{})
	go func() { waitErr = cmd.Wait(); close(done) }()
	var timer <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-done:
		return waitErr, nil
	case <-ctx.Done():
		stopErr = ctx.Err()
	case <-timer:
		stopErr = fmt.Errorf("timed out after %s", timeout)
	}
	r.Stop(cmd, done, stopGrace)
	<-done
	return waitErr, stopErr
}

// WriteFile writes data at path as the agent user, creating parent dirs.
func (r *Runner) WriteFile(ctx context.Context, path string, data []byte) error {
	if !r.Sandboxed() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o644)
	}
	out, code, err := r.Run(ctx, "/", nil, time.Minute, data, "sh", "-c", `mkdir -p "$(dirname "$1")" && cat > "$1"`, "_", path)
	if err != nil || code != 0 {
		return fmt.Errorf("write %s: %v %s", path, err, out)
	}
	return nil
}

// MkdirAll creates a directory as the agent user.
func (r *Runner) MkdirAll(ctx context.Context, path string) error {
	if !r.Sandboxed() {
		return os.MkdirAll(path, 0o755)
	}
	return r.check(r.Run(ctx, "/", nil, time.Minute, nil, "mkdir", "-p", path))
}

var symlinkSeq atomic.Int64

// Symlink creates (or replaces) a symlink as the agent user. It builds the
// link under a temporary name and renames it into place, so a reader never
// finds the link missing and two callers cannot trip over each other.
func (r *Runner) Symlink(ctx context.Context, target, link string) error {
	tmp := fmt.Sprintf("%s.%d.tmp", link, symlinkSeq.Add(1))
	if !r.Sandboxed() {
		os.Remove(tmp)
		if err := os.Symlink(target, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, link); err != nil {
			os.Remove(tmp)
			return err
		}
		return nil
	}
	if err := r.check(r.Run(ctx, "/", nil, time.Minute, nil, "ln", "-sfn", target, tmp)); err != nil {
		return err
	}
	// -T: replace link itself, never move tmp into the directory it points at.
	if err := r.check(r.Run(ctx, "/", nil, time.Minute, nil, "mv", "-fT", tmp, link)); err != nil {
		r.Run(ctx, "/", nil, time.Minute, nil, "rm", "-f", tmp)
		return err
	}
	return nil
}

// RemoveAll deletes a path as the agent user.
func (r *Runner) RemoveAll(ctx context.Context, path string) error {
	if !r.Sandboxed() {
		return os.RemoveAll(path)
	}
	return r.check(r.Run(ctx, "/", nil, 10*time.Minute, nil, "rm", "-rf", path))
}

// MkdirTemp creates a private (0700) temporary directory owned by the agent
// user and returns its path. Remove it with RemoveAll.
func (r *Runner) MkdirTemp(ctx context.Context, prefix string) (string, error) {
	if !r.Sandboxed() {
		return os.MkdirTemp("", prefix)
	}
	out, code, err := r.Run(ctx, "/", nil, time.Minute, nil, "mktemp", "-d", filepath.Join(os.TempDir(), prefix+"XXXXXXXX"))
	if err := r.check(out, code, err); err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (r *Runner) check(out string, code int, err error) error {
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("exit %d: %s", code, strings.TrimSpace(out))
	}
	return nil
}

// ReadFile reads a file the agent may have written. It refuses symlinks and
// any path that resolves outside root, so an agent cannot point the server
// at files only the server can read.
func ReadFile(root, path string) ([]byte, error) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if realDir != realRoot && !strings.HasPrefix(realDir, realRoot+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s resolves outside %s", path, root)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var buf bytes.Buffer
	_, err = buf.ReadFrom(f)
	return buf.Bytes(), err
}
