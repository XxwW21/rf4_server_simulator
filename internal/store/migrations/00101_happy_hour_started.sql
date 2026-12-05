-- 显式持久化“当天已由动作激活”，不再用“当天存在 happy_hour_state 行”推断。
-- 旧逻辑跨日后第一次空闲 keepalive 会写当天新行，第二次 keepalive 就会把
-- 挂机误判成已激活并开始扣额度。这里重建表加 started 列，并尽量保留升级前
-- 当天正在生效的额度（同日且已用时间或在线 active 的行标记为已激活）。
DROP TABLE IF EXISTS happy_hour_state_new;
CREATE TABLE happy_hour_state_new(
    uid INTEGER PRIMARY KEY,
    local_day TEXT NOT NULL,
    used_millis INTEGER NOT NULL DEFAULT 0 CHECK(used_millis >= 0),
    last_tick INTEGER NOT NULL,
    session_key TEXT NOT NULL DEFAULT '',
    active INTEGER NOT NULL DEFAULT 0 CHECK(active IN (0,1)),
    started INTEGER NOT NULL DEFAULT 0 CHECK(started IN (0,1))
);
INSERT INTO happy_hour_state_new(uid,local_day,used_millis,last_tick,session_key,active,started)
    SELECT uid,local_day,used_millis,last_tick,session_key,active,
           CASE WHEN local_day=date('now','+8 hours') AND (used_millis>0 OR active=1) THEN 1 ELSE 0 END
    FROM happy_hour_state;
DROP TABLE happy_hour_state;
ALTER TABLE happy_hour_state_new RENAME TO happy_hour_state;
