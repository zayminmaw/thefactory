// Package gitd is the push helper (docs/architecture.md › Git service).
//
// In the container it runs as `factory gitd` under OS user factory-git, the
// only user that can read the push key. It keeps one bare mirror per project.
// It never runs git inside a repo an agent can write: it only fetches from
// the factory's working clone (git's fetch path is safe against untrusted
// repos) and pushes from its own mirror. The working clone uses the mirror
// as its origin, so agents never need the key to fetch either.
package gitd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"thefactory/internal/gitx"
)

// Request is one operation, sent as a JSON line over the Unix socket.
type Request struct {
	Op       string `json:"op"`       // sync | push
	Project  string `json:"project"`  // project name (mirror dir name)
	Upstream string `json:"upstream"` // remote URL or local path
	WorkRepo string `json:"workrepo"` // factory's working clone (push only)
	Branch   string `json:"branch"`   // factory/<card> (push only)
}

type Response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	SHA   string `json:"sha,omitempty"`
}

// Pusher is what the server uses; Service implements it in-process and
// Client over the socket.
type Pusher interface {
	Sync(ctx context.Context, project, upstream string) error
	Push(ctx context.Context, project, upstream, workRepo, branch string) (string, error)
	MirrorPath(project string) string
	// Remove deletes the project's mirror; a missing mirror is not an error.
	Remove(ctx context.Context, project string) error
}

// Service performs the git operations.
type Service struct {
	Dir     string // where mirrors live, e.g. /data/gitd
	KeyPath string // SSH private key; optional
	Home    string // for known_hosts
}

var (
	branchRe  = regexp.MustCompile(`^factory/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	projectRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func (s *Service) MirrorPath(project string) string {
	return filepath.Join(s.Dir, project+".git")
}

func (s *Service) env() []string {
	env := []string{"GIT_CONFIG_NOSYSTEM=1"}
	if s.KeyPath != "" {
		if _, err := os.Stat(s.KeyPath); err == nil {
			kh := filepath.Join(s.Home, "known_hosts")
			env = append(env, fmt.Sprintf("GIT_SSH_COMMAND=ssh -i %s -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=%s", s.KeyPath, kh))
		}
	}
	return env
}

// git runs in the mirror with hardening that ignores hooks.
func (s *Service) git(ctx context.Context, dir string, args ...string) (string, error) {
	full := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "safe.directory=*", "-c", "protocol.file.allow=always"}, args...)
	out, err := gitx.GitEnv(ctx, dir, s.env(), full...)
	return strings.TrimSpace(out), err
}

func validUpstream(u string) error {
	if u == "" {
		return fmt.Errorf("upstream is empty")
	}
	if strings.HasPrefix(u, "-") || strings.Contains(u, "::") || strings.HasPrefix(u, "ext:") {
		return fmt.Errorf("upstream %q is not allowed", u)
	}
	return nil
}

func (s *Service) ensureMirror(ctx context.Context, project string) (string, error) {
	if !projectRe.MatchString(project) {
		return "", fmt.Errorf("bad project name %q", project)
	}
	m := s.MirrorPath(project)
	if _, err := os.Stat(filepath.Join(m, "HEAD")); err == nil {
		return m, nil
	}
	if err := os.MkdirAll(m, 0o755); err != nil {
		return "", err
	}
	if _, err := s.git(ctx, m, "init", "-q", "--bare"); err != nil {
		return "", err
	}
	return m, nil
}

// Sync fetches every branch of upstream into the mirror.
func (s *Service) Sync(ctx context.Context, project, upstream string) error {
	if err := validUpstream(upstream); err != nil {
		return err
	}
	m, err := s.ensureMirror(ctx, project)
	if err != nil {
		return err
	}
	if _, err := s.git(ctx, m, "fetch", "-q", "--prune", "--no-write-fetch-head", "--", upstream, "+refs/heads/*:refs/heads/*"); err != nil {
		return err
	}
	// Point the mirror's HEAD at the upstream default branch when known.
	head, err := s.git(ctx, m, "ls-remote", "--symref", "--", upstream, "HEAD")
	if err != nil {
		return err
	}
	for _, l := range strings.Split(head, "\n") {
		if strings.HasPrefix(l, "ref: ") {
			ref := strings.Fields(strings.TrimPrefix(l, "ref: "))[0]
			if _, err := s.git(ctx, m, "symbolic-ref", "HEAD", ref); err != nil {
				return err
			}
		}
	}
	return nil
}

// Push copies one factory/* branch from the working clone into the mirror
// and pushes it upstream. It returns the pushed commit.
func (s *Service) Push(ctx context.Context, project, upstream, workRepo, branch string) (string, error) {
	if !branchRe.MatchString(branch) || strings.Contains(branch, "..") {
		return "", fmt.Errorf("refusing to push %q: only factory/* branches", branch)
	}
	if err := validUpstream(upstream); err != nil {
		return "", err
	}
	m, err := s.ensureMirror(ctx, project)
	if err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch
	if _, err := s.git(ctx, m, "fetch", "-q", "--no-write-fetch-head", "--", workRepo, "+"+ref+":"+ref); err != nil {
		return "", err
	}
	sha, err := s.git(ctx, m, "rev-parse", ref)
	if err != nil {
		return "", err
	}
	// Card branches belong to the factory, so a rebased branch may replace
	// an earlier push of the same branch.
	if _, err := s.git(ctx, m, "push", "-q", "--force", "--", upstream, ref+":"+ref); err != nil {
		return "", err
	}
	return sha, nil
}

// Handle dispatches a Request.
func (s *Service) Handle(ctx context.Context, r Request) Response {
	switch r.Op {
	case "sync":
		if err := s.Sync(ctx, r.Project, r.Upstream); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{OK: true}
	case "push":
		sha, err := s.Push(ctx, r.Project, r.Upstream, r.WorkRepo, r.Branch)
		if err != nil {
			return Response{Error: err.Error()}
		}
		return Response{OK: true, SHA: sha}
	case "remove":
		if err := s.Remove(ctx, r.Project); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{OK: true}
	}
	return Response{Error: "unknown op " + r.Op}
}

// Remove deletes a project's mirror.
func (s *Service) Remove(ctx context.Context, project string) error {
	if !projectRe.MatchString(project) {
		return fmt.Errorf("bad project name %q", project)
	}
	return os.RemoveAll(s.MirrorPath(project))
}

// HasKey reports whether a push key is installed.
func (s *Service) HasKey() bool {
	_, err := os.Stat(s.KeyPath)
	return s.KeyPath != "" && err == nil
}
