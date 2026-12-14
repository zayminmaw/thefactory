package store

import (
	"context"
	"database/sql"
	"errors"
)

// Attachment is an image the human attached to a card or an idea chat
// message. Blob is loaded only by GetAttachment.
type Attachment struct {
	ID            int64  `json:"id"`
	ProjectID     int64  `json:"project_id"`
	CardID        *int64 `json:"card_id"`
	IdeaSessionID *int64 `json:"idea_session_id"`
	Name          string `json:"name"`
	Mime          string `json:"mime"`
	Size          int64  `json:"size"`
	SHA256        string `json:"sha256"`
	Blob          []byte `json:"-"`
	CreatedAt     int64  `json:"created_at"`
}

const attachmentCols = `id, project_id, card_id, idea_session_id, name, mime, size, sha256, created_at`

func (s *Store) AddAttachment(ctx context.Context, a *Attachment) error {
	a.CreatedAt = Now()
	a.Size = int64(len(a.Blob))
	res, err := s.w.ExecContext(ctx, `INSERT INTO attachments(project_id, card_id, idea_session_id, name, mime, size, sha256, blob, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		a.ProjectID, a.CardID, a.IdeaSessionID, a.Name, a.Mime, a.Size, a.SHA256, a.Blob, a.CreatedAt)
	if err == nil {
		a.ID, _ = res.LastInsertId()
	}
	return err
}

func scanAttachment(sc scanner, withBlob bool) (*Attachment, error) {
	var a Attachment
	var card, idea sql.NullInt64
	dest := []any{&a.ID, &a.ProjectID, &card, &idea, &a.Name, &a.Mime, &a.Size, &a.SHA256, &a.CreatedAt}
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
	if idea.Valid {
		a.IdeaSessionID = &idea.Int64
	}
	return &a, nil
}

func (s *Store) GetAttachment(ctx context.Context, id int64) (*Attachment, error) {
	return scanAttachment(s.r.QueryRowContext(ctx, `SELECT `+attachmentCols+`, blob FROM attachments WHERE id=?`, id), true)
}

// ListCardAttachments lists a card's attachments without blobs, oldest first.
func (s *Store) ListCardAttachments(ctx context.Context, cardID int64) ([]*Attachment, error) {
	return queryAll(ctx, s, func(sc scanner) (*Attachment, error) { return scanAttachment(sc, false) },
		`SELECT `+attachmentCols+` FROM attachments WHERE card_id=? ORDER BY id`, cardID)
}

// ListIdeaAttachments lists an idea chat's attachments without blobs, oldest first.
func (s *Store) ListIdeaAttachments(ctx context.Context, sessionID int64) ([]*Attachment, error) {
	return queryAll(ctx, s, func(sc scanner) (*Attachment, error) { return scanAttachment(sc, false) },
		`SELECT `+attachmentCols+` FROM attachments WHERE idea_session_id=? ORDER BY id`, sessionID)
}

// ClaimForIdea moves uploads of a project that belong to nothing yet into an
// idea chat. It fails, changing nothing, unless every id is such an upload
// (or already in this chat).
func (s *Store) ClaimForIdea(ctx context.Context, projectID, sessionID int64, ids []int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, `UPDATE attachments SET idea_session_id=? WHERE id=? AND project_id=? AND card_id IS NULL AND (idea_session_id IS NULL OR idea_session_id=?)`,
				sessionID, id, projectID, sessionID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrNotFound
			}
		}
		return nil
	})
}

// CopyAttachmentToCard attaches a copy of an attachment to a card of the
// same project.
func (s *Store) CopyAttachmentToCard(ctx context.Context, id, cardID int64) error {
	res, err := s.w.ExecContext(ctx, `INSERT INTO attachments(project_id, card_id, idea_session_id, name, mime, size, sha256, blob, created_at)
		SELECT a.project_id, ?, NULL, a.name, a.mime, a.size, a.sha256, a.blob, ? FROM attachments a JOIN cards c ON c.id=? AND c.project_id=a.project_id WHERE a.id=?`,
		cardID, Now(), cardID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAttachment(ctx context.Context, id int64) error {
	_, err := s.w.ExecContext(ctx, `DELETE FROM attachments WHERE id=?`, id)
	return err
}
