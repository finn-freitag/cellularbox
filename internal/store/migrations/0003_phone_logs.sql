CREATE TABLE IF NOT EXISTS phone_logs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    phone_id   TEXT NOT NULL REFERENCES phones(id) ON DELETE CASCADE,
    source     TEXT NOT NULL,
    ts         TEXT NOT NULL,
    boot       TEXT NOT NULL DEFAULT '',
    seq        INTEGER NOT NULL DEFAULT 0,
    text       TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_phone_logs_phone ON phone_logs(phone_id, id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_phone_logs_dedupe ON phone_logs(phone_id, boot, seq) WHERE source = 'phone';
