CREATE TABLE IF NOT EXISTS registration_code (
    id            INTEGER PRIMARY KEY,
    code_hash     TEXT NOT NULL UNIQUE,
    created_ts    INTEGER NOT NULL,
    redeemed_uid  INTEGER UNIQUE CHECK (redeemed_uid BETWEEN 100000 AND 999999),
    redeemed_ts   INTEGER,
    CHECK ((redeemed_uid IS NULL) = (redeemed_ts IS NULL))
);
