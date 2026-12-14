package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"thefactory/internal/bus"
)

// projectWork tracks one project's background work (card stages, setup,
// onboarding, baseline, idea chats) so removing the project can cancel it
// and wait for it to end.
type projectWork struct {
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	n        int  // jobs running
	removing bool // no new work starts
}

// beginProjectWork registers a job for project id. It returns the context
// the job runs under (cancelled when the project is removed) and the func
// to call when the job ends; ok is false while the project is being removed.
func (e *Engine) beginProjectWork(id int64) (ctx context.Context, done func(), ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	w := e.projectWorkLocked(id)
	if w.removing {
		return nil, nil, false
	}
	w.n++
	w.wg.Add(1)
	var once sync.Once
	return w.ctx, func() {
		once.Do(func() {
			e.mu.Lock()
			w.n--
			e.mu.Unlock()
			w.wg.Done()
		})
	}, true
}

func (e *Engine) projectWorkLocked(id int64) *projectWork {
	w := e.pwork[id]
	if w == nil {
		w = &projectWork{}
		w.ctx, w.cancel = context.WithCancel(e.life)
		e.pwork[id] = w
	}
	return w
}

// ProjectBackground runs fn in the background as work of project id.
func (e *Engine) ProjectBackground(id int64, name string, fn func(ctx context.Context) error) error {
	if _, err := e.Store.GetProject(e.life, id); err != nil {
		return err
	}
	ctx, done, ok := e.beginProjectWork(id)
	if !ok {
		return invalid("the project is being removed")
	}
	err := e.goBG(func() {
		defer done()
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			e.Log.Error(name, "project", id, "err", err)
		}
	})
	if err != nil {
		done()
	}
	return err
}

// ErrBusy refuses an action because work is running.
type ErrBusy struct{ Msg string }

func (e *ErrBusy) Error() string { return e.Msg }

// RemoveWait bounds how long removal waits for a project's work to stop
// after cancelling it. A variable so tests can shorten it.
var RemoveWait = 90 * time.Second

// DeleteProject removes a project from the factory: it stops the project's
// work, deletes the factory's own copies (clone, worktrees, drafts, git
// mirror) and every record of the project. The user's repo, the remote and
// branches already pushed are never touched. With work running it refuses
// unless force is set, which cancels the work first.
func (e *Engine) DeleteProject(ctx context.Context, id int64, force bool) error {
	p, err := e.Store.GetProject(ctx, id)
	if err != nil {
		return err
	}
	e.mu.Lock()
	w := e.projectWorkLocked(id)
	if w.n > 0 && !force && !w.removing {
		n := w.n
		e.mu.Unlock()
		return &ErrBusy{Msg: fmt.Sprintf("%s has %d job(s) running; remove it anyway to cancel them", p.Name, n)}
	}
	w.removing = true
	e.mu.Unlock()

	cards, err := e.Store.ListCards(ctx, id)
	if err != nil {
		return err
	}
	for _, c := range cards {
		e.interrupt(c.ID) // a cancelled stage is then not escalated
	}
	w.cancel()
	idle := make(chan struct{})
	go func() { w.wg.Wait(); close(idle) }()
	select {
	case <-idle:
	case <-time.After(RemoveWait):
		return e.removeFailed(id, errors.New("its runs are still stopping; try again in a minute"))
	case <-ctx.Done():
		return ctx.Err()
	}
	for _, c := range cards {
		e.Previews.Stop(previewKey("card", c.ID))
		e.Previews.Stop(previewKey("tests", c.ID))
	}
	e.forgetRunKit(ctx, id)

	// Files first: a clone left behind would be reused if a project with the
	// same name is added again.
	for _, dir := range []string{e.WS.ProjectDir(p.Name), e.draftDir(p)} {
		if err := e.removeTree(ctx, dir); err != nil {
			return e.removeFailed(id, err)
		}
	}
	if err := e.Pusher.Remove(ctx, p.Name); err != nil {
		return e.removeFailed(id, fmt.Errorf("remove git mirror: %w", err))
	}
	if err := e.Store.DeleteProject(ctx, id); err != nil {
		return e.removeFailed(id, err)
	}
	e.mu.Lock()
	delete(e.pwork, id)
	for _, c := range cards {
		delete(e.gen, c.ID)
	}
	e.mu.Unlock()
	e.Bus.Publish(bus.Event{Type: "project.deleted", ProjectID: id, Data: map[string]int64{"id": id}})
	e.Log.Info("project removed", "project", p.Name)
	return nil
}

// removeFailed records why removal stopped. The project stays frozen (no
// new work starts) so removing it again picks up where this left off.
func (e *Engine) removeFailed(id int64, err error) error {
	e.setStatus(context.Background(), id, "error", "removal failed: "+err.Error())
	return fmt.Errorf("remove project: %w", err)
}

// removeTree deletes a folder the agent user and the server may both have
// written to: each removes what it owns, and the folder must be gone after.
func (e *Engine) removeTree(ctx context.Context, dir string) error {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	aerr := e.Runner.RemoveAll(ctx, dir)
	os.RemoveAll(dir)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	return fmt.Errorf("could not delete %s: %v", dir, aerr)
}
