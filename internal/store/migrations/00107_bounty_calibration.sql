-- Existing pending encounters and captured history retain their identity.
ALTER TABLE bounty_fish ADD COLUMN encounter_ppm INTEGER NOT NULL DEFAULT 0
    CHECK (encounter_ppm BETWEEN 0 AND 100000);

CREATE TABLE IF NOT EXISTS bounty_week (
    week INTEGER NOT NULL,
    level TEXT NOT NULL,
    PRIMARY KEY (week, level)
);
