package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

type Run struct {
	ID              int64   `json:"id"`
	ProjectID       int64   `json:"project_id"`
	CardID          *int64  `json:"card_id"`
	Role            string  `json:"role"`
	Backend         string  `json:"backend"`
	Model           string  `json:"model"`
	Attempt         int     `json:"attempt"`
	Status          string  `json:"status"`
	ExitCode        *int    `json:"exit_code"`
	Error           string  `json:"error"`
	NumTurns        int     `json:"num_turns"`
	StartedAt       int64   `json:"started_at"`
	EndedAt         *int64  `json:"ended_at"`
	CostEstimateUSD float64 `json:"cost_estimate_usd"`
	SessionID       string  `json:"session_id"`
	// Token counts from the CLI. Prompt tokens are split by billing: new
	// input, written to the prompt cache, read from it.
	InputTokens       int64 `json:"input_tokens"`
	CacheWriteTokens  int64 `json:"cache_write_tokens"`
	CacheReadTokens   int64 `json:"cache_read_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
	PeakContextTokens int64 `json:"peak_context_tokens"` // largest single-turn prompt
}

const runCols = `id, project_id, card_id, role, backend, model, attempt, status, exit_code, error, num_turns, started_at, ended_at, cost_estimate_usd, session_id, input_tokens, cache_write_tokens, cache_read_tokens, output_tokens, peak_context_tokens`

func scanRun(sc scanner) (*Run, error) {
	var r Run
	var card, exit, ended sql.NullInt64
	err := sc.Scan(&r.ID, &r.ProjectID, &card, &r.Role, &r.Backend, &r.Model, &r.Attempt, &r.Status, &exit, &r.Error, &r.NumTurns, &r.StartedAt, &ended, &r.CostEstimateUSD, &r.SessionID,
		&r.InputTokens, &r.CacheWriteTokens, &r.CacheReadTokens, &r.OutputTokens, &r.PeakContextTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if card.Valid {
		r.CardID = &card.Int64
	}
	if exit.Valid {
		v := int(exit.Int64)
		r.ExitCode = &v
	}
	if ended.Valid {
		r.EndedAt = &ended.Int64
	}
	return &r, nil
}

func (s *Store) CreateRun(ctx context.Context, r *Run) error {
	r.StartedAt = Now()
	if r.Status == "" {
		r.Status = "running"
	}
	res, err := s.w.ExecContext(ctx, `INSERT INTO runs(project_id, card_id, role, backend, model, attempt, status, started_at) VALUES(?,?,?,?,?,?,?,?)`,
		r.ProjectID, r.CardID, r.Role, r.Backend, r.Model, r.Attempt, r.Status, r.StartedAt)
	if err == nil {
		r.ID, _ = res.LastInsertId()
	}
	return err
}

func (s *Store) FinishRun(ctx context.Context, r *Run) error {
	now := Now()
	r.EndedAt = &now
	_, err := s.w.ExecContext(ctx, `UPDATE runs SET status=?, exit_code=?, error=?, num_turns=?, ended_at=?, cost_estimate_usd=?, session_id=?, model=?,
		input_tokens=?, cache_write_tokens=?, cache_read_tokens=?, output_tokens=?, peak_context_tokens=? WHERE id=?`,
		r.Status, r.ExitCode, r.Error, r.NumTurns, now, r.CostEstimateUSD, r.SessionID, r.Model,
		r.InputTokens, r.CacheWriteTokens, r.CacheReadTokens, r.OutputTokens, r.PeakContextTokens, r.ID)
	return err
}

func (s *Store) GetRun(ctx context.Context, id int64) (*Run, error) {
	return scanRun(s.r.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs WHERE id=?`, id))
}

// CountRuns counts a card's runs of one role.
func (s *Store) CountRuns(ctx context.Context, cardID int64, role string) (int, error) {
	var n int
	err := s.r.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE card_id=? AND role=?`, cardID, role).Scan(&n)
	return n, err
}

func (s *Store) ListRuns(ctx context.Context, cardID int64) ([]*Run, error) {
	return queryAll(ctx, s, scanRun, `SELECT `+runCols+` FROM runs WHERE card_id=? ORDER BY id`, cardID)
}

// LatestRun returns a card's most recent run of a role.
func (s *Store) LatestRun(ctx context.Context, cardID int64, role string) (*Run, error) {
	return scanRun(s.r.QueryRowContext(ctx, `SELECT `+runCols+` FROM runs WHERE card_id=? AND role=? ORDER BY id DESC LIMIT 1`, cardID, role))
}

// FixerRunCounts counts Fixer runs per card in a project.
func (s *Store) FixerRunCounts(ctx context.Context, projectID int64) (map[int64]int, error) {
	type row struct {
		card int64
		n    int
	}
	rows, err := queryAll(ctx, s, func(sc scanner) (row, error) { var r row; return r, sc.Scan(&r.card, &r.n) },
		`SELECT card_id, COUNT(*) FROM runs WHERE project_id=? AND role='fixer' AND card_id IS NOT NULL GROUP BY card_id`, projectID)
	out := map[int64]int{}
	for _, r := range rows {
		out[r.card] = r.n
	}
	return out, err
}

// ---- run events

type RunEvent struct {
	RunID   int64           `json:"run_id"`
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	At      int64           `json:"at"`
}

var gzPool = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzPool.Get().(*gzip.Writer)
	w.Reset(&buf)
	w.Write(b)
	w.Close()
	gzPool.Put(w)
	return buf.Bytes()
}

func gunzip(b []byte) []byte {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return b
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return b
	}
	return out
}

func (s *Store) AddRunEvent(ctx context.Context, e *RunEvent) error {
	if e.At == 0 {
		e.At = Now()
	}
	_, err := s.w.ExecContext(ctx, `INSERT INTO run_events(run_id, seq, type, payload, at) VALUES(?,?,?,?,?)`, e.RunID, e.Seq, e.Type, gz(e.Payload), e.At)
	return err
}

// ListRunEvents pages events after seq (exclusive).
func (s *Store) ListRunEvents(ctx context.Context, runID, afterSeq int64, limit int) ([]RunEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	return queryAll(ctx, s, func(sc scanner) (RunEvent, error) {
		var e RunEvent
		var p []byte
		err := sc.Scan(&e.RunID, &e.Seq, &e.Type, &p, &e.At)
		e.Payload = gunzip(p)
		return e, err
	}, `SELECT run_id, seq, type, payload, at FROM run_events WHERE run_id=? AND seq>? ORDER BY seq LIMIT ?`, runID, afterSeq, limit)
}

// ---- artifacts

type Artifact struct {
	ID        int64  `json:"id"`
	CardID    *int64 `json:"card_id"`
	RunID     *int64 `json:"run_id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Blob      []byte `json:"-"`
	SHA256    string `json:"sha256"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) AddArtifact(ctx context.Context, a *Artifact) error {
	a.CreatedAt = Now()
	res, err := s.w.ExecContext(ctx, `INSERT INTO artifacts(card_id, run_id, kind, name, path, blob, sha256, created_at) VALUES(?,?,?,?,?,?,?,?)`,
		a.CardID, a.RunID, a.Kind, a.Name, a.Path, a.Blob, a.SHA256, a.CreatedAt)
	if err == nil {
		a.ID, _ = res.LastInsertId()
	}
	return err
}

func scanArtifact(sc scanner, withBlob bool) (*Artifact, error) {
	var a Artifact
	var card, run sql.NullInt64
	dest := []any{&a.ID, &card, &run, &a.Kind, &a.Name, &a.Path, &a.SHA256, &a.CreatedAt}
	if withBlob {
		dest = append(dest, &a.Blob)
	}
	if err := sc.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if card.Valid {
		a.CardID = &card.Int64
	}
	if run.Valid {
		a.RunID = &run.Int64
	}
	return &a, nil
}

// ListArtifacts lists a card's artifacts without blobs, newest first.
func (s *Store) ListArtifacts(ctx context.Context, cardID int64) ([]*Artifact, error) {
	return queryAll(ctx, s, func(sc scanner) (*Artifact, error) { return scanArtifact(sc, false) },
		`SELECT id, card_id, run_id, kind, name, path, sha256, created_at FROM artifacts WHERE card_id=? ORDER BY id DESC`, cardID)
}

func (s *Store) GetArtifact(ctx context.Context, id int64) (*Artifact, error) {
	return scanArtifact(s.r.QueryRowContext(ctx, `SELECT id, card_id, run_id, kind, name, path, sha256, created_at, blob FROM artifacts WHERE id=?`, id), true)
}

// LatestArtifact returns the newest artifact of a kind for a card.
func (s *Store) LatestArtifact(ctx context.Context, cardID int64, kind string) (*Artifact, error) {
	return scanArtifact(s.r.QueryRowContext(ctx, `SELECT id, card_id, run_id, kind, name, path, sha256, created_at, blob FROM artifacts WHERE card_id=? AND kind=? ORDER BY id DESC LIMIT 1`, cardID, kind), true)
}

// LatestArtifactBlobs returns, per card, the blob of its newest artifact of
// a kind. Cards without one are absent.
func (s *Store) LatestArtifactBlobs(ctx context.Context, kind string, cardIDs []int64) (map[int64][]byte, error) {
	out := map[int64][]byte{}
	if len(cardIDs) == 0 {
		return out, nil
	}
	args := []any{kind}
	for _, id := range cardIDs {
		args = append(args, id)
	}
	type row struct {
		card int64
		blob []byte
	}
	rows, err := queryAll(ctx, s, func(sc scanner) (row, error) { var r row; return r, sc.Scan(&r.card, &r.blob) },
		`SELECT card_id, blob FROM artifacts WHERE id IN (SELECT MAX(id) FROM artifacts WHERE kind=? AND card_id IN (`+placeholders(len(cardIDs))+`) GROUP BY card_id)`, args...)
	for _, r := range rows {
		out[r.card] = r.blob
	}
	return out, err
}

// ---- gates

type Gate struct {
	ID           int64           `json:"id"`
	ProjectID    int64           `json:"project_id"`
	CardID       *int64          `json:"card_id"`
	Kind         string          `json:"kind"`
	Status       string          `json:"status"`
	ReturnColumn string          `json:"return_column"`
	Summary      string          `json:"summary"`
	Payload      json.RawMessage `json:"payload"`
	OpenedAt     int64           `json:"opened_at"`
	DecidedBy    string          `json:"decided_by"`
	DecidedAt    *int64          `json:"decided_at"`
	Note         string          `json:"note"`
}

const gateCols = `id, project_id, card_id, kind, status, return_column, summary, payload_json, opened_at, decided_by, decided_at, note`

func scanGate(sc scanner) (*Gate, error) {
	var g Gate
	var card, dec sql.NullInt64
	var payload string
	if err := sc.Scan(&g.ID, &g.ProjectID, &card, &g.Kind, &g.Status, &g.ReturnColumn, &g.Summary, &payload, &g.OpenedAt, &g.DecidedBy, &dec, &g.Note); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	g.Payload = json.RawMessage(payload)
	if card.Valid {
		g.CardID = &card.Int64
	}
	if dec.Valid {
		g.DecidedAt = &dec.Int64
	}
	return &g, nil
}

func (s *Store) CreateGate(ctx context.Context, g *Gate) error {
	g.OpenedAt = Now()
	g.Status = "open"
	if len(g.Payload) == 0 {
		g.Payload = json.RawMessage(`{}`)
	}
	res, err := s.w.ExecContext(ctx, `INSERT INTO gates(project_id, card_id, kind, status, return_column, summary, payload_json, opened_at) VALUES(?,?,?,?,?,?,?,?)`,
		g.ProjectID, g.CardID, g.Kind, g.Status, g.ReturnColumn, g.Summary, string(g.Payload), g.OpenedAt)
	if err == nil {
		g.ID, _ = res.LastInsertId()
	}
	return err
}

func (s *Store) GetGate(ctx context.Context, id int64) (*Gate, error) {
	return scanGate(s.r.QueryRowContext(ctx, `SELECT `+gateCols+` FROM gates WHERE id=?`, id))
}

// DecideGate closes an open gate. It fails if the gate is no longer open.
func (s *Store) DecideGate(ctx context.Context, id int64, status, by, note string) error {
	res, err := s.w.ExecContext(ctx, `UPDATE gates SET status=?, decided_by=?, decided_at=?, note=? WHERE id=? AND status='open'`, status, by, Now(), note, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("gate is not open")
	}
	return nil
}

// ListOpenGates lists open gates, oldest first; projectID 0 means all.
func (s *Store) ListOpenGates(ctx context.Context, projectID int64) ([]*Gate, error) {
	q := `SELECT ` + gateCols + ` FROM gates WHERE status='open'`
	args := []any{}
	if projectID != 0 {
		q += ` AND project_id=?`
		args = append(args, projectID)
	}
	return queryAll(ctx, s, scanGate, q+` ORDER BY opened_at`, args...)
}

// OpenGateForCard returns the card's open gate, if any.
func (s *Store) OpenGateForCard(ctx context.Context, cardID int64) (*Gate, error) {
	return scanGate(s.r.QueryRowContext(ctx, `SELECT `+gateCols+` FROM gates WHERE card_id=? AND status='open' ORDER BY id DESC LIMIT 1`, cardID))
}

// CloseOpenGatesForCard rejects any open gates of a card (used when a human
// moves the card by hand) and returns the gates it closed.
func (s *Store) CloseOpenGatesForCard(ctx context.Context, cardID int64, note string) ([]*Gate, error) {
	return queryOn(ctx, s.w, scanGate, `UPDATE gates SET status='rejected', decided_by='human', decided_at=?, note=? WHERE card_id=? AND status='open' RETURNING `+gateCols, Now(), note, cardID)
}

// ---- backends

type BackendRow struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	SignedIn         bool   `json:"signed_in"`
	RateLimitedUntil *int64 `json:"rate_limited_until"`
	LastCheck        *int64 `json:"last_check"`
	Detail           string `json:"detail"`
}

func (s *Store) UpsertBackend(ctx context.Context, b *BackendRow) error {
	_, err := s.w.ExecContext(ctx, `INSERT INTO backends(name, version, signed_in, rate_limited_until, last_check, detail) VALUES(?,?,?,?,?,?)
		ON CONFLICT(name) DO UPDATE SET version=excluded.version, signed_in=excluded.signed_in, rate_limited_until=excluded.rate_limited_until, last_check=excluded.last_check, detail=excluded.detail`,
		b.Name, b.Version, b.SignedIn, b.RateLimitedUntil, b.LastCheck, b.Detail)
	return err
}

func (s *Store) GetBackend(ctx context.Context, name string) (*BackendRow, error) {
	var b BackendRow
	var rl, lc sql.NullInt64
	err := s.r.QueryRowContext(ctx, `SELECT name, version, signed_in, rate_limited_until, last_check, detail FROM backends WHERE name=?`, name).
		Scan(&b.Name, &b.Version, &b.SignedIn, &rl, &lc, &b.Detail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if rl.Valid {
		b.RateLimitedUntil = &rl.Int64
	}
	if lc.Valid {
		b.LastCheck = &lc.Int64
	}
	return &b, nil
}
