package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"thefactory/internal/bus"
	"thefactory/internal/config"
	"thefactory/internal/preview"
	"thefactory/internal/store"
	"thefactory/internal/workspace"
)

// The run kit is the board's Run page: it starts a project's app (the
// default branch, or a card's worktree) with every service factory.yaml
// lists and streams each service's log (docs/verification.md › Run kit).
// One run per project; starting another stops the one before.

// Run kit states.
const (
	KitIdle      = "idle"      // never started
	KitPreparing = "preparing" // fetching, checking out, reading factory.yaml
	KitSetup     = "setup"     // running the setup command
	KitStarting  = "starting"  // starting services in order
	KitRunning   = "running"   // every service was ready
	KitFailed    = "failed"
	KitStopped   = "stopped"
)

// SetupLog is the log name of the run kit's own steps and setup command.
const SetupLog = "setup"

// RunKitView is a project's run as the board shows it.
type RunKitView struct {
	ProjectID int64  `json:"project_id"`
	RunID     int64  `json:"run_id"`  // new for each start; 0 before the first
	CardID    *int64 `json:"card_id"` // nil: the default branch

	Label     string                  `json:"label"` // the branch that runs
	Dir       string                  `json:"dir,omitempty"`
	Commit    string                  `json:"commit,omitempty"`
	State     string                  `json:"state"`
	Error     string                  `json:"error,omitempty"`
	App       string                  `json:"app,omitempty"`
	StartedAt int64                   `json:"started_at,omitempty"`
	Services  []preview.ServiceStatus `json:"services"`
}

// RunKitLogs is one log of a run (SetupLog or a service). It is also the
// data of a runkit.log stream event: the lines added since the last one.
type RunKitLogs struct {
	RunID   int64          `json:"run_id"`
	Service string         `json:"service"`
	Lines   []preview.Line `json:"lines"`
}

type runKit struct {
	mu     sync.Mutex
	view   RunKitView
	setup  *preview.LineLog
	group  *preview.Group
	ctx    context.Context    // ends when the run is stopped, fails, or the factory shuts down
	cancel context.CancelFunc // stops the run
	done   chan struct{}      // closed when the start job ends
	sent   map[string]int64   // last seq published per log
	sentMu sync.Mutex
}

var kitSeq atomic.Int64

func kitKey(projectID int64) string { return previewKey("run", projectID) }

// kitLogBatch caps the lines one runkit.log event carries; a client that
// sees a gap in seq refetches the log.
const kitLogBatch = 500

var kitFlushEvery = 250 * time.Millisecond

func (k *runKit) snapshot() RunKitView {
	k.mu.Lock()
	v := k.view
	g := k.group
	k.mu.Unlock()
	if g != nil {
		v.Services = g.Status()
	}
	if v.Services == nil {
		v.Services = []preview.ServiceStatus{}
	}
	return v
}

func (k *runKit) set(fn func(v *RunKitView)) {
	k.mu.Lock()
	fn(&k.view)
	k.mu.Unlock()
}

func (k *runKit) stopped() bool { return k.ctx.Err() != nil }

func (e *Engine) kit(projectID int64) *runKit {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.kits[projectID]
}

func (e *Engine) publishKit(k *runKit) {
	v := k.snapshot()
	e.Bus.Publish(bus.Event{Type: "runkit.updated", ProjectID: v.ProjectID, Data: v})
}

// flushKitLogs publishes the lines added to each of k's logs since the
// last flush.
func (e *Engine) flushKitLogs(k *runKit) {
	k.sentMu.Lock()
	defer k.sentMu.Unlock()
	k.mu.Lock()
	logs := map[string]*preview.LineLog{SetupLog: k.setup}
	if k.group != nil {
		for _, s := range k.group.Status() {
			logs[s.Name] = k.group.Log(s.Name)
		}
	}
	pid, rid := k.view.ProjectID, k.view.RunID
	k.mu.Unlock()
	for name, l := range logs {
		if l == nil || l.Last() == k.sent[name] {
			continue
		}
		lines, last := l.Since(k.sent[name], kitLogBatch)
		k.sent[name] = last
		if len(lines) > 0 {
			e.Bus.Publish(bus.Event{Type: "runkit.log", ProjectID: pid, Data: RunKitLogs{RunID: rid, Service: name, Lines: lines}})
		}
	}
}

// GetRunKit reports a project's run (state idle before the first start).
func (e *Engine) GetRunKit(ctx context.Context, projectID int64) (*RunKitView, error) {
	if _, err := e.Store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	if k := e.kit(projectID); k != nil {
		v := k.snapshot()
		return &v, nil
	}
	return &RunKitView{ProjectID: projectID, State: KitIdle, Services: []preview.ServiceStatus{}}, nil
}

// RunKitLog returns one log of the project's current run: SetupLog or a
// service name.
func (e *Engine) RunKitLog(ctx context.Context, projectID int64, service string) (*RunKitLogs, error) {
	if _, err := e.Store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	k := e.kit(projectID)
	if k == nil {
		return &RunKitLogs{Service: service, Lines: []preview.Line{}}, nil
	}
	k.mu.Lock()
	l, rid := k.setup, k.view.RunID
	if service != SetupLog {
		l = nil
		if k.group != nil {
			l = k.group.Log(service)
		}
	}
	k.mu.Unlock()
	out := &RunKitLogs{RunID: rid, Service: service, Lines: []preview.Line{}}
	if l != nil {
		out.Lines, _ = l.Since(0, 0)
	}
	return out, nil // a service not started yet (or not in this run) has no lines
}

// StartRunKit starts the project's app: with cardID nil the default branch
// runs in its own worktree, otherwise that card's worktree runs. Any
// earlier run of the project is stopped first. It returns at once; the
// board follows progress on the stream.
func (e *Engine) StartRunKit(ctx context.Context, projectID int64, cardID *int64) (*RunKitView, error) {
	p, err := e.Store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var card *store.Card
	view := RunKitView{ProjectID: p.ID, Label: p.DefaultBranch}
	if cardID != nil {
		c, gerr := e.Store.GetCard(ctx, *cardID)
		if gerr != nil || c.ProjectID != p.ID {
			return nil, invalid("no such card in this project")
		}
		if c.WorktreePath == "" {
			return nil, invalid("%s has no worktree: the factory has not started it, or cleaned it up after Done", c.Key)
		}
		if _, serr := os.Stat(c.WorktreePath); serr != nil {
			return nil, invalid("%s's worktree is missing", c.Key)
		}
		card = c
		view.CardID, view.Label = &c.ID, workspace.Branch(c.Key)
	}
	// Two starts at once would both stop the old run and both register a
	// new one: hold the project's start lock until this one is registered.
	unlock := e.kitMu.lock(projectID)
	defer unlock()
	if err := e.StopRunKit(ctx, projectID); err != nil {
		return nil, err
	}
	view.RunID, view.State, view.StartedAt = kitSeq.Add(1), KitPreparing, time.Now().UnixMilli()
	k := &runKit{view: view, setup: preview.NewLineLog(preview.LogLines), done: make(chan struct{}), sent: map[string]int64{}}
	k.ctx, k.cancel = context.WithCancel(e.life)
	e.mu.Lock()
	e.kits[projectID] = k
	e.mu.Unlock()
	err = e.ProjectBackground(projectID, "run kit", func(pctx context.Context) error {
		defer close(k.done)
		ctx, cancel := context.WithCancel(pctx)
		defer cancel()
		defer context.AfterFunc(k.ctx, cancel)()
		err := e.runKit(ctx, k, p, card)
		switch {
		case k.stopped():
			// StopRunKit set the state.
		case err == nil:
			// StopRunKit may have set Stopped after the check above and
			// before its cancel: never overwrite that.
			k.set(func(v *RunKitView) {
				if v.State != KitStopped {
					v.State = KitRunning
				}
			})
		default:
			k.setup.Println("run failed: " + err.Error())
			k.set(func(v *RunKitView) { v.State, v.Error = KitFailed, err.Error() })
			k.cancel() // nothing runs any more: end the log pump
		}
		e.publishKit(k)
		return nil
	})
	if err != nil {
		close(k.done)
		k.cancel()
		e.mu.Lock()
		delete(e.kits, projectID)
		e.mu.Unlock()
		return nil, err
	}
	go e.pumpKitLogs(k)
	e.publishKit(k)
	v := k.snapshot()
	return &v, nil
}

// pumpKitLogs streams k's new log lines until k's run ends.
func (e *Engine) pumpKitLogs(k *runKit) {
	t := time.NewTicker(kitFlushEvery)
	defer t.Stop()
	for {
		select {
		case <-k.ctx.Done():
			e.flushKitLogs(k)
			return
		case <-t.C:
			e.flushKitLogs(k)
		}
	}
}

func (e *Engine) runKit(ctx context.Context, k *runKit, p *store.Project, card *store.Card) error {
	log := k.setup
	dir := ""
	if card != nil {
		dir = card.WorktreePath
		log.Println("Running " + workspace.Branch(card.Key) + " in its worktree")
	} else {
		log.Println("Fetching " + p.DefaultBranch + " …")
		has, err := e.sync(ctx, p)
		if err != nil {
			return fmt.Errorf("fetch: %w", err)
		}
		if !has {
			return errors.New("the default branch has no commits yet")
		}
		unlock := e.lockProject(p.ID)
		dir, err = e.WS.RunWorktree(ctx, e.wsProject(p))
		unlock()
		if err != nil {
			return fmt.Errorf("check out %s: %w", p.DefaultBranch, err)
		}
	}
	commit, _ := e.Runner.Git(ctx, dir, "rev-parse", "--short", "HEAD")
	k.set(func(v *RunKitView) { v.Dir, v.Commit = dir, commit })
	if commit != "" {
		log.Println("At commit " + commit)
	}
	cfg, err := e.loadProjectConfig(p, dir)
	if err != nil {
		return err
	}
	svcs, app := cfg.AppServices()
	if len(svcs) == 0 {
		return errors.New("factory.yaml sets neither run.services nor preview.start, so there is nothing to run")
	}
	k.set(func(v *RunKitView) { v.App = app })
	// A card's worktree already has its dependencies (its CI ran setup);
	// installing again could race a running stage.
	if card == nil {
		if setup := setupCommand(cfg); setup != "" {
			k.set(func(v *RunKitView) { v.State = KitSetup })
			e.publishKit(k)
			log.Println("$ " + setup)
			code, err := e.Runner.ShellTo(ctx, dir, []string{"CI=1"}, 10*time.Minute, log, setup)
			log.Flush()
			if err != nil {
				return fmt.Errorf("setup: %w", err)
			}
			if code != 0 {
				return fmt.Errorf("setup: exit status %d", code)
			}
		}
	}
	if k.stopped() {
		return ctx.Err()
	}
	g, err := e.Previews.NewGroup(kitKey(p.ID), svcs, func() { e.publishKit(k) })
	if err != nil {
		return err
	}
	k.mu.Lock()
	k.group = g
	k.view.State = KitStarting
	k.mu.Unlock()
	if k.stopped() { // StopRunKit may have run before the group was registered
		e.Previews.Stop(kitKey(p.ID))
		return ctx.Err()
	}
	log.Println(fmt.Sprintf("Starting %d service(s) …", len(svcs)))
	return g.Start(ctx, dir)
}

func setupCommand(cfg config.Project) string {
	if cfg.Commands.Setup != "" {
		return cfg.Commands.Setup
	}
	return cfg.Hooks.AfterCreate
}

// startApp starts the project's app (cfg.AppServices) under key in dir for
// card checks and returns the app service's port, or on failure the
// services' output.
func (e *Engine) startApp(ctx context.Context, key, dir string, cfg config.Project) (int, string, error) {
	svcs, app := cfg.AppServices()
	g, err := e.Previews.StartGroup(ctx, key, dir, svcs, nil)
	if g == nil {
		return 0, "", err
	}
	if err != nil {
		return 0, g.Text(), err
	}
	return g.Port(app), "", nil
}

// StopRunKit stops the project's run, if one is going. Its logs stay
// readable until the next start.
func (e *Engine) StopRunKit(ctx context.Context, projectID int64) error {
	k := e.kit(projectID)
	if k == nil || k.stopped() {
		return nil
	}
	k.set(func(v *RunKitView) {
		if v.State != KitFailed {
			v.State = KitStopped
		}
	})
	k.cancel()
	var err error
	select {
	case <-k.done:
	case <-time.After(30 * time.Second):
		e.Log.Warn("run kit: start job still stopping", "project", projectID)
	case <-ctx.Done():
		err = ctx.Err()
	}
	e.Previews.Stop(kitKey(projectID))
	e.flushKitLogs(k)
	e.publishKit(k)
	return err
}

// stopRunKitForCard stops the project's run if it runs the card's worktree
// (the worktree is about to go away).
func (e *Engine) stopRunKitForCard(ctx context.Context, projectID, cardID int64) {
	if k := e.kit(projectID); k != nil {
		v := k.snapshot()
		if v.CardID != nil && *v.CardID == cardID {
			e.StopRunKit(ctx, projectID)
		}
	}
}

// forgetRunKit stops the project's run and drops it (project removal).
func (e *Engine) forgetRunKit(ctx context.Context, projectID int64) {
	e.StopRunKit(ctx, projectID)
	e.mu.Lock()
	delete(e.kits, projectID)
	e.mu.Unlock()
}
