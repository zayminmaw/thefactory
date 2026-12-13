package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"thefactory/internal/board"
	"thefactory/internal/ci"
	"thefactory/internal/gitx"
	"thefactory/internal/store"
)

// maybeLibrarian opens a Librarian card when a project has run enough or a
// failure or finding keeps recurring (docs/memory.md › How the Librarian learns).
func (e *Engine) maybeLibrarian(ctx context.Context) {
	projects, err := e.Store.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, p := range projects {
		if p.Status != "ready" {
			continue
		}
		if e.openCardOfKind(ctx, p.ID, store.KindLibrarian) != nil {
			continue
		}
		cfg := e.projectConfig(p, e.WS.RepoPath(p.Name))
		ev := e.librarianEvidence(ctx, p)
		every := cfg.Roles.Librarian.EveryRuns
		if len(ev.keys) == 0 && (every <= 0 || p.Settings.RunsSinceLib < every) {
			continue
		}
		e.StartLibrarian(ctx, p.ID, ev)
	}
}

type libEvidence struct {
	keys     []string
	text     string
	cardKeys []int64
}

func (e *Engine) librarianEvidence(ctx context.Context, p *store.Project) libEvidence {
	seen := map[string]bool{}
	for _, k := range p.Settings.LibrarianSeen {
		seen[k] = true
	}
	var ev libEvidence
	var b strings.Builder
	sigs, _ := e.Store.RecurringSignatures(ctx, p.ID, 3)
	for _, s := range sigs {
		if seen["sig:"+s.Hash] {
			continue
		}
		ev.keys = append(ev.keys, "sig:"+s.Hash)
		ev.cardKeys = append(ev.cardKeys, s.Cards...)
		fmt.Fprintf(&b, "### CI failure seen on %d cards (signature %s)\n```text\n%s\n```\n", len(s.Cards), s.Hash, ci.Tail(s.Sample, 1500))
	}
	fs, _ := e.Store.RecurringFindings(ctx, p.ID, 3)
	for _, f := range fs {
		if seen["finding:"+f.Key] {
			continue
		}
		ev.keys = append(ev.keys, "finding:"+f.Key)
		ev.cardKeys = append(ev.cardKeys, f.Cards...)
		fmt.Fprintf(&b, "### Review finding raised %d times\n%s\n", f.Count, f.Body)
	}
	flaky, _ := e.Store.ListFlaky(ctx, p.ID, 10)
	if len(flaky) > 0 {
		b.WriteString("### Recent flaky tests\n")
		for _, f := range flaky {
			fmt.Fprintf(&b, "```text\n%s\n```\n", ci.Tail(f, 600))
		}
	}
	ev.text = b.String()
	return ev
}

// StartLibrarian creates the Librarian card; it starts in Building.
func (e *Engine) StartLibrarian(ctx context.Context, projectID int64, ev libEvidence) (*store.Card, error) {
	p, err := e.Store.GetProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if ev.text == "" && ev.keys == nil {
		ev = e.librarianEvidence(ctx, p)
	}
	c := &store.Card{ProjectID: projectID, Title: "Librarian: memory proposal", Kind: store.KindLibrarian, Type: "chore", Priority: 3,
		AllowProtected: true, RiskTier: board.TierHigh, RiskReasons: []string{"high: memory and agent instructions"},
		Description: "Proposed changes to .factory/memory, CLAUDE.md, AGENTS.md or skill overrides, drawn from recent runs.\n\n" + ev.text,
		AC:          []store.AC{{Given: "the evidence in this card", When: "an agent works on this repo again", Then: "the memory change prevents the repeated mistake"}}}
	if err := e.CreateCard(ctx, c); err != nil {
		return nil, err
	}
	evb, _ := json.Marshal(map[string]any{"keys": ev.keys, "cards": ev.cardKeys})
	e.artifact(ctx, c.ID, 0, "librarian_evidence", "evidence.json", evb, "")
	e.updateProject(ctx, projectID, func(p *store.Project) {
		p.Settings.RunsSinceLib = 0
		p.Settings.LibrarianSeen = append(p.Settings.LibrarianSeen, ev.keys...)
	})
	unlock := e.lockCard(c.ID)
	defer unlock()
	fresh, err := e.Store.GetCard(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return fresh, e.move(ctx, fresh, board.Building, "system", "librarian triggered")
}

// stageLibrarian runs the Librarian in the card's worktree and turns its
// edits into a proposal gate.
func (e *Engine) stageLibrarian(ctx context.Context, se *stageEnv, gen int64) error {
	runs, _ := e.recentRunSummary(ctx, se.proj.ID)
	sections := []section{
		{Title: "Evidence", Body: se.card.Description, Data: true},
		{Title: "Recent runs", Body: runs},
	}
	if se.card.Hint != "" {
		sections = append(sections, section{Title: "Human's note on the last proposal", Body: se.card.Hint, Data: true})
	}
	before, err := gitx.Head(ctx, e.Runner, se.wt)
	if err != nil {
		return err
	}
	res, err := e.runAgent(ctx, agentReq{Card: se.card, Project: se.proj, Cfg: se.cfg, Role: RoleLibrarian, Dir: se.wt,
		Prompt:   "Propose the smallest memory or skill change that would stop these mistakes from repeating. Edit only .factory/memory/, .factory/skills/, CLAUDE.md or AGENTS.md.",
		Sections: sections})
	if err != nil {
		return err
	}
	var lo librarianOut
	res.decode(&lo)
	if _, err := gitx.CommitAll(ctx, e.Runner, se.wt, "docs(memory): "+cmp.Or(lo.Title, "librarian proposal")); err != nil {
		return e.guardStop(ctx, se.card.ID, gen, board.Building, fmt.Errorf("commit the Librarian's proposal: %w", err))
	}
	files, err := e.filesSince(ctx, se.wt, before)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !(strings.HasPrefix(f, ".factory/memory/") || strings.HasPrefix(f, ".factory/skills/") || f == "CLAUDE.md" || f == "AGENTS.md") {
			return e.guardStop(ctx, se.card.ID, gen, board.Building, fmt.Errorf("librarian edited %s, outside memory and skills", f))
		}
	}
	diff, err := e.diffText(ctx, se)
	if err != nil {
		return err
	}
	ev, err := json.Marshal(map[string]any{"card": se.card.Key, "rationale": lo.Rationale})
	if err != nil {
		return err
	}
	m := &store.MemoryProposal{ProjectID: se.proj.ID, Title: lo.Title, Diff: diff, Evidence: ev}
	if err := e.Store.CreateMemoryProposal(ctx, m); err != nil {
		return err
	}
	if _, err := e.saveArtifact(ctx, se.card.ID, res.RunID, "diff", "memory proposal diff", []byte(diff), ""); err != nil {
		return err
	}
	return e.apply(ctx, se.card.ID, gen, func(c *store.Card, p *store.Project) error {
		c.Hint = ""
		if len(files) == 0 {
			c.Labels = append(c.Labels, "no-change")
			return e.move(ctx, c, board.Done, RoleLibrarian, "nothing to propose")
		}
		return e.escalate(ctx, c, "memory_proposal", board.Done, cmp.Or(lo.Title, "memory proposal")+": "+lo.Rationale, map[string]any{"proposal_id": m.ID, "files": files})
	})
}

func (e *Engine) recentRunSummary(ctx context.Context, projectID int64) (string, error) {
	rows, err := e.Store.Query(ctx, `SELECT r.role, r.status, r.error, COALESCE(c.key,'') FROM runs r LEFT JOIN cards c ON c.id=r.card_id
		WHERE r.project_id=? ORDER BY r.id DESC LIMIT 40`, projectID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var role, status, errText, key string
		rows.Scan(&role, &status, &errText, &key)
		fmt.Fprintf(&b, "- %s %s %s %s\n", key, role, status, ci.Tail(errText, 200))
	}
	return b.String(), nil
}
