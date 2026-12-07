CREATE TABLE IF NOT EXISTS launcher_device (
    proof TEXT PRIMARY KEY,
    account_id INTEGER NOT NULL,
    label TEXT NOT NULL,
    created_ts INTEGER NOT NULL,
    expires_ts INTEGER NOT NULL,
    revoked INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS launcher_device_account ON launcher_device(account_id, expires_ts);
