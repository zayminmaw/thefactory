package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"thefactory/internal/board"
	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/store"
)

// updateProject applies fn to a fresh copy of the project and saves it.
func (e *Engine) updateProject(ctx context.Context, id int64, fn func(p *store.Project)) (*store.Project, error) {
	unlock := e.lockProjectSettings()
	defer unlock()
	p, err := e.Store.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}
	fn(p)
	if err := e.Store.UpdateProject(ctx, p); err != nil {
		return nil, err
	}
	e.Bus.Publish(bus.Event{Type: "project.updated", ProjectID: p.ID, Data: p})
	return p, nil
}

// Run starts the scheduler, backend checks and the janitor. It blocks until
// ctx ends and every stage it started has stopped. It fails at once if it
// cannot clear the "running" marks a crash left behind, because the
// scheduler skips marked cards forever.
func (e *Engine) Run(ctx context.Context) error {
	if err := e.Store.ResetRunningCards(ctx); err != nil {
		return fmt.Errorf("reset cards left running: %w", err)
	}
	e.RefreshBackends(ctx)
	if err := e.goBG(func() { e.mergeWatcher(ctx) }); err != nil {
		return err
	}
	if err := e.goBG(func() { e.janitor(ctx) }); err != nil {
		return err
	}
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	statusTick := time.NewTicker(10 * time.Minute)
	defer statusTick.Stop()
	for {
		e.dispatch(ctx)
		select {
		case <-ctx.Done():
			e.mu.Lock()
			e.closing = true
			for _, c := range e.cancels {
				c()
			}
			e.mu.Unlock()
			e.stopLife()
			e.Previews.StopAll()
			e.bg.Wait()
			return nil
		case <-tick.C:
		case <-e.wake:
		case <-statusTick.C:
			go e.RefreshBackends(ctx)
		}
	}
}

// RefreshBackends checks every CLI by running it, all backends at once.
func (e *Engine) RefreshBackends(ctx context.Context) {
	var wg sync.WaitGroup
	for name, b := range e.Backends {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, _ := b.Status(ctx)
			e.mu.Lock()
			if st.Account != "" && st.Account != e.Settings.Account(name) {
				e.mu.Unlock() // the account was switched while this check ran
				return
			}
			bs := e.bstate[name]
			bs.status = st
			bs.checkedAt = time.Now()
			e.mu.Unlock()
			now := store.Now()
			row, _ := e.Store.GetBackend(ctx, name)
			if row == nil {
				row = &store.BackendRow{Name: name}
			}
			row.Version, row.SignedIn, row.LastCheck, row.Detail = st.Version, st.SignedIn, &now, st.Detail
			e.Store.UpsertBackend(ctx, row)
		}()
	}
	wg.Wait()
	e.Bus.Publish(bus.Event{Type: "backend.status", Data: e.BackendStatuses()})
	e.Wake()
}

// BackendView is what the UI shows per backend.
type BackendView struct {
	Name             string `json:"name"`
	State            string `json:"state"` // ready | busy | rate_limited | signed_out | not_installed | disabled
	Enabled          bool   `json:"enabled"`
	Version          string `json:"version"`
	Detail           string `json:"detail"`
	Running          int    `json:"running"`
	Limit            int    `json:"limit"`
	RateLimitedUntil int64  `json:"rate_limited_until,omitempty"`
	CheckedAt        int64  `json:"checked_at,omitempty"`
	Account          string `json:"account"` // active account: a name from settings, or "default"
	// SignIn is the vendor sign-in command for the active account, for the
	// user to run in their own terminal; nil when the backend has none.
	SignIn *SignInView `json:"sign_in,omitempty"`
}

func (e *Engine) BackendStatuses() []BackendView {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []BackendView
	for name, st := range e.bstate {
		v := BackendView{Name: name, Version: st.status.Version, Detail: st.status.Detail, Limit: e.Settings.Concurrency.PerBackend,
			Enabled: e.Settings.BackendEnabled(name), Account: e.Settings.Account(name), SignIn: e.signInView(name)}
		for _, s := range e.running {
			for _, b := range s.backends {
				if b == name {
					v.Running++
				}
			}
		}
		if !st.checkedAt.IsZero() {
			v.CheckedAt = st.checkedAt.UnixMilli()
		}
		switch {
		case !v.Enabled:
			v.State = "disabled"
		case !st.status.Installed:
			v.State = "not_installed"
		case !st.status.SignedIn:
			v.State = "signed_out"
		case time.Now().Before(st.rateLimitUntil):
			v.State = "rate_limited"
			v.RateLimitedUntil = st.rateLimitUntil.UnixMilli()
		case v.Running >= v.Limit:
			v.State = "busy"
		default:
			v.State = "ready"
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// stageFor says which stage a card needs now, or "" if none.
func stageFor(c *store.Card) string {
	if c.IsDraft || c.RunState == "running" || c.HeldFor != "" {
		return ""
	}
	switch c.Column {
	case board.ToDo:
		if c.SpecRequested {
			return board.ToDo
		}
		return ""
	case board.Ready, board.Planning, board.Building, board.Review, board.Verifying:
		return c.Column
	}
	return ""
}

// stageRoles lists the roles whose backends a stage needs.
func stageRoles(stage string, cfg config.Project, c *store.Card) []string {
	switch stage {
	case board.ToDo:
		return []string{RoleSpecChecker}
	case board.Ready, board.Planning:
		r := []string{RolePlanner}
		if testAuthorOn(cfg, c) {
			r = append(r, RoleTestAuthor)
		}
		return r
	case board.Building:
		if c != nil && c.Kind == store.KindLibrarian {
			return []string{RoleLibrarian}
		}
		return []string{RoleImplementer, RoleFixer}
	case board.Review:
		return []string{RoleReviewer}
	case board.Verifying:
		return []string{RoleRelease, RoleImplementer, RoleFixer}
	}
	return nil
}

// testAuthorOn: the Test Author writes Playwright E2E tests, so it needs an
// e2e command to run them; without one it is skipped.
func testAuthorOn(cfg config.Project, c *store.Card) bool {
	if strings.TrimSpace(cfg.Commands.E2E) == "" {
		return false
	}
	if c != nil && c.TestAuthor != nil {
		return *c.TestAuthor
	}
	return cfg.Roles.TestAuthor.IsEnabled()
}

// tryClaim reserves slots for a job if its backends are ready and have room.
func (e *Engine) tryClaim(key jobKey, need stageSlot) bool {
	for _, b := range need.backends {
		if !e.backendReady(b) {
			return false
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, busy := e.running[key]; busy {
		return false
	}
	if !e.roomLocked(need.backends, need.build) {
		return false
	}
	e.running[key] = need
	return true
}

// roomLocked reports whether the backends (and a build slot, if asked) have
// room. The caller holds e.mu.
func (e *Engine) roomLocked(backends []string, build bool) bool {
	perB := map[string]int{}
	nb := 0
	for _, s := range e.running {
		for _, b := range s.backends {
			perB[b]++
		}
		if s.build {
			nb++
		}
	}
	for _, b := range backends {
		if perB[b] >= e.Settings.Concurrency.PerBackend {
			return false
		}
	}
	return !build || nb < e.Settings.Concurrency.Build
}

// addBackend makes a running job hold a slot on a backend, if the backend is
// ready and has room. It reports true when the job holds the slot, or when the
// scheduler doesn't track the job.
func (e *Engine) addBackend(key jobKey, name string) bool {
	ready := e.backendReady(name)
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.running[key]
	if !ok || slices.Contains(s.backends, name) {
		return true
	}
	if !ready || !e.roomLocked([]string{name}, false) {
		return false
	}
	s.backends = append(slices.Clip(s.backends), name)
	e.running[key] = s
	return true
}

// holdBackend waits until a running job holds a slot on a backend. A role's
// backend can change after its job claimed slots (the user turned one off), and
// the run must not start on the new backend without a slot. The old backend's
// slot stays held until the job ends.
func (e *Engine) holdBackend(ctx context.Context, key jobKey, name string) error {
	for !e.addBackend(key, name) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}

// releaseJob frees a job's slots.
func (e *Engine) releaseJob(key jobKey) {
	e.mu.Lock()
	delete(e.running, key)
	e.mu.Unlock()
	e.Wake()
}

// slotsFor lists the backends a set of roles needs.
func (e *Engine) slotsFor(c *store.Card, cfg config.Project, roles []string, build bool) stageSlot {
	var bs []string
	for _, r := range roles {
		if b := e.resolveBackend(c, cfg, r); !slices.Contains(bs, b) {
			bs = append(bs, b)
		}
	}
	return stageSlot{backends: bs, build: build}
}

// dispatch starts stages for cards that are ready and fit in free slots.
func (e *Engine) dispatch(ctx context.Context) {
	cards, err := e.Store.ActiveCards(ctx)
	if err != nil {
		e.Log.Error("dispatch", "err", err)
		return
	}
	// A project with an unfinished baseline or initializer card (including
	// one pushed but not merged) runs only that card.
	gating, err := e.Store.GatedProjects(ctx)
	if err != nil {
		if ctx.Err() == nil {
			e.Log.Error("dispatch", "err", err)
		}
		return
	}
	var deps []int64
	for _, c := range cards {
		if c.Column == board.Ready || c.Column == board.Building {
			deps = append(deps, c.BlockedBy...)
		}
	}
	pending, err := e.Store.PendingAmong(ctx, deps)
	if err != nil {
		if ctx.Err() == nil {
			e.Log.Error("dispatch", "err", err)
		}
		return
	}
	// Work closest to Done first, then by priority.
	order := map[string]int{board.Verifying: 0, board.Review: 1, board.Building: 2, board.Planning: 3, board.Ready: 4, board.ToDo: 5}
	sort.SliceStable(cards, func(i, j int) bool {
		if order[cards[i].Column] != order[cards[j].Column] {
			return order[cards[i].Column] < order[cards[j].Column]
		}
		if cards[i].Priority != cards[j].Priority {
			return cards[i].Priority < cards[j].Priority
		}
		return cards[i].Position < cards[j].Position
	})
	projects := map[int64]*store.Project{}
	configs := map[int64]config.Project{} // factory.yaml read once per project per tick
	for _, c := range cards {
		stage := stageFor(c)
		if stage == "" {
			continue
		}
		p := projects[c.ProjectID]
		if p == nil {
			if p, err = e.Store.GetProject(ctx, c.ProjectID); err != nil {
				continue
			}
			projects[c.ProjectID] = p
			configs[p.ID] = e.projectConfig(p, e.WS.RepoPath(p.Name))
		}
		if p.Status != "ready" {
			continue
		}
		// Repo hooks and MCP servers run without a prompt under claude -p, so
		// the user must confirm them (in setup) before the first run.
		if len(p.Settings.HooksFound) > 0 && !p.Settings.HooksConfirmed && c.Kind != store.KindSetup {
			continue
		}
		// A card waits for its blocked_by cards before Planning, and again
		// before Building: the server adds blockers when plans overlap.
		blocked := slices.ContainsFunc(c.BlockedBy, func(id int64) bool { return pending[id] })
		if stage == board.Ready && (blocked || gating[c.ProjectID] && !store.GatesProject(c.Kind)) {
			continue
		}
		if stage == board.Building && blocked {
			continue
		}
		cfg := configs[p.ID]
		pctx, pdone, ok := e.beginProjectWork(p.ID)
		if !ok {
			continue // the project is being removed
		}
		if !e.tryClaim(cardJob(c.ID), e.slotsFor(c, cfg, stageRoles(stage, cfg, c), board.BuildStage(stage))) {
			pdone()
			continue
		}
		sctx, cancel := context.WithCancel(pctx)
		e.mu.Lock()
		e.cancels[c.ID] = cancel
		gen := e.gen[c.ID]
		e.mu.Unlock()
		e.Store.SetRunState(ctx, c.ID, "running")
		if fresh, err := e.Store.GetCard(ctx, c.ID); err == nil {
			e.publishCard(fresh)
		}
		if err := e.goBG(func() { defer pdone(); e.runStage(sctx, c.ID, gen, stage) }); err != nil {
			pdone()
			cancel()
			e.releaseJob(cardJob(c.ID))
			return
		}
	}
}

func (e *Engine) runStage(ctx context.Context, cardID, gen int64, stage string) {
	defer func() {
		if r := recover(); r != nil {
			e.Log.Error("stage panic", "card", cardID, "stage", stage, "panic", r)
			e.finishStage(cardID, gen, stage, fmt.Errorf("internal error: %v", r))
		}
		e.mu.Lock()
		if c := e.cancels[cardID]; c != nil {
			c()
		}
		delete(e.cancels, cardID)
		e.mu.Unlock()
		e.releaseJob(cardJob(cardID))
		bg := context.Background()
		if err := e.Store.SetRunState(bg, cardID, "idle"); err != nil {
			e.Log.Error("card stays marked running (skipped by the scheduler) until restart", "card", cardID, "err", err)
		}
		if c, err := e.Store.GetCard(bg, cardID); err == nil {
			e.publishCard(c)
		}
		e.Bus.Publish(bus.Event{Type: "backend.status", Data: e.BackendStatuses()})
		e.Wake()
	}()
	var err error
	switch stage {
	case board.ToDo:
		err = e.stageSpecCheck(ctx, cardID, gen)
	case board.Ready:
		err = e.stageDispatchReady(ctx, cardID, gen)
	case board.Planning:
		err = e.stagePlanning(ctx, cardID, gen)
	case board.Building:
		err = e.stageBuilding(ctx, cardID, gen)
	case board.Review:
		err = e.stageReview(ctx, cardID, gen)
	case board.Verifying:
		err = e.stageVerifying(ctx, cardID, gen)
	}
	e.finishStage(cardID, gen, stage, err)
}

// finishStage handles a stage error: rate limits leave the card in place;
// anything else (unless the card was interrupted) goes to Needs you.
func (e *Engine) finishStage(cardID, gen int64, stage string, err error) {
	if err == nil || errors.Is(err, ErrStale) || errors.Is(err, errHandled) {
		return
	}
	bg := context.Background()
	if errors.Is(err, ErrRateLimited) {
		e.note(bg, cardID, "system", "note", "Paused: the backend is rate-limited. The card waits in place and resumes automatically.")
		return
	}
	if errors.Is(err, context.Canceled) && e.generation(cardID) != gen {
		return
	}
	e.Log.Warn("stage failed", "card", cardID, "stage", stage, "err", err)
	e.apply(bg, cardID, gen, func(c *store.Card, p *store.Project) error {
		if c.Column == board.NeedsYou || c.Column == board.Done {
			return nil
		}
		return e.escalate(bg, c, "escalation", c.Column, fmt.Sprintf("%s stage failed: %v", stage, err), map[string]string{"error": err.Error()})
	})
}

// CancelCardRun stops a card's running stage; the card goes to Needs you.
func (e *Engine) CancelCardRun(ctx context.Context, cardID int64) error {
	e.mu.Lock()
	_, running := e.running[cardJob(cardID)]
	e.mu.Unlock()
	if !running {
		return fmt.Errorf("card has no running stage")
	}
	unlock := e.lockCard(cardID)
	e.interrupt(cardID)
	c, err := e.Store.GetCard(ctx, cardID)
	if err == nil && c.Column != board.NeedsYou && c.Column != board.Done {
		err = e.escalate(ctx, c, "escalation", c.Column, "run cancelled by you", nil)
	}
	unlock()
	return err
}
