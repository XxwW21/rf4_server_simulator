UPDATE profile SET region='CN' WHERE region IS NOT 'CN';

-- 旧全球榜已覆盖所有合资格渔获。直接改键，迁移只处理有限的榜位，不重扫历史。
DELETE FROM fish_leaderboard_top WHERE region<>'GL';
UPDATE fish_leaderboard_top SET region='CN' WHERE region='GL';

-- 保留原分区封存记录供历史追溯。新中国榜继承覆盖全服的旧全球快照。
UPDATE fish_leaderboard_closed_week SET region='legacy:CN' WHERE region='CN';
UPDATE fish_leaderboard_closed_week
SET region='CN', result_json=json_set(result_json,'$.region','CN')
WHERE region='GL';

-- 榜位维护触发器继续使用同一视图，只产出中国区榜位。
DROP VIEW IF EXISTS fish_leaderboard_candidates;
CREATE VIEW fish_leaderboard_candidates AS
SELECT CASE board.column1 WHEN 'water' THEN lower(trim(COALESCE(NULLIF(c.loc_level,''),c.loc,''))) ELSE board.column1 END AS scope,
       CASE board.column1
           WHEN 'weekly' THEN CAST(strftime('%s',CAST(c.ts AS INTEGER),'unixepoch','start of day','-6 days','weekday 1') AS INTEGER)
           WHEN 'absolute' THEN CAST(strftime('%Y',CAST(c.ts AS INTEGER),'unixepoch') AS INTEGER)
           ELSE 0 END AS period,
       method.column1 AS kind, 'CN' AS region, c.fish_key, c.weight_g, c.ts, c.id AS catch_id
FROM catch_log c
CROSS JOIN (VALUES('weekly'),('absolute'),('water')) board
CROSS JOIN (VALUES('DEF'),('TL'),('UL'),('L'),('BL'),('SEA')) method
WHERE c.source IN ('catch','keep','release') AND c.board_excluded=0
  AND c.uid BETWEEN 1 AND 2147483647 AND c.fish_key<>'' AND c.weight_g BETWEEN 1 AND 2147483647
  AND c.ts>0 AND c.ts<253402300800
  AND (board.column1<>'water' OR trim(COALESCE(NULLIF(c.loc_level,''),c.loc,''))<>'')
  AND CASE method.column1
      WHEN 'DEF' THEN 1
      WHEN 'TL' THEN c.board_rod_type=3
      WHEN 'UL' THEN c.board_rod_power IN ('UL','ULL')
      WHEN 'L' THEN c.board_rod_power IN ('UL','ULL','L')
      WHEN 'BL' THEN c.board_rod_type IN (9,10,11) AND c.board_reel_size IN (1,2,3)
      WHEN 'SEA' THEN c.board_rod_type IN (15,16)
  END;
