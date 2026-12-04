CREATE TABLE IF NOT EXISTS public_profile_record (
    uid INTEGER NOT NULL,
    metric TEXT NOT NULL,
    group_key TEXT NOT NULL,
    group_number INTEGER NOT NULL,
    score INTEGER NOT NULL,
    catch_id INTEGER NOT NULL REFERENCES catch_log(id) ON UPDATE CASCADE ON DELETE CASCADE,
    PRIMARY KEY(uid,metric,group_key,group_number)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_public_profile_record_catch ON public_profile_record(catch_id);

-- 旧渔获没有可靠钓法时，按饵预选，读取时再按物品定义归类。
CREATE VIEW IF NOT EXISTS public_profile_record_candidates AS
SELECT c.uid, m.column1 AS metric,
       CASE m.column1 WHEN 'pull' THEN COALESCE(c.fish_key,'')
            WHEN 'method' THEN CASE WHEN c.tackle_cat IN (1,2,3,11) THEN '' ELSE c.bait END
            ELSE '' END AS group_key,
       CASE m.column1 WHEN 'pull' THEN CASE WHEN c.grade BETWEEN 1 AND 4 THEN c.grade ELSE 0 END
            WHEN 'method' THEN CASE WHEN c.tackle_cat IN (1,2,3,11) THEN c.tackle_cat ELSE 0 END
            ELSE 0 END AS group_number,
       CASE m.column1 WHEN 'xp' THEN COALESCE(c.xp,0)
            WHEN 'silver' THEN COALESCE(c.silver,0) ELSE COALESCE(c.weight_g,0) END AS score,
       c.id AS catch_id
  FROM catch_log c CROSS JOIN (VALUES('pull'),('method'),('xp'),('silver')) m
 WHERE c.bait<>'' AND (m.column1<>'method' OR c.tackle_cat IS NOT 11);

CREATE VIEW IF NOT EXISTS public_profile_record_rollup AS
SELECT uid,metric,group_key,group_number,score,catch_id FROM (
    SELECT *, ROW_NUMBER() OVER (
        PARTITION BY uid,metric,group_key,group_number ORDER BY score DESC,catch_id
    ) AS position
    FROM public_profile_record_candidates
) WHERE position=1;

INSERT OR IGNORE INTO public_profile_record SELECT * FROM public_profile_record_rollup;

CREATE TRIGGER IF NOT EXISTS trg_public_profile_record_insert AFTER INSERT ON catch_log
BEGIN
    INSERT INTO public_profile_record
    SELECT uid,metric,group_key,group_number,score,catch_id
      FROM public_profile_record_candidates WHERE catch_id=NEW.id
    ON CONFLICT(uid,metric,group_key,group_number) DO UPDATE SET
        score=excluded.score, catch_id=excluded.catch_id
    WHERE excluded.score>score OR (excluded.score=score AND excluded.catch_id<catch_id);
END;

-- 入护可能补记更高的经验或售价，直接上调候选。只有原候选被降级或
-- 移出分组时才标脏。其余影响排序的变更由 00080 的触发器处理。
CREATE TRIGGER IF NOT EXISTS trg_public_profile_record_update
AFTER UPDATE OF bait,xp,silver,tackle_cat ON catch_log
WHEN OLD.bait IS NOT NEW.bait OR OLD.xp IS NOT NEW.xp OR OLD.silver IS NOT NEW.silver
  OR OLD.tackle_cat IS NOT NEW.tackle_cat
BEGIN
    INSERT OR IGNORE INTO public_profile_catch_dirty
    SELECT OLD.uid WHERE EXISTS (
        SELECT 1 FROM public_profile_record WHERE catch_id=OLD.id AND (
            COALESCE(NEW.bait,'')=''
            OR (metric='method' AND (OLD.tackle_cat IS NOT NEW.tackle_cat
                OR (group_number=0 AND OLD.bait IS NOT NEW.bait)))
            OR (metric='xp' AND COALESCE(NEW.xp,0)<COALESCE(OLD.xp,0))
            OR (metric='silver' AND COALESCE(NEW.silver,0)<COALESCE(OLD.silver,0))
        )
    );

    INSERT INTO public_profile_record
    SELECT uid,metric,group_key,group_number,score,catch_id
      FROM public_profile_record_candidates WHERE catch_id=NEW.id
    ON CONFLICT(uid,metric,group_key,group_number) DO UPDATE SET
        score=excluded.score, catch_id=excluded.catch_id
    WHERE excluded.score>score OR (excluded.score=score AND excluded.catch_id<catch_id);
END;
