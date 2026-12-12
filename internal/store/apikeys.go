package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/finn-freitag/cellularbox/internal/auth"
)

type APIKey struct {
	ID             string   `json:"id"`
	UserID         string   `json:"user_id"`
	Name           string   `json:"name"`
	KeyPrefix      string   `json:"key_prefix"`
	PhoneIDs       []string `json:"phone_ids"`
	SendMode       string   `json:"send_mode"`
	SendNumbers    []string `json:"send_numbers"`
	ReceiveMode    string   `json:"receive_mode"`
	ReceiveNumbers []string `json:"receive_numbers"`
	AllowUSSD      bool     `json:"allow_ussd"`
	LastUsedAt     string   `json:"last_used_at"`
	CreatedAt      string   `json:"created_at"`
}

func (k APIKey) AllowsPhone(phoneID string) bool {
	if len(k.PhoneIDs) == 0 {
		return true
	}
	return slices.Contains(k.PhoneIDs, phoneID)
}

func (k APIKey) CanSendTo(recipient string) bool {
	return auth.MatchesNumberScope(k.SendMode, k.SendNumbers, recipient)
}

func (k APIKey) CanReceiveFrom(sender string) bool {
	return auth.MatchesNumberScope(k.ReceiveMode, k.ReceiveNumbers, sender)
}

type APIKeySpec struct {
	Name           string   `json:"name"`
	PhoneIDs       []string `json:"phone_ids"`
	SendMode       string   `json:"send_mode"`
	SendNumbers    []string `json:"send_numbers"`
	ReceiveMode    string   `json:"receive_mode"`
	ReceiveNumbers []string `json:"receive_numbers"`
	AllowUSSD      bool     `json:"allow_ussd"`
}

const apiKeyColumns = `
	id, user_id, name, key_prefix, phone_ids_json,
	send_mode, send_numbers_json, receive_mode, receive_numbers_json,
	allow_ussd, last_used_at, created_at`

func scanAPIKey(scanner interface{ Scan(dest ...any) error }) (APIKey, error) {
	var k APIKey
	var phonesJSON, sendJSON, recvJSON string
	var allowUSSD int
	err := scanner.Scan(
		&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &phonesJSON,
		&k.SendMode, &sendJSON, &k.ReceiveMode, &recvJSON,
		&allowUSSD, &k.LastUsedAt, &k.CreatedAt,
	)
	if err != nil {
		return APIKey{}, err
	}
	k.PhoneIDs = unmarshalStringSlice(phonesJSON)
	k.SendNumbers = unmarshalStringSlice(sendJSON)
	k.ReceiveNumbers = unmarshalStringSlice(recvJSON)
	k.AllowUSSD = allowUSSD != 0
	return k, nil
}

func (s *Store) CreateAPIKey(ctx context.Context, userID string, spec APIKeySpec) (APIKey, string, error) {
	plain, prefix, hash, err := auth.NewToken("cb_key")
	if err != nil {
		return APIKey{}, "", err
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "Application Key"
	}
	sendMode := spec.SendMode
	if !auth.ValidateScopeMode(sendMode) {
		sendMode = auth.ScopeNone
	}
	recvMode := spec.ReceiveMode
	if !auth.ValidateScopeMode(recvMode) {
		recvMode = auth.ScopeNone
	}

	id := auth.NewID("key")
	now := nowISO()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO api_keys (
			id, user_id, name, key_prefix, key_hash, phone_ids_json,
			send_mode, send_numbers_json, receive_mode, receive_numbers_json,
			allow_ussd, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, name, prefix, hash, marshalStringSlice(spec.PhoneIDs),
		sendMode, marshalStringSlice(spec.SendNumbers),
		recvMode, marshalStringSlice(spec.ReceiveNumbers),
		boolToInt(spec.AllowUSSD), now,
	)
	if err != nil {
		return APIKey{}, "", err
	}
	k, err := s.GetAPIKeyByID(ctx, userID, id)
	return k, plain, err
}

func (s *Store) UpdateAPIKey(ctx context.Context, userID, keyID string, spec APIKeySpec) (APIKey, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "Application Key"
	}
	sendMode := spec.SendMode
	if !auth.ValidateScopeMode(sendMode) {
		sendMode = auth.ScopeNone
	}
	recvMode := spec.ReceiveMode
	if !auth.ValidateScopeMode(recvMode) {
		recvMode = auth.ScopeNone
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE api_keys SET
			name = ?,
			phone_ids_json = ?,
			send_mode = ?,
			send_numbers_json = ?,
			receive_mode = ?,
			receive_numbers_json = ?,
			allow_ussd = ?
		WHERE id = ? AND user_id = ?`,
		name,
		marshalStringSlice(spec.PhoneIDs),
		sendMode, marshalStringSlice(spec.SendNumbers),
		recvMode, marshalStringSlice(spec.ReceiveNumbers),
		boolToInt(spec.AllowUSSD),
		keyID, userID,
	)
	if err != nil {
		return APIKey{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return APIKey{}, ErrNotFound
	}
	return s.GetAPIKeyByID(ctx, userID, keyID)
}

func (s *Store) GetAPIKeyByID(ctx context.Context, userID, keyID string) (APIKey, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE id = ? AND user_id = ?`, keyID, userID)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return APIKey{}, ErrNotFound
	}
	return k, err
}

func (s *Store) GetAPIKeyByHash(ctx context.Context, keyHash string) (APIKey, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE key_hash = ?`, keyHash)
	k, err := scanAPIKey(row)
	if errors.Is(err, sql.ErrNoRows) {
		return APIKey{}, ErrNotFound
	}
	if err != nil {
		return APIKey{}, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, nowISO(), k.ID)
	return k, nil
}

func (s *Store) ListAPIKeysByUser(ctx context.Context, userID string) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+apiKeyColumns+` FROM api_keys WHERE user_id = ? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIKey(ctx context.Context, userID, keyID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ? AND user_id = ?`, keyID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
