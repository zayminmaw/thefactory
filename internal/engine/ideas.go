package engine

import (
	"context"
	"fmt"
	"strings"

	"thefactory/internal/bus"
	"thefactory/internal/store"
)

// IdeaTurn adds the human's message to a Ticket Writer chat and runs the
// Ticket Writer in the background. Draft cards it writes land in To do as
// drafts; it never moves them to Ready.
func (e *Engine) IdeaTurn(ctx context.Context, projectID, sessionID int64, message string) (*store.IdeaSession, error) {
	if strings.TrimSpace(message) == "" {
		return nil, invalid("empty message")
	}
	p, err := e.Store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	var is *store.IdeaSession
	if sessionID == 0 {
		is = &store.IdeaSession{ProjectID: projectID, Backend: "claude"}
		if err := e.Store.CreateIdeaSession(ctx, is); err != nil {
			return nil, err
		}
	} else if is, err = e.Store.GetIdeaSession(ctx, sessionID); err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.ideaBusy[is.ID] {
		e.mu.Unlock()
		return nil, invalid("the Ticket Writer is still answering")
	}
	e.ideaBusy[is.ID] = true
	e.mu.Unlock()
	is.Messages = append(is.Messages, store.IdeaMessage{Role: "human", Text: message, At: store.Now()})
	if err := e.Store.UpdateIdeaSession(ctx, is); err != nil {
		e.mu.Lock()
		delete(e.ideaBusy, is.ID)
		e.mu.Unlock()
		return nil, err
	}
	e.Bus.Publish(bus.Event{Type: "idea.updated", ProjectID: projectID, Data: map[string]any{"session": is, "busy": true}})
	if err := e.ProjectBackground(projectID, "idea", func(ctx context.Context) error { e.ideaRun(ctx, p, is.ID); return nil }); err != nil {
		e.mu.Lock()
		delete(e.ideaBusy, is.ID)
		e.mu.Unlock()
		return nil, err
	}
	return is, nil
}

func (e *Engine) IdeaBusy(id int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ideaBusy[id]
}

func (e *Engine) ideaRun(ctx context.Context, p *store.Project, id int64) {
	defer func() {
		// A bare goroutine: a panic here would take the server down.
		if r := recover(); r != nil {
			e.Log.Error("ticket writer panicked", "session", id, "panic", r)
		}
		e.mu.Lock()
		delete(e.ideaBusy, id)
		e.mu.Unlock()
		if is, err := e.Store.GetIdeaSession(context.Background(), id); err == nil {
			e.Bus.Publish(bus.Event{Type: "idea.updated", ProjectID: p.ID, Data: map[string]any{"session": is, "busy": false}})
		}
	}()
	fail := func(err error) {
		e.Log.Error("ticket writer", "session", id, "err", err)
		is, gerr := e.Store.GetIdeaSession(ctx, id)
		if gerr != nil {
			e.Log.Error("ticket writer: record failure", "session", id, "err", gerr)
			return
		}
		is.Messages = append(is.Messages, store.IdeaMessage{Role: "system", Text: "The Ticket Writer failed: " + err.Error(), At: store.Now()})
		if uerr := e.Store.UpdateIdeaSession(ctx, is); uerr != nil {
			e.Log.Error("ticket writer: record failure", "session", id, "err", uerr)
		}
	}
	if _, err := e.sync(ctx, p); err != nil {
		fail(err)
		return
	}
	repo := e.WS.RepoPath(p.Name)
	cfg := e.projectConfig(p, repo)
	release, err := e.acquire(ctx, otherJob("idea", id), cfg, []string{RoleTicketWriter})
	if err != nil {
		fail(err)
		return
	}
	defer release()
	is, err := e.Store.GetIdeaSession(ctx, id)
	if err != nil {
		fail(err)
		return
	}
	var conv strings.Builder
	for _, m := range is.Messages {
		fmt.Fprintf(&conv, "**%s:** %s\n\n", m.Role, m.Text)
	}
	cards, err := e.Store.ListCards(ctx, p.ID)
	if err != nil {
		fail(err)
		return
	}
	var existing strings.Builder
	for _, c := range cards {
		fmt.Fprintf(&existing, "- %s [%s%s] %s\n", c.Key, c.Column, map[bool]string{true: ", draft"}[c.IsDraft], c.Title)
	}
	mode := "existing project"
	if p.Settings.Greenfield {
		mode = "greenfield project (nothing built yet; an initializer card scaffolds the stack first)"
	}
	res, err := e.runAgent(ctx, agentReq{Job: otherJob("idea", id), Project: p, Cfg: cfg, Role: RoleTicketWriter, Dir: repo,
		Prompt: "Continue the idea chat. Ask what you need to know; write draft cards with acceptance criteria once the goal is clear.",
		Sections: []section{{Title: "Project", Body: p.Name + ": " + mode}, {Title: "Conversation so far", Body: conv.String(), Data: true},
			{Title: "Cards already on the board", Body: existing.String(), Data: true}, e.memorySection(repo, conv.String())}})
	if err != nil {
		fail(err)
		return
	}
	var out ticketsOut
	if err := res.decode(&out); err != nil {
		fail(err)
		return
	}
	if is, err = e.Store.GetIdeaSession(ctx, id); err != nil {
		fail(err)
		return
	}
	reply := out.Reply
	byTitle := map[string]int64{}
	for _, c := range cards {
		byTitle[strings.ToLower(c.Title)] = c.ID
	}
	initializer := e.openCardOfKind(ctx, p.ID, store.KindInitializer)
	var created, failed []string
	for _, tc := range out.Cards {
		c := &store.Card{ProjectID: p.ID, Title: tc.Title, Description: tc.Description, Type: tc.Type, Priority: tc.Priority, IsDraft: true}
		for _, a := range tc.AC {
			c.AC = append(c.AC, store.AC{Given: a.Given, When: a.When, Then: a.Then})
		}
		for _, t := range tc.BlockedByTitles {
			if bid, ok := byTitle[strings.ToLower(t)]; ok {
				c.BlockedBy = append(c.BlockedBy, bid)
			}
		}
		if initializer != nil {
			c.BlockedBy = append(c.BlockedBy, initializer.ID)
		}
		if err := e.CreateCard(ctx, c); err != nil {
			failed = append(failed, fmt.Sprintf("%q (%v)", tc.Title, err))
			continue
		}
		byTitle[strings.ToLower(c.Title)] = c.ID
		created = append(created, c.Key)
	}
	if len(created) > 0 {
		reply += fmt.Sprintf("\n\n(Draft cards: %s. Edit them, then send them to To do.)", strings.Join(created, ", "))
	}
	if len(failed) > 0 {
		reply += "\n\n(These cards could not be created: " + strings.Join(failed, "; ") + ".)"
	}
	if strings.TrimSpace(out.ProjectMD) != "" && initializer != nil {
		if _, err := e.saveArtifact(ctx, initializer.ID, res.RunID, "project_md", "project.md (from idea chat)", []byte(out.ProjectMD), ""); err != nil {
			reply += "\n\n(The project.md draft could not be saved: " + err.Error() + ". Ask again to regenerate it.)"
		}
	}
	is.Messages = append(is.Messages, store.IdeaMessage{Role: "ticket_writer", Text: reply, At: store.Now()})
	if err := e.Store.UpdateIdeaSession(ctx, is); err != nil {
		e.Log.Error("ticket writer: save reply", "session", id, "err", err)
	}
}
