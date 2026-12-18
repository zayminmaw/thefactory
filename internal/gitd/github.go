package gitd

// The GitHub side of gitd (docs/github.md): the one token, git's HTTPS auth
// for github.com, and the few REST calls the factory makes. Only gitd reads
// the token; nothing it returns contains it.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"thefactory/internal/config"
)

// TokenStatus describes the stored token without revealing it.
type TokenStatus struct {
	Set     bool   `json:"set"`
	Login   string `json:"login"`
	Expires string `json:"expires"` // as GitHub reports it; empty when it never expires
	Error   string `json:"error"`   // why the stored token does not work
}

// PR is what the factory needs to know about one pull request.
type PR struct {
	Number         int    `json:"number"`
	URL            string `json:"url"`
	State          string `json:"state"` // open | closed
	Merged         bool   `json:"merged"`
	Draft          bool   `json:"draft"`
	Mergeable      *bool  `json:"mergeable"`       // nil while GitHub computes it
	MergeableState string `json:"mergeable_state"` // clean | blocked | behind | dirty | unstable | unknown | has_hooks | draft
	HeadSHA        string `json:"head_sha"`
	Checks         string `json:"checks"`        // none | pending | success | failure; "" when not read (checksMatter)
	ChecksDetail   string `json:"checks_detail"` // the failing or pending checks' names
	// CheckRunsHidden: the token may not read check runs (fine-grained
	// tokens have no Checks permission), so Checks counts commit statuses
	// only and MergeableState is the only view of the check runs.
	CheckRunsHidden bool `json:"check_runs_hidden"`
}

// RemoteCheck is what a connection test found.
type RemoteCheck struct {
	Repo          string `json:"repo"`           // owner/name, for GitHub
	DefaultBranch string `json:"default_branch"` // the remote's HEAD branch
	CanPush       bool   `json:"can_push"`
	Detail        string `json:"detail"`
}

var fullSHARe = regexp.MustCompile(`^[0-9a-f]{40}$`)

var ghRepoRe = regexp.MustCompile(`^(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)([A-Za-z0-9][A-Za-z0-9-]*)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)

// ParseGitHub returns owner and repo for a github.com remote URL.
func ParseGitHub(u string) (owner, repo string, ok bool) {
	m := ghRepoRe.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil || m[2] == "." || m[2] == ".." {
		return "", "", false
	}
	return m[1], m[2], true
}

// GitHubHTTPS is the HTTPS clone URL of a github.com remote, which the token
// authenticates; other URLs come back unchanged.
func GitHubHTTPS(u string) string {
	if o, r, ok := ParseGitHub(u); ok {
		return "https://github.com/" + o + "/" + r + ".git"
	}
	return u
}

func (s *Service) tokenPath() string { return filepath.Join(s.Dir, "auth", "github-token") }

func (s *Service) token() string {
	b, err := os.ReadFile(s.tokenPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// authEnv gives git the token for github.com over HTTPS, through git's
// environment config so it never shows in a URL, an argument or an error.
func (s *Service) authEnv(upstream string) []string {
	// Only HTTPS carries the token; an SSH URL uses the SSH key. git would
	// scope the header to github.com anyway; checking the upstream here keeps
	// the token out of every other git call, readably, at the trust boundary.
	if _, _, ok := ParseGitHub(upstream); !ok || !strings.HasPrefix(upstream, "https://") {
		return nil
	}
	t := s.token()
	if t == "" {
		return nil
	}
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + t))
	return []string{"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://github.com/.extraheader",
		"GIT_CONFIG_VALUE_0=AUTHORIZATION: basic " + basic}
}

type statusCache struct {
	mu  sync.Mutex
	st  TokenStatus
	at  time.Time
	tok string
}

// TokenStatus reports the stored token's account and expiry, checked with
// GitHub at most every few minutes.
func (s *Service) TokenStatus(ctx context.Context) (TokenStatus, error) {
	t := s.token()
	if t == "" {
		return TokenStatus{}, nil
	}
	s.cache.mu.Lock()
	defer s.cache.mu.Unlock()
	if s.cache.tok == t && time.Since(s.cache.at) < 5*time.Minute {
		return s.cache.st, nil
	}
	st := s.checkToken(ctx, t)
	s.cache.st, s.cache.at, s.cache.tok = st, time.Now(), t
	return st, nil
}

func (s *Service) checkToken(ctx context.Context, t string) TokenStatus {
	st := TokenStatus{Set: true}
	var user struct {
		Login string `json:"login"`
	}
	h, err := s.api(ctx, t, http.MethodGet, "/user", nil, &user)
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.Login, st.Expires = user.Login, h.Get("github-authentication-token-expiration")
	return st
}

// SetToken checks a token with GitHub and stores it for gitd alone.
func (s *Service) SetToken(ctx context.Context, t string) (TokenStatus, error) {
	t = strings.TrimSpace(t)
	if t == "" || strings.ContainsAny(t, " \t\r\n") {
		return TokenStatus{}, errors.New("paste the whole token, without spaces")
	}
	st := s.checkToken(ctx, t)
	if st.Error != "" {
		return TokenStatus{}, fmt.Errorf("GitHub refused the token: %s", st.Error)
	}
	if err := os.MkdirAll(filepath.Dir(s.tokenPath()), 0o700); err != nil {
		return TokenStatus{}, err
	}
	if err := os.Chmod(filepath.Dir(s.tokenPath()), 0o700); err != nil {
		return TokenStatus{}, err
	}
	tmp := s.tokenPath() + ".tmp"
	if err := os.WriteFile(tmp, []byte(t+"\n"), 0o600); err != nil {
		return TokenStatus{}, err
	}
	if err := os.Rename(tmp, s.tokenPath()); err != nil {
		return TokenStatus{}, err
	}
	s.cache.mu.Lock()
	s.cache.st, s.cache.at, s.cache.tok = st, time.Now(), t
	s.cache.mu.Unlock()
	return st, nil
}

// ClearToken deletes the stored token.
func (s *Service) ClearToken(ctx context.Context) error {
	if err := os.Remove(s.tokenPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.cache.mu.Lock()
	s.cache.tok = ""
	s.cache.mu.Unlock()
	return nil
}

// apiError is a GitHub answer other than 2xx.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("GitHub answered %d", e.Status)
	}
	return fmt.Sprintf("GitHub answered %d: %s", e.Status, e.Message)
}

// PermanentError is an error retrying will not fix, as it arrives over
// the socket (Response.Permanent) or from a setup check.
type PermanentError struct{ Msg string }

func (e PermanentError) Error() string { return e.Msg }

// IsPermanent reports whether err is one that retrying will not fix: no
// token, not a GitHub remote, or GitHub answering 401, 403 (other than a
// rate limit) or 404.
func IsPermanent(err error) bool {
	var p PermanentError
	if errors.As(err, &p) {
		return true
	}
	var a *apiError
	if !errors.As(err, &a) {
		return false
	}
	return a.Status == http.StatusUnauthorized || a.Status == http.StatusNotFound ||
		a.Status == http.StatusForbidden && !strings.Contains(strings.ToLower(a.Message), "rate limit")
}

func (s *Service) apiBase() string {
	if s.APIBase != "" {
		return strings.TrimRight(s.APIBase, "/")
	}
	return "https://api.github.com"
}

// answerCache keeps the last answer to each GET with its ETag. Asking again
// with If-None-Match costs nothing against GitHub's rate limit when the
// answer has not changed (304), which is most of the merge watcher's polls.
type answerCache struct {
	mu sync.Mutex
	m  map[string]cachedAnswer // by token and path
	// noRuns: repos whose check runs the token may not read, and since when.
	noRuns map[string]time.Time
}

type cachedAnswer struct {
	etag string
	body []byte
}

// maxCachedAnswers bounds the cache; past it, the cache starts over.
const maxCachedAnswers = 512

func (c *answerCache) get(key string) (cachedAnswer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a, ok := c.m[key]
	return a, ok
}

func (c *answerCache) put(key string, a cachedAnswer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= maxCachedAnswers {
		c.m = map[string]cachedAnswer{}
	}
	c.m[key] = a
}

// runsHidden reports whether check runs on repo key were refused within the
// last hour; refused, the token cannot be given access, so asking is waste.
func (c *answerCache) runsHidden(key string, refused bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if refused {
		if c.noRuns == nil {
			c.noRuns = map[string]time.Time{}
		}
		c.noRuns[key] = time.Now()
		return true
	}
	at, ok := c.noRuns[key]
	return ok && time.Since(at) < time.Hour
}

// tokenKey keys cached answers by token without keeping the token itself.
func tokenKey(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:8])
}

// api calls the GitHub REST API with token t and decodes a JSON answer. A
// GET is conditional on the answer cached for it.
func (s *Service) api(ctx context.Context, t, method, path string, body, out any) (http.Header, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.apiBase()+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "thefactory")
	req.Header.Set("Authorization", "Bearer "+t)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	key := ""
	var cached cachedAnswer
	if method == http.MethodGet {
		key = tokenKey(t) + " " + path
		if a, ok := s.answers.get(key); ok {
			cached = a
			req.Header.Set("If-None-Match", a.etag)
		}
	}
	cl := &http.Client{Timeout: 30 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		// The error text holds the URL only, never the header.
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusNotModified && cached.etag != "":
		b = cached.body
	case resp.StatusCode/100 == 2 && key != "" && resp.Header.Get("ETag") != "":
		s.answers.put(key, cachedAnswer{etag: resp.Header.Get("ETag"), body: b})
	}
	if resp.StatusCode/100 != 2 && resp.StatusCode != http.StatusNotModified {
		var m struct {
			Message string `json:"message"`
		}
		json.Unmarshal(b, &m)
		return resp.Header, &apiError{Status: resp.StatusCode, Message: m.Message}
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.Header, fmt.Errorf("GitHub answer: %w", err)
		}
	}
	return resp.Header, nil
}

// repoAPI resolves upstream to its /repos/owner/name path and the token.
func (s *Service) repoAPI(upstream string) (string, string, error) {
	o, r, ok := ParseGitHub(upstream)
	if !ok {
		return "", "", PermanentError{fmt.Sprintf("%q is not a GitHub repository", upstream)}
	}
	t := s.token()
	if t == "" {
		return "", "", PermanentError{"no GitHub token: add one on Agents and settings"}
	}
	return "/repos/" + url.PathEscape(o) + "/" + url.PathEscape(r), t, nil
}

type ghPull struct {
	Number         int    `json:"number"`
	HTMLURL        string `json:"html_url"`
	State          string `json:"state"`
	Merged         bool   `json:"merged"`
	Draft          bool   `json:"draft"`
	Mergeable      *bool  `json:"mergeable"`
	MergeableState string `json:"mergeable_state"`
	Head           struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"base"`
}

func (p ghPull) pr() PR {
	return PR{Number: p.Number, URL: p.HTMLURL, State: p.State, Merged: p.Merged, Draft: p.Draft, Mergeable: p.Mergeable,
		MergeableState: p.MergeableState, HeadSHA: p.Head.SHA}
}

// ours reports whether a PR is a factory branch of the repo itself (not a fork).
func (p ghPull) ours() bool {
	return branchRe.MatchString(p.Head.Ref) && p.Head.Repo != nil && strings.EqualFold(p.Head.Repo.FullName, p.Base.Repo.FullName)
}

// OpenPR opens a PR from a factory branch, or returns the open one for it.
func (s *Service) OpenPR(ctx context.Context, upstream, branch, base, title, body string) (PR, error) {
	if !validBranch(branch) {
		return PR{}, fmt.Errorf("refusing a pull request from %q: only factory/* branches", branch)
	}
	rp, t, err := s.repoAPI(upstream)
	if err != nil {
		return PR{}, err
	}
	// Most pushes have no PR yet: create first, and look for the open one
	// only when GitHub refuses because it exists (422).
	var p ghPull
	_, err = s.api(ctx, t, http.MethodPost, rp+"/pulls", map[string]any{"title": title, "body": body, "head": branch, "base": base}, &p)
	var ae *apiError
	if !errors.As(err, &ae) || ae.Status != http.StatusUnprocessableEntity {
		if err != nil {
			return PR{}, err
		}
		return p.pr(), nil
	}
	o, _, _ := ParseGitHub(upstream)
	var open []ghPull
	q := url.Values{"state": {"open"}, "head": {o + ":" + branch}}
	if _, lerr := s.api(ctx, t, http.MethodGet, rp+"/pulls?"+q.Encode(), nil, &open); lerr != nil || len(open) == 0 {
		return PR{}, err // GitHub's reason for refusing
	}
	return open[0].pr(), nil
}

// GetPR reads a PR and, withChecks, the state of the checks on its head commit.
func (s *Service) GetPR(ctx context.Context, upstream string, number int, withChecks bool) (PR, error) {
	rp, t, err := s.repoAPI(upstream)
	if err != nil {
		return PR{}, err
	}
	var p ghPull
	if _, err := s.api(ctx, t, http.MethodGet, fmt.Sprintf("%s/pulls/%d", rp, number), nil, &p); err != nil {
		return PR{}, err
	}
	pr := p.pr()
	if withChecks && checksMatter(pr) {
		pr.Checks, pr.ChecksDetail, pr.CheckRunsHidden, err = s.checks(ctx, t, rp, pr.HeadSHA)
		if err != nil {
			return PR{}, err
		}
	}
	return pr, nil
}

// FeedbackItem is one piece of feedback people left on a PR: a review, an
// inline review comment or a conversation comment.
type FeedbackItem struct {
	Kind   string `json:"kind"` // review | inline | comment
	Author string `json:"author"`
	Bot    bool   `json:"bot,omitempty"`
	State  string `json:"state,omitempty"` // review: changes_requested | commented
	Path   string `json:"path,omitempty"`  // inline
	Line   int    `json:"line,omitempty"`  // inline
	Body   string `json:"body"`
	URL    string `json:"url"`
	At     string `json:"at"` // when it was written, RFC 3339 UTC
}

type ghUser struct {
	Login string `json:"login"`
	Type  string `json:"type"`
}

// feedbackPage is GitHub's page size; one page of each kind is read, so a
// PR with more than 100 reviews or comments of a kind since the last look
// loses the oldest of them.
const feedbackPage = "100"

// PRFeedback returns the feedback written on a PR after since (RFC 3339;
// empty: all of it), oldest first. Approvals, pending and dismissed reviews,
// and empty review bodies are not feedback.
func (s *Service) PRFeedback(ctx context.Context, upstream string, number int, since string) ([]FeedbackItem, error) {
	rp, t, err := s.repoAPI(upstream)
	if err != nil {
		return nil, err
	}
	var after time.Time
	if since != "" {
		if after, err = time.Parse(time.RFC3339, since); err != nil {
			return nil, fmt.Errorf("feedback since %q: %w", since, err)
		}
	}
	newer := func(at string) bool {
		ts, err := time.Parse(time.RFC3339, at)
		return err == nil && ts.After(after)
	}
	q := url.Values{"per_page": {feedbackPage}}
	if since != "" {
		q.Set("since", since) // comments: updated at or after
	}
	var out []FeedbackItem

	var reviews []struct {
		User        ghUser `json:"user"`
		Body        string `json:"body"`
		State       string `json:"state"`
		HTMLURL     string `json:"html_url"`
		SubmittedAt string `json:"submitted_at"`
	}
	if _, err := s.api(ctx, t, http.MethodGet, fmt.Sprintf("%s/pulls/%d/reviews?per_page=%s", rp, number, feedbackPage), nil, &reviews); err != nil {
		return nil, err
	}
	for _, r := range reviews {
		state := strings.ToLower(r.State)
		body := strings.TrimSpace(r.Body)
		if !newer(r.SubmittedAt) || (state != "changes_requested" && !(state == "commented" && body != "")) {
			continue
		}
		out = append(out, FeedbackItem{Kind: "review", Author: r.User.Login, Bot: r.User.Type == "Bot", State: state, Body: body, URL: r.HTMLURL, At: r.SubmittedAt})
	}

	var inline []struct {
		User         ghUser `json:"user"`
		Body         string `json:"body"`
		Path         string `json:"path"`
		Line         *int   `json:"line"`
		OriginalLine *int   `json:"original_line"`
		HTMLURL      string `json:"html_url"`
		CreatedAt    string `json:"created_at"`
	}
	if _, err := s.api(ctx, t, http.MethodGet, fmt.Sprintf("%s/pulls/%d/comments?%s", rp, number, q.Encode()), nil, &inline); err != nil {
		return nil, err
	}
	for _, c := range inline {
		if !newer(c.CreatedAt) {
			continue
		}
		line := 0
		if l := cmp.Or(c.Line, c.OriginalLine); l != nil {
			line = *l
		}
		out = append(out, FeedbackItem{Kind: "inline", Author: c.User.Login, Bot: c.User.Type == "Bot", Path: c.Path, Line: line,
			Body: strings.TrimSpace(c.Body), URL: c.HTMLURL, At: c.CreatedAt})
	}

	var comments []struct {
		User      ghUser `json:"user"`
		Body      string `json:"body"`
		HTMLURL   string `json:"html_url"`
		CreatedAt string `json:"created_at"`
	}
	if _, err := s.api(ctx, t, http.MethodGet, fmt.Sprintf("%s/issues/%d/comments?%s", rp, number, q.Encode()), nil, &comments); err != nil {
		return nil, err
	}
	for _, c := range comments {
		if newer(c.CreatedAt) && strings.TrimSpace(c.Body) != "" {
			out = append(out, FeedbackItem{Kind: "comment", Author: c.User.Login, Bot: c.User.Type == "Bot", Body: strings.TrimSpace(c.Body), URL: c.HTMLURL, At: c.CreatedAt})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At < out[j].At })
	return out, nil
}

// checksMatter reports whether a PR's checks can change what the merge
// watcher does with it. They cannot for a PR that is closed, a draft, in
// conflict, or one GitHub reports clean: mergeable with every check passed.
func checksMatter(pr PR) bool {
	return pr.State == "open" && pr.HeadSHA != "" && !pr.Draft && pr.MergeableState != "clean" && pr.MergeableState != "dirty"
}

// MergedPRs returns those of numbers that GitHub reports merged. It reads
// the recently updated closed PRs, a page of 100 at a time, instead of each
// PR: a PR not among the last few hundred closed counts as not merged.
func (s *Service) MergedPRs(ctx context.Context, upstream string, numbers []int) ([]int, error) {
	rp, t, err := s.repoAPI(upstream)
	if err != nil || len(numbers) == 0 {
		return nil, err
	}
	want := map[int]bool{}
	for _, n := range numbers {
		want[n] = true
	}
	var merged []int
	for page := 1; page <= mergedPRPages && len(want) > 0; page++ {
		var closed []struct {
			Number   int     `json:"number"`
			MergedAt *string `json:"merged_at"`
		}
		q := url.Values{"state": {"closed"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		if _, err := s.api(ctx, t, http.MethodGet, rp+"/pulls?"+q.Encode(), nil, &closed); err != nil {
			return nil, err
		}
		for _, c := range closed {
			if want[c.Number] {
				delete(want, c.Number)
				if c.MergedAt != nil {
					merged = append(merged, c.Number)
				}
			}
		}
		if len(closed) < 100 {
			break
		}
	}
	return merged, nil
}

// mergedPRPages bounds MergedPRs to the last 300 closed PRs.
const mergedPRPages = 3

// checks combines the check runs and commit statuses on sha. hidden is true
// when the token may not read check runs; only the statuses count then.
func (s *Service) checks(ctx context.Context, t, rp, sha string) (state, detail string, hidden bool, err error) {
	var runs struct {
		Runs []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	var comb struct {
		State    string `json:"state"`
		Statuses []struct {
			Context string `json:"context"`
			State   string `json:"state"`
		} `json:"statuses"`
	}
	// The two reads are independent; run them together.
	statusErr := make(chan error, 1)
	go func() {
		_, err := s.api(ctx, t, http.MethodGet, rp+"/commits/"+url.PathEscape(sha)+"/status", nil, &comb)
		statusErr <- err
	}()
	var runsErr error
	runsKey := tokenKey(t) + " " + rp
	if hidden = s.answers.runsHidden(runsKey, false); !hidden {
		_, runsErr = s.api(ctx, t, http.MethodGet, rp+"/commits/"+url.PathEscape(sha)+"/check-runs?per_page=100", nil, &runs)
	}
	if err := <-statusErr; err != nil {
		return "", "", false, fmt.Errorf("read commit statuses (the token needs Commit statuses: read): %w", err)
	}
	var ae *apiError
	if errors.As(runsErr, &ae) && ae.Status == http.StatusForbidden && IsPermanent(runsErr) {
		// A fine-grained token cannot be given Checks: read.
		hidden, runsErr = s.answers.runsHidden(runsKey, true), nil
	}
	if runsErr != nil {
		return "", "", false, fmt.Errorf("read check runs (check that the token has access to this repository): %w", runsErr)
	}
	var failed, pending []string
	for _, r := range runs.Runs {
		switch {
		case r.Status != "completed":
			pending = append(pending, r.Name)
		case r.Conclusion == "success" || r.Conclusion == "neutral" || r.Conclusion == "skipped":
		default:
			failed = append(failed, r.Name+" ("+r.Conclusion+")")
		}
	}
	for _, st := range comb.Statuses {
		switch st.State {
		case "pending":
			pending = append(pending, st.Context)
		case "failure", "error":
			failed = append(failed, st.Context+" ("+st.State+")")
		}
	}
	switch {
	case len(failed) > 0:
		return "failure", strings.Join(failed, ", "), hidden, nil
	case len(pending) > 0:
		return "pending", strings.Join(pending, ", "), hidden, nil
	case len(runs.Runs) == 0 && len(comb.Statuses) == 0:
		return "none", "", hidden, nil
	}
	return "success", "", hidden, nil
}

// reachReason says why git could not reach upstream, in git's own words
// without the command line, or in plain words when GitHub refused access.
func (s *Service) reachReason(upstream string, err error) string {
	why := err.Error()
	// git's first fatal line says what went wrong; later ones are generic.
	if _, rest, ok := strings.Cut(why, "fatal: "); ok {
		why, _, _ = strings.Cut(rest, "\n")
		why = strings.TrimSpace(why)
	}
	if _, _, gh := ParseGitHub(upstream); !gh {
		return why
	}
	for _, denied := range []string{"could not read username", "authentication failed", "not found", "403"} {
		if strings.Contains(strings.ToLower(why), denied) {
			if s.token() == "" {
				return "GitHub refused access: the repository is private or does not exist, and no GitHub token is set (add one on Agents and settings)"
			}
			return "GitHub refused access: the token cannot read this repository, or it does not exist"
		}
	}
	return why
}

// MergePR merges a factory PR whose head is still sha.
func (s *Service) MergePR(ctx context.Context, upstream string, number int, sha, method, title string) (PR, error) {
	if !slices.Contains(config.MergeMethods, method) {
		return PR{}, fmt.Errorf("bad merge method %q", method)
	}
	if !fullSHARe.MatchString(sha) {
		return PR{}, errors.New("merge needs the full pushed commit")
	}
	rp, t, err := s.repoAPI(upstream)
	if err != nil {
		return PR{}, err
	}
	var p ghPull
	if _, err := s.api(ctx, t, http.MethodGet, fmt.Sprintf("%s/pulls/%d", rp, number), nil, &p); err != nil {
		return PR{}, err
	}
	if !p.ours() {
		return PR{}, fmt.Errorf("refusing to merge PR #%d: its head is not a factory/* branch of this repository", number)
	}
	body := map[string]any{"sha": sha, "merge_method": method}
	if title != "" && method == "squash" {
		body["commit_title"] = title
	}
	var res struct {
		Merged bool `json:"merged"`
	}
	if _, err := s.api(ctx, t, http.MethodPut, fmt.Sprintf("%s/pulls/%d/merge", rp, number), body, &res); err != nil {
		return PR{}, err
	}
	pr := p.pr()
	pr.Merged = res.Merged
	if res.Merged {
		pr.State = "closed"
	}
	return pr, nil
}

// CheckRemote tests that gitd can reach upstream, and for GitHub that the
// token may push to it.
func (s *Service) CheckRemote(ctx context.Context, upstream string) (RemoteCheck, error) {
	if err := validUpstream(upstream); err != nil {
		return RemoteCheck{}, err
	}
	var rc RemoteCheck
	o, r, gh := ParseGitHub(upstream)
	if gh && s.token() != "" {
		// The repository answer has the default branch and the push right,
		// so git need not list the remote too.
		rc.Repo = o + "/" + r
		rp, t, err := s.repoAPI(upstream)
		if err != nil {
			return rc, err
		}
		var repo struct {
			DefaultBranch string `json:"default_branch"`
			Permissions   struct {
				Push bool `json:"push"`
			} `json:"permissions"`
		}
		var ae *apiError
		if _, err := s.api(ctx, t, http.MethodGet, rp, nil, &repo); errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return rc, fmt.Errorf("cannot reach %s: GitHub refused access: the token cannot read this repository, or it does not exist", upstream)
		} else if err != nil {
			return rc, fmt.Errorf("read %s: %w", rc.Repo, err)
		}
		rc.DefaultBranch, rc.CanPush = repo.DefaultBranch, repo.Permissions.Push
	} else {
		if err := os.MkdirAll(s.Dir, 0o755); err != nil {
			return RemoteCheck{}, err
		}
		ref, err := s.remoteHead(ctx, s.Dir, upstream)
		if err != nil {
			return rc, fmt.Errorf("cannot reach %s: %s", upstream, s.reachReason(upstream, err))
		}
		rc.DefaultBranch = strings.TrimPrefix(ref, "refs/heads/")
		if !gh {
			rc.CanPush, rc.Detail = true, "reachable; push rights are checked on the first push"
			return rc, nil
		}
		return rc, PermanentError{"no GitHub token: add one on Agents and settings"}
	}
	if !rc.CanPush {
		rc.Detail = "the token cannot push to " + rc.Repo + ": give it Contents: read and write on this repository"
	} else {
		rc.Detail = "the token can push to " + rc.Repo
	}
	return rc, nil
}
