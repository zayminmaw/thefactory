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
	Op       string `json:"op"`       // sync | push | remove | token_status | token_set | token_clear | pr_open | pr_get | pr_merge | prs_merged | check_remote | pr_feedback
	Project  string `json:"project"`  // project name (mirror dir name)
	Upstream string `json:"upstream"` // remote URL or local path
	WorkRepo string `json:"workrepo"` // factory's working clone (push only)
	Branch   string `json:"branch"`   // factory/<card> (push, pr_open)
	Token    string `json:"token,omitempty"`
	Base     string `json:"base,omitempty"`  // pr_open
	Title    string `json:"title,omitempty"` // pr_open, pr_merge
	Body     string `json:"body,omitempty"`  // pr_open
	Number   int    `json:"number,omitempty"`
	Checks   bool   `json:"checks,omitempty"`  // pr_get: also read the head's checks
	SHA      string `json:"sha,omitempty"`     // pr_merge: the expected head
	Method   string `json:"method,omitempty"`  // pr_merge
	Numbers  []int  `json:"numbers,omitempty"` // prs_merged
	Since    string `json:"since,omitempty"`   // pr_feedback
}

type Response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Permanent: retrying will not fix Error (IsPermanent).
	Permanent bool           `json:"permanent,omitempty"`
	SHA       string         `json:"sha,omitempty"`
	Token     *TokenStatus   `json:"token,omitempty"`
	PR        *PR            `json:"pr,omitempty"`
	Remote    *RemoteCheck   `json:"remote,omitempty"`
	Merged    []int          `json:"merged,omitempty"`   // prs_merged
	Feedback  []FeedbackItem `json:"feedback,omitempty"` // pr_feedback
}

// Pusher is what the server uses; Service implements it in-process and
// Client over the socket.
type Pusher interface {
	Sync(ctx context.Context, project, upstream string) error
	Push(ctx context.Context, project, upstream, workRepo, branch string) (string, error)
	MirrorPath(project string) string
	// Remove deletes the project's mirror; a missing mirror is not an error.
	Remove(ctx context.Context, project string) error
	GitHub
}

// GitHub is the token and pull-request side (docs/github.md).
type GitHub interface {
	TokenStatus(ctx context.Context) (TokenStatus, error)
	SetToken(ctx context.Context, token string) (TokenStatus, error)
	ClearToken(ctx context.Context) error
	OpenPR(ctx context.Context, upstream, branch, base, title, body string) (PR, error)
	// GetPR reads a PR; withChecks also reads its head's checks when they can
	// change the outcome (checksMatter).
	GetPR(ctx context.Context, upstream string, number int, withChecks bool) (PR, error)
	// MergedPRs returns those of numbers that GitHub reports merged.
	MergedPRs(ctx context.Context, upstream string, numbers []int) ([]int, error)
	MergePR(ctx context.Context, upstream string, number int, sha, method, title string) (PR, error)
	// PRFeedback returns reviews and comments written on a PR after since.
	PRFeedback(ctx context.Context, upstream string, number int, since string) ([]FeedbackItem, error)
	CheckRemote(ctx context.Context, upstream string) (RemoteCheck, error)
}

// Service performs the git operations.
type Service struct {
	Dir     string // where mirrors live, e.g. /data/gitd; the token is in Dir/auth
	KeyPath string // SSH private key; optional
	Home    string // for known_hosts
	APIBase string // GitHub REST API; default https://api.github.com (tests override)
	cache   statusCache
	answers answerCache // GitHub GET answers, for conditional requests
}

var (
	branchRe  = regexp.MustCompile(`^factory/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	projectRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func (s *Service) MirrorPath(project string) string {
	return filepath.Join(s.Dir, project+".git")
}

func (s *Service) env(upstream string) []string {
	env := append([]string{"GIT_CONFIG_NOSYSTEM=1"}, s.authEnv(upstream)...)
	if s.KeyPath != "" {
		if _, err := os.Stat(s.KeyPath); err == nil {
			kh := filepath.Join(s.Home, "known_hosts")
			env = append(env, fmt.Sprintf("GIT_SSH_COMMAND=ssh -i %s -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=%s", s.KeyPath, kh))
		}
	}
	return env
}

// git runs in the mirror with hardening that ignores hooks. upstream, when
// set, is the remote the command talks to, for its credentials.
func (s *Service) git(ctx context.Context, dir, upstream string, args ...string) (string, error) {
	full := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "safe.directory=*", "-c", "protocol.file.allow=always"}, args...)
	out, err := gitx.GitEnv(ctx, dir, s.env(upstream), full...)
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
	if _, err := s.git(ctx, m, "", "init", "-q", "--bare"); err != nil {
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
	if _, err := s.git(ctx, m, upstream, "fetch", "-q", "--prune", "--no-write-fetch-head", "--", upstream, "+refs/heads/*:refs/heads/*"); err != nil {
		return err
	}
	// Point the mirror's HEAD at the upstream default branch when known.
	ref, err := s.remoteHead(ctx, m, upstream)
	if err != nil || ref == "" {
		return err
	}
	_, err = s.git(ctx, m, "", "symbolic-ref", "HEAD", ref)
	return err
}

// remoteHead returns the ref upstream's HEAD points at (refs/heads/...), or
// "" when the remote does not say.
func (s *Service) remoteHead(ctx context.Context, dir, upstream string) (string, error) {
	head, err := s.git(ctx, dir, upstream, "ls-remote", "--symref", "--", upstream, "HEAD")
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(head, "\n") {
		if strings.HasPrefix(l, "ref: ") {
			return strings.Fields(strings.TrimPrefix(l, "ref: "))[0], nil
		}
	}
	return "", nil
}

// validBranch reports whether branch is a factory/* branch gitd may touch.
func validBranch(branch string) bool {
	return branchRe.MatchString(branch) && !strings.Contains(branch, "..")
}

// Push copies one factory/* branch from the working clone into the mirror
// and pushes it upstream. It returns the pushed commit.
func (s *Service) Push(ctx context.Context, project, upstream, workRepo, branch string) (string, error) {
	if !validBranch(branch) {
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
	if _, err := s.git(ctx, m, "", "fetch", "-q", "--no-write-fetch-head", "--", workRepo, "+"+ref+":"+ref); err != nil {
		return "", err
	}
	sha, err := s.git(ctx, m, "", "rev-parse", ref)
	if err != nil {
		return "", err
	}
	// Card branches belong to the factory, so a rebased branch may replace
	// an earlier push of the same branch.
	if _, err := s.git(ctx, m, upstream, "push", "-q", "--force", "--", upstream, ref+":"+ref); err != nil {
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
	case "token_status":
		return reply(s.TokenStatus(ctx))
	case "token_set":
		return reply(s.SetToken(ctx, r.Token))
	case "token_clear":
		return reply(struct{}{}, s.ClearToken(ctx))
	case "pr_open":
		return reply(s.OpenPR(ctx, r.Upstream, r.Branch, r.Base, r.Title, r.Body))
	case "pr_get":
		return reply(s.GetPR(ctx, r.Upstream, r.Number, r.Checks))
	case "pr_merge":
		return reply(s.MergePR(ctx, r.Upstream, r.Number, r.SHA, r.Method, r.Title))
	case "prs_merged":
		merged, err := s.MergedPRs(ctx, r.Upstream, r.Numbers)
		if err != nil {
			return reply(nil, err)
		}
		return Response{OK: true, Merged: merged}
	case "check_remote":
		return reply(s.CheckRemote(ctx, r.Upstream))
	case "pr_feedback":
		items, err := s.PRFeedback(ctx, r.Upstream, r.Number, r.Since)
		if err != nil {
			return reply(nil, err)
		}
		return Response{OK: true, Feedback: items}
	}
	return Response{Error: "unknown op " + r.Op}
}

// reply wraps a result: the token, PR or remote check it carries, or the error.
func reply(v any, err error) Response {
	if err != nil {
		return Response{Error: err.Error(), Permanent: IsPermanent(err)}
	}
	r := Response{OK: true}
	switch x := v.(type) {
	case TokenStatus:
		r.Token = &x
	case PR:
		r.PR = &x
	case RemoteCheck:
		r.Remote = &x
	}
	return r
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
