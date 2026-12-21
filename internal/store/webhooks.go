package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/finn-freitag/cellularbox/internal/auth"
)

type Webhook struct {
	ID                 string   `json:"id"`
	UserID             string   `json:"user_id"`
	Name               string   `json:"name"`
	URL                string   `json:"url"`
	Secret             string   `json:"secret"`
	Enabled            bool     `json:"enabled"`
	Events             []string `json:"events"`
	PhoneIDs           []string `json:"phone_ids"`
	FromMode           string   `json:"from_mode"` // all | allowlist
	FromNumbers        []string `json:"from_numbers"`
	IncludeInlineMedia bool     `json:"include_inline_media"`
	CreatedAt          string   `json:"created_at"`
}

// MatchesPhoneEvent checks everything except the sender filter, which only applies to messages.
func (w Webhook) MatchesPhoneEvent(event, phoneID string) bool {
	if !w.Enabled {
		return false
	}
	if len(w.Events) > 0 && !slices.Contains(w.Events, event) {
		return false
	}
	return len(w.PhoneIDs) == 0 || slices.Contains(w.PhoneIDs, phoneID)
}

func (w Webhook) MatchesIncoming(event, phoneID, sender string) bool {
	if !w.MatchesPhoneEvent(event, phoneID) {
		return false
	}
	mode := w.FromMode
	if mode == "" {
		mode = auth.ScopeAll
	}
	return auth.MatchesNumberScope(mode, w.FromNumbers, sender)
}

type WebhookSpec struct {
	Name               string   `json:"name"`
	URL                string   `json:"url"`
	Secret             string   `json:"secret"`
	Enabled            bool     `json:"enabled"`
	Events             []string `json:"events"`
	PhoneIDs           []string `json:"phone_ids"`
	FromMode           string   `json:"from_mode"`
	FromNumbers        []string `json:"from_numbers"`
	IncludeInlineMedia bool     `json:"include_inline_media"`
}

type WebhookDelivery struct {
	ID           string `json:"id"`
	WebhookID    string `json:"webhook_id"`
	MessageID    string `json:"message_id"`
	Event        string `json:"event"`
	Status       string `json:"status"`
	Attempts     int    `json:"attempts"`
	ResponseCode int    `json:"response_code"`
	ResponseBody string `json:"response_body"`
	DurationMs   int64  `json:"duration_ms"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

const webhookColumns = `
	id, user_id, name, url, secret, enabled,
	events_json, phone_ids_json, from_mode, from_numbers_json,
	include_inline_media, created_at`

func scanWebhook(scanner interface{ Scan(dest ...any) error }) (Webhook, error) {
	var w Webhook
	var enabled, inline int
	var eventsJSON, phonesJSON, fromJSON string
	err := scanner.Scan(
		&w.ID, &w.UserID, &w.Name, &w.URL, &w.Secret, &enabled,
		&eventsJSON, &phonesJSON, &w.FromMode, &fromJSON,
		&inline, &w.CreatedAt,
	)
	if err != nil {
		return Webhook{}, err
	}
	w.Enabled = enabled != 0
	w.IncludeInlineMedia = inline != 0
	w.Events = unmarshalStringSlice(eventsJSON)
	w.PhoneIDs = unmarshalStringSlice(phonesJSON)
	w.FromNumbers = unmarshalStringSlice(fromJSON)
	return w, nil
}

func (s *Store) CreateWebhook(ctx context.Context, userID string, spec WebhookSpec) (Webhook, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "Incoming SMS Webhook"
	}
	secret := strings.TrimSpace(spec.Secret)
	if secret == "" {
		plain, _, _, err := auth.NewToken("cb_whsec")
		if err != nil {
			return Webhook{}, err
		}
		secret = plain
	}
	events := spec.Events
	if len(events) == 0 {
		events = []string{"sms.received", "mms.received"}
	}
	fromMode := spec.FromMode
	if fromMode != auth.ScopeAllowlist {
		fromMode = auth.ScopeAll
	}
	id := auth.NewID("whk")
	now := nowISO()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO webhooks (
			id, user_id, name, url, secret, enabled,
			events_json, phone_ids_json, from_mode, from_numbers_json,
			include_inline_media, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, name, strings.TrimSpace(spec.URL), secret, boolToInt(spec.Enabled),
		marshalStringSlice(events), marshalStringSlice(spec.PhoneIDs),
		fromMode, marshalStringSlice(spec.FromNumbers),
		boolToInt(spec.IncludeInlineMedia), now,
	)
	if err != nil {
		return Webhook{}, err
	}
	return s.GetWebhookByID(ctx, userID, id)
}

func (s *Store) UpdateWebhook(ctx context.Context, userID, webhookID string, spec WebhookSpec) (Webhook, error) {
	existing, err := s.GetWebhookByID(ctx, userID, webhookID)
	if err != nil {
		return Webhook{}, err
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = existing.Name
	}
	secret := strings.TrimSpace(spec.Secret)
	if secret == "" {
		secret = existing.Secret
	}
	events := spec.Events
	if len(events) == 0 {
		events = []string{"sms.received", "mms.received"}
	}
	fromMode := spec.FromMode
	if fromMode != auth.ScopeAllowlist {
		fromMode = auth.ScopeAll
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE webhooks SET
			name = ?, url = ?, secret = ?, enabled = ?,
			events_json = ?, phone_ids_json = ?, from_mode = ?, from_numbers_json = ?,
			include_inline_media = ?
		WHERE id = ? AND user_id = ?`,
		name, strings.TrimSpace(spec.URL), secret, boolToInt(spec.Enabled),
		marshalStringSlice(events), marshalStringSlice(spec.PhoneIDs),
		fromMode, marshalStringSlice(spec.FromNumbers),
		boolToInt(spec.IncludeInlineMedia),
		webhookID, userID,
	)
	if err != nil {
		return Webhook{}, err
	}
	return s.GetWebhookByID(ctx, userID, webhookID)
}

func (s *Store) GetWebhookByID(ctx context.Context, userID, webhookID string) (Webhook, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+webhookColumns+` FROM webhooks WHERE id = ? AND user_id = ?`, webhookID, userID)
	w, err := scanWebhook(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Webhook{}, ErrNotFound
	}
	return w, err
}

func (s *Store) ListWebhooksByUser(ctx context.Context, userID string) ([]Webhook, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+webhookColumns+` FROM webhooks WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Webhook{}
	for rows.Next() {
		w, err := scanWebhook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) DeleteWebhook(ctx context.Context, userID, webhookID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM webhooks WHERE id = ? AND user_id = ?`, webhookID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RecordWebhookDelivery(ctx context.Context, d WebhookDelivery) (WebhookDelivery, error) {
	now := nowISO()
	if d.ID == "" {
		d.ID = auth.NewID("whd")
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	if len(d.ResponseBody) > 1024 {
		d.ResponseBody = d.ResponseBody[:1024]
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO webhook_deliveries (id, webhook_id, message_id, event, status, attempts, response_code, response_body, duration_ms, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			status = excluded.status,
			attempts = excluded.attempts,
			response_code = excluded.response_code,
			response_body = excluded.response_body,
			duration_ms = excluded.duration_ms,
			updated_at = excluded.updated_at`,
		d.ID, d.WebhookID, d.MessageID, d.Event, d.Status, d.Attempts, d.ResponseCode, d.ResponseBody, d.DurationMs, d.CreatedAt, d.UpdatedAt,
	)
	return d, err
}

func (s *Store) ListWebhookDeliveries(ctx context.Context, userID, webhookID string, limit int) ([]WebhookDelivery, error) {
	if _, err := s.GetWebhookByID(ctx, userID, webhookID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, webhook_id, message_id, event, status, attempts, response_code, response_body, duration_ms, created_at, updated_at
		FROM webhook_deliveries WHERE webhook_id = ? ORDER BY created_at DESC LIMIT ?`, webhookID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WebhookDelivery{}
	for rows.Next() {
		var d WebhookDelivery
		if err := rows.Scan(&d.ID, &d.WebhookID, &d.MessageID, &d.Event, &d.Status, &d.Attempts, &d.ResponseCode, &d.ResponseBody, &d.DurationMs, &d.CreatedAt, &d.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
