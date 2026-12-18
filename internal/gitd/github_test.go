package gitd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestParseGitHub(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/o/r.git":     "o/r",
		"https://github.com/o/r":         "o/r",
		"git@github.com:o/r.git":         "o/r",
		"ssh://git@github.com/o/my.repo": "o/my.repo",
		"https://gitlab.com/o/r.git":     "",
		"/mnt/source/r":                  "",
		"https://github.com/o/..":        "",
	} {
		o, r, ok := ParseGitHub(in)
		got := ""
		if ok {
			got = o + "/" + r
		}
		if got != want {
			t.Errorf("ParseGitHub(%q) = %q, want %q", in, got, want)
		}
	}
	if got := GitHubHTTPS("git@github.com:o/r.git"); got != "https://github.com/o/r.git" {
		t.Fatalf("GitHubHTTPS: %s", got)
	}
}

// fakeAPI is a tiny GitHub: one repo o/r with PRs and checks.
type fakeAPI struct {
	mu      sync.Mutex
	pulls   map[int]map[string]any
	merged  []map[string]any
	runs    []map[string]any
	runsErr string // check-runs answers 403 with this message
	auth    []string
	headRef string
	calls   map[string]int // "GET /path" -> requests, 304s included
	unmod   int            // answers sent as 304 Not Modified
	since   []string       // the since parameter of each comment read
	// PR 7's feedback.
	reviews, inline, comments []map[string]any
}

// count returns how many requests hit method and path since the last reset.
func (f *fakeAPI) count(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method+" "+path]
}

func (f *fakeAPI) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls, f.unmod = map[string]int{}, 0
}

func (f *fakeAPI) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(401)
			w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		p := r.URL.Path
		if f.calls == nil {
			f.calls = map[string]int{}
		}
		f.calls[r.Method+" "+p]++
		// GETs carry an ETag and honour If-None-Match, as GitHub does.
		send := func(v any) {
			b, _ := json.Marshal(v)
			if r.Method == "GET" {
				etag := fmt.Sprintf(`"%x"`, sha256.Sum256(b))
				if r.Header.Get("If-None-Match") == etag {
					f.unmod++
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", etag)
			}
			w.Write(b)
		}
		switch {
		case p == "/user":
			w.Header().Set("github-authentication-token-expiration", "2027-01-01 00:00:00 UTC")
			send(map[string]string{"login": "me"})
		case p == "/repos/o/r":
			send(map[string]any{"default_branch": "main", "permissions": map[string]bool{"push": true}})
		case p == "/repos/o/r/pulls" && r.Method == "GET" && r.URL.Query().Get("state") == "closed":
			var closed []any
			for n, pr := range f.pulls {
				if pr["state"] == "closed" {
					var at any
					if pr["merged"] == true {
						at = "2026-12-16T00:00:00Z"
					}
					closed = append(closed, map[string]any{"number": n, "merged_at": at})
				}
			}
			send(closed)
		case p == "/repos/o/r/pulls" && r.Method == "GET":
			if r.URL.Query().Get("head") != "o:factory/X-1" {
				t.Errorf("head filter %q", r.URL.Query().Get("head"))
			}
			var open []any
			for _, pr := range f.pulls {
				if pr["state"] == "open" {
					open = append(open, pr)
				}
			}
			send(open)
		case p == "/repos/o/r/pulls" && r.Method == "POST":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if pr := f.pulls[7]; pr != nil && pr["state"] == "open" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				send(map[string]string{"message": "Validation Failed"})
				return
			}
			pr := map[string]any{"number": 7, "html_url": "https://github.com/o/r/pull/7", "state": "open", "mergeable": true, "mergeable_state": "clean",
				"head": map[string]any{"ref": body["head"], "sha": strings.Repeat("a", 40), "repo": map[string]any{"full_name": "o/r"}},
				"base": map[string]any{"repo": map[string]any{"full_name": "o/r"}}, "title": body["title"]}
			f.pulls[7] = pr
			send(pr)
		case p == "/repos/o/r/pulls/7" && r.Method == "GET":
			pr := f.pulls[7]
			head := pr["head"].(map[string]any)
			ref := head["ref"]
			if f.headRef != "" {
				head["ref"] = f.headRef
			}
			send(pr)
			head["ref"] = ref
		case p == "/repos/o/r/pulls/7/merge":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.merged = append(f.merged, body)
			f.pulls[7]["merged"] = true
			f.pulls[7]["state"] = "closed"
			send(map[string]any{"merged": true})
		case p == "/repos/o/r/pulls/7/reviews":
			send(nonNilList(f.reviews))
		case p == "/repos/o/r/pulls/7/comments":
			f.since = append(f.since, r.URL.Query().Get("since"))
			send(nonNilList(f.inline))
		case p == "/repos/o/r/issues/7/comments":
			f.since = append(f.since, r.URL.Query().Get("since"))
			send(nonNilList(f.comments))
		case strings.HasSuffix(p, "/check-runs") && f.runsErr != "":
			w.WriteHeader(403)
			send(map[string]string{"message": f.runsErr})
		case strings.HasSuffix(p, "/check-runs"):
			send(map[string]any{"total_count": len(f.runs), "check_runs": f.runs})
		case strings.HasSuffix(p, "/status"):
			send(map[string]any{"state": "success", "statuses": []any{}})
		default:
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"Not Found"}`))
		}
	})
}

func TestIsPermanent(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&apiError{Status: 401, Message: "Bad credentials"}, true},
		{&apiError{Status: 403, Message: "Resource not accessible by personal access token"}, true},
		{&apiError{Status: 403, Message: "API rate limit exceeded for user"}, false},
		{&apiError{Status: 404}, true},
		{&apiError{Status: 502}, false},
		{fmt.Errorf("read: %w", &apiError{Status: 404}), true},
		{PermanentError{Msg: "no GitHub token"}, true},
		{errors.New("dial tcp: i/o timeout"), false},
	} {
		if got := IsPermanent(c.err); got != c.want {
			t.Errorf("IsPermanent(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestTokenAndPullRequests(t *testing.T) {
	ctx := context.Background()
	f := &fakeAPI{pulls: map[int]map[string]any{}}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	s := &Service{Dir: t.TempDir(), APIBase: srv.URL}

	if st, _ := s.TokenStatus(ctx); st.Set {
		t.Fatal("no token yet")
	}
	if _, err := s.SetToken(ctx, "bad"); err == nil || strings.Contains(err.Error(), "bad") && strings.Contains(err.Error(), "Bearer") {
		t.Fatalf("bad token: %v", err)
	}
	if _, err := os.Stat(s.tokenPath()); err == nil {
		t.Fatal("a refused token was stored")
	}
	st, err := s.SetToken(ctx, "good")
	if err != nil || st.Login != "me" || st.Expires == "" {
		t.Fatalf("set token: %+v %v", st, err)
	}
	fi, err := os.Stat(s.tokenPath())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file mode: %v %v", fi, err)
	}
	if di, _ := os.Stat(filepath.Dir(s.tokenPath())); di.Mode().Perm() != 0o700 {
		t.Fatalf("token dir mode %v", di.Mode())
	}
	// The status answer over the socket never carries the token.
	resp := s.Handle(ctx, Request{Op: "token_status"})
	if b, _ := json.Marshal(resp); strings.Contains(string(b), "good") {
		t.Fatalf("token leaked: %s", b)
	}
	// git gets the token through its environment only for github.com.
	if env := strings.Join(s.env("https://github.com/o/r.git"), " "); !strings.Contains(env, "extraheader") {
		t.Fatalf("no auth header for GitHub: %s", env)
	}
	if env := strings.Join(s.env("/mnt/source/r"), " "); strings.Contains(env, "extraheader") {
		t.Fatalf("auth header for a local path: %s", env)
	}

	up := "https://github.com/o/r.git"
	if _, err := s.OpenPR(ctx, up, "main", "main", "t", "b"); err == nil {
		t.Fatal("opened a PR from a non-factory branch")
	}
	f.reset()
	pr, err := s.OpenPR(ctx, up, "factory/X-1", "main", "X-1: title", "body")
	if err != nil || pr.Number != 7 || f.count("GET", "/repos/o/r/pulls") != 0 {
		t.Fatalf("open: %+v %v (%d lists)", pr, err, f.count("GET", "/repos/o/r/pulls"))
	}
	// A re-push finds the open PR after GitHub refuses a second one.
	if pr, err = s.OpenPR(ctx, up, "factory/X-1", "main", "X-1: title", "body"); err != nil || pr.Number != 7 {
		t.Fatalf("re-open: %+v %v", pr, err)
	}
	if rc, err := s.CheckRemote(ctx, up); err != nil || rc.DefaultBranch != "main" || !rc.CanPush {
		t.Fatalf("check remote with a token: %+v %v", rc, err)
	}

	// GitHub's clean merge state means every check passed: no check reads.
	f.reset()
	if pr, _ = s.GetPR(ctx, up, 7, true); pr.Checks != "" || f.count("GET", "/repos/o/r/commits/"+strings.Repeat("a", 40)+"/status") != 0 {
		t.Fatalf("clean PR read its checks: %+v", pr)
	}
	f.mu.Lock()
	f.pulls[7]["mergeable_state"] = "unstable"
	f.mu.Unlock()

	f.runs = []map[string]any{{"name": "ci", "status": "in_progress", "conclusion": nil}}
	if pr, _ = s.GetPR(ctx, up, 7, true); pr.Checks != "pending" || pr.ChecksDetail != "ci" {
		t.Fatalf("pending: %+v", pr)
	}
	f.runs = []map[string]any{{"name": "ci", "status": "completed", "conclusion": "failure"}}
	if pr, _ = s.GetPR(ctx, up, 7, true); pr.Checks != "failure" {
		t.Fatalf("failure: %+v", pr)
	}
	f.runs = []map[string]any{{"name": "ci", "status": "completed", "conclusion": "success"}}
	if pr, _ = s.GetPR(ctx, up, 7, true); pr.Checks != "success" {
		t.Fatalf("success: %+v", pr)
	}
	// Unchanged answers come back as 304s, free of the rate limit.
	f.reset()
	s.GetPR(ctx, up, 7, true)
	if f.unmod != 3 {
		t.Fatalf("want the pull, status and check runs unchanged (3 x 304), got %d", f.unmod)
	}
	// A fine-grained token cannot read check runs: count the statuses only,
	// and stop asking for check runs for a while.
	f.runsErr = "Resource not accessible by personal access token"
	runsPath := "/repos/o/r/commits/" + strings.Repeat("a", 40) + "/check-runs"
	if pr, err = s.GetPR(ctx, up, 7, true); err != nil || pr.Checks != "none" || !pr.CheckRunsHidden {
		t.Fatalf("check runs hidden: %+v %v", pr, err)
	}
	f.reset()
	if pr, err = s.GetPR(ctx, up, 7, true); err != nil || !pr.CheckRunsHidden || f.count("GET", runsPath) != 0 {
		t.Fatalf("asked for hidden check runs again: %+v %v", pr, err)
	}
	s.answers = answerCache{} // forget, as an hour later
	// A rate limit is an error, and not a permanent one.
	f.runsErr = "You have exceeded a secondary rate limit"
	if _, err = s.GetPR(ctx, up, 7, true); err == nil || IsPermanent(err) {
		t.Fatalf("rate limit: %v (permanent %v)", err, IsPermanent(err))
	}
	f.runsErr = ""
	if pr, _ = s.GetPR(ctx, up, 7, true); pr.CheckRunsHidden {
		t.Fatalf("hidden with readable check runs: %+v", pr)
	}

	sha := strings.Repeat("a", 40)
	f.headRef = "feature/hand-made"
	if _, err := s.MergePR(ctx, up, 7, sha, "squash", "X-1: title (#7)"); err == nil {
		t.Fatal("merged a PR whose head is not a factory branch")
	}
	f.headRef = ""
	if _, err := s.MergePR(ctx, up, 7, sha, "octopus", ""); err == nil {
		t.Fatal("accepted a bad merge method")
	}
	pr, err = s.MergePR(ctx, up, 7, sha, "squash", "X-1: title (#7)")
	if err != nil || !pr.Merged {
		t.Fatalf("merge: %+v %v", pr, err)
	}
	if len(f.merged) != 1 || f.merged[0]["sha"] != sha || f.merged[0]["merge_method"] != "squash" {
		t.Fatalf("merge request %+v", f.merged)
	}
	if got, err := s.MergedPRs(ctx, up, []int{7, 8}); err != nil || len(got) != 1 || got[0] != 7 {
		t.Fatalf("merged PRs: %v %v", got, err)
	}

	if err := s.ClearToken(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPR(ctx, up, 7, true); err == nil || !strings.Contains(err.Error(), "no GitHub token") {
		t.Fatalf("after clear: %v", err)
	}
}

// A remote git cannot reach is reported in git's words, without the git
// command line; GitHub's refusal is reported in plain words.
func TestReachReason(t *testing.T) {
	s := &Service{Dir: t.TempDir()}
	_, err := s.CheckRemote(context.Background(), filepath.Join(t.TempDir(), "missing"))
	if err == nil || strings.Contains(err.Error(), "ls-remote") || !strings.Contains(err.Error(), "does not appear to be a git repository") {
		t.Fatalf("local: %v", err)
	}
	gitErr := errors.New("git -c core.hooksPath=/dev/null ls-remote --symref -- https://github.com/o/r.git HEAD: exit status 128: fatal: could not read Username for 'https://github.com': terminal prompts disabled")
	if got := s.reachReason("https://github.com/o/r.git", gitErr); !strings.Contains(got, "no GitHub token is set") {
		t.Fatalf("github, no token: %s", got)
	}
}

func nonNilList(l []map[string]any) []map[string]any {
	if l == nil {
		return []map[string]any{}
	}
	return l
}

func TestPRFeedback(t *testing.T) {
	ctx := context.Background()
	f := &fakeAPI{pulls: map[int]map[string]any{}}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	s := &Service{Dir: t.TempDir(), APIBase: srv.URL}
	if _, err := s.SetToken(ctx, "good"); err != nil {
		t.Fatal(err)
	}
	up := "https://github.com/o/r.git"
	user := func(login, typ string) map[string]any { return map[string]any{"login": login, "type": typ} }
	f.reviews = []map[string]any{
		{"user": user("ana", "User"), "state": "APPROVED", "body": "ship it", "submitted_at": "2026-12-18T10:05:00Z"},
		{"user": user("ana", "User"), "state": "CHANGES_REQUESTED", "body": "Handle the empty title.", "html_url": "u1", "submitted_at": "2026-12-18T10:04:00Z"},
		{"user": user("ana", "User"), "state": "COMMENTED", "body": "", "submitted_at": "2026-12-18T10:03:00Z"},
		{"user": user("bo", "User"), "state": "CHANGES_REQUESTED", "body": "old", "submitted_at": "2026-12-18T09:00:00Z"},
	}
	f.inline = []map[string]any{
		{"user": user("ana", "User"), "body": "Off by one here.", "path": "src/a.js", "line": 12, "html_url": "u2", "created_at": "2026-12-18T10:03:00Z"},
		{"user": user("ana", "User"), "body": "outdated", "path": "src/b.js", "line": nil, "original_line": 4, "html_url": "u3", "created_at": "2026-12-18T10:02:00Z"},
	}
	f.comments = []map[string]any{
		{"user": user("coderabbit", "Bot"), "body": "Summary...", "html_url": "u4", "created_at": "2026-12-18T10:06:00Z"},
		{"user": user("ana", "User"), "body": "   ", "created_at": "2026-12-18T10:07:00Z"},
	}
	items, err := s.PRFeedback(ctx, up, 7, "2026-12-18T10:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, fmt.Sprintf("%s %s %v %s %s:%d %s", it.Kind, it.Author, it.Bot, it.State, it.Path, it.Line, it.Body))
	}
	want := []string{
		"inline ana false  src/b.js:4 outdated",
		"inline ana false  src/a.js:12 Off by one here.",
		"review ana false changes_requested :0 Handle the empty title.",
		"comment coderabbit true  :0 Summary...",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("feedback:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(f.since) != 2 || f.since[0] != "2026-12-18T10:00:00Z" || f.since[1] != "2026-12-18T10:00:00Z" {
		t.Fatalf("comment reads must pass since, so a long PR's newest comments are on the page: %v", f.since)
	}
	// Unchanged answers come back as 304s, which GitHub does not count.
	f.reset()
	if _, err := s.PRFeedback(ctx, up, 7, "2026-12-18T10:00:00Z"); err != nil || f.unmod != 3 {
		t.Fatalf("second read: %v, %d not-modified", err, f.unmod)
	}
	if _, err := s.PRFeedback(ctx, up, 7, "yesterday"); err == nil {
		t.Fatal("a bad since was accepted")
	}
	if all, _ := s.PRFeedback(ctx, up, 7, ""); len(all) != 5 {
		t.Fatalf("all feedback: %d items", len(all))
	}
}
