package store

import (
	"context"
	"database/sql"
)

// LeaderboardTackle is captured while the fish is on its original rig.
type LeaderboardTackle struct {
	RodType  int64  `json:"rod_type,omitempty"`
	RodPower string `json:"rod_power,omitempty"`
	ReelSize int64  `json:"reel_size,omitempty"`
}

type LeaderboardKey struct {
	Scope  string
	Period int64
	Kind   string
	Region string
}

type LeaderboardCatch struct {
	FishKey string
	Water   string
	Bait    string
	UID     int64
	Name    string
	WeightG int64
	XP      int64
	TS      float64
}

const leaderboardCatchesQuery = `
	SELECT top.fish_key, COALESCE(NULLIF(c.loc_level,''),c.loc,''), COALESCE(c.bait,''),
	       c.uid, COALESCE(p.name,''), top.weight_g, COALESCE(c.xp,0), top.ts
	FROM fish_leaderboard_top top
	JOIN catch_log c ON c.id=top.catch_id
	LEFT JOIN profile p ON p.uid=c.uid
	WHERE top.scope=? AND top.period=? AND top.kind=? AND top.region=?
	ORDER BY top.fish_key, top.weight_g DESC, top.ts, top.catch_id`

func (d *DB) LeaderboardCatches(ctx context.Context, board LeaderboardKey) ([]LeaderboardCatch, error) {
	return readLeaderboardCatches(ctx, d.SQL, leaderboardCatchesQuery, board.Scope, board.Period, board.Kind, board.Region)
}

type leaderboardQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readLeaderboardCatches(ctx context.Context, db leaderboardQueryer, query string, args ...any) ([]LeaderboardCatch, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var catches []LeaderboardCatch
	for rows.Next() {
		var c LeaderboardCatch
		if err := rows.Scan(&c.FishKey, &c.Water, &c.Bait, &c.UID, &c.Name, &c.WeightG, &c.XP, &c.TS); err != nil {
			return nil, err
		}
		catches = append(catches, c)
	}
	return catches, rows.Err()
}

func (d *DB) WaterLeaderboardCatches(ctx context.Context, board LeaderboardKey) ([]LeaderboardCatch, error) {
	const query = `
		WITH scopes(scope) AS (
			SELECT ?
			UNION SELECT loc FROM loc_alias WHERE alias=?
			UNION SELECT alias FROM loc_alias WHERE loc=?
		), ranked AS (
			SELECT top.*, ROW_NUMBER() OVER (
				PARTITION BY top.fish_key ORDER BY top.weight_g DESC,top.ts,top.catch_id
			) AS position
			FROM scopes JOIN fish_leaderboard_top top USING(scope)
			WHERE top.period=0 AND top.kind=? AND top.region=?
		)
		SELECT top.fish_key, COALESCE(NULLIF(c.loc_level,''),c.loc,''), COALESCE(c.bait,''),
		       c.uid, COALESCE(p.name,''), top.weight_g, COALESCE(c.xp,0), top.ts
		FROM ranked top JOIN catch_log c ON c.id=top.catch_id LEFT JOIN profile p ON p.uid=c.uid
		WHERE position<=5 ORDER BY top.fish_key,position`
	return readLeaderboardCatches(ctx, d.SQL, query, board.Scope, board.Scope, board.Scope, board.Kind, board.Region)
}

// LeaderboardFishKeys supplies the empty fish groups without scanning catch_log.
func (d *DB) LeaderboardFishKeys(ctx context.Context, water string) ([]string, error) {
	query := `SELECT fish_key FROM species_weight WHERE fish_key<>'' ORDER BY fish_key`
	var args []any
	if water != "" {
		query = `SELECT fish_key FROM map_fish_roster WHERE loc=? OR loc=(SELECT loc FROM loc_alias WHERE alias=?)
			UNION SELECT fish_key FROM loc_wiki_fish WHERE loc=? OR loc=(SELECT loc FROM loc_alias WHERE alias=?)`
		args = []any{water, water, water, water}
	}
	rows, err := d.SQL.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// CloseLeaderboardWeek reads an existing snapshot or seals the previous week after
// taking the same write lock that protects fish settlement at the UTC boundary.
func (d *DB) CloseLeaderboardWeek(ctx context.Context, board LeaderboardKey, encode func([]LeaderboardCatch) ([]byte, error)) ([]byte, error) {
	const lookup = `SELECT result_json FROM fish_leaderboard_closed_week WHERE period=? AND kind=? AND region=?`
	var raw []byte
	if err := d.SQL.QueryRowContext(ctx, lookup, board.Period, board.Kind, board.Region).Scan(&raw); err != sql.ErrNoRows {
		return raw, err
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE fish_leaderboard_closed_week SET result_json=result_json WHERE 0`); err != nil {
		return nil, err
	}
	if err := tx.QueryRowContext(ctx, lookup, board.Period, board.Kind, board.Region).Scan(&raw); err != sql.ErrNoRows {
		return raw, err
	}
	catches, err := readLeaderboardCatches(ctx, tx, leaderboardCatchesQuery, board.Scope, board.Period, board.Kind, board.Region)
	if err != nil {
		return nil, err
	}
	raw, err = encode(catches)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fish_leaderboard_closed_week(period,kind,region,result_json) VALUES(?,?,?,?)`,
		board.Period, board.Kind, board.Region, string(raw)); err != nil {
		return nil, err
	}
	return raw, tx.Commit()
}
