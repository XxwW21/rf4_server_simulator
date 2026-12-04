ALTER TABLE catch_log ADD COLUMN competition_rig_type INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS competition_ticket(
    comp_id TEXT NOT NULL,
    uid INTEGER NOT NULL,
    currency INTEGER NOT NULL,
    amount INTEGER NOT NULL,
    paid_ts REAL NOT NULL,
    refunded_ts REAL NOT NULL DEFAULT 0,
    PRIMARY KEY(comp_id,uid)
);
CREATE INDEX IF NOT EXISTS idx_competition_ticket_budget
    ON competition_ticket(uid,currency,paid_ts) WHERE refunded_ts=0;

CREATE TABLE IF NOT EXISTS competition_final(
    comp_id TEXT PRIMARY KEY,
    payload TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS competition_ack(
    comp_id TEXT NOT NULL,
    uid INTEGER NOT NULL,
    PRIMARY KEY(comp_id,uid)
);
CREATE INDEX IF NOT EXISTS idx_competition_result_uid_rank ON competition_result(uid, rank);
CREATE INDEX IF NOT EXISTS idx_competition_running_end ON competition(started_ts+duration_sec) WHERE state=2;
