ALTER TABLE phones ADD COLUMN balance_alert_threshold TEXT NOT NULL DEFAULT '';
ALTER TABLE phones ADD COLUMN balance_alert_to TEXT NOT NULL DEFAULT '';
ALTER TABLE phones ADD COLUMN balance_alert_sent_at TEXT NOT NULL DEFAULT '';
