package store

import (
	"context"
	"database/sql"
)

type BountyFish struct {
	ID, Level, Species         string
	Week, Grade, WeightG, Gold int64
	LengthM                    float64
	CaughtUID, CaughtAt        int64
	CaughtName, Bait           string
}

func (d *DB) HasBountyWeek(ctx context.Context, week int64, level string) (bool, error) {
	var exists bool
	err := d.SQL.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM bounty_fish WHERE week=? AND level=?)`, week, level).Scan(&exists)
	return exists, err
}

// CreateBountyWeek commits a complete map slate at once. A competing creator
// uses the slate already committed by the first writer.
func (d *DB) CreateBountyWeek(ctx context.Context, week int64, level string, fish []BountyFish) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE bounty_fish SET week=week WHERE week=? AND level=? AND 0`, week, level); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM bounty_fish WHERE week=? AND level=?)`, week, level).Scan(&exists); err != nil || exists {
		return err
	}
	for _, f := range fish {
		if _, err := tx.ExecContext(ctx, `INSERT INTO bounty_fish
			(id,week,level,species,grade,weight_g,length_m,gold) VALUES(?,?,?,?,?,?,?,?)`,
			f.ID, week, level, f.Species, f.Grade, f.WeightG, f.LengthM, f.Gold); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanBountyFish(row interface{ Scan(...any) error }) (BountyFish, error) {
	var f BountyFish
	err := row.Scan(&f.ID, &f.Week, &f.Level, &f.Species, &f.Grade, &f.WeightG,
		&f.LengthM, &f.Gold, &f.CaughtUID, &f.CaughtName, &f.CaughtAt, &f.Bait)
	return f, err
}

const bountyFishCols = `id,week,level,species,grade,weight_g,length_m,gold,caught_uid,caught_name,caught_at,bait`

func (d *DB) BountyFishList(ctx context.Context, week int64, level string) ([]BountyFish, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT `+bountyFishCols+` FROM bounty_fish
		WHERE level=? AND (week=? OR (week<? AND caught_uid>0))
		ORDER BY (week=?) DESC, (caught_uid=0) DESC, caught_at DESC, species`,
		level, week, week, week)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BountyFish{}
	for rows.Next() {
		f, err := scanBountyFish(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (d *DB) AvailableBountyFish(ctx context.Context, week, now int64, level, species string, grade, maxWeight int64) (BountyFish, error) {
	return scanBountyFish(d.SQL.QueryRowContext(ctx, `SELECT `+bountyFishCols+` FROM bounty_fish
		WHERE week=? AND level=? AND species=? AND grade=? AND weight_g<=?
		  AND caught_uid=0 AND reserved_until<=?`, week, level, species, grade, maxWeight, now))
}

// ReserveBountyFish persists the playable encounter before the fish can be sent.
// The snapshot and exclusive reservation are discarded together on failure.
func (d *DB) ReserveBountyFish(ctx context.Context, st *FishingState, now int64) (bool, error) {
	f := st.Pending
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE bounty_fish SET encounter_guid=?,reserved_uid=?,reserved_until=?
		WHERE id=? AND caught_uid=0 AND reserved_until<=? AND week<=? AND week+604800>?
		AND level=? AND species=? AND grade=? AND weight_g=?`,
		f.FishGUID, st.UID, now+1800, f.BountyID, now, now, now,
		f.LocLevel, f.Species, f.Grade, f.WeightG)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if err := saveFishingState(ctx, tx, st); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func ClaimBountyFishTx(ctx context.Context, tx *sql.Tx, uid, now int64, id, encounter, level, species string, grade, weight int64, bait string) (BountyFish, error) {
	f, err := scanBountyFish(tx.QueryRowContext(ctx, `UPDATE bounty_fish
		SET caught_uid=?,caught_name=(SELECT name FROM profile WHERE uid=?),caught_at=?,bait=?,reserved_until=0
		WHERE id=? AND encounter_guid=? AND reserved_uid=? AND reserved_until>?
		  AND caught_uid=0 AND level=? AND species=? AND grade=? AND weight_g=?
		  AND week<=? AND week+604800>?
		RETURNING `+bountyFishCols, uid, uid, now, bait, id, encounter, uid, now, level, species, grade, weight, now, now))
	if err == sql.ErrNoRows {
		return BountyFish{}, nil
	}
	return f, err
}
