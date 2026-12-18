package engine

// GitHub: connecting a project, opening pull requests, and the merge watcher
// for auto-merge and dark factory mode (docs/github.md). Every GitHub call
// goes through gitd, which alone holds the token.

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"thefactory/internal/board"
	"thefactory/internal/gitd"
	"thefactory/internal/store"
)

// RemoteView says where a project's pushes go and what it could connect to.
type RemoteView struct {
	Upstream   string           `json:"upstream"`    // what the factory fetches from and pushes to
	Kind       string           `json:"kind"`        // folder | github | other
	SourcePath string           `json:"source_path"` // the mounted folder, if the project came from one
	OriginURL  string           `json:"origin_url"`  // the folder's origin, read from its .git/config
	ConnectURL string           `json:"connect_url"` // origin as the HTTPS URL to connect, when it is on GitHub
	Token      gitd.TokenStatus `json:"token"`
	CanMerge   bool             `json:"can_merge"`  // the factory can open and merge PRs here
	CantMerge  string           `json:"cant_merge"` // why it cannot, when CanMerge is false
}

// Remote describes the project's remote.
func (e *Engine) Remote(ctx context.Context, projectID int64) (*RemoteView, error) {
	p, err := e.Store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	v := &RemoteView{Upstream: e.wsProject(p).Upstream, SourcePath: p.SourcePath, Kind: remoteKind(p)}
	if p.SourcePath != "" {
		v.OriginURL = originURL(p.SourcePath)
		if isGitHub(v.OriginURL) {
			v.ConnectURL = gitd.GitHubHTTPS(v.OriginURL)
		}
	}
	v.Token, err = e.Pusher.TokenStatus(ctx)
	if err != nil {
		v.Token.Error = err.Error()
	}
	v.CantMerge = cantMerge(v.Kind, v.Token)
	v.CanMerge = v.CantMerge == ""
	return v, nil
}

// remoteKind is where a project pushes: its source folder, GitHub, or
// another remote.
func remoteKind(p *store.Project) string {
	switch {
	case p.RepoURL == "":
		return "folder"
	case isGitHub(p.RepoURL):
		return "github"
	}
	return "other"
}

// cantMerge says why the factory cannot open and merge pull requests for a
// remote of this kind with this token; "" means it can. Auto-merge and dark
// factory mode need it (docs/github.md).
func cantMerge(kind string, tok gitd.TokenStatus) string {
	switch {
	case kind == "folder":
		return "this project pushes to its local folder: connect the GitHub remote in Project setup › Remote"
	case kind != "github":
		return "the factory merges only on GitHub"
	case !tok.Set:
		return "there is no GitHub token: add one on Agents and settings"
	case tok.Error != "":
		return "the GitHub token does not work (" + tok.Error + "): replace it on Agents and settings"
	}
	return ""
}

// mergeBlocker is cantMerge for a project, reading the token's state from gitd.
func (e *Engine) mergeBlocker(ctx context.Context, p *store.Project) string {
	kind := remoteKind(p)
	if kind != "github" {
		return cantMerge(kind, gitd.TokenStatus{})
	}
	tok, err := e.Pusher.TokenStatus(ctx)
	if err != nil {
		tok.Error = err.Error()
	}
	return cantMerge(kind, tok)
}

func isGitHub(u string) bool { _, _, ok := gitd.ParseGitHub(u); return ok }

// githubRepo is owner/name of the GitHub repo PRs go to: the project's
// remote, or for a folder project the folder's origin.
func githubRepo(p *store.Project) string {
	u := p.RepoURL
	if u == "" && p.SourcePath != "" {
		u = originURL(p.SourcePath)
	}
	return repoName(u)
}

// repoName is owner/name of a GitHub URL, or "".
func repoName(u string) string {
	if o, r, ok := gitd.ParseGitHub(u); ok {
		return o + "/" + r
	}
	return ""
}

// originURL reads remote "origin"'s url from a repo's git config without
// running git (the folder belongs to the host user). Empty when unknown.
func originURL(dir string) string {
	gd, ok := resolveGitDir(dir)
	if !ok {
		return ""
	}
	// A linked worktree keeps its config in the common dir, the last of refDirs.
	dirs := refDirs(gd)
	f, err := os.Open(filepath.Join(dirs[len(dirs)-1], "config"))
	if err != nil {
		return ""
	}
	defer f.Close()
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "[") {
			in = strings.EqualFold(strings.Join(strings.Fields(l), " "), `[remote "origin"]`)
			continue
		}
		if k, v, ok := strings.Cut(l, "="); in && ok && strings.EqualFold(strings.TrimSpace(k), "url") {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// TestRemote checks that gitd can reach u (normalized to HTTPS for GitHub)
// and that the token may push there.
func (e *Engine) TestRemote(ctx context.Context, projectID int64, u string) (*gitd.RemoteCheck, error) {
	if _, err := e.Store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	_, rc, err := e.checkRemoteURL(ctx, u)
	if err != nil {
		return nil, err
	}
	return &rc, nil
}

// checkRemoteURL normalizes a remote URL (GitHub becomes HTTPS, which the
// token authenticates) and asks gitd to reach it.
func (e *Engine) checkRemoteURL(ctx context.Context, raw string) (string, gitd.RemoteCheck, error) {
	u := gitd.GitHubHTTPS(strings.TrimSpace(raw))
	if u == "" {
		return "", gitd.RemoteCheck{}, invalid("give the remote URL")
	}
	rc, err := e.Pusher.CheckRemote(ctx, u)
	if err != nil {
		return u, rc, invalid("%v", err)
	}
	return u, rc, nil
}

func (e *Engine) GitHubToken(ctx context.Context) (gitd.TokenStatus, error) {
	return e.Pusher.TokenStatus(ctx)
}

func (e *Engine) SetGitHubToken(ctx context.Context, token string) (gitd.TokenStatus, error) {
	st, err := e.Pusher.SetToken(ctx, token)
	if err != nil {
		return st, invalid("%v", err)
	}
	return st, nil
}

func (e *Engine) ClearGitHubToken(ctx context.Context) error { return e.Pusher.ClearToken(ctx) }

// ---------------------------------------------------------------- PRs

func prTitle(c *store.Card) string { return c.Key + ": " + c.Title }

// prBody is the PR description, written by fixed code from the card.
func (e *Engine) prBody(ctx context.Context, c *store.Card) string {
	var b strings.Builder
	if d := strings.TrimSpace(c.Description); d != "" {
		b.WriteString(d + "\n\n")
	}
	if len(c.AC) > 0 {
		b.WriteString("## Acceptance criteria\n\n")
		for _, a := range c.AC {
			fmt.Fprintf(&b, "- **%s** Given %s, when %s, then %s\n", a.Key, a.Given, a.When, a.Then)
		}
		b.WriteString("\n")
	}
	if c.RiskTier != "" {
		fmt.Fprintf(&b, "## Risk: %s\n\n", c.RiskTier)
		for _, r := range c.RiskReasons {
			b.WriteString("- " + r + "\n")
		}
		b.WriteString("\n")
	}
	if a, err := e.Store.LatestArtifact(ctx, c.ID, "review"); err == nil && a != nil {
		var r reviewOut
		if json.Unmarshal(a.Blob, &r) == nil && r.Summary != "" {
			fmt.Fprintf(&b, "## Review (%s)\n\n%s\n\n", r.Verdict, r.Summary)
		}
	}
	fmt.Fprintf(&b, "---\nBuilt by thefactory from card %s.\n", c.Key)
	return b.String()
}

// CardPR is the link to open a card's pull request by hand. The card itself
// carries its PR number, URL and merge state.
type CardPR struct {
	CompareURL string `json:"compare_url"` // pre-filled "open a pull request" page; empty when there is a PR or no GitHub repo
}

// refPath escapes a branch name for a URL path, keeping its slashes.
func refPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, x := range parts {
		parts[i] = url.PathEscape(x)
	}
	return strings.Join(parts, "/")
}

// maxCompareBody keeps the pre-filled link under GitHub's URL limit.
const maxCompareBody = 5000

// CardPRView returns the link to open the card's PR.
func (e *Engine) CardPRView(ctx context.Context, id int64) (*CardPR, error) {
	c, p, err := e.cardAndProject(ctx, id)
	if err != nil {
		return nil, err
	}
	v := &CardPR{}
	if repo := githubRepo(p); c.PRNumber == 0 && repo != "" && c.PushedSHA != "" {
		body := e.prBody(ctx, c)
		if len(body) > maxCompareBody {
			body = body[:maxCompareBody] + "\n\n…(cut; see card " + c.Key + " for the rest)"
		}
		q := url.Values{"quick_pull": {"1"}, "title": {prTitle(c)}, "body": {body}}
		v.CompareURL = fmt.Sprintf("https://github.com/%s/compare/%s...%s?%s", repo,
			refPath(p.DefaultBranch), refPath(c.Branch), q.Encode())
	}
	return v, nil
}

// autoMergeReason says why the factory merges a card's PR; "" means it does not.
func autoMergeReason(p *store.Project, c *store.Card) string {
	switch {
	case p.Settings.DarkFactory:
		return "dark factory mode"
	case p.Settings.AutoMergeLow && c.RiskTier == board.TierLow:
		return "auto-merge for low tier"
	}
	return ""
}

// upperFirst capitalizes an ASCII sentence start, such as an autoMergeReason.
func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// openPR opens (or finds) the PR for a card just pushed to GitHub, decides
// whether the factory merges it, and posts the push note, which starts with
// pushed. It never fails the push: a PR that cannot be opened leaves a note
// and the link to open it by hand. The caller holds the card lock and saves
// the card.
func (e *Engine) openPR(ctx context.Context, c *store.Card, p *store.Project, pushed string) {
	prev := c.PRNumber
	c.PRNumber, c.PRURL, c.AutoMerge, c.MergeWaitSince = 0, "", false, 0
	st, err := e.Pusher.TokenStatus(ctx)
	if err != nil || !st.Set {
		msg := pushed + "\nOpen the pull request with the button on the card."
		if autoMergeReason(p, c) != "" {
			msg += " There is no GitHub token, so the factory cannot open or merge it: add one on Agents and settings."
		}
		e.note(ctx, c.ID, "system", "note", msg)
		return
	}
	up := e.wsProject(p).Upstream
	verb := "Opened"
	var pr gitd.PR
	if prev > 0 {
		// A re-push after a rebase or rework: the open PR follows the branch.
		if pr, err = e.Pusher.GetPR(ctx, up, prev, false); err == nil && pr.State == "open" {
			verb = "Updated"
		}
	}
	if verb == "Opened" {
		pr, err = e.Pusher.OpenPR(ctx, up, c.Branch, p.DefaultBranch, prTitle(c), e.prBody(ctx, c))
	}
	if err != nil {
		e.note(ctx, c.ID, "system", "note", pushed+"\nCould not open the pull request: "+err.Error()+". Open it with the button on the card.")
		return
	}
	c.PRNumber, c.PRURL = pr.Number, pr.URL
	if c.FeedbackSeenAt == "" {
		c.FeedbackSeenAt = feedbackStart()
	}
	why := autoMergeReason(p, c)
	c.AutoMerge = why != ""
	msg := fmt.Sprintf("%s\n%s pull request #%d: %s", pushed, verb, pr.Number, pr.URL)
	if c.AutoMerge {
		msg += fmt.Sprintf("\nThe factory merges it when GitHub's checks pass (%s).", why)
	} else {
		msg += "\nMerge it on GitHub when you are happy with it."
	}
	e.note(ctx, c.ID, "system", "note", msg)
}

// ---------------------------------------------------------------- merge watcher

// mergeWaitLimit is how long the watcher waits for checks before asking.
const mergeWaitLimit = 6 * time.Hour

func (e *Engine) mergeWatcher(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		e.watchMerges(ctx)
	}
}

// watchMerges takes one look at every auto-merge PR, as work of its project
// so a project removal waits for it.
func (e *Engine) watchMerges(ctx context.Context) {
	cards, err := e.Store.AutoMergeCards(ctx)
	if err != nil {
		e.Log.Error("merge watcher", "err", err)
		return
	}
	projects := map[int64]*store.Project{}
	synced := map[int64]error{} // one fetch per project per pass, when a PR is about to merge
	for _, c := range cards {
		pctx, done, ok := e.beginProjectWork(c.ProjectID)
		if !ok {
			continue
		}
		p := projects[c.ProjectID]
		if p == nil {
			if p, err = e.Store.GetProject(pctx, c.ProjectID); err == nil {
				projects[c.ProjectID] = p
			}
		}
		if err == nil {
			err = e.watchMerge(pctx, p, c, synced)
		}
		done()
		if err != nil && ctx.Err() == nil {
			e.Log.Error("merge watcher", "card", c.Key, "err", err)
		}
	}
}

// watchMerge decides, for one auto-merge card, to wait, merge or ask. It
// reads GitHub before taking the card lock, then checks the card has not
// changed meanwhile.
func (e *Engine) watchMerge(ctx context.Context, p *store.Project, seen *store.Card, synced map[int64]error) error {
	up := e.wsProject(p).Upstream
	if e.isRefreshing(seen.ID) {
		return nil
	}
	pr, prErr := e.Pusher.GetPR(ctx, up, seen.PRNumber, true)
	var syncErr error
	if prErr == nil && pr.State == "open" && pr.MergeableState == "clean" {
		// About to merge: fetch (once per project per pass), so the
		// base-moved check below sees the default branch as it is now.
		var done bool
		if syncErr, done = synced[p.ID]; !done {
			_, syncErr = e.sync(ctx, p)
			synced[p.ID] = syncErr
		}
	}
	unlock := e.lockCard(seen.ID)
	defer unlock()
	c, err := e.Store.GetCard(ctx, seen.ID)
	if err != nil {
		return err
	}
	if c.Column != board.Done || c.Merged || !c.AutoMerge || c.PRNumber != seen.PRNumber || c.PushedSHA != seen.PushedSHA {
		return nil
	}
	if syncErr != nil {
		return e.mergeWait(ctx, c, "could not fetch the default branch: "+syncErr.Error())
	}
	if prErr != nil {
		if gitd.IsPermanent(prErr) {
			// A token or access problem: waiting would hide it.
			return e.mergeBlocked(ctx, c, "GitHub could not be read: "+prErr.Error())
		}
		return e.mergeWait(ctx, c, "GitHub could not be read: "+prErr.Error())
	}
	switch {
	case pr.Merged:
		e.note(ctx, c.ID, "system", "note", fmt.Sprintf("Pull request #%d was merged on GitHub.", pr.Number))
		return e.setMerged(ctx, c)
	case pr.State == "closed":
		c.AutoMerge, c.MergeWaitSince = false, 0
		e.note(ctx, c.ID, "system", "note", fmt.Sprintf("Pull request #%d was closed without merging; the factory stopped watching it. Mark the card merged if the work is no longer needed.", pr.Number))
		return e.saveCard(ctx, c)
	case pr.HeadSHA != c.PushedSHA:
		return e.mergeBlocked(ctx, c, fmt.Sprintf("the branch on GitHub (%s) is not the commit the factory pushed (%s), so the factory will not merge it", short(pr.HeadSHA), short(c.PushedSHA)))
	case pr.Draft:
		return e.mergeBlocked(ctx, c, "the pull request is a draft")
	case pr.Checks == "failure":
		return e.mergeBlocked(ctx, c, "checks failed on GitHub: "+pr.ChecksDetail)
	case pr.Checks == "pending":
		return e.mergeWait(ctx, c, "checks still running: "+pr.ChecksDetail)
	case pr.Mergeable == nil || pr.MergeableState == "unknown" || pr.MergeableState == "":
		return e.mergeWait(ctx, c, "GitHub is still working out whether it can merge")
	case pr.MergeableState == "dirty":
		return e.autoRefresh(ctx, c, "the branch conflicts with "+p.DefaultBranch)
	case pr.MergeableState == "behind":
		return e.autoRefresh(ctx, c, "branch protection needs the branch up to date with "+p.DefaultBranch)
	case pr.MergeableState == "blocked":
		return e.mergeBlocked(ctx, c, "branch protection blocks the merge (a required review or check)")
	case pr.MergeableState == "unstable" && pr.CheckRunsHidden:
		// GitHub's merge state is the only view of the check runs then.
		return e.mergeWait(ctx, c, "GitHub reports a check failing or still running (the token cannot read check runs, so their names are not known)")
	}
	// Never merge a change tested only against an older default branch:
	// rebase and test it again first (docs/github.md › Keeping the branch current).
	if e.baseMoved(ctx, p, c) {
		return e.autoRefresh(ctx, c, p.DefaultBranch+" moved since the push")
	}
	method := e.projectConfig(p, e.WS.RepoPath(p.Name)).Merge.Method
	merged, err := e.Pusher.MergePR(ctx, up, pr.Number, c.PushedSHA, method, fmt.Sprintf("%s (#%d)", prTitle(c), pr.Number))
	if err != nil {
		return e.mergeBlocked(ctx, c, "GitHub refused the merge: "+err.Error())
	}
	if !merged.Merged {
		return e.mergeWait(ctx, c, "GitHub accepted the merge but has not finished it")
	}
	delete(synced, p.ID) // the default branch just moved: the next card in this pass fetches again
	e.note(ctx, c.ID, "system", "note", fmt.Sprintf("Merged pull request #%d (%s, %s).", pr.Number, method, cmp.Or(autoMergeReason(p, c), "auto-merge")))
	return e.setMerged(ctx, c)
}

func short(sha string) string { return sha[:min(12, len(sha))] }

// mergeWait keeps waiting, up to mergeWaitLimit, then asks the human.
func (e *Engine) mergeWait(ctx context.Context, c *store.Card, why string) error {
	now := store.Now()
	if c.MergeWaitSince == 0 {
		c.MergeWaitSince = now
		return e.saveCard(ctx, c)
	}
	if time.Duration(now-c.MergeWaitSince)*time.Millisecond >= mergeWaitLimit {
		return e.mergeBlocked(ctx, c, fmt.Sprintf("waited %s: %s", mergeWaitLimit, why))
	}
	return nil
}

// mergeBlocked sends an auto-merge card to Needs you. The caller holds the lock.
func (e *Engine) mergeBlocked(ctx context.Context, c *store.Card, why string) error {
	c.MergeWaitSince = 0
	return e.escalate(ctx, c, "merge_blocked", board.Done, fmt.Sprintf("Cannot merge PR #%d: %s", c.PRNumber, why),
		map[string]any{"pr_number": c.PRNumber, "pr_url": c.PRURL, "reason": why})
}

// mergedPRs asks GitHub, in one call for the project, which of the cards'
// PRs merged. GitHub knows about squash merges, which git ancestry cannot
// see. Empty when it cannot tell (not GitHub, no token, GitHub down); the
// caller then checks git.
func (e *Engine) mergedPRs(ctx context.Context, p *store.Project, cards []*store.Card) map[int]bool {
	var nums []int
	for _, c := range cards {
		if c.PRNumber > 0 {
			nums = append(nums, c.PRNumber)
		}
	}
	if len(nums) == 0 || remoteKind(p) != "github" {
		return nil
	}
	merged, err := e.Pusher.MergedPRs(ctx, e.wsProject(p).Upstream, nums)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			e.Log.Warn("merged check: read PRs", "project", p.Name, "err", err)
		}
		return nil
	}
	out := make(map[int]bool, len(merged))
	for _, n := range merged {
		out[n] = true
	}
	return out
}
