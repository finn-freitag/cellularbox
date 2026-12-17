package store

import (
	"context"
	"time"
)

// PhoneLogKeep is the number of log lines retained per phone; older lines are pruned.
const PhoneLogKeep = 3000

// PhoneLog is one line of a phone's activity log: either streamed from the Android app
// (source "phone", ts = phone clock) or written by the server about that phone (source "server").
type PhoneLog struct {
	ID      int64  `json:"id"`
	PhoneID string `json:"phone_id"`
	Source  string `json:"source"`
	TS      string `json:"ts"`
	Text    string `json:"text"`
	Boot    string `json:"-"`
	Seq     int64  `json:"-"`
}

// AppendPhoneLogs stores log lines and returns the ones actually inserted (phone lines already
// stored under the same boot/seq are skipped, so re-sent batches are harmless).
func (s *Store) AppendPhoneLogs(ctx context.Context, phoneID string, logs []PhoneLog) ([]PhoneLog, error) {
	if len(logs) == 0 {
		return nil, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	out := make([]PhoneLog, 0, len(logs))
	for _, l := range logs {
		if l.TS == "" {
			l.TS = nowISO()
		}
		if len(l.Text) > 4000 {
			l.Text = l.Text[:4000] + "…"
		}
		res, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO phone_logs (phone_id, source, ts, boot, seq, text) VALUES (?, ?, ?, ?, ?, ?)`,
			phoneID, l.Source, l.TS, l.Boot, l.Seq, l.Text)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		l.ID, _ = res.LastInsertId()
		l.PhoneID = phoneID
		out = append(out, l)
	}
	if len(out) > 0 {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM phone_logs WHERE phone_id = ? AND id <= (SELECT id FROM phone_logs WHERE phone_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`,
			phoneID, phoneID, PhoneLogKeep); err != nil {
			return nil, err
		}
	}
	return out, tx.Commit()
}

// ListPhoneLogs returns the newest `limit` log lines of a phone in chronological order.
func (s *Store) ListPhoneLogs(ctx context.Context, phoneID string, limit int) ([]PhoneLog, error) {
	if limit <= 0 || limit > PhoneLogKeep {
		limit = PhoneLogKeep
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, phone_id, source, ts, text FROM (
			SELECT id, phone_id, source, ts, text FROM phone_logs WHERE phone_id = ? ORDER BY id DESC LIMIT ?
		) ORDER BY ts ASC, id ASC`, phoneID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PhoneLog{}
	for rows.Next() {
		var l PhoneLog
		if err := rows.Scan(&l.ID, &l.PhoneID, &l.Source, &l.TS, &l.Text); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ClearPhoneLogs deletes all stored log lines of a phone.
func (s *Store) ClearPhoneLogs(ctx context.Context, phoneID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM phone_logs WHERE phone_id = ?`, phoneID)
	return err
}

// FormatPhoneTS converts a phone's epoch-millisecond timestamp to RFC3339 (UTC).
func FormatPhoneTS(ms int64) string {
	if ms <= 0 {
		return nowISO()
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339Nano)
}
