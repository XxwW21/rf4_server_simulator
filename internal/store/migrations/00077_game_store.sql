CREATE TABLE IF NOT EXISTS game_store_price (
    sku TEXT PRIMARY KEY,
    price INTEGER NOT NULL CHECK (price > 0)
);
CREATE TABLE IF NOT EXISTS game_store_session (
    secret_hash TEXT PRIMARY KEY,
    uid INTEGER NOT NULL,
    token_hash TEXT NOT NULL,
    login_token_hash TEXT NOT NULL,
    expires INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS game_store_session_uid ON game_store_session(uid);
CREATE TABLE IF NOT EXISTS game_store_order (
    uid INTEGER NOT NULL,
    request_id TEXT NOT NULL,
    sku TEXT NOT NULL,
    quantity INTEGER NOT NULL,
    price INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    PRIMARY KEY (uid, request_id)
);
