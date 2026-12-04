-- catch_log 的榜单快照列由迁移器在同一事务内补齐。
-- 按筛选键覆盖索引，每鱼种保留前五。加载时只读取这些行和其对应的渔获。
CREATE TABLE IF NOT EXISTS fish_leaderboard_top (
    scope TEXT NOT NULL,
    period INTEGER NOT NULL,
    kind TEXT NOT NULL,
    region TEXT NOT NULL,
    fish_key TEXT NOT NULL,
    weight_g INTEGER NOT NULL,
    ts REAL NOT NULL,
    catch_id INTEGER NOT NULL REFERENCES catch_log(id) ON DELETE CASCADE,
    PRIMARY KEY(scope, period, kind, region, fish_key, weight_g DESC, ts, catch_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_fish_leaderboard_catch ON fish_leaderboard_top(catch_id);

CREATE TABLE IF NOT EXISTS fish_leaderboard_closed_week (
    period INTEGER NOT NULL,
    kind TEXT NOT NULL,
    region TEXT NOT NULL,
    result_json TEXT NOT NULL,
    PRIMARY KEY(period, kind, region)
) WITHOUT ROWID;

-- 使用整秒做 UTC 日历计算，避免 SQLite 的日期转换把 23:59:59.999… 四舍五入到次日。
CREATE VIEW IF NOT EXISTS fish_leaderboard_candidates AS
SELECT CASE board.column1 WHEN 'water' THEN lower(trim(COALESCE(NULLIF(c.loc_level,''),c.loc,''))) ELSE board.column1 END AS scope,
       CASE board.column1
           WHEN 'weekly' THEN CAST(strftime('%s',CAST(c.ts AS INTEGER),'unixepoch','start of day','-6 days','weekday 1') AS INTEGER)
           WHEN 'absolute' THEN CAST(strftime('%Y',CAST(c.ts AS INTEGER),'unixepoch') AS INTEGER)
           ELSE 0 END AS period,
       method.column1 AS kind, CASE area.column1 WHEN 0 THEN 'GL' ELSE c.board_region END AS region,
       c.fish_key, c.weight_g, c.ts, c.id AS catch_id
FROM catch_log c
CROSS JOIN (VALUES('weekly'),('absolute'),('water')) board
CROSS JOIN (VALUES('DEF'),('TL'),('UL'),('L'),('BL'),('SEA')) method
CROSS JOIN (VALUES(0),(1)) area
WHERE c.source IN ('catch','keep','release') AND c.board_excluded=0
  AND c.uid BETWEEN 1 AND 2147483647 AND c.fish_key<>'' AND c.weight_g BETWEEN 1 AND 2147483647
  AND c.ts>0 AND c.ts<253402300800
  AND (board.column1<>'water' OR trim(COALESCE(NULLIF(c.loc_level,''),c.loc,''))<>'')
  AND (area.column1=0 OR c.board_region NOT IN ('','GL'))
  AND CASE method.column1
      WHEN 'DEF' THEN 1
      WHEN 'TL' THEN c.board_rod_type=3
      WHEN 'UL' THEN c.board_rod_power IN ('UL','ULL')
      WHEN 'L' THEN c.board_rod_power IN ('UL','ULL','L')
      WHEN 'BL' THEN c.board_rod_type IN (9,10,11) AND c.board_reel_size IN (1,2,3)
      WHEN 'SEA' THEN c.board_rod_type IN (15,16)
  END;

-- 升级旧库时只展开综合榜。旧纪录没有可信的竿轮和钓获区快照。
INSERT OR IGNORE INTO fish_leaderboard_top
SELECT scope, period, kind, region, fish_key, weight_g, ts, catch_id
FROM (
    SELECT *, ROW_NUMBER() OVER (
        PARTITION BY scope, period, kind, region, fish_key ORDER BY weight_g DESC, ts, catch_id
    ) AS position FROM fish_leaderboard_candidates
) WHERE position<=5;

CREATE TRIGGER IF NOT EXISTS trg_fish_leaderboard_insert AFTER INSERT ON catch_log
BEGIN
    INSERT INTO fish_leaderboard_top
    SELECT c.* FROM fish_leaderboard_candidates c WHERE c.catch_id=NEW.id AND NOT EXISTS (
        SELECT 1 FROM fish_leaderboard_top t
        WHERE t.scope=c.scope AND t.period=c.period AND t.kind=c.kind AND t.region=c.region AND t.fish_key=c.fish_key
          AND (t.weight_g>c.weight_g OR (t.weight_g=c.weight_g AND (t.ts,t.catch_id)<(c.ts,c.catch_id)))
        LIMIT 1 OFFSET 4
    );

    DELETE FROM fish_leaderboard_top
    WHERE (scope, period, kind, region, fish_key, weight_g, ts, catch_id) IN (
        SELECT c.scope,c.period,c.kind,c.region,c.fish_key,t.weight_g,t.ts,t.catch_id
        FROM fish_leaderboard_top c
        JOIN fish_leaderboard_top t ON t.catch_id=(
            SELECT catch_id FROM fish_leaderboard_top
            WHERE scope=c.scope AND period=c.period AND kind=c.kind AND region=c.region AND fish_key=c.fish_key
            ORDER BY weight_g DESC,ts,catch_id LIMIT 1 OFFSET 5
        ) AND t.scope=c.scope AND t.period=c.period AND t.kind=c.kind AND t.region=c.region
          AND t.fish_key=c.fish_key
        WHERE c.catch_id=NEW.id
    );
END;

-- 管理工具删除一条入榜渔获时，为受影响的榜位递补第六名。
CREATE TRIGGER IF NOT EXISTS trg_fish_leaderboard_delete BEFORE DELETE ON catch_log
BEGIN
    INSERT OR IGNORE INTO fish_leaderboard_top
    SELECT c.scope,c.period,c.kind,c.region,c.fish_key,c.weight_g,c.ts,c.catch_id
    FROM fish_leaderboard_top t
    JOIN fish_leaderboard_candidates c ON c.catch_id=(
        SELECT catch_id FROM fish_leaderboard_candidates
        WHERE scope=t.scope AND period=t.period AND kind=t.kind AND region=t.region AND fish_key=t.fish_key
        ORDER BY weight_g DESC,ts,catch_id LIMIT 1 OFFSET 5
    ) AND c.scope=t.scope AND c.period=t.period AND c.kind=t.kind AND c.region=t.region
      AND c.fish_key=t.fish_key
    WHERE t.catch_id=OLD.id;

    DELETE FROM fish_leaderboard_top WHERE catch_id=OLD.id;
END;
