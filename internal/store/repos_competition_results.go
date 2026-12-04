package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

type CompetitionFilter struct {
	Name, Map                            string
	Formats, Conditions, Durations, Fees []int64
}

// CompetitionLobby only scans rooms that can still accept registrations.
func (d *DB) CompetitionLobby(ctx context.Context, f CompetitionFilter) ([]*Competition, error) {
	terms := []string{"state IN (1,5)"}
	var args []any
	if f.Name != "" {
		terms = append(terms, "instr(lower(name),lower(?))>0")
		args = append(args, f.Name)
	}
	if f.Map != "" {
		terms = append(terms, "map_key=?")
		args = append(args, f.Map)
	}
	const opts = `CASE WHEN json_valid(cond_json) THEN cond_json ELSE '{}' END`
	for _, filter := range []struct {
		expression string
		values     []int64
	}{
		{`COALESCE(json_extract(` + opts + `,'$.format'),1)`, f.Formats},
		{`COALESCE(json_extract(` + opts + `,'$.win_cond'),2)`, f.Conditions},
		{"duration_sec", f.Durations},
		{`COALESCE(json_extract(` + opts + `,'$.currency'),0)`, f.Fees},
	} {
		if len(filter.values) != 0 {
			terms = append(terms, filter.expression+` IN (SELECT value FROM json_each(?))`)
			encoded, _ := json.Marshal(filter.values)
			args = append(args, string(encoded))
		}
	}
	rows, err := d.SQL.QueryContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE `+
		strings.Join(terms, " AND ")+` ORDER BY created_ts DESC,id LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rooms := make(map[string]*Competition)
	var ids []string
	var out []*Competition
	for rows.Next() {
		c := &Competition{}
		if err := scanCompetition(rows, c); err != nil {
			return nil, err
		}
		rooms[c.ID] = c
		ids = append(ids, c.ID)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	rows.Close()
	encoded, _ := json.Marshal(ids)
	members, err := d.SQL.QueryContext(ctx, `SELECT comp_id,uid,team,ready FROM competition_member
		WHERE comp_id IN (SELECT value FROM json_each(?)) ORDER BY comp_id,uid`, string(encoded))
	if err != nil {
		return nil, err
	}
	defer members.Close()
	for members.Next() {
		var id string
		var m CompetitionMember
		if err := members.Scan(&id, &m.UID, &m.Team, &m.Ready); err != nil {
			return nil, err
		}
		rooms[id].Members = append(rooms[id].Members, m)
	}
	return out, members.Err()
}

type CompetitionCatch struct {
	UID, WeightG, Grade, Tackle, Rig, Rod int64
	Species, Water, Power                 string
}

type CompetitionStanding struct {
	UID, Team, Rank, Score, Prize int64
	Best                          CompetitionCatch
	Highlights                    []CompetitionCatch
}

// CompetitionMatchResults is the sealed payload of competition_final.
type CompetitionMatchResults struct {
	Players []CompetitionStanding
	Teams   [2]CompetitionStanding
}

type competitionCatchReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func ReadCompetitionCatches(ctx context.Context, q competitionCatchReader, c *Competition, until float64) ([]CompetitionCatch, error) {
	if c.StartedTS <= 0 || until <= c.StartedTS {
		return nil, nil
	}
	// Plan uses the membership index followed by the uid/time range on catch_log.
	rows, err := q.QueryContext(ctx, `SELECT m.uid, c.fish_key, c.weight_g, COALESCE(c.grade,0),
		COALESCE(NULLIF(c.loc_level,''),c.loc,''), c.tackle_cat, c.competition_rig_type,
		c.board_rod_type,c.board_rod_power
		FROM competition_member m JOIN catch_log c ON c.uid=m.uid
		WHERE m.comp_id=? AND c.ts>=? AND c.ts<? AND c.weight_g>0 AND c.fish_key<>''
		AND c.board_excluded=0 AND c.source IN ('catch','keep','release')
		AND (?='' OR c.loc_level=? OR c.loc=?)`, c.ID, c.StartedTS, until, c.MapKey, c.MapKey, c.MapKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CompetitionCatch
	for rows.Next() {
		var r CompetitionCatch
		if err := rows.Scan(&r.UID, &r.Species, &r.WeightG, &r.Grade, &r.Water, &r.Tackle, &r.Rig, &r.Rod, &r.Power); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) DueCompetitions(ctx context.Context, now float64) ([]string, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT id FROM competition WHERE state=2 AND started_ts>0
		AND started_ts+duration_sec<=? ORDER BY started_ts+duration_sec,id LIMIT 50`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (d *DB) RunningCompetitionID(ctx context.Context, uid int64, now float64) (string, error) {
	var id string
	err := d.SQL.QueryRowContext(ctx, `SELECT c.id FROM competition_member m JOIN competition c ON c.id=m.comp_id
		WHERE m.uid=? AND c.state=2 AND c.started_ts+c.duration_sec>? LIMIT 1`, uid, now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (d *DB) CompetitionFinal(ctx context.Context, id string) (string, error) {
	var raw string
	err := d.SQL.QueryRowContext(ctx, `SELECT payload FROM competition_final WHERE comp_id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

func (d *DB) CompetitionCareer(ctx context.Context, uid int64) (played, won int64, err error) {
	err = d.SQL.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(rank=1),0) FROM competition_result WHERE uid=?`, uid).
		Scan(&played, &won)
	return
}

func prepareCompetitionProfileDeletion(ctx context.Context, tx *sql.Tx, uid int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM competition WHERE owner=? AND state IN (1,5)`, uid)
	if err != nil {
		return err
	}
	var cancelled []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		cancelled = append(cancelled, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range cancelled {
		if err := refundCompetitionTickets(ctx, tx, id, 0); err != nil {
			return err
		}
	}

	rows, err = tx.QueryContext(ctx, `SELECT f.comp_id,f.payload FROM competition_final f JOIN competition c ON c.id=f.comp_id
		WHERE c.owner<>?1 AND c.id IN (SELECT comp_id FROM competition_member WHERE uid=?1
		UNION SELECT comp_id FROM competition_result WHERE uid=?1)`, uid)
	if err != nil {
		return err
	}
	type sealedRoom struct {
		id, payload string
	}
	var finals []sealedRoom
	for rows.Next() {
		var room sealedRoom
		if err := rows.Scan(&room.id, &room.payload); err != nil {
			rows.Close()
			return err
		}
		finals = append(finals, room)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, room := range finals {
		var result CompetitionMatchResults
		if err := json.Unmarshal([]byte(room.payload), &result); err != nil {
			return err
		}
		result.Players = slices.DeleteFunc(result.Players, func(st CompetitionStanding) bool { return st.UID == uid })
		for i := range result.Teams {
			team := &result.Teams[i]
			if team.Best.UID == uid {
				team.Best.UID = 0
			}
			for j := range team.Highlights {
				if team.Highlights[j].UID == uid {
					team.Highlights[j].UID = 0
				}
			}
		}
		payload, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE competition_final SET payload=? WHERE comp_id=?`, string(payload), room.id); err != nil {
			return err
		}
	}
	return nil
}

// FinalizeCompetition seals the exact cutoff, persisted standings and wallet transfers together.
func (d *DB) FinalizeCompetition(ctx context.Context, id string, now float64,
	settle func(context.Context, *sql.Tx, *Competition) (string, []CompetitionResult, error)) (bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	changed, err := tx.ExecContext(ctx, `UPDATE competition SET state=3,finished_ts=started_ts+duration_sec
		WHERE id=? AND state=2 AND started_ts>0 AND duration_sec>0 AND started_ts+duration_sec<=?`, id, now)
	if err != nil {
		return false, err
	}
	n, err := changed.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	c, err := getCompetitionCoreTx(ctx, tx, id)
	if err != nil {
		return false, err
	}
	members, err := tx.QueryContext(ctx, `SELECT uid,team,ready FROM competition_member WHERE comp_id=? ORDER BY uid`, id)
	if err != nil {
		return false, err
	}
	c.Members, err = scanCompetitionMembers(members)
	members.Close()
	if err != nil {
		return false, err
	}
	raw, results, err := settle(ctx, tx, c)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO competition_final(comp_id,payload) VALUES(?,?)`, id, raw); err != nil {
		return false, err
	}
	for _, r := range results {
		if _, err := tx.ExecContext(ctx, `INSERT INTO competition_result(comp_id,uid,rank,score,weight_g,grade,updated_ts)
			VALUES(?,?,?,?,?,?,?) ON CONFLICT(comp_id,uid) DO UPDATE SET rank=excluded.rank,score=excluded.score,
			weight_g=excluded.weight_g,grade=excluded.grade,updated_ts=excluded.updated_ts`, id, r.UID, r.Rank, r.Score, r.WeightG, r.Grade, c.FinishedTS); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}
