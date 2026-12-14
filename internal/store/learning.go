package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// ---- failure signatures

// RecordSignature upserts a CI failure signature and logs which card hit it.
// It returns the number of distinct cards that have hit this signature.
func (s *Store) RecordSignature(ctx context.Context, projectID, cardID, runID int64, hash, sample string) (int, error) {
	now := Now()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO failure_signatures(hash, project_id, sample_text, first_seen, last_seen, count) VALUES(?,?,?,?,?,1)
			ON CONFLICT(project_id, hash) DO UPDATE SET count=count+1, last_seen=excluded.last_seen`, hash, projectID, sample, now, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO signature_hits(project_id, hash, card_id, run_id, at) VALUES(?,?,?,?,?)`, projectID, hash, cardID, runID, now)
		return err
	})
	if err != nil {
		return 0, err
	}
	var n int
	err = s.r.QueryRowContext(ctx, `SELECT COUNT(DISTINCT card_id) FROM signature_hits WHERE project_id=? AND hash=?`, projectID, hash).Scan(&n)
	return n, err
}

type SignatureStat struct {
	Hash   string  `json:"hash"`
	Sample string  `json:"sample"`
	Count  int     `json:"count"`
	Cards  []int64 `json:"cards"`
}

// RecurringSignatures lists signatures seen on at least minCards cards.
func (s *Store) RecurringSignatures(ctx context.Context, projectID int64, minCards int) ([]SignatureStat, error) {
	return queryAll(ctx, s, func(sc scanner) (SignatureStat, error) {
		var st SignatureStat
		var cards string
		err := sc.Scan(&st.Hash, &st.Sample, &st.Count, &cards)
		json.Unmarshal([]byte(cards), &st.Cards)
		return st, err
	}, `SELECT f.hash, f.sample_text, f.count, json_group_array(DISTINCT h.card_id)
		FROM failure_signatures f JOIN signature_hits h ON h.project_id=f.project_id AND h.hash=f.hash
		WHERE f.project_id=? GROUP BY f.hash HAVING COUNT(DISTINCT h.card_id) >= ?`, projectID, minCards)
}

// ---- review findings

// RecordFinding stores a reviewer finding and returns how many times the
// same normalized finding has been raised in the project.
func (s *Store) RecordFinding(ctx context.Context, projectID, cardID, runID int64, key, body string) (int, error) {
	if _, err := s.w.ExecContext(ctx, `INSERT INTO review_findings(project_id, card_id, run_id, finding_key, body, at) VALUES(?,?,?,?,?,?)`,
		projectID, cardID, runID, key, body, Now()); err != nil {
		return 0, err
	}
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM review_findings WHERE project_id=? AND finding_key=?`, projectID, key).Scan(&n)
	return n, err
}

type FindingStat struct {
	Key   string  `json:"key"`
	Body  string  `json:"body"`
	Count int     `json:"count"`
	Cards []int64 `json:"cards"`
}

func (s *Store) RecurringFindings(ctx context.Context, projectID int64, min int) ([]FindingStat, error) {
	return queryAll(ctx, s, func(sc scanner) (FindingStat, error) {
		var f FindingStat
		var cards string
		err := sc.Scan(&f.Key, &f.Body, &f.Count, &cards)
		json.Unmarshal([]byte(cards), &f.Cards)
		return f, err
	}, `SELECT finding_key, MIN(body), COUNT(*), json_group_array(DISTINCT card_id) FROM review_findings
		WHERE project_id=? GROUP BY finding_key HAVING COUNT(*) >= ?`, projectID, min)
}

// ---- flaky tests

func (s *Store) RecordFlaky(ctx context.Context, projectID, cardID int64, step, sample string) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO flaky_tests(project_id, card_id, step, sample, at) VALUES(?,?,?,?,?)`, projectID, cardID, step, sample, Now())
	return err
}

// ListFlaky returns samples of recent flaky test failures.
func (s *Store) ListFlaky(ctx context.Context, projectID int64, limit int) ([]string, error) {
	return queryAll(ctx, s, func(sc scanner) (string, error) { var v string; return v, sc.Scan(&v) },
		`SELECT sample FROM flaky_tests WHERE project_id=? ORDER BY id DESC LIMIT ?`, projectID, limit)
}

// ---- memory proposals

type MemoryProposal struct {
	ID        int64           `json:"id"`
	ProjectID int64           `json:"project_id"`
	Title     string          `json:"title"`
	Diff      string          `json:"diff"`
	Evidence  json.RawMessage `json:"evidence"`
	Status    string          `json:"status"`
	CreatedAt int64           `json:"created_at"`
}

func (s *Store) CreateMemoryProposal(ctx context.Context, m *MemoryProposal) error {
	m.CreatedAt = Now()
	m.Status = "open"
	if len(m.Evidence) == 0 {
		m.Evidence = json.RawMessage(`{}`)
	}
	res, err := s.w.ExecContext(ctx, `INSERT INTO memory_proposals(project_id, title, diff, evidence_json, status, created_at) VALUES(?,?,?,?,?,?)`,
		m.ProjectID, m.Title, m.Diff, string(m.Evidence), m.Status, m.CreatedAt)
	if err == nil {
		m.ID, _ = res.LastInsertId()
	}
	return err
}

// ---- idea sessions (Ticket Writer chat)

type IdeaMessage struct {
	Role string `json:"role"` // human | ticket_writer
	Text string `json:"text"`
	At   int64  `json:"at"`
	// Images are attachment ids the human sent with the message.
	Images []int64 `json:"images,omitempty"`
}

type IdeaSession struct {
	ID        int64         `json:"id"`
	ProjectID int64         `json:"project_id"`
	Backend   string        `json:"backend"`
	SessionID string        `json:"session_id"`
	Messages  []IdeaMessage `json:"messages"`
	CreatedAt int64         `json:"created_at"`
	UpdatedAt int64         `json:"updated_at"`
}

func (s *Store) CreateIdeaSession(ctx context.Context, is *IdeaSession) error {
	now := Now()
	is.CreatedAt, is.UpdatedAt = now, now
	if is.Messages == nil {
		is.Messages = []IdeaMessage{}
	}
	res, err := s.w.ExecContext(ctx, `INSERT INTO idea_sessions(project_id, backend, session_id, messages_json, created_at, updated_at) VALUES(?,?,?,?,?,?)`,
		is.ProjectID, is.Backend, is.SessionID, mustJSON(is.Messages), now, now)
	if err == nil {
		is.ID, _ = res.LastInsertId()
	}
	return err
}

func (s *Store) GetIdeaSession(ctx context.Context, id int64) (*IdeaSession, error) {
	var is IdeaSession
	var msgs string
	err := s.r.QueryRowContext(ctx, `SELECT id, project_id, backend, session_id, messages_json, created_at, updated_at FROM idea_sessions WHERE id=?`, id).
		Scan(&is.ID, &is.ProjectID, &is.Backend, &is.SessionID, &msgs, &is.CreatedAt, &is.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(msgs), &is.Messages)
	return &is, nil
}

func (s *Store) UpdateIdeaSession(ctx context.Context, is *IdeaSession) error {
	is.UpdatedAt = Now()
	_, err := s.w.ExecContext(ctx, `UPDATE idea_sessions SET session_id=?, messages_json=?, updated_at=? WHERE id=?`, is.SessionID, mustJSON(is.Messages), is.UpdatedAt, is.ID)
	return err
}

// ---- retention

// Prune deletes data older than the retention windows (in days).
func (s *Store) Prune(ctx context.Context, runsDays, eventsDays, sigDays int) error {
	day := int64(24 * 3600 * 1000)
	now := Now()
	stmts := []struct {
		q   string
		arg int64
	}{
		{`DELETE FROM run_events WHERE run_id IN (SELECT id FROM runs WHERE started_at < ?)`, now - int64(eventsDays)*day},
		{`DELETE FROM runs WHERE started_at < ? AND status <> 'running'`, now - int64(runsDays)*day},
		{`DELETE FROM failure_signatures WHERE last_seen < ?`, now - int64(sigDays)*day},
		{`DELETE FROM signature_hits WHERE at < ?`, now - int64(sigDays)*day},
		// Uploads never sent with an idea chat message.
		{`DELETE FROM attachments WHERE card_id IS NULL AND idea_session_id IS NULL AND created_at < ?`, now - day},
	}
	for _, st := range stmts {
		if _, err := s.w.ExecContext(ctx, st.q, st.arg); err != nil {
			return err
		}
	}
	return nil
}
