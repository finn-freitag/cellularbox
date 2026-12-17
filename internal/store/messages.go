package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/finn-freitag/cellularbox/internal/auth"
)

type Attachment struct {
	ID          string `json:"id"`
	MessageID   string `json:"message_id"`
	UserID      string `json:"-"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	StoragePath string `json:"-"`
	URL         string `json:"url,omitempty"`
	CreatedAt   string `json:"created_at"`
}

type Message struct {
	ID          string       `json:"id"`
	Seq         int64        `json:"seq"`
	UserID      string       `json:"user_id"`
	PhoneID     string       `json:"phone_id"`
	APIKeyID    string       `json:"api_key_id,omitempty"`
	PhoneMsgUID string       `json:"-"`
	Direction   string       `json:"direction"` // outbound | inbound
	Kind        string       `json:"type"`      // sms | mms
	FromNumber  string       `json:"from"`
	ToNumber    string       `json:"to"`
	Subject     string       `json:"subject,omitempty"`
	Body        string       `json:"body"`
	Status      string       `json:"status"` // queued | dispatched | sent | delivered | failed | received
	ErrorText   string       `json:"error,omitempty"`
	PartsCount  int          `json:"parts_count"`
	Attachments []Attachment `json:"attachments,omitempty"`
	CreatedAt   string       `json:"created_at"`
	UpdatedAt   string       `json:"updated_at"`
}

type MessageFilter struct {
	UserID    string
	PhoneID   string
	Direction string // outbound | inbound | ""
	Kind      string // sms | mms | ""
	From      string
	To        string
	SinceSeq  int64
	SinceISO  string
	Search    string
	Limit     int
}

const msgColumns = `
	id, seq, user_id, phone_id, api_key_id, phone_msg_uid,
	direction, kind, from_number, to_number, subject, body,
	status, error_text, parts_count, created_at, updated_at`

func scanMessage(scanner interface{ Scan(dest ...any) error }) (Message, error) {
	var m Message
	err := scanner.Scan(
		&m.ID, &m.Seq, &m.UserID, &m.PhoneID, &m.APIKeyID, &m.PhoneMsgUID,
		&m.Direction, &m.Kind, &m.FromNumber, &m.ToNumber, &m.Subject, &m.Body,
		&m.Status, &m.ErrorText, &m.PartsCount, &m.CreatedAt, &m.UpdatedAt,
	)
	return m, err
}

func (s *Store) CreateMessage(ctx context.Context, m Message, attachments []Attachment) (Message, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, false, err
	}
	defer func() { _ = tx.Rollback() }()

	if m.PhoneMsgUID != "" {
		row := tx.QueryRowContext(ctx, `SELECT `+msgColumns+` FROM messages WHERE phone_id = ? AND phone_msg_uid = ?`, m.PhoneID, m.PhoneMsgUID)
		existing, err := scanMessage(row)
		if err == nil {
			_ = tx.Rollback()
			atts, _ := s.listAttachmentsForMessage(ctx, existing.ID)
			existing.Attachments = atts
			return existing, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Message{}, false, err
		}
	}

	var nextSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM messages`).Scan(&nextSeq); err != nil {
		return Message{}, false, err
	}
	if m.ID == "" {
		m.ID = auth.NewID("msg")
	}
	now := nowISO()
	if m.CreatedAt == "" {
		m.CreatedAt = now
	}
	m.UpdatedAt = now
	m.Seq = nextSeq
	if m.PartsCount < 1 {
		m.PartsCount = 1
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, seq, user_id, phone_id, api_key_id, phone_msg_uid,
			direction, kind, from_number, to_number, subject, body,
			status, error_text, parts_count, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.Seq, m.UserID, m.PhoneID, m.APIKeyID, m.PhoneMsgUID,
		m.Direction, m.Kind, m.FromNumber, m.ToNumber, m.Subject, m.Body,
		m.Status, m.ErrorText, m.PartsCount, m.CreatedAt, m.UpdatedAt,
	)
	if err != nil {
		return Message{}, false, err
	}

	savedAtts := make([]Attachment, 0, len(attachments))
	for _, a := range attachments {
		if a.ID == "" {
			a.ID = auth.NewID("att")
		}
		a.MessageID = m.ID
		a.UserID = m.UserID
		a.CreatedAt = now
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO message_attachments (id, message_id, user_id, filename, content_type, size_bytes, storage_path, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, a.MessageID, a.UserID, a.Filename, a.ContentType, a.SizeBytes, a.StoragePath, a.CreatedAt,
		); err != nil {
			return Message{}, false, err
		}
		savedAtts = append(savedAtts, a)
	}

	if err := tx.Commit(); err != nil {
		return Message{}, false, err
	}
	m.Attachments = savedAtts
	return m, false, nil
}

func (s *Store) UpdateMessageStatus(ctx context.Context, phoneID, messageID, status, errorText string, partsCount int) (Message, error) {
	now := nowISO()
	// Prevent out-of-order state regressions (e.g. 'dispatched' overwriting 'sent'/'failed', or 'sent' overwriting 'delivered').
	guard := ` AND (? != 'dispatched' OR status = 'queued') AND (? != 'sent' OR status != 'delivered')`
	if partsCount > 0 {
		_, err := s.db.ExecContext(ctx,
			`UPDATE messages SET status = ?, error_text = ?, parts_count = ?, updated_at = ? WHERE id = ? AND phone_id = ?`+guard,
			status, errorText, partsCount, now, messageID, phoneID, status, status,
		)
		if err != nil {
			return Message{}, err
		}
	} else {
		_, err := s.db.ExecContext(ctx,
			`UPDATE messages SET status = ?, error_text = ?, updated_at = ? WHERE id = ? AND phone_id = ?`+guard,
			status, errorText, now, messageID, phoneID, status, status,
		)
		if err != nil {
			return Message{}, err
		}
	}
	return s.GetMessageByIDAnyUser(ctx, messageID)
}

func (s *Store) GetMessageByID(ctx context.Context, userID, msgID string) (Message, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+msgColumns+` FROM messages WHERE id = ? AND user_id = ?`, msgID, userID)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, err
	}
	atts, err := s.listAttachmentsForMessage(ctx, m.ID)
	if err != nil {
		return Message{}, err
	}
	m.Attachments = atts
	return m, nil
}

func (s *Store) GetMessageByIDAnyUser(ctx context.Context, msgID string) (Message, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+msgColumns+` FROM messages WHERE id = ?`, msgID)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, err
	}
	atts, err := s.listAttachmentsForMessage(ctx, m.ID)
	if err != nil {
		return Message{}, err
	}
	m.Attachments = atts
	return m, nil
}

func (s *Store) GetAttachmentByID(ctx context.Context, attID string) (Attachment, error) {
	var a Attachment
	err := s.db.QueryRowContext(ctx,
		`SELECT id, message_id, user_id, filename, content_type, size_bytes, storage_path, created_at FROM message_attachments WHERE id = ?`,
		attID,
	).Scan(&a.ID, &a.MessageID, &a.UserID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.StoragePath, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	return a, err
}

func (s *Store) listAttachmentsForMessage(ctx context.Context, msgID string) ([]Attachment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, message_id, user_id, filename, content_type, size_bytes, storage_path, created_at FROM message_attachments WHERE message_id = ? ORDER BY created_at ASC`,
		msgID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.MessageID, &a.UserID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.StoragePath, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListQueuedOutboundForPhone(ctx context.Context, phoneID string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+msgColumns+` FROM messages WHERE phone_id = ? AND direction = 'outbound' AND status IN ('queued', 'dispatched') ORDER BY seq ASC LIMIT 100`,
		phoneID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		atts, err := s.listAttachmentsForMessage(ctx, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Attachments = atts
	}
	return out, nil
}

func (s *Store) ListMessages(ctx context.Context, f MessageFilter) ([]Message, error) {
	var where []string
	var args []any

	if f.UserID != "" {
		where = append(where, "user_id = ?")
		args = append(args, f.UserID)
	}
	if f.PhoneID != "" {
		where = append(where, "phone_id = ?")
		args = append(args, f.PhoneID)
	}
	if f.Direction != "" {
		where = append(where, "direction = ?")
		args = append(args, f.Direction)
	}
	if f.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, f.Kind)
	}
	if f.SinceSeq > 0 {
		where = append(where, "seq > ?")
		args = append(args, f.SinceSeq)
	}
	if f.SinceISO != "" {
		where = append(where, "created_at > ?")
		args = append(args, f.SinceISO)
	}
	if f.From != "" {
		where = append(where, "from_number = ?")
		args = append(args, f.From)
	}
	if f.To != "" {
		where = append(where, "to_number = ?")
		args = append(args, f.To)
	}
	if q := strings.TrimSpace(f.Search); q != "" {
		like := "%" + q + "%"
		where = append(where, "(body LIKE ? OR from_number LIKE ? OR to_number LIKE ? OR subject LIKE ?)")
		args = append(args, like, like, like, like)
	}

	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	query := `SELECT ` + msgColumns + ` FROM messages`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += ` ORDER BY seq DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	ids := []string{}
	idxByID := map[string]int{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		idxByID[m.ID] = len(out)
		ids = append(ids, m.ID)
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) > 0 {
		placeholders := make([]string, len(ids))
		aArgs := make([]any, len(ids))
		for i, id := range ids {
			placeholders[i] = "?"
			aArgs[i] = id
		}
		aRows, err := s.db.QueryContext(ctx,
			`SELECT id, message_id, user_id, filename, content_type, size_bytes, storage_path, created_at FROM message_attachments WHERE message_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY created_at ASC`,
			aArgs...,
		)
		if err != nil {
			return nil, err
		}
		defer aRows.Close()
		for aRows.Next() {
			var a Attachment
			if err := aRows.Scan(&a.ID, &a.MessageID, &a.UserID, &a.Filename, &a.ContentType, &a.SizeBytes, &a.StoragePath, &a.CreatedAt); err != nil {
				return nil, err
			}
			if idx, ok := idxByID[a.MessageID]; ok {
				out[idx].Attachments = append(out[idx].Attachments, a)
			}
		}
	}
	return out, nil
}

// FailPendingOutboundMMS marks all not-yet-finished outbound MMS of a phone as failed
// (used when the phone is switched to SMS only) and returns how many were affected.
func (s *Store) FailPendingOutboundMMS(ctx context.Context, phoneID, reason string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE messages SET status = 'failed', error_text = ?, updated_at = ? WHERE phone_id = ? AND direction = 'outbound' AND kind = 'mms' AND status IN ('queued', 'dispatched')`,
		reason, nowISO(), phoneID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
