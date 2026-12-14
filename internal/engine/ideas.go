package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"thefactory/internal/board"
	"thefactory/internal/bus"
	"thefactory/internal/store"
)

// IdeaTurn adds the human's message to a Ticket Writer chat and runs the
// Ticket Writer in the background. Draft cards it writes land in To do as
// drafts; it never moves them to Ready. imageIDs are uploads of the project
// (AddAttachment without a card) sent with the message.
func (e *Engine) IdeaTurn(ctx context.Context, projectID, sessionID int64, message string, imageIDs []int64) (*store.IdeaSession, error) {
	if strings.TrimSpace(message) == "" && len(imageIDs) == 0 {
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
	release := func() {
		e.mu.Lock()
		delete(e.ideaBusy, is.ID)
		e.mu.Unlock()
	}
	if len(imageIDs) > 0 {
		if err := e.Store.ClaimForIdea(ctx, projectID, is.ID, imageIDs); err != nil {
			release()
			if errors.Is(err, store.ErrNotFound) {
				return nil, invalid("an attached image is missing or belongs elsewhere; attach it again")
			}
			return nil, err
		}
	}
	is.Messages = append(is.Messages, store.IdeaMessage{Role: "human", Text: message, At: store.Now(), Images: imageIDs})
	if err := e.Store.UpdateIdeaSession(ctx, is); err != nil {
		release()
		return nil, err
	}
	e.Bus.Publish(bus.Event{Type: "idea.updated", ProjectID: projectID, Data: map[string]any{"session": is, "busy": true}})
	if err := e.ProjectBackground(projectID, "idea", func(ctx context.Context) error { e.ideaRun(ctx, p, is.ID); return nil }); err != nil {
		release()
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
		if len(m.Images) > 0 {
			ids := make([]string, len(m.Images))
			for i, id := range m.Images {
				ids[i] = fmt.Sprint(id)
			}
			fmt.Fprintf(&conv, "(attached images: %s)\n\n", strings.Join(ids, ", "))
		}
	}
	images, err := e.Store.ListIdeaAttachments(ctx, id)
	if err != nil {
		fail(err)
		return
	}
	chatImages := map[int64]bool{}
	for _, a := range images {
		chatImages[a.ID] = true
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
	res, err := e.runAgent(ctx, agentReq{Job: otherJob("idea", id), Project: p, Cfg: cfg, Role: RoleTicketWriter, Dir: repo, Images: images,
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
	var created, failed, imgFailed []string
	for _, tc := range out.Cards {
		c := &store.Card{ProjectID: p.ID, Title: tc.Title, Description: tc.Description, Type: tc.Type, Priority: tc.Priority, IsDraft: true}
		for _, a := range tc.AC {
			c.AC = append(c.AC, a.toStore())
		}
		for _, t := range tc.BlockedByTitles {
			if bid, ok := byTitle[strings.ToLower(t)]; ok {
				c.BlockedBy = append(c.BlockedBy, bid)
			}
		}
		if initializer != nil { // the store drops repeats
			c.BlockedBy = append(c.BlockedBy, initializer.ID)
		}
		if err := e.CreateCard(ctx, c); err != nil {
			failed = append(failed, fmt.Sprintf("%q (%v)", tc.Title, err))
			continue
		}
		byTitle[strings.ToLower(c.Title)] = c.ID
		created = append(created, c.Key)
		for _, img := range tc.ImageIDs {
			if !chatImages[img] {
				continue // not this chat's image
			}
			if err := e.Store.CopyAttachmentToCard(ctx, img, c.ID); err != nil {
				imgFailed = append(imgFailed, fmt.Sprintf("image %d on %s (%v)", img, c.Key, err))
			}
		}
	}
	if len(created) > 0 {
		reply += fmt.Sprintf("\n\n(Draft cards: %s. Edit them, then send them to To do.)", strings.Join(created, ", "))
	}
	if len(failed) > 0 {
		reply += "\n\n(These cards could not be created: " + strings.Join(failed, "; ") + ".)"
	}
	if len(imgFailed) > 0 {
		reply += "\n\n(These images could not be attached: " + strings.Join(imgFailed, "; ") + ". Attach them to the drafts by hand.)"
	}
	if initializer != nil && strings.TrimSpace(out.Initializer.Stack) != "" {
		reply += "\n\n(" + e.applyInitializer(ctx, initializer.ID, out) + ")"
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

// maxInitializerExtraAC caps the Ticket Writer's criteria on top of the fixed
// three, so the card stays one session's work.
const maxInitializerExtraAC = 3

// applyInitializer writes the stack the idea chat settled on into the open
// initializer card, keeping its fixed duties and criteria and the human's
// own edits. It only
// rewrites a card that has not started, so a run never sees its spec change
// underneath it. It returns a note for the Ticket Writer's reply.
func (e *Engine) applyInitializer(ctx context.Context, id int64, out ticketsOut) string {
	unlock := e.lockCard(id)
	defer unlock()
	c, err := e.Store.GetCard(ctx, id)
	if err != nil {
		return "The stack could not be written into the initializer card: " + err.Error()
	}
	if c.Column != board.ToDo || c.RunState == "running" || c.HeldFor != "" {
		return fmt.Sprintf("%s has already started, so the stack was not written into it. Send it back to To do to update it.", c.Key)
	}
	c.Description = withInitializerStack(c.Description, out.Initializer.Stack)
	ac := initializerAC()
	// The Ticket Writer sometimes restates a criterion already on the card.
	// One with the same Given and When is a repeat (the Spec Checker flags it
	// as a duplicate), so it is dropped.
	seen := map[string]int{} // scenario -> index in ac
	for i, a := range ac {
		seen[acScenario(a.Given, a.When)] = i
	}
	// The human's criteria stay; one with a fixed criterion's scenario
	// replaces it. The Ticket Writer's criteria from earlier turns go: this
	// turn's restate the stack as it stands now.
	for _, a := range c.AC {
		if a.Source != "" {
			continue
		}
		a.ID, a.Key = 0, ""
		k := acScenario(a.Given, a.When)
		if i, ok := seen[k]; ok {
			if ac[i].Source == store.ACFactory {
				ac[i] = a
			}
			continue
		}
		seen[k] = len(ac)
		ac = append(ac, a)
	}
	extra := 0
	for _, a := range out.Initializer.AC {
		k := acScenario(a.Given, a.When)
		if _, ok := seen[k]; ok || extra == maxInitializerExtraAC {
			continue
		}
		seen[k] = len(ac)
		extra++
		s := a.toStore()
		s.Source = store.ACTicketWriter
		ac = append(ac, s)
	}
	if err := e.Store.UpdateCard(ctx, c); err != nil {
		return "The stack could not be written into " + c.Key + ": " + err.Error()
	}
	if err := e.Store.SetAC(ctx, id, ac); err != nil {
		return "The stack's criteria could not be written into " + c.Key + ": " + err.Error()
	}
	if fresh, err := e.Store.GetCard(ctx, id); err == nil {
		e.publishCard(fresh)
	}
	return fmt.Sprintf("%s %q now names this stack and scaffolds it before the other cards.", c.Key, c.Title)
}

// acScenario normalizes a criterion's Given and When for duplicate checks.
func acScenario(given, when string) string {
	norm := func(s string) string {
		return strings.Join(strings.Fields(strings.ToLower(strings.TrimRight(strings.TrimSpace(s), "."))), " ")
	}
	return norm(given) + "\x00" + norm(when)
}
