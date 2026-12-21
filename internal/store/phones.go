package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/ussd"
)

const (
	DefaultKeepaliveIntervalDays = 180
	DefaultKeepaliveBody         = "CellularBox SIM life-sign"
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
	// BalanceAlertThreshold is the amount below which the user is notified ("" = alert off).
	BalanceAlertThreshold string `json:"balance_alert_threshold"`
	// BalanceAlertTo optionally receives the alert as an SMS sent from this phone.
	BalanceAlertTo string `json:"balance_alert_to"`
	// BalanceAlertSentAt is set while the balance is low and the user was already notified.
	BalanceAlertSentAt string `json:"balance_alert_sent_at"`
	BalanceLow         bool   `json:"balance_low"`
	// MMSSendEnabled is false when the user marked the phone as unable to send MMS (SMS only).
	MMSSendEnabled           bool   `json:"mms_send_enabled"`
	KeepaliveEnabled         bool   `json:"keepalive_enabled"`
	KeepaliveIntervalDays    int    `json:"keepalive_interval_days"`
	KeepaliveTo              string `json:"keepalive_to"`
	KeepaliveBody            string `json:"keepalive_body"`
	KeepaliveResetOnActivity bool   `json:"keepalive_reset_on_activity"`
	KeepaliveStartedAt       string `json:"keepalive_started_at"`
	KeepaliveLastSentAt      string `json:"keepalive_last_sent_at"`
	KeepaliveLastAttemptAt   string `json:"keepalive_last_attempt_at"`
	KeepalivePendingMsgID    string `json:"keepalive_pending_msg_id,omitempty"`
	LastKeepaliveError       string `json:"last_keepalive_error"`
	LastOutboundSentAt       string `json:"last_outbound_sent_at"`
	KeepaliveNextAt          string `json:"keepalive_next_at"`
	LastSeenAt               string `json:"last_seen_at"`
	CreatedAt                string `json:"created_at"`
	Online                   bool   `json:"online"`
}

func (p *Phone) computeDerived() {
	if strings.TrimSpace(p.NumberOverride) != "" {
		p.PhoneNumber = strings.TrimSpace(p.NumberOverride)
	} else {
		p.PhoneNumber = strings.TrimSpace(p.ReportedNumber)
	}
	if p.KeepaliveIntervalDays <= 0 {
		p.KeepaliveIntervalDays = DefaultKeepaliveIntervalDays
	}
	if strings.TrimSpace(p.KeepaliveBody) == "" {
		p.KeepaliveBody = DefaultKeepaliveBody
	}
	p.BalanceLow = ussd.IsBelow(p.BalanceAmount, p.BalanceAlertThreshold)
	p.KeepaliveNextAt = ""
	if p.KeepaliveEnabled && strings.TrimSpace(p.KeepaliveTo) != "" {
		if nextDue, ok := p.KeepaliveNextDueTime(); ok {
			p.KeepaliveNextAt = nextDue.UTC().Format(time.RFC3339)
		}
	}
}

// KeepaliveNextDueTime returns the UTC timestamp when the next SIM life-sign SMS is due.
func (p Phone) KeepaliveNextDueTime() (time.Time, bool) {
	if !p.KeepaliveEnabled || strings.TrimSpace(p.KeepaliveTo) == "" {
		return time.Time{}, false
	}
	days := p.KeepaliveIntervalDays
	if days <= 0 {
		days = DefaultKeepaliveIntervalDays
	}

	var baseline time.Time
	for _, raw := range []string{p.KeepaliveLastSentAt, p.KeepaliveStartedAt, p.CreatedAt} {
		if raw == "" {
			continue
		}
		if t, err := parseISO(raw); err == nil {
			baseline = t
			break
		}
	}
	if p.KeepaliveResetOnActivity && p.LastOutboundSentAt != "" {
		if t, err := parseISO(p.LastOutboundSentAt); err == nil {
			if baseline.IsZero() || t.After(baseline) {
				baseline = t
			}
		}
	}
	if baseline.IsZero() {
		return time.Time{}, false
	}
	return baseline.Add(time.Duration(days) * 24 * time.Hour), true
}

func parseISO(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, s)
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
	Name                     string `json:"name"`
	NumberOverride           string `json:"number_override"`
	USSDCode                 string `json:"ussd_code"`
	USSDRegex                string `json:"ussd_regex"`
	USSDIntervalMin          int    `json:"ussd_interval_min"`
	KeepaliveEnabled         bool   `json:"keepalive_enabled"`
	KeepaliveIntervalDays    int    `json:"keepalive_interval_days"`
	KeepaliveTo              string `json:"keepalive_to"`
	KeepaliveBody            string `json:"keepalive_body"`
	KeepaliveResetOnActivity *bool  `json:"keepalive_reset_on_activity"`
	MMSSendEnabled           *bool  `json:"mms_send_enabled"`
	// Omitted alert fields keep their value; an empty threshold turns the alert off.
	BalanceAlertThreshold *string `json:"balance_alert_threshold"`
	BalanceAlertTo        *string `json:"balance_alert_to"`
}

const phoneColumns = `
	id, user_id, name, token_prefix,
	reported_number, number_override, carrier, device_model, android_version, app_version,
	sim_slot, battery_pct, signal_dbm, capabilities_json,
	ussd_code, ussd_regex, ussd_interval_min,
	balance_amount, balance_currency, balance_raw, balance_updated_at, last_ussd_error,
	keepalive_enabled, keepalive_interval_days, keepalive_to, keepalive_body,
	keepalive_reset_on_activity, keepalive_started_at, keepalive_last_sent_at,
	keepalive_last_attempt_at, keepalive_pending_msg_id, last_keepalive_error,
	mms_send_disabled,
	balance_alert_threshold, balance_alert_to, balance_alert_sent_at,
	COALESCE((SELECT MAX(m.created_at) FROM messages m WHERE m.phone_id = phones.id AND m.direction = 'outbound' AND m.status IN ('sent', 'delivered')), ''),
	last_seen_at, created_at`

func scanPhone(scanner interface{ Scan(dest ...any) error }) (Phone, error) {
	var p Phone
	var capsJSON string
	var kaEnabled, kaReset, mmsDisabled int
	err := scanner.Scan(
		&p.ID, &p.UserID, &p.Name, &p.TokenPrefix,
		&p.ReportedNumber, &p.NumberOverride, &p.Carrier, &p.DeviceModel, &p.AndroidVersion, &p.AppVersion,
		&p.SimSlot, &p.BatteryPct, &p.SignalDbm, &capsJSON,
		&p.USSDCode, &p.USSDRegex, &p.USSDIntervalMin,
		&p.BalanceAmount, &p.BalanceCurrency, &p.BalanceRaw, &p.BalanceUpdatedAt, &p.LastUSSDError,
		&kaEnabled, &p.KeepaliveIntervalDays, &p.KeepaliveTo, &p.KeepaliveBody,
		&kaReset, &p.KeepaliveStartedAt, &p.KeepaliveLastSentAt,
		&p.KeepaliveLastAttemptAt, &p.KeepalivePendingMsgID, &p.LastKeepaliveError,
		&mmsDisabled,
		&p.BalanceAlertThreshold, &p.BalanceAlertTo, &p.BalanceAlertSentAt,
		&p.LastOutboundSentAt,
		&p.LastSeenAt, &p.CreatedAt,
	)
	if err != nil {
		return Phone{}, err
	}
	p.KeepaliveEnabled = kaEnabled != 0
	p.KeepaliveResetOnActivity = kaReset != 0
	p.MMSSendEnabled = mmsDisabled == 0
	p.Capabilities = unmarshalStringSlice(capsJSON)
	if len(p.Capabilities) == 0 {
		p.Capabilities = []string{"sms", "mms"}
	}
	p.computeDerived()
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
	existing, err := s.GetPhoneByID(ctx, userID, phoneID)
	if err != nil {
		return Phone{}, err
	}

	name := strings.TrimSpace(u.Name)
	if name == "" {
		name = "Android Phone"
	}
	interval := u.USSDIntervalMin
	if interval < 0 {
		interval = 0
	}

	kaDays := u.KeepaliveIntervalDays
	if kaDays <= 0 {
		kaDays = DefaultKeepaliveIntervalDays
	}
	if kaDays > 3650 {
		kaDays = 3650
	}
	kaBody := strings.TrimSpace(u.KeepaliveBody)
	if kaBody == "" {
		kaBody = DefaultKeepaliveBody
	}
	kaReset := existing.KeepaliveResetOnActivity
	if u.KeepaliveResetOnActivity != nil {
		kaReset = *u.KeepaliveResetOnActivity
	}
	mmsEnabled := existing.MMSSendEnabled
	if u.MMSSendEnabled != nil {
		mmsEnabled = *u.MMSSendEnabled
	}
	alertThreshold, alertTo := existing.BalanceAlertThreshold, existing.BalanceAlertTo
	if u.BalanceAlertThreshold != nil {
		alertThreshold = strings.TrimSpace(*u.BalanceAlertThreshold)
	}
	if u.BalanceAlertTo != nil {
		alertTo = strings.TrimSpace(*u.BalanceAlertTo)
	}
	alertSentAt := existing.BalanceAlertSentAt
	if alertThreshold != existing.BalanceAlertThreshold || alertTo != existing.BalanceAlertTo {
		alertSentAt = "" // changed alert settings re-arm the alert
	}
	kaStartedAt := existing.KeepaliveStartedAt
	if u.KeepaliveEnabled && (!existing.KeepaliveEnabled || kaStartedAt == "") {
		kaStartedAt = nowISO()
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE phones SET
			name = ?,
			number_override = ?,
			ussd_code = ?,
			ussd_regex = ?,
			ussd_interval_min = ?,
			keepalive_enabled = ?,
			keepalive_interval_days = ?,
			keepalive_to = ?,
			keepalive_body = ?,
			keepalive_reset_on_activity = ?,
			keepalive_started_at = ?,
			mms_send_disabled = ?,
			balance_alert_threshold = ?,
			balance_alert_to = ?,
			balance_alert_sent_at = ?,
			last_keepalive_error = CASE WHEN ? = 0 THEN '' ELSE last_keepalive_error END
		WHERE id = ? AND user_id = ?`,
		name,
		strings.TrimSpace(u.NumberOverride),
		strings.TrimSpace(u.USSDCode),
		strings.TrimSpace(u.USSDRegex),
		interval,
		boolToInt(u.KeepaliveEnabled),
		kaDays,
		strings.TrimSpace(u.KeepaliveTo),
		kaBody,
		boolToInt(kaReset),
		kaStartedAt,
		boolToInt(!mmsEnabled),
		alertThreshold,
		alertTo,
		alertSentAt,
		boolToInt(u.KeepaliveEnabled),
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

func (s *Store) MarkPhoneKeepaliveDispatched(ctx context.Context, phoneID, msgID string) (Phone, error) {
	now := nowISO()
	_, err := s.db.ExecContext(ctx,
		`UPDATE phones SET keepalive_pending_msg_id = ?, keepalive_last_attempt_at = ?, last_keepalive_error = '' WHERE id = ?`,
		msgID, now, phoneID,
	)
	if err != nil {
		return Phone{}, err
	}
	return s.GetPhoneByIDAnyUser(ctx, phoneID)
}

// MarkPhoneKeepaliveResult updates keepalive state if msgID matches the phone's in-flight life-sign SMS.
func (s *Store) MarkPhoneKeepaliveResult(ctx context.Context, phoneID, msgID string, ok bool, errText string) (Phone, bool, error) {
	p, err := s.GetPhoneByIDAnyUser(ctx, phoneID)
	if err != nil {
		return Phone{}, false, err
	}
	if p.KeepalivePendingMsgID == "" || p.KeepalivePendingMsgID != msgID {
		return p, false, nil
	}
	now := nowISO()
	if ok {
		_, err = s.db.ExecContext(ctx,
			`UPDATE phones SET keepalive_last_sent_at = ?, keepalive_pending_msg_id = '', last_keepalive_error = '' WHERE id = ?`,
			now, phoneID,
		)
	} else {
		_, err = s.db.ExecContext(ctx,
			`UPDATE phones SET keepalive_pending_msg_id = '', last_keepalive_error = ? WHERE id = ?`,
			strings.TrimSpace(errText), phoneID,
		)
	}
	if err != nil {
		return Phone{}, false, err
	}
	updated, err := s.GetPhoneByIDAnyUser(ctx, phoneID)
	return updated, true, err
}

// SetPhoneKeepaliveTimestamps overrides keepalive timestamps (used in tests for schedule verification).
func (s *Store) SetPhoneKeepaliveTimestamps(ctx context.Context, phoneID, startedAt, lastSentAt, lastAttemptAt string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE phones SET keepalive_started_at = ?, keepalive_last_sent_at = ?, keepalive_last_attempt_at = ?, keepalive_pending_msg_id = '' WHERE id = ?`,
		startedAt, lastSentAt, lastAttemptAt, phoneID,
	)
	return err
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

// ClaimBalanceAlert marks the low-balance alert as sent and reports whether this call was the one
// that did so, so that each drop below the threshold notifies only once.
func (s *Store) ClaimBalanceAlert(ctx context.Context, phoneID string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE phones SET balance_alert_sent_at = ? WHERE id = ? AND balance_alert_sent_at = ''`,
		nowISO(), phoneID,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RearmBalanceAlert lets the next drop below the threshold notify again.
func (s *Store) RearmBalanceAlert(ctx context.Context, phoneID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE phones SET balance_alert_sent_at = '' WHERE id = ?`, phoneID)
	return err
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
