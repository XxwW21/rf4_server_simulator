CREATE TABLE IF NOT EXISTS workshop_enhance_attempt (
    uid INTEGER NOT NULL,
    request_id TEXT NOT NULL,
    result_json TEXT NOT NULL,
    PRIMARY KEY(uid, request_id)
);
