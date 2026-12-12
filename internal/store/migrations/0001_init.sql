CREATE TABLE IF NOT EXISTS settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

INSERT OR IGNORE INTO settings (key, value) VALUES ('allow_registration', 'false');

CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
    name          TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT NOT NULL UNIQUE,
    user_agent TEXT NOT NULL DEFAULT '',
    client_ip  TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS phones (
    id                 TEXT PRIMARY KEY,
    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name               TEXT NOT NULL,
    token_prefix       TEXT NOT NULL,
    token_hash         TEXT NOT NULL UNIQUE,
    reported_number    TEXT NOT NULL DEFAULT '',
    number_override    TEXT NOT NULL DEFAULT '',
    carrier            TEXT NOT NULL DEFAULT '',
    device_model       TEXT NOT NULL DEFAULT '',
    android_version    TEXT NOT NULL DEFAULT '',
    app_version        TEXT NOT NULL DEFAULT '',
    sim_slot           INTEGER NOT NULL DEFAULT 0,
    battery_pct        INTEGER NOT NULL DEFAULT -1,
    signal_dbm         INTEGER NOT NULL DEFAULT 0,
    capabilities_json  TEXT NOT NULL DEFAULT '["sms","mms"]',
    ussd_code          TEXT NOT NULL DEFAULT '',
    ussd_regex         TEXT NOT NULL DEFAULT '',
    ussd_interval_min  INTEGER NOT NULL DEFAULT 0,
    balance_amount     TEXT NOT NULL DEFAULT '',
    balance_currency   TEXT NOT NULL DEFAULT '',
    balance_raw        TEXT NOT NULL DEFAULT '',
    balance_updated_at TEXT NOT NULL DEFAULT '',
    last_ussd_error    TEXT NOT NULL DEFAULT '',
    last_seen_at       TEXT NOT NULL DEFAULT '',
    created_at         TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_phones_user_id ON phones(user_id);

CREATE TABLE IF NOT EXISTS api_keys (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    key_prefix           TEXT NOT NULL,
    key_hash             TEXT NOT NULL UNIQUE,
    phone_ids_json       TEXT NOT NULL DEFAULT '[]',
    send_mode            TEXT NOT NULL DEFAULT 'none' CHECK (send_mode IN ('none', 'all', 'allowlist')),
    send_numbers_json    TEXT NOT NULL DEFAULT '[]',
    receive_mode         TEXT NOT NULL DEFAULT 'none' CHECK (receive_mode IN ('none', 'all', 'allowlist')),
    receive_numbers_json TEXT NOT NULL DEFAULT '[]',
    allow_ussd           INTEGER NOT NULL DEFAULT 0,
    last_used_at         TEXT NOT NULL DEFAULT '',
    created_at           TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_api_keys_user_id ON api_keys(user_id);

CREATE TABLE IF NOT EXISTS messages (
    id            TEXT PRIMARY KEY,
    seq           INTEGER NOT NULL DEFAULT 0,
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    phone_id      TEXT NOT NULL REFERENCES phones(id) ON DELETE CASCADE,
    api_key_id    TEXT NOT NULL DEFAULT '',
    phone_msg_uid TEXT NOT NULL DEFAULT '',
    direction     TEXT NOT NULL CHECK (direction IN ('outbound', 'inbound')),
    kind          TEXT NOT NULL CHECK (kind IN ('sms', 'mms')),
    from_number   TEXT NOT NULL DEFAULT '',
    to_number     TEXT NOT NULL DEFAULT '',
    subject       TEXT NOT NULL DEFAULT '',
    body          TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL CHECK (status IN ('queued', 'dispatched', 'sent', 'delivered', 'failed', 'received')),
    error_text    TEXT NOT NULL DEFAULT '',
    parts_count   INTEGER NOT NULL DEFAULT 1,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_user_created ON messages(user_id, seq DESC);
CREATE INDEX IF NOT EXISTS idx_messages_phone_status ON messages(phone_id, status);
CREATE UNIQUE INDEX IF NOT EXISTS idx_messages_phone_uid ON messages(phone_id, phone_msg_uid) WHERE phone_msg_uid != '';

CREATE TABLE IF NOT EXISTS message_attachments (
    id           TEXT PRIMARY KEY,
    message_id   TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filename     TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes   INTEGER NOT NULL,
    storage_path TEXT NOT NULL,
    created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attachments_message_id ON message_attachments(message_id);

CREATE TABLE IF NOT EXISTS webhooks (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    url                  TEXT NOT NULL,
    secret               TEXT NOT NULL,
    enabled              INTEGER NOT NULL DEFAULT 1,
    events_json          TEXT NOT NULL DEFAULT '["sms.received","mms.received"]',
    phone_ids_json       TEXT NOT NULL DEFAULT '[]',
    from_mode            TEXT NOT NULL DEFAULT 'all' CHECK (from_mode IN ('all', 'allowlist')),
    from_numbers_json    TEXT NOT NULL DEFAULT '[]',
    include_inline_media INTEGER NOT NULL DEFAULT 0,
    created_at           TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_webhooks_user_id ON webhooks(user_id);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
    id            TEXT PRIMARY KEY,
    webhook_id    TEXT NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
    message_id    TEXT NOT NULL DEFAULT '',
    event         TEXT NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts      INTEGER NOT NULL DEFAULT 0,
    response_code INTEGER NOT NULL DEFAULT 0,
    response_body TEXT NOT NULL DEFAULT '',
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_webhook ON webhook_deliveries(webhook_id, created_at DESC);
