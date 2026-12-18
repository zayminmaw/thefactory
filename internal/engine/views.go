package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"thefactory/internal/board"
	"thefactory/internal/config"
	"thefactory/internal/gitd"
	"thefactory/internal/gitx"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

// ---- diff

type DiffView struct {
	Base  string          `json:"base"`
	Diff  string          `json:"diff"`
	Files []gitx.FileStat `json:"files"`
}

// CardDiff returns the card branch's diff against the base branch.
func (e *Engine) CardDiff(ctx context.Context, id int64) (*DiffView, error) {
	c, p, err := e.cardAndProject(ctx, id)
	if err != nil {
		return nil, err
	}
	wp := e.wsProject(p)
	v := &DiffView{Base: workspace.BaseRef(wp), Files: []gitx.FileStat{}}
	repo := e.WS.RepoPath(p.Name)
	br := workspace.Branch(c.Key)
	// for-each-ref exits 0 whether or not the branch exists, so an error is
	// a real git failure, not "no branch yet".
	ref := "refs/heads/" + br
	out, err := e.Runner.Git(ctx, repo, "for-each-ref", "--format=%(refname)", "--", ref)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(strings.Split(out, "\n"), ref) {
		return v, nil // the card has no branch yet
	}
	base := v.Base
	has, err := e.WS.HasCommits(ctx, wp)
	if err != nil {
		return nil, err
	}
	if !has {
		base = ""
	}
	if v.Diff, err = gitx.Diff(ctx, e.Runner, repo, base, br); err != nil {
		return nil, err
	}
	if v.Files, err = gitx.DiffStats(ctx, e.Runner, repo, base, br); err != nil {
		return nil, err
	}
	if v.Files == nil {
		v.Files = []gitx.FileStat{}
	}
	return v, nil
}

// ---- setup

type SetupView struct {
	Project       *store.Project    `json:"project"`
	Files         map[string]string `json:"files"`
	Onboarding    json.RawMessage   `json:"onboarding"`
	HooksFound    []string          `json:"hooks_found"`
	BaselineGreen bool              `json:"baseline_green"`
	BaselineLog   string            `json:"baseline_log"`
	SetupCardID   *int64            `json:"setup_card_id"`
	GateID        *int64            `json:"gate_id"`
}

func (e *Engine) Setup(ctx context.Context, projectID int64) (*SetupView, error) {
	p, err := e.Store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	files, err := e.Drafts(p)
	if err != nil {
		return nil, err
	}
	v := &SetupView{Project: p, Files: files, Onboarding: json.RawMessage("null"), HooksFound: p.Settings.HooksFound,
		BaselineGreen: p.Settings.BaselineGreen, BaselineLog: p.Settings.BaselineLog}
	if v.HooksFound == nil {
		v.HooksFound = []string{}
	}
	cards, err := e.Store.ListCards(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, c := range cards {
		if c.Kind != store.KindSetup {
			continue
		}
		id := c.ID
		v.SetupCardID = &id
		if a, err := e.Store.LatestArtifact(ctx, c.ID, "onboarding"); err == nil {
			v.Onboarding = a.Blob
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if g, err := e.Store.OpenGateForCard(ctx, c.ID); err == nil && g.Kind == "setup_approval" {
			gid := g.ID
			v.GateID = &gid
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	return v, nil
}

// ---- artifacts

// ArtifactFiles lists files under an artifact's folder (reports).
func ArtifactFiles(dir string) []string {
	out := []string{}
	if dir == "" {
		return out
	}
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || len(out) >= 500 {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, rel)
		return nil
	})
	sort.Strings(out)
	return out
}

// ---- settings

type SettingsPatch struct {
	Concurrency *struct {
		PerBackend int `json:"per_backend"`
		Build      int `json:"build"`
	} `json:"concurrency"`
	Models       map[string]map[string]string `json:"models"`
	Efforts      map[string]map[string]string `json:"efforts"`
	StallMinutes *int                         `json:"stall_minutes"`
	// DisabledBackends replaces the list of turned-off backends when present.
	DisabledBackends *[]string `json:"disabled_backends"`
	// Accounts replaces the account list and active account of each backend present.
	Accounts map[string]config.BackendAccounts `json:"accounts"`
}

func (e *Engine) PatchSettings(p SettingsPatch) (config.Settings, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.Settings
	if p.Concurrency != nil {
		if p.Concurrency.PerBackend < 1 || p.Concurrency.PerBackend > 8 || p.Concurrency.Build < 1 || p.Concurrency.Build > 8 {
			return s, invalid("concurrency must be 1-8")
		}
		s.Concurrency.PerBackend, s.Concurrency.Build = p.Concurrency.PerBackend, p.Concurrency.Build
	}
	for _, grid := range []map[string]map[string]string{p.Models, p.Efforts} {
		for b := range grid {
			if _, ok := e.Backends[b]; !ok {
				return s, invalid("unknown backend %s", b)
			}
		}
	}
	if p.Models != nil {
		s.Models = p.Models
	}
	if p.Efforts != nil {
		s.Efforts = p.Efforts
	}
	if err := s.Validate(); err != nil {
		return e.Settings, invalid("%s", err)
	}
	if p.DisabledBackends != nil {
		off := []string{}
		for _, b := range *p.DisabledBackends {
			if _, ok := e.Backends[b]; !ok {
				return s, invalid("unknown backend %s", b)
			}
			if !slices.Contains(off, b) {
				off = append(off, b)
			}
		}
		slices.Sort(off)
		s.DisabledBackends = off
	}
	if p.Accounts != nil {
		acc := maps.Clone(s.Accounts)
		if acc == nil {
			acc = map[string]config.BackendAccounts{}
		}
		for b, a := range p.Accounts {
			if _, ok := e.Backends[b]; !ok {
				return s, invalid("unknown backend %s", b)
			}
			if err := config.CheckAccounts(a); err != nil {
				return s, invalid("accounts.%s: %s", b, err)
			}
			if a.Active == config.DefaultAccount {
				a.Active = ""
			}
			a.Names = slices.Clone(a.Names)
			acc[b] = a
		}
		s.Accounts = acc
	}
	if p.StallMinutes != nil {
		if *p.StallMinutes < 1 {
			return s, invalid("stall_minutes must be at least 1")
		}
		s.StallMinutes = *p.StallMinutes
	}
	if e.SettingsPath != "" {
		if err := config.SaveSettings(e.SettingsPath, s); err != nil {
			return s, err
		}
	}
	prev := map[string]string{}
	for name := range e.Backends {
		prev[name] = e.Settings.Account(name)
	}
	e.Settings = s
	if changed := e.applyAccounts(prev); len(changed) > 0 {
		go e.RefreshBackends(e.life)
	}
	return s, nil
}

func (e *Engine) CheckBackend(ctx context.Context, name string) error {
	b, ok := e.Backends[name]
	if !ok {
		return invalid("unknown backend %s", name)
	}
	e.RefreshBackends(ctx)
	return b.Check(ctx, e.Settings.Model(name, "small"))
}

// ---- metrics

type WeeklyMetric struct {
	Week                string  `json:"week"`
	Done                int     `json:"done"`
	EscapeRate          float64 `json:"escape_rate"`
	FirstPassCIRate     float64 `json:"first_pass_ci_rate"`
	AvgFixerTries       float64 `json:"avg_fixer_tries"`
	FixerLimitShare     float64 `json:"fixer_limit_share"`
	ReviewRejectionRate float64 `json:"review_rejection_rate"`
	SpecRejectionRate   float64 `json:"spec_rejection_rate"`
	HumanWaitHours      float64 `json:"human_wait_hours"`
	LeadTimeHours       float64 `json:"lead_time_hours"`
	Runs                int     `json:"runs"`
	CostUSD             float64 `json:"cost_usd"`
}

type UsageRow struct {
	Role    string  `json:"role"`
	Backend string  `json:"backend"`
	Runs    int     `json:"runs"`
	CostUSD float64 `json:"cost_usd"`
	// PromptTokens sums every turn's prompt (new input, cache writes and
	// cache reads); OutputTokens includes thinking.
	PromptTokens int64 `json:"prompt_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	// AvgPeakContext is the mean of each run's largest prompt, over runs
	// that reported tokens.
	AvgPeakContext int64 `json:"avg_peak_context"`
}

type Metrics struct {
	Weeks []WeeklyMetric `json:"weeks"`
	Usage []UsageRow     `json:"usage"`
}

func weekStart(ms int64) string {
	t := time.UnixMilli(ms).UTC()
	wd := (int(t.Weekday()) + 6) % 7 // Monday=0
	return t.AddDate(0, 0, -wd).Format("2006-01-02")
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return math.Round(float64(a)/float64(b)*1000) / 1000
}

// Metrics computes the metrics in docs/metrics.md per week for the last 12 weeks.
func (e *Engine) Metrics(ctx context.Context, projectID int64) (*Metrics, error) {
	since := time.Now().AddDate(0, 0, -84).UnixMilli()
	cards, err := e.Store.ListCards(ctx, projectID)
	if err != nil {
		return nil, err
	}
	weeks := map[string]*WeeklyMetric{}
	get := func(ms int64) *WeeklyMetric {
		k := weekStart(ms)
		if weeks[k] == nil {
			weeks[k] = &WeeklyMetric{Week: k}
		}
		return weeks[k]
	}
	type agg struct {
		escapes, firstPass, fixerRuns, fixerLimit int
		lead                                      float64
	}
	aggs := map[string]*agg{}
	fixerRuns, err := e.Store.FixerRunCounts(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("metrics: fixer runs: %w", err)
	}
	var bugs []*store.Card
	for _, c := range cards {
		if c.Type == "bug" {
			bugs = append(bugs, c)
		}
	}
	for _, c := range cards {
		if c.Column != board.Done || c.DoneAt == nil || *c.DoneAt < since || c.PushedSHA == "" {
			continue
		}
		w := get(*c.DoneAt)
		a := aggs[w.Week]
		if a == nil {
			a = &agg{}
			aggs[w.Week] = a
		}
		w.Done++
		a.lead += float64(*c.DoneAt-c.CreatedAt) / 3.6e6
		a.fixerRuns += fixerRuns[c.ID]
		if fixerRuns[c.ID] == 0 {
			a.firstPass++
		}
		for _, o := range bugs {
			if o.CreatedAt > *c.DoneAt && (strings.Contains(o.Title, c.Key) || strings.Contains(o.Description, c.Key) || slices.Contains(o.Labels, "escape:"+c.Key)) {
				a.escapes++
				break
			}
		}
	}
	// Gates: fixer limit, spec rejections, human wait.
	waits := map[string][]float64{}
	err = e.queryEach(ctx, `SELECT kind, opened_at, decided_at FROM gates WHERE project_id=? AND opened_at>=?`, []any{projectID, since}, func(scan func(...any) error) error {
		var kind string
		var opened int64
		var decided *int64
		if err := scan(&kind, &opened, &decided); err != nil {
			return err
		}
		w := get(opened)
		if aggs[w.Week] == nil {
			aggs[w.Week] = &agg{}
		}
		switch kind {
		case "fixer_exhausted":
			aggs[w.Week].fixerLimit++
		case "spec_questions":
			w.SpecRejectionRate++ // count for now, ratio below
		}
		if decided != nil {
			waits[w.Week] = append(waits[w.Week], float64(*decided-opened)/3.6e6)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("metrics: gates: %w", err)
	}
	for k, ws := range waits {
		sum := 0.0
		for _, x := range ws {
			sum += x
		}
		weeks[k].HumanWaitHours = math.Round(sum/float64(len(ws))*10) / 10
	}
	// Runs, cost, spec and review rates.
	specRuns, reviewRuns, reviewFails := map[string]int{}, map[string]int{}, map[string]int{}
	err = e.queryEach(ctx, `SELECT r.role, r.started_at, r.cost_estimate_usd FROM runs r WHERE r.project_id=? AND r.started_at>=?`, []any{projectID, since}, func(scan func(...any) error) error {
		var role string
		var at int64
		var cost float64
		if err := scan(&role, &at, &cost); err != nil {
			return err
		}
		w := get(at)
		w.Runs++
		w.CostUSD = math.Round((w.CostUSD+cost)*100) / 100
		switch role {
		case RoleSpecChecker:
			specRuns[w.Week]++
		case RoleReviewer:
			reviewRuns[w.Week]++
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("metrics: runs: %w", err)
	}
	err = e.queryEach(ctx, `SELECT a.created_at, a.blob FROM artifacts a JOIN cards c ON c.id=a.card_id WHERE c.project_id=? AND a.kind='review' AND a.created_at>=?`, []any{projectID, since}, func(scan func(...any) error) error {
		var at int64
		var blob []byte
		if err := scan(&at, &blob); err != nil {
			return err
		}
		var r reviewOut
		if err := json.Unmarshal(blob, &r); err != nil {
			return fmt.Errorf("review record from %s: %w", weekStart(at), err)
		}
		if !r.Passed() {
			reviewFails[weekStart(at)]++
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("metrics: reviews: %w", err)
	}
	out := &Metrics{Weeks: []WeeklyMetric{}, Usage: []UsageRow{}}
	for k, w := range weeks {
		a := aggs[k]
		if a == nil {
			a = &agg{}
		}
		w.EscapeRate = ratio(a.escapes, w.Done)
		w.FirstPassCIRate = ratio(a.firstPass, w.Done)
		w.FixerLimitShare = ratio(a.fixerLimit, w.Done)
		if w.Done > 0 {
			w.AvgFixerTries = math.Round(float64(a.fixerRuns)/float64(w.Done)*100) / 100
			w.LeadTimeHours = math.Round(a.lead/float64(w.Done)*10) / 10
		}
		w.SpecRejectionRate = ratio(int(w.SpecRejectionRate), specRuns[k])
		w.ReviewRejectionRate = ratio(reviewFails[k], reviewRuns[k])
		out.Weeks = append(out.Weeks, *w)
	}
	sort.Slice(out.Weeks, func(i, j int) bool { return out.Weeks[i].Week > out.Weeks[j].Week })
	err = e.queryEach(ctx, `SELECT role, backend, COUNT(*), COALESCE(SUM(cost_estimate_usd),0),
		COALESCE(SUM(input_tokens+cache_write_tokens+cache_read_tokens),0), COALESCE(SUM(output_tokens),0),
		COALESCE(CAST(AVG(NULLIF(peak_context_tokens,0)) AS INTEGER),0) FROM runs WHERE project_id=? AND started_at>=? GROUP BY role, backend ORDER BY role`, []any{projectID, time.Now().AddDate(0, 0, -30).UnixMilli()}, func(scan func(...any) error) error {
		var u UsageRow
		if err := scan(&u.Role, &u.Backend, &u.Runs, &u.CostUSD, &u.PromptTokens, &u.OutputTokens, &u.AvgPeakContext); err != nil {
			return err
		}
		u.CostUSD = math.Round(u.CostUSD*100) / 100
		out.Usage = append(out.Usage, u)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("metrics: usage: %w", err)
	}
	return out, nil
}

// queryEach runs q and calls fn with each row's Scan. Query, scan and
// iteration errors are returned, so a failed read never shows as zero.
func (e *Engine) queryEach(ctx context.Context, q string, args []any, fn func(scan func(...any) error) error) error {
	rows, err := e.Store.Query(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

var branchNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,100}$`)

// ProjectPatch holds the project fields a human may change; nil leaves one as it is.
type ProjectPatch struct {
	DefaultBranch  *string `json:"default_branch"`
	HooksConfirmed *bool   `json:"hooks_confirmed"`
	// RepoURL connects the project to a remote ("" goes back to the source
	// folder). It is tested with gitd before it is saved.
	RepoURL      *string `json:"repo_url"`
	AutoMergeLow *bool   `json:"auto_merge_low"`
	DarkFactory  *bool   `json:"dark_factory"`
	// PRFeedback: ask (open a gate) or auto (rework at once) on new PR feedback.
	PRFeedback *string `json:"pr_feedback"`
}

// checkMergeSwitches refuses to turn auto-merge or dark factory mode on
// while the factory cannot merge: on, they would skip approvals and still
// merge nothing. Turning them off, or leaving them on, is always allowed.
func (e *Engine) checkMergeSwitches(ctx context.Context, id int64, pp ProjectPatch) error {
	on := func(b *bool) bool { return b != nil && *b }
	if !on(pp.AutoMergeLow) && !on(pp.DarkFactory) {
		return nil
	}
	p, err := e.Store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	if (!on(pp.AutoMergeLow) || p.Settings.AutoMergeLow) && (!on(pp.DarkFactory) || p.Settings.DarkFactory) {
		return nil
	}
	if pp.RepoURL != nil {
		p.RepoURL = *pp.RepoURL
	}
	if why := e.mergeBlocker(ctx, p); why != "" {
		return invalid("the factory cannot merge yet: %s", why)
	}
	return nil
}

// PatchProject updates the few project fields a human may change.
func (e *Engine) PatchProject(ctx context.Context, id int64, pp ProjectPatch) (*store.Project, error) {
	if d := pp.DefaultBranch; d != nil && (!branchNameRe.MatchString(*d) || strings.Contains(*d, "..")) {
		return nil, invalid("bad branch name")
	}
	if pp.RepoURL != nil {
		cur, err := e.Store.GetProject(ctx, id)
		if err != nil {
			return nil, err
		}
		u := strings.TrimSpace(*pp.RepoURL)
		switch {
		case u == "" && cur.SourcePath == "":
			return nil, invalid("this project was cloned from a URL; it has no folder to go back to")
		case u != "":
			var rc gitd.RemoteCheck
			if u, rc, err = e.checkRemoteURL(ctx, u); err != nil {
				return nil, err
			}
			if !rc.CanPush {
				return nil, invalid("%s", rc.Detail)
			}
		}
		pp.RepoURL = &u
	}
	if err := e.checkMergeSwitches(ctx, id, pp); err != nil {
		return nil, err
	}
	if pp.PRFeedback != nil && *pp.PRFeedback != store.PRFeedbackAsk && *pp.PRFeedback != store.PRFeedbackAuto {
		return nil, invalid("pr_feedback must be %s or %s", store.PRFeedbackAsk, store.PRFeedbackAuto)
	}
	var turnedDark bool
	p, err := e.updateProject(ctx, id, func(p *store.Project) {
		if pp.DefaultBranch != nil && *pp.DefaultBranch != "" {
			p.DefaultBranch = *pp.DefaultBranch
		}
		if pp.HooksConfirmed != nil {
			p.Settings.HooksConfirmed = *pp.HooksConfirmed
		}
		if pp.RepoURL != nil {
			p.RepoURL = *pp.RepoURL
		}
		if pp.AutoMergeLow != nil {
			p.Settings.AutoMergeLow = *pp.AutoMergeLow
		}
		if pp.DarkFactory != nil {
			turnedDark = *pp.DarkFactory && !p.Settings.DarkFactory
			p.Settings.DarkFactory = *pp.DarkFactory
		}
		if pp.PRFeedback != nil {
			p.Settings.PRFeedback = *pp.PRFeedback
		}
	})
	if err == nil && turnedDark {
		e.Log.Warn("dark factory mode turned on", "project", p.Name)
	}
	e.Wake()
	return p, err
}

// RunLibrarianNow starts the Librarian on demand.
func (e *Engine) RunLibrarianNow(ctx context.Context, projectID int64) (*store.Card, error) {
	if c := e.openCardOfKind(ctx, projectID, store.KindLibrarian); c != nil {
		return nil, invalid("a Librarian card (%s) is already open", c.Key)
	}
	return e.StartLibrarian(ctx, projectID, libEvidence{})
}
