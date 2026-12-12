package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/finn-freitag/cellularbox/internal/auth"
)

type Phone struct {
	ID               string   `json:"id"`
	UserID           string   `json:"user_id"`
	Name             string   `json:"name"`
	TokenPrefix      string   `json:"token_prefix"`
	PhoneNumber      string   `json:"phone_number"`
	ReportedNumber   string   `json:"reported_number"`
	NumberOverride   string   `json:"number_override"`
	Carrier          string   `json:"carrier"`
	DeviceModel      string   `json:"device_model"`
	AndroidVersion   string   `json:"android_version"`
	AppVersion       string   `json:"app_version"`
	SimSlot          int      `json:"sim_slot"`
	BatteryPct       int      `json:"battery_pct"`
	SignalDbm        int      `json:"signal_dbm"`
	Capabilities     []string `json:"capabilities"`
	USSDCode         string   `json:"ussd_code"`
	USSDRegex        string   `json:"ussd_regex"`
	USSDIntervalMin  int      `json:"ussd_interval_min"`
	BalanceAmount    string   `json:"balance_amount"`
	BalanceCurrency  string   `json:"balance_currency"`
	BalanceRaw       string   `json:"balance_raw"`
	BalanceUpdatedAt string   `json:"balance_updated_at"`
	LastUSSDError    string   `json:"last_ussd_error"`
	LastSeenAt       string   `json:"last_seen_at"`
	CreatedAt        string   `json:"created_at"`
	Online           bool     `json:"online"`
}

func (p *Phone) computeEffectiveNumber() {
	if strings.TrimSpace(p.NumberOverride) != "" {
		p.PhoneNumber = strings.TrimSpace(p.NumberOverride)
	} else {
		p.PhoneNumber = strings.TrimSpace(p.ReportedNumber)
	}
}

type PhoneTelemetry struct {
	ReportedNumber string
	Carrier        string
	DeviceModel    string
	AndroidVersion string
	AppVersion     string
	SimSlot        int
	BatteryPct     int
	SignalDbm      int
	Capabilities   []string
}

type PhoneSettingsUpdate struct {
	Name            string `json:"name"`
	NumberOverride  string `json:"number_override"`
	USSDCode        string `json:"ussd_code"`
	USSDRegex       string `json:"ussd_regex"`
	USSDIntervalMin int    `json:"ussd_interval_min"`
}

const phoneColumns = `
	id, user_id, name, token_prefix,
	reported_number, number_override, carrier, device_model, android_version, app_version,
	sim_slot, battery_pct, signal_dbm, capabilities_json,
	ussd_code, ussd_regex, ussd_interval_min,
	balance_amount, balance_currency, balance_raw, balance_updated_at, last_ussd_error,
	last_seen_at, created_at`

func scanPhone(scanner interface{ Scan(dest ...any) error }) (Phone, error) {
	var p Phone
	var capsJSON string
	err := scanner.Scan(
		&p.ID, &p.UserID, &p.Name, &p.TokenPrefix,
		&p.ReportedNumber, &p.NumberOverride, &p.Carrier, &p.DeviceModel, &p.AndroidVersion, &p.AppVersion,
		&p.SimSlot, &p.BatteryPct, &p.SignalDbm, &capsJSON,
		&p.USSDCode, &p.USSDRegex, &p.USSDIntervalMin,
		&p.BalanceAmount, &p.BalanceCurrency, &p.BalanceRaw, &p.BalanceUpdatedAt, &p.LastUSSDError,
		&p.LastSeenAt, &p.CreatedAt,
	)
	if err != nil {
		return Phone{}, err
	}
	p.Capabilities = unmarshalStringSlice(capsJSON)
	if len(p.Capabilities) == 0 {
		p.Capabilities = []string{"sms", "mms"}
	}
	p.computeEffectiveNumber()
	return p, nil
}

func (s *Store) CreatePhone(ctx context.Context, userID, name, ussdCode string) (Phone, string, error) {
	plain, prefix, hash, err := auth.NewToken("cb_pat")
	if err != nil {
		return Phone{}, "", err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Android Phone"
	}
	id := auth.NewID("phn")
	now := nowISO()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO phones (id, user_id, name, token_prefix, token_hash, ussd_code, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, userID, name, prefix, hash, strings.TrimSpace(ussdCode), now,
	)
	if err != nil {
		return Phone{}, "", err
	}
	p, err := s.GetPhoneByID(ctx, userID, id)
	return p, plain, err
}

func (s *Store) RotatePhoneToken(ctx context.Context, userID, phoneID string) (string, string, error) {
	plain, prefix, hash, err := auth.NewToken("cb_pat")
	if err != nil {
		return "", "", err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE phones SET token_prefix = ?, token_hash = ? WHERE id = ? AND user_id = ?`,
		prefix, hash, phoneID, userID,
	)
	if err != nil {
		return "", "", err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return "", "", ErrNotFound
	}
	return plain, prefix, nil
}

func (s *Store) GetPhoneByTokenHash(ctx context.Context, tokenHash string) (Phone, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+phoneColumns+` FROM phones WHERE token_hash = ?`, tokenHash)
	p, err := scanPhone(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Phone{}, ErrNotFound
	}
	return p, err
}

func (s *Store) GetPhoneByID(ctx context.Context, userID, phoneID string) (Phone, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+phoneColumns+` FROM phones WHERE id = ? AND user_id = ?`, phoneID, userID)
	p, err := scanPhone(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Phone{}, ErrNotFound
	}
	return p, err
}

func (s *Store) GetPhoneByIDAnyUser(ctx context.Context, phoneID string) (Phone, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+phoneColumns+` FROM phones WHERE id = ?`, phoneID)
	p, err := scanPhone(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Phone{}, ErrNotFound
	}
	return p, err
}

func (s *Store) ListPhonesByUser(ctx context.Context, userID string) ([]Phone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+phoneColumns+` FROM phones WHERE user_id = ? ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Phone{}
	for rows.Next() {
		p, err := scanPhone(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ListAllPhones(ctx context.Context) ([]Phone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+phoneColumns+` FROM phones ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Phone{}
	for rows.Next() {
		p, err := scanPhone(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdatePhoneTelemetry(ctx context.Context, phoneID string, t PhoneTelemetry) (Phone, error) {
	caps := t.Capabilities
	if len(caps) == 0 {
		caps = []string{"sms", "mms"}
	}
	now := nowISO()
	_, err := s.db.ExecContext(ctx, `
		UPDATE phones SET
			reported_number = CASE WHEN ? != '' THEN ? ELSE reported_number END,
			carrier         = CASE WHEN ? != '' THEN ? ELSE carrier END,
			device_model    = CASE WHEN ? != '' THEN ? ELSE device_model END,
			android_version = CASE WHEN ? != '' THEN ? ELSE android_version END,
			app_version     = CASE WHEN ? != '' THEN ? ELSE app_version END,
			sim_slot        = ?,
			battery_pct     = ?,
			signal_dbm      = ?,
			capabilities_json = ?,
			last_seen_at    = ?
		WHERE id = ?`,
		t.ReportedNumber, t.ReportedNumber,
		t.Carrier, t.Carrier,
		t.DeviceModel, t.DeviceModel,
		t.AndroidVersion, t.AndroidVersion,
		t.AppVersion, t.AppVersion,
		t.SimSlot, t.BatteryPct, t.SignalDbm,
		marshalStringSlice(caps), now, phoneID,
	)
	if err != nil {
		return Phone{}, err
	}
	return s.GetPhoneByIDAnyUser(ctx, phoneID)
}

func (s *Store) TouchPhoneSeen(ctx context.Context, phoneID string, batteryPct, signalDbm int) error {
	if batteryPct >= 0 {
		_, err := s.db.ExecContext(ctx, `UPDATE phones SET last_seen_at = ?, battery_pct = ?, signal_dbm = ? WHERE id = ?`, nowISO(), batteryPct, signalDbm, phoneID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE phones SET last_seen_at = ? WHERE id = ?`, nowISO(), phoneID)
	return err
}

func (s *Store) UpdatePhoneSettings(ctx context.Context, userID, phoneID string, u PhoneSettingsUpdate) (Phone, error) {
	name := strings.TrimSpace(u.Name)
	if name == "" {
		name = "Android Phone"
	}
	interval := u.USSDIntervalMin
	if interval < 0 {
		interval = 0
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE phones SET
			name = ?,
			number_override = ?,
			ussd_code = ?,
			ussd_regex = ?,
			ussd_interval_min = ?
		WHERE id = ? AND user_id = ?`,
		name,
		strings.TrimSpace(u.NumberOverride),
		strings.TrimSpace(u.USSDCode),
		strings.TrimSpace(u.USSDRegex),
		interval,
		phoneID, userID,
	)
	if err != nil {
		return Phone{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Phone{}, ErrNotFound
	}
	return s.GetPhoneByID(ctx, userID, phoneID)
}

func (s *Store) UpdatePhoneBalance(ctx context.Context, phoneID, amount, currency, raw, errMsg string) (Phone, error) {
	now := nowISO()
	if errMsg != "" {
		_, err := s.db.ExecContext(ctx,
			`UPDATE phones SET last_ussd_error = ?, last_seen_at = ? WHERE id = ?`,
			errMsg, now, phoneID,
		)
		if err != nil {
			return Phone{}, err
		}
		return s.GetPhoneByIDAnyUser(ctx, phoneID)
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE phones SET
			balance_amount = CASE WHEN ? != '' THEN ? ELSE balance_amount END,
			balance_currency = CASE WHEN ? != '' THEN ? ELSE balance_currency END,
			balance_raw = ?,
			balance_updated_at = ?,
			last_ussd_error = '',
			last_seen_at = ?
		WHERE id = ?`,
		amount, amount, currency, currency, raw, now, now, phoneID,
	)
	if err != nil {
		return Phone{}, err
	}
	return s.GetPhoneByIDAnyUser(ctx, phoneID)
}

func (s *Store) DeletePhone(ctx context.Context, userID, phoneID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM phones WHERE id = ? AND user_id = ?`, phoneID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
