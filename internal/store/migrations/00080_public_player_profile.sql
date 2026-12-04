-- 按鱼种保存总数和最佳纪录。water 为空表示所有水域，水域下只累计奖杯鱼。
CREATE TABLE IF NOT EXISTS public_profile_catch (
    uid INTEGER NOT NULL,
    water TEXT NOT NULL,
    fish_key TEXT NOT NULL,
    total INTEGER NOT NULL,
    trophy INTEGER NOT NULL,
    blue INTEGER NOT NULL,
    weight INTEGER NOT NULL,
    caught_at REAL NOT NULL,
    best_id INTEGER NOT NULL,
    PRIMARY KEY(uid,water,fish_key)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS public_profile_catch_dirty (
    uid INTEGER PRIMARY KEY
);

CREATE TABLE IF NOT EXISTS public_profile_playtime (
    uid INTEGER PRIMARY KEY,
    seconds INTEGER NOT NULL,
    through_unix INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_competition_result_profile ON competition_result(uid,rank);

CREATE VIEW IF NOT EXISTS public_profile_catch_candidates AS
SELECT uid, '' AS water, COALESCE(fish_key,'') AS fish_key,
       COALESCE(grade,0) AS grade, COALESCE(weight_g,0) AS weight,
       COALESCE(ts,0) AS caught_at, id AS best_id
FROM catch_log
UNION ALL
SELECT uid, COALESCE(NULLIF(loc_level,''),loc), fish_key,
       grade, COALESCE(weight_g,0), COALESCE(ts,0), id
FROM catch_log
WHERE grade>=3 AND fish_key<>'' AND COALESCE(NULLIF(loc_level,''),loc,'')<>'';

-- GROUP BY 前先选出每组唯一的最佳纪录。回填和后台修改后的修复共用口径。
CREATE VIEW IF NOT EXISTS public_profile_catch_rollup AS
SELECT uid,water,fish_key,COUNT(*) AS total,SUM(grade>=3) AS trophy,SUM(grade>=4) AS blue,
       MAX(CASE WHEN position=1 THEN weight END) AS weight,
       MAX(CASE WHEN position=1 THEN caught_at END) AS caught_at,
       MAX(CASE WHEN position=1 THEN best_id END) AS best_id
FROM (
    SELECT *, ROW_NUMBER() OVER (
        PARTITION BY uid,water,fish_key ORDER BY weight DESC,caught_at,best_id
    ) AS position
    FROM public_profile_catch_candidates
) GROUP BY uid,water,fish_key;

INSERT OR IGNORE INTO public_profile_catch SELECT * FROM public_profile_catch_rollup;

CREATE TRIGGER IF NOT EXISTS trg_public_profile_catch_insert AFTER INSERT ON catch_log
BEGIN
    INSERT INTO public_profile_catch
    SELECT uid,water,fish_key,1,grade>=3,grade>=4,weight,caught_at,best_id
      FROM public_profile_catch_candidates WHERE best_id=NEW.id
    ON CONFLICT(uid,water,fish_key) DO UPDATE SET
        total=total+1, trophy=trophy+excluded.trophy, blue=blue+excluded.blue,
        weight=MAX(weight,excluded.weight),
        caught_at=CASE WHEN (-excluded.weight,excluded.caught_at,excluded.best_id)<(-weight,caught_at,best_id)
                       THEN excluded.caught_at ELSE caught_at END,
        best_id=CASE WHEN (-excluded.weight,excluded.caught_at,excluded.best_id)<(-weight,caught_at,best_id)
                     THEN excluded.best_id ELSE best_id END;
END;

CREATE TRIGGER IF NOT EXISTS trg_public_profile_catch_update
AFTER UPDATE OF uid,id,fish_key,grade,weight_g,ts,loc,loc_level ON catch_log
WHEN OLD.uid IS NOT NEW.uid OR OLD.id IS NOT NEW.id OR OLD.fish_key IS NOT NEW.fish_key
  OR OLD.grade IS NOT NEW.grade OR OLD.weight_g IS NOT NEW.weight_g OR OLD.ts IS NOT NEW.ts
  OR OLD.loc IS NOT NEW.loc OR OLD.loc_level IS NOT NEW.loc_level
BEGIN
    INSERT OR IGNORE INTO public_profile_catch_dirty VALUES(OLD.uid),(NEW.uid);
END;

CREATE TRIGGER IF NOT EXISTS trg_public_profile_catch_delete AFTER DELETE ON catch_log
BEGIN
    INSERT OR IGNORE INTO public_profile_catch_dirty VALUES(OLD.uid);
END;
