package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

type Project struct {
	ID            int64           `json:"id"`
	Name          string          `json:"name"`
	KeyPrefix     string          `json:"key_prefix"`
	RepoURL       string          `json:"repo_url"`
	SourcePath    string          `json:"source_path"`
	DefaultBranch string          `json:"default_branch"`
	ClonePath     string          `json:"clone_path"`
	Settings      ProjectSettings `json:"settings"`
	NextCardNum   int64           `json:"-"`
	Status        string          `json:"status"`
	StatusDetail  string          `json:"status_detail"`
	CreatedAt     int64           `json:"created_at"`
}

// ProjectSettings is the per-project state kept in SQLite (not in git).
type ProjectSettings struct {
	ColumnModes    map[string]string `json:"column_modes"`    // column -> auto|manual
	HooksConfirmed bool              `json:"hooks_confirmed"` // user confirmed repo hooks/MCP servers
	Greenfield     bool              `json:"greenfield"`
	BaselineGreen  bool              `json:"baseline_green"`
	RunsSinceLib   int               `json:"runs_since_librarian"`
	HooksFound     []string          `json:"hooks_found"`
	BaselineLog    string            `json:"baseline_log,omitempty"`
	BaselineAt     int64             `json:"baseline_at,omitempty"`
	LibrarianSeen  []string          `json:"librarian_seen,omitempty"` // signature/finding keys already proposed
	// AutoMergeLow lets the factory merge low-tier PRs; DarkFactory skips the
	// human gates and merges every tier (docs/github.md). Kept here, never in
	// factory.yaml, so no committed change can turn them on.
	AutoMergeLow bool `json:"auto_merge_low"`
	DarkFactory  bool `json:"dark_factory"`
	// PRFeedback is what new feedback on a factory PR does: PRFeedbackAsk
	// ("" too) opens a gate, PRFeedbackAuto reworks the card at once.
	PRFeedback string `json:"pr_feedback"`
}

const (
	PRFeedbackAsk  = "ask"
	PRFeedbackAuto = "auto"
)

var PRFeedbackModes = []string{PRFeedbackAsk, PRFeedbackAuto}

type AC struct {
	ID     int64  `json:"id"`
	Key    string `json:"key"`
	Given  string `json:"given"`
	When   string `json:"when"`
	Then   string `json:"then"`
	Locked bool   `json:"locked"`
	// Source says who wrote it: "" the human, ACFactory or ACTicketWriter.
	// Kept out of the API; only the server sets it.
	Source string `json:"-"`
}

// Acceptance-criterion sources other than the human.
const (
	ACFactory      = "factory"
	ACTicketWriter = "ticket_writer"
)

type Card struct {
	ID               int64             `json:"id"`
	ProjectID        int64             `json:"project_id"`
	Key              string            `json:"key"`
	Title            string            `json:"title"`
	Description      string            `json:"description"`
	Type             string            `json:"type"`
	Priority         int               `json:"priority"`
	Labels           []string          `json:"labels"`
	Column           string            `json:"column"`
	Position         float64           `json:"position"`
	RiskTier         string            `json:"risk_tier"`
	PlannerTier      string            `json:"planner_tier"`
	RuleTier         string            `json:"rule_tier"`
	RiskReasons      []string          `json:"risk_reasons"`
	BlockedBy        []int64           `json:"blocked_by"`
	BackendOverrides map[string]string `json:"backend_overrides"` // role -> backend
	RunState         string            `json:"run_state"`
	HeldFor          string            `json:"held_for"`
	SpecRequested    bool              `json:"spec_requested"`
	ReturnColumn     string            `json:"return_column"`
	ReviewRound      int               `json:"review_round"`
	AllowProtected   bool              `json:"allow_protected"`
	TestAuthor       *bool             `json:"test_author"`
	IsDraft          bool              `json:"is_draft"`
	Kind             string            `json:"kind"`
	Branch           string            `json:"branch"`
	WorktreePath     string            `json:"worktree_path"`
	PushedSHA        string            `json:"pushed_sha"`
	Merged           bool              `json:"merged"`
	PreviewPort      int               `json:"preview_port"`
	PRNumber         int               `json:"pr_number"`
	PRURL            string            `json:"pr_url"`
	AutoMerge        bool              `json:"auto_merge"`
	MergeWaitSince   int64             `json:"merge_wait_since"`
	RefreshCount     int               `json:"refresh_count"`    // rebases the factory started on its own
	FeedbackRounds   int               `json:"feedback_rounds"`  // reworks started by PR feedback
	FeedbackSeenAt   string            `json:"feedback_seen_at"` // newest PR feedback handled (GitHub time)
	StageAttempt     int               `json:"stage_attempt"`
	Hint             string            `json:"hint"`
	DoneAt           *int64            `json:"done_at"`
	CreatedAt        int64             `json:"created_at"`
	UpdatedAt        int64             `json:"updated_at"`
	AC               []AC              `json:"acceptance_criteria"`
}

// Card kinds.
const (
	KindNormal      = "normal"
	KindInitializer = "initializer"
	KindBaseline    = "baseline"
	KindSetup       = "setup"
	KindLibrarian   = "librarian"
)

// GatesProject reports whether an unfinished card of this kind holds back
// every other card in its project (docs/setup.md).
func GatesProject(kind string) bool { return kind == KindInitializer || kind == KindBaseline }

const cardCols = `id, project_id, key, title, description, type, priority, labels_json, column_name, position,
 risk_tier, planner_tier, rule_tier, risk_reasons_json, blocked_by_json, backend_overrides_json, run_state, held_for,
 spec_requested, return_column, review_round, allow_protected, test_author, is_draft, kind, branch, worktree_path,
 pushed_sha, merged, preview_port, stage_attempt, hint, done_at, created_at, updated_at,
 pr_number, pr_url, auto_merge, merge_wait_since, refresh_count, feedback_rounds, feedback_seen_at`

type scanner interface{ Scan(...any) error }

func scanCard(sc scanner) (*Card, error) {
	var c Card
	var labels, reasons, blocked, overrides string
	var ta sql.NullInt64
	var done sql.NullInt64
	err := sc.Scan(&c.ID, &c.ProjectID, &c.Key, &c.Title, &c.Description, &c.Type, &c.Priority, &labels, &c.Column, &c.Position,
		&c.RiskTier, &c.PlannerTier, &c.RuleTier, &reasons, &blocked, &overrides, &c.RunState, &c.HeldFor,
		&c.SpecRequested, &c.ReturnColumn, &c.ReviewRound, &c.AllowProtected, &ta, &c.IsDraft, &c.Kind, &c.Branch, &c.WorktreePath,
		&c.PushedSHA, &c.Merged, &c.PreviewPort, &c.StageAttempt, &c.Hint, &done, &c.CreatedAt, &c.UpdatedAt,
		&c.PRNumber, &c.PRURL, &c.AutoMerge, &c.MergeWaitSince, &c.RefreshCount, &c.FeedbackRounds, &c.FeedbackSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(labels), &c.Labels)
	json.Unmarshal([]byte(reasons), &c.RiskReasons)
	json.Unmarshal([]byte(blocked), &c.BlockedBy)
	c.BlockedBy = uniqueIDs(c.BlockedBy)
	json.Unmarshal([]byte(overrides), &c.BackendOverrides)
	if c.Labels == nil {
		c.Labels = []string{}
	}
	if c.RiskReasons == nil {
		c.RiskReasons = []string{}
	}
	if c.BlockedBy == nil {
		c.BlockedBy = []int64{}
	}
	if c.BackendOverrides == nil {
		c.BackendOverrides = map[string]string{}
	}
	if ta.Valid {
		v := ta.Int64 == 1
		c.TestAuthor = &v
	}
	if done.Valid {
		c.DoneAt = &done.Int64
	}
	c.AC = []AC{}
	return &c, nil
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ---- projects

const projectCols = `id, name, key_prefix, repo_url, source_path, default_branch, clone_path, settings_json, next_card_num, status, status_detail, created_at`

func scanProject(sc scanner) (*Project, error) {
	var p Project
	var settings string
	err := sc.Scan(&p.ID, &p.Name, &p.KeyPrefix, &p.RepoURL, &p.SourcePath, &p.DefaultBranch, &p.ClonePath, &settings, &p.NextCardNum, &p.Status, &p.StatusDetail, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(settings), &p.Settings)
	if p.Settings.PRFeedback == "" {
		p.Settings.PRFeedback = PRFeedbackAsk // projects from before the setting
	}
	if p.Settings.ColumnModes == nil {
		p.Settings.ColumnModes = map[string]string{}
	}
	return &p, nil
}

func (s *Store) CreateProject(ctx context.Context, p *Project) error {
	p.CreatedAt = Now()
	if p.Status == "" {
		p.Status = "new"
	}
	res, err := s.w.ExecContext(ctx, `INSERT INTO projects(name, key_prefix, repo_url, source_path, default_branch, clone_path, settings_json, status, created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, p.Name, p.KeyPrefix, p.RepoURL, p.SourcePath, p.DefaultBranch, p.ClonePath, mustJSON(p.Settings), p.Status, p.CreatedAt)
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) GetProject(ctx context.Context, id int64) (*Project, error) {
	return scanProject(s.r.QueryRowContext(ctx, `SELECT `+projectCols+` FROM projects WHERE id=?`, id))
}

func (s *Store) ListProjects(ctx context.Context) ([]*Project, error) {
	return queryAll(ctx, s, scanProject, `SELECT `+projectCols+` FROM projects ORDER BY id`)
}

// DeleteProject deletes a project and everything recorded for it: most
// tables cascade from projects; the history tables without a foreign key are
// cleared here.
func (s *Store) DeleteProject(ctx context.Context, id int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM signature_hits WHERE project_id=?`,
			`DELETE FROM review_findings WHERE project_id=?`,
			`DELETE FROM flaky_tests WHERE project_id=?`,
			`DELETE FROM projects WHERE id=?`,
		} {
			if _, err := tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) UpdateProject(ctx context.Context, p *Project) error {
	_, err := s.w.ExecContext(ctx, `UPDATE projects SET name=?, repo_url=?, source_path=?, default_branch=?, clone_path=?, settings_json=?, status=?, status_detail=? WHERE id=?`,
		p.Name, p.RepoURL, p.SourcePath, p.DefaultBranch, p.ClonePath, mustJSON(p.Settings), p.Status, p.StatusDetail, p.ID)
	return err
}

// ---- cards

// CreateCard inserts a card and its acceptance criteria, assigning the key.
func (s *Store) CreateCard(ctx context.Context, c *Card) error {
	now := Now()
	c.CreatedAt, c.UpdatedAt = now, now
	if c.Column == "" {
		c.Column = "todo"
	}
	if c.RunState == "" {
		c.RunState = "idle"
	}
	if c.Kind == "" {
		c.Kind = KindNormal
	}
	if c.Type == "" {
		c.Type = "feature"
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var prefix string
		var num int64
		if err := tx.QueryRowContext(ctx, `SELECT key_prefix, next_card_num FROM projects WHERE id=?`, c.ProjectID).Scan(&prefix, &num); err != nil {
			return fmt.Errorf("project %d: %w", c.ProjectID, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE projects SET next_card_num=next_card_num+1 WHERE id=?`, c.ProjectID); err != nil {
			return err
		}
		c.Key = fmt.Sprintf("%s-%d", prefix, num)
		if c.Position == 0 {
			tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(position),0)+1 FROM cards WHERE project_id=? AND column_name=?`, c.ProjectID, c.Column).Scan(&c.Position)
		}
		var ta any
		if c.TestAuthor != nil {
			ta = boolInt(*c.TestAuthor)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO cards(project_id, key, title, description, type, priority, labels_json, column_name, position,
			blocked_by_json, backend_overrides_json, run_state, test_author, is_draft, kind, risk_tier, risk_reasons_json, allow_protected, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.ProjectID, c.Key, c.Title, c.Description, c.Type, c.Priority, mustJSON(nonNil(c.Labels)), c.Column, c.Position,
			mustJSON(nonNil(uniqueIDs(c.BlockedBy))), mustJSON(nonNilM(c.BackendOverrides)), c.RunState, ta, c.IsDraft, c.Kind, c.RiskTier,
			mustJSON(nonNil(c.RiskReasons)), c.AllowProtected, now, now)
		if err != nil {
			return err
		}
		c.ID, _ = res.LastInsertId()
		return replaceAC(ctx, tx, c.ID, c.AC)
	})
}

func replaceAC(ctx context.Context, tx *sql.Tx, cardID int64, acs []AC) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM acceptance_criteria WHERE card_id=?`, cardID); err != nil {
		return err
	}
	for i, a := range acs {
		if a.Key == "" {
			a.Key = fmt.Sprintf("AC-%d", i+1)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO acceptance_criteria(card_id, ac_key, given_text, when_text, then_text, locked, source) VALUES(?,?,?,?,?,?,?)`,
			cardID, a.Key, a.Given, a.When, a.Then, a.Locked, a.Source); err != nil {
			return err
		}
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// uniqueIDs drops repeated ids, keeping the first of each in order. Blocker
// lists come from several sources (the human, the Ticket Writer's titles, the
// initializer), so the same card can be named twice.
func uniqueIDs(ids []int64) []int64 {
	if len(ids) < 2 {
		return ids
	}
	seen := make(map[int64]bool, len(ids))
	out := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}
func nonNilM(v map[string]string) map[string]string {
	if v == nil {
		return map[string]string{}
	}
	return v
}

func (s *Store) GetCard(ctx context.Context, id int64) (*Card, error) {
	c, err := scanCard(s.r.QueryRowContext(ctx, `SELECT `+cardCols+` FROM cards WHERE id=?`, id))
	if err != nil {
		return nil, err
	}
	return c, s.loadAC(ctx, []*Card{c})
}

// CardProjectID returns a card's project.
func (s *Store) CardProjectID(ctx context.Context, cardID int64) (int64, error) {
	var pid int64
	err := s.r.QueryRowContext(ctx, `SELECT project_id FROM cards WHERE id=?`, cardID).Scan(&pid)
	return pid, err
}

// ListCards returns a project's cards, optionally limited to columns.
func (s *Store) ListCards(ctx context.Context, projectID int64, columns ...string) ([]*Card, error) {
	q := `SELECT ` + cardCols + ` FROM cards WHERE project_id=?`
	args := []any{projectID}
	if len(columns) > 0 {
		q += ` AND column_name IN (` + placeholders(len(columns)) + `)`
		for _, c := range columns {
			args = append(args, c)
		}
	}
	q += ` ORDER BY column_name, position, id`
	return s.queryCards(ctx, q, args...)
}

// ActiveCards returns non-draft cards of every project outside Done, without
// acceptance criteria (the scheduler does not need them).
func (s *Store) ActiveCards(ctx context.Context) ([]*Card, error) {
	return queryAll(ctx, s, scanCard, `SELECT `+cardCols+` FROM cards WHERE column_name <> 'done' AND is_draft=0 ORDER BY priority, position, id`)
}

// unfinished is the SQL test for a card that other cards still wait on: not
// in Done, or in Done with a pushed branch the user has not merged yet.
// Cards start from origin/<default>, so they see a card's work only once it
// is merged.
const unfinished = `(column_name<>'done' OR (pushed_sha<>'' AND merged=0))`

// PendingAmong returns which of ids are cards that still exist and are
// unfinished. A deleted card blocks nothing.
func (s *Store) PendingAmong(ctx context.Context, ids []int64) (map[int64]bool, error) {
	if len(ids) == 0 {
		return map[int64]bool{}, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return s.idSet(ctx, `SELECT id FROM cards WHERE `+unfinished+` AND id IN (`+placeholders(len(ids))+`)`, args...)
}

// GatedProjects lists projects with an unfinished initializer or baseline
// card. Their other cards do not start until it is merged.
func (s *Store) GatedProjects(ctx context.Context) (map[int64]bool, error) {
	return s.idSet(ctx, `SELECT DISTINCT project_id FROM cards WHERE kind IN (?, ?) AND `+unfinished, KindInitializer, KindBaseline)
}

// idSet runs a query that selects one id column and returns the ids as a set.
func (s *Store) idSet(ctx context.Context, query string, args ...any) (map[int64]bool, error) {
	ids, err := queryAll(ctx, s, func(sc scanner) (int64, error) { var id int64; return id, sc.Scan(&id) }, query, args...)
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, err
}

// AutoMergeCards lists Done cards whose PR the factory merges, not merged yet.
func (s *Store) AutoMergeCards(ctx context.Context) ([]*Card, error) {
	return queryAll(ctx, s, scanCard, `SELECT `+cardCols+` FROM cards WHERE column_name='done' AND merged=0 AND auto_merge=1 AND pr_number>0 ORDER BY project_id, id`)
}

// DoneUnmerged lists pushed Done cards not yet seen merged.

func (s *Store) DoneUnmerged(ctx context.Context) ([]*Card, error) {
	return queryAll(ctx, s, scanCard, `SELECT `+cardCols+` FROM cards WHERE column_name='done' AND merged=0 AND pushed_sha<>'' ORDER BY project_id, id`)
}

// DoneWithWorktree lists Done cards that still have a worktree.
func (s *Store) DoneWithWorktree(ctx context.Context) ([]*Card, error) {
	return queryAll(ctx, s, scanCard, `SELECT `+cardCols+` FROM cards WHERE column_name='done' AND worktree_path<>'' ORDER BY project_id, id`)
}

func (s *Store) queryCards(ctx context.Context, q string, args ...any) ([]*Card, error) {
	out, err := queryAll(ctx, s, scanCard, q, args...)
	if err != nil {
		return nil, err
	}
	return out, s.loadAC(ctx, out)
}

func (s *Store) loadAC(ctx context.Context, cards []*Card) error {
	if len(cards) == 0 {
		return nil
	}
	byID := map[int64]*Card{}
	args := make([]any, 0, len(cards))
	for _, c := range cards {
		byID[c.ID] = c
		args = append(args, c.ID)
	}
	rows, err := s.r.QueryContext(ctx, `SELECT card_id, id, ac_key, given_text, when_text, then_text, locked, source FROM acceptance_criteria
		WHERE card_id IN (`+placeholders(len(args))+`) ORDER BY card_id, id`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int64
		var a AC
		if err := rows.Scan(&cid, &a.ID, &a.Key, &a.Given, &a.When, &a.Then, &a.Locked, &a.Source); err != nil {
			return err
		}
		byID[cid].AC = append(byID[cid].AC, a)
	}
	return rows.Err()
}

// UpdateCard writes every mutable card field. Acceptance criteria are
// written separately with SetAC.
func (s *Store) UpdateCard(ctx context.Context, c *Card) error {
	c.UpdatedAt = Now()
	var ta any
	if c.TestAuthor != nil {
		ta = boolInt(*c.TestAuthor)
	}
	_, err := s.w.ExecContext(ctx, `UPDATE cards SET title=?, description=?, type=?, priority=?, labels_json=?, column_name=?, position=?,
		risk_tier=?, planner_tier=?, rule_tier=?, risk_reasons_json=?, blocked_by_json=?, backend_overrides_json=?, run_state=?, held_for=?,
		spec_requested=?, return_column=?, review_round=?, allow_protected=?, test_author=?, is_draft=?, kind=?, branch=?, worktree_path=?,
		pushed_sha=?, merged=?, preview_port=?, stage_attempt=?, hint=?, done_at=?, updated_at=?,
		pr_number=?, pr_url=?, auto_merge=?, merge_wait_since=?, refresh_count=?, feedback_rounds=?, feedback_seen_at=? WHERE id=?`,
		c.Title, c.Description, c.Type, c.Priority, mustJSON(nonNil(c.Labels)), c.Column, c.Position,
		c.RiskTier, c.PlannerTier, c.RuleTier, mustJSON(nonNil(c.RiskReasons)), mustJSON(nonNil(uniqueIDs(c.BlockedBy))), mustJSON(nonNilM(c.BackendOverrides)), c.RunState, c.HeldFor,
		c.SpecRequested, c.ReturnColumn, c.ReviewRound, c.AllowProtected, ta, c.IsDraft, c.Kind, c.Branch, c.WorktreePath,
		c.PushedSHA, c.Merged, c.PreviewPort, c.StageAttempt, c.Hint, c.DoneAt, c.UpdatedAt,
		c.PRNumber, c.PRURL, c.AutoMerge, c.MergeWaitSince, c.RefreshCount, c.FeedbackRounds, c.FeedbackSeenAt, c.ID)
	return err
}

// SetAC replaces a card's acceptance criteria.
func (s *Store) SetAC(ctx context.Context, cardID int64, acs []AC) error {
	return s.Tx(ctx, func(tx *sql.Tx) error { return replaceAC(ctx, tx, cardID, acs) })
}

func (s *Store) DeleteCard(ctx context.Context, id int64) error {
	_, err := s.w.ExecContext(ctx, `DELETE FROM cards WHERE id=?`, id)
	return err
}

// SetRunState flips only run_state; used by the scheduler around runs.
func (s *Store) SetRunState(ctx context.Context, id int64, state string) error {
	_, err := s.w.ExecContext(ctx, `UPDATE cards SET run_state=?, updated_at=? WHERE id=?`, state, Now(), id)
	return err
}

// ResetRunningCards marks every running card idle; called at startup since
// no run survives a restart.
func (s *Store) ResetRunningCards(ctx context.Context) error {
	if _, err := s.w.ExecContext(ctx, `UPDATE runs SET status='cancelled', error='factory restarted', ended_at=? WHERE status='running'`, Now()); err != nil {
		return err
	}
	_, err := s.w.ExecContext(ctx, `UPDATE cards SET run_state='idle' WHERE run_state='running'`)
	return err
}

// ---- card events

type CardEvent struct {
	ID     int64  `json:"id"`
	CardID int64  `json:"card_id"`
	From   string `json:"from_column"`
	To     string `json:"to_column"`
	Actor  string `json:"actor"`
	Reason string `json:"reason"`
	At     int64  `json:"at"`
}

func (s *Store) AddCardEvent(ctx context.Context, e *CardEvent) error {
	e.At = Now()
	res, err := s.w.ExecContext(ctx, `INSERT INTO card_events(card_id, from_column, to_column, actor, reason, at) VALUES(?,?,?,?,?,?)`,
		e.CardID, e.From, e.To, e.Actor, e.Reason, e.At)
	if err == nil {
		e.ID, _ = res.LastInsertId()
	}
	return err
}

// MovedSince reports whether the card changed column after at (ms).
func (s *Store) MovedSince(ctx context.Context, cardID, at int64) (bool, error) {
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM card_events WHERE card_id=? AND from_column<>to_column AND at>?`, cardID, at).Scan(&n)
	return n > 0, err
}

func (s *Store) ListCardEvents(ctx context.Context, cardID int64) ([]CardEvent, error) {
	return queryAll(ctx, s, func(sc scanner) (CardEvent, error) {
		var e CardEvent
		return e, sc.Scan(&e.ID, &e.CardID, &e.From, &e.To, &e.Actor, &e.Reason, &e.At)
	}, `SELECT id, card_id, from_column, to_column, actor, reason, at FROM card_events WHERE card_id=? ORDER BY id`, cardID)
}

// ---- thread

type ThreadMessage struct {
	ID     int64  `json:"id"`
	CardID int64  `json:"card_id"`
	Author string `json:"author"`
	Body   string `json:"body"`
	Kind   string `json:"kind"`
	At     int64  `json:"at"`
}

func (s *Store) AddThreadMessage(ctx context.Context, m *ThreadMessage) error {
	m.At = Now()
	res, err := s.w.ExecContext(ctx, `INSERT INTO thread_messages(card_id, author, body, kind, at) VALUES(?,?,?,?,?)`, m.CardID, m.Author, m.Body, m.Kind, m.At)
	if err == nil {
		m.ID, _ = res.LastInsertId()
	}
	return err
}

func (s *Store) ListThread(ctx context.Context, cardID int64) ([]ThreadMessage, error) {
	return queryAll(ctx, s, func(sc scanner) (ThreadMessage, error) {
		var m ThreadMessage
		return m, sc.Scan(&m.ID, &m.CardID, &m.Author, &m.Body, &m.Kind, &m.At)
	}, `SELECT id, card_id, author, body, kind, at FROM thread_messages WHERE card_id=? ORDER BY id`, cardID)
}

// ---- notes (Implementer -> Fixer only)

func (s *Store) AddCardNote(ctx context.Context, cardID, runID int64, body string) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO card_notes(card_id, run_id, body, at) VALUES(?,?,?,?)`, cardID, runID, body, Now())
	return err
}

func (s *Store) ListCardNotes(ctx context.Context, cardID int64) ([]string, error) {
	return queryAll(ctx, s, func(sc scanner) (string, error) { var b string; return b, sc.Scan(&b) },
		`SELECT body FROM card_notes WHERE card_id=? ORDER BY id`, cardID)
}
