package engine

import (
	"context"
	"encoding/json"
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
	if _, err := e.Runner.Git(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+br); err != nil {
		return v, nil
	}
	base := v.Base
	has, err := e.WS.HasCommits(ctx, wp)
	if err != nil {
		return nil, err
	}
	if !has {
		base = ""
	}
	v.Diff, _ = gitx.Diff(ctx, e.Runner, repo, base, br)
	if files, err := gitx.DiffStats(ctx, e.Runner, repo, base, br); err == nil {
		v.Files = files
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
	cards, _ := e.Store.ListCards(ctx, projectID)
	for _, c := range cards {
		if c.Kind != store.KindSetup {
			continue
		}
		id := c.ID
		v.SetupCardID = &id
		if a, err := e.Store.LatestArtifact(ctx, c.ID, "onboarding"); err == nil {
			v.Onboarding = a.Blob
		}
		if g, err := e.Store.OpenGateForCard(ctx, c.ID); err == nil && g.Kind == "setup_approval" {
			gid := g.ID
			v.GateID = &gid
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
	e.Settings = s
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
	fixerRuns, _ := e.Store.FixerRunCounts(ctx, projectID)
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
	rows, err := e.Store.Query(ctx, `SELECT kind, opened_at, decided_at FROM gates WHERE project_id=? AND opened_at>=?`, projectID, since)
	if err == nil {
		waits := map[string][]float64{}
		for rows.Next() {
			var kind string
			var opened int64
			var decided *int64
			rows.Scan(&kind, &opened, &decided)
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
		}
		rows.Close()
		for k, ws := range waits {
			sum := 0.0
			for _, x := range ws {
				sum += x
			}
			weeks[k].HumanWaitHours = math.Round(sum/float64(len(ws))*10) / 10
		}
	}
	// Runs, cost, spec and review rates.
	specRuns, reviewRuns, reviewFails := map[string]int{}, map[string]int{}, map[string]int{}
	rrows, err := e.Store.Query(ctx, `SELECT r.role, r.started_at, r.cost_estimate_usd, r.card_id, r.id FROM runs r WHERE r.project_id=? AND r.started_at>=?`, projectID, since)
	if err == nil {
		for rrows.Next() {
			var role string
			var at int64
			var cost float64
			var cardID *int64
			var runID int64
			rrows.Scan(&role, &at, &cost, &cardID, &runID)
			w := get(at)
			w.Runs++
			w.CostUSD = math.Round((w.CostUSD+cost)*100) / 100
			switch role {
			case RoleSpecChecker:
				specRuns[w.Week]++
			case RoleReviewer:
				reviewRuns[w.Week]++
			}
		}
		rrows.Close()
	}
	arows, err := e.Store.Query(ctx, `SELECT a.created_at, a.blob FROM artifacts a JOIN cards c ON c.id=a.card_id WHERE c.project_id=? AND a.kind='review' AND a.created_at>=?`, projectID, since)
	if err == nil {
		for arows.Next() {
			var at int64
			var blob []byte
			arows.Scan(&at, &blob)
			var r reviewOut
			if json.Unmarshal(blob, &r) == nil && !r.Passed() {
				reviewFails[weekStart(at)]++
			}
		}
		arows.Close()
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
	urows, err := e.Store.Query(ctx, `SELECT role, backend, COUNT(*), COALESCE(SUM(cost_estimate_usd),0) FROM runs WHERE project_id=? AND started_at>=? GROUP BY role, backend ORDER BY role`, projectID, time.Now().AddDate(0, 0, -30).UnixMilli())
	if err == nil {
		for urows.Next() {
			var u UsageRow
			urows.Scan(&u.Role, &u.Backend, &u.Runs, &u.CostUSD)
			u.CostUSD = math.Round(u.CostUSD*100) / 100
			out.Usage = append(out.Usage, u)
		}
		urows.Close()
	}
	return out, nil
}

var branchNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,100}$`)

// PatchProject updates the few project fields a human may change.
func (e *Engine) PatchProject(ctx context.Context, id int64, defaultBranch *string, hooksConfirmed *bool) (*store.Project, error) {
	if defaultBranch != nil && (!branchNameRe.MatchString(*defaultBranch) || strings.Contains(*defaultBranch, "..")) {
		return nil, invalid("bad branch name")
	}
	p, err := e.updateProject(ctx, id, func(p *store.Project) {
		if defaultBranch != nil && *defaultBranch != "" {
			p.DefaultBranch = *defaultBranch
		}
		if hooksConfirmed != nil {
			p.Settings.HooksConfirmed = *hooksConfirmed
		}
	})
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
