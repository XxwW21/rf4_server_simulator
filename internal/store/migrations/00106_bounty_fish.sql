CREATE TABLE IF NOT EXISTS bounty_fish (
    id TEXT PRIMARY KEY,
    week INTEGER NOT NULL,
    level TEXT NOT NULL,
    species TEXT NOT NULL,
    grade INTEGER NOT NULL CHECK (grade IN (3,4)),
    weight_g INTEGER NOT NULL CHECK (weight_g > 0),
    length_m REAL NOT NULL CHECK (length_m > 0),
    gold INTEGER NOT NULL CHECK (gold BETWEEN 20 AND 300),
    encounter_guid TEXT NOT NULL DEFAULT '',
    reserved_uid INTEGER NOT NULL DEFAULT 0,
    reserved_until INTEGER NOT NULL DEFAULT 0,
    caught_uid INTEGER NOT NULL DEFAULT 0,
    caught_name TEXT NOT NULL DEFAULT '',
    caught_at INTEGER NOT NULL DEFAULT 0,
    bait TEXT NOT NULL DEFAULT '',
    UNIQUE (week, level, species)
);

CREATE INDEX IF NOT EXISTS bounty_fish_history ON bounty_fish(level, caught_at DESC)
    WHERE caught_uid > 0;

CREATE TRIGGER IF NOT EXISTS bounty_fish_pending_update
AFTER UPDATE OF pending_json, updated_ts ON fishing_state
WHEN OLD.pending_json IS NOT NULL AND json_valid(OLD.pending_json)
     AND json_extract(OLD.pending_json, '$.bounty_id') IS NOT NULL
BEGIN
    UPDATE bounty_fish SET
        reserved_until = CASE
            WHEN COALESCE(json_extract(NEW.pending_json, '$.fish_guid'), '') = encounter_guid
              THEN unixepoch() + 1800 ELSE 0 END,
        reserved_uid = CASE
            WHEN COALESCE(json_extract(NEW.pending_json, '$.fish_guid'), '') = encounter_guid
              THEN reserved_uid ELSE 0 END,
        encounter_guid = CASE
            WHEN COALESCE(json_extract(NEW.pending_json, '$.fish_guid'), '') = encounter_guid
              THEN encounter_guid ELSE '' END
    WHERE id = json_extract(OLD.pending_json, '$.bounty_id')
      AND encounter_guid = json_extract(OLD.pending_json, '$.fish_guid')
      AND reserved_uid = OLD.uid AND caught_uid = 0
      AND reserved_until > unixepoch();
END;

CREATE TRIGGER IF NOT EXISTS bounty_fish_pending_delete
AFTER DELETE ON fishing_state
WHEN OLD.pending_json IS NOT NULL AND json_valid(OLD.pending_json)
     AND json_extract(OLD.pending_json, '$.bounty_id') IS NOT NULL
BEGIN
    UPDATE bounty_fish SET reserved_until=0, reserved_uid=0, encounter_guid=''
    WHERE id = json_extract(OLD.pending_json, '$.bounty_id')
      AND encounter_guid = json_extract(OLD.pending_json, '$.fish_guid')
      AND reserved_uid = OLD.uid AND caught_uid = 0;
END;
