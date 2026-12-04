package store

import (
	"context"
	"database/sql"
)

// FindPublicProfiles 只返回构造公开资料卡所需的档案字段。
func (d *DB) FindPublicProfiles(ctx context.Context, query string, exactUID, lastUID int64) ([]Profile, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT uid,name,level,role
		  FROM profile
		 WHERE uid BETWEEN 1 AND :last AND COALESCE(banned,0)=0
		   AND (uid=:exact OR instr(lower(name),lower(:query))>0)
		 ORDER BY CASE WHEN uid=:exact THEN 0 WHEN name=:query COLLATE NOCASE THEN 1
		               WHEN instr(lower(name),lower(:query))=1 THEN 2 ELSE 3 END,
		          uid
		 LIMIT 50`, sql.Named("last", lastUID), sql.Named("exact", exactUID), sql.Named("query", query))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []Profile
	for rows.Next() {
		var p Profile
		if err := rows.Scan(&p.UID, &p.Name, &p.Level, &p.Role); err != nil {
			return nil, err
		}
		matches = append(matches, p)
	}
	return matches, rows.Err()
}

type PublicProfileCatch struct {
	Water string // 空串表示该鱼种在所有水域的累计结果。
	CatchRecord
	Total, Trophy, Blue int64
}

type PublicProfileRecord struct {
	CatchRecord
	TackleCat int64
}

// readPublicProfileCatch 在同一读快照里检查是否有后台修订，避免混用旧分组和新纪录行。
func (d *DB) readPublicProfileCatch(ctx context.Context, uid int64, read func(*sql.Tx) error) error {
	for {
		tx, err := d.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		var dirty bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM public_profile_catch_dirty WHERE uid=?)`, uid).Scan(&dirty)
		if err == nil && !dirty {
			err = read(tx)
		}
		_ = tx.Rollback()
		if err != nil || !dirty {
			return err
		}
		if err := d.rebuildPublicProfileCatch(ctx, uid); err != nil {
			return err
		}
	}
}

func (d *DB) rebuildPublicProfileCatch(ctx context.Context, uid int64) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 优先执行写语句拿锁。并发修复的后一方看到标记已被消费时跳过重建。
	cleared, err := tx.ExecContext(ctx, `DELETE FROM public_profile_catch_dirty WHERE uid=?`, uid)
	if err != nil {
		return err
	}
	n, err := cleared.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM public_profile_catch WHERE uid=?`, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO public_profile_catch SELECT * FROM public_profile_catch_rollup WHERE uid=?`, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM public_profile_record WHERE uid=?`, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO public_profile_record SELECT * FROM public_profile_record_rollup WHERE uid=?`, uid); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) PublicProfileCatches(ctx context.Context, uid int64) ([]PublicProfileCatch, error) {
	var catches []PublicProfileCatch
	err := d.readPublicProfileCatch(ctx, uid, func(tx *sql.Tx) (err error) {
		catches, err = publicProfileCatches(ctx, tx, uid)
		return err
	})
	return catches, err
}

func publicProfileCatches(ctx context.Context, tx *sql.Tx, uid int64) ([]PublicProfileCatch, error) {
	rows, err := tx.QueryContext(ctx, `
			SELECT p.water,p.fish_key,p.total,p.trophy,p.blue,p.best_id,p.weight,p.caught_at,
			       COALESCE(c.loc,''),COALESCE(c.loc_level,''),COALESCE(c.grade,0),
			       COALESCE(c.length_m,0),COALESCE(c.xp,0),COALESCE(c.bait,''),COALESCE(c.catch_guid,'')
			  FROM public_profile_catch p JOIN catch_log c ON c.id=p.best_id
			 WHERE p.uid=? ORDER BY p.water,p.weight DESC,p.fish_key`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var catches []PublicProfileCatch
	for rows.Next() {
		var r PublicProfileCatch
		if err := rows.Scan(&r.Water, &r.FishKey, &r.Total, &r.Trophy, &r.Blue, &r.ID, &r.WeightG,
			&r.TS, &r.Loc, &r.LocLevel, &r.Grade, &r.LengthM, &r.XP, &r.Bait, &r.GUID); err != nil {
			return nil, err
		}
		catches = append(catches, r)
	}
	return catches, rows.Err()
}

// PublicProfileCatchStats reads the totals and card candidates from one snapshot.
// scanAll is for force curves that do not increase monotonically with weight.
func (d *DB) PublicProfileCatchStats(ctx context.Context, uid int64, scanAll bool) ([]PublicProfileCatch, []PublicProfileRecord, error) {
	var catches []PublicProfileCatch
	var records []PublicProfileRecord
	err := d.readPublicProfileCatch(ctx, uid, func(tx *sql.Tx) error {
		var err error
		catches, err = publicProfileCatches(ctx, tx, uid)
		if err != nil {
			return err
		}
		filter := `c.uid=:uid AND c.id IN (SELECT catch_id FROM public_profile_record WHERE uid=:uid)`
		if scanAll {
			filter = `c.uid=:uid AND c.bait<>''`
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT COALESCE(c.ts,0),COALESCE(c.loc,''),COALESCE(c.loc_level,''),COALESCE(c.fish_key,''),
			       COALESCE(c.weight_g,0),COALESCE(c.grade,0),COALESCE(c.length_m,0),c.bait,
			       COALESCE(c.xp,0),COALESCE(c.silver,0),COALESCE(c.catch_guid,''),COALESCE(c.tackle_cat,0)
			  FROM catch_log c WHERE `+filter+` ORDER BY c.id`, sql.Named("uid", uid))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r PublicProfileRecord
			if err := rows.Scan(&r.TS, &r.Loc, &r.LocLevel, &r.FishKey, &r.WeightG, &r.Grade, &r.LengthM,
				&r.Bait, &r.XP, &r.Silver, &r.GUID, &r.TackleCat); err != nil {
				return err
			}
			records = append(records, r)
		}
		return rows.Err()
	})
	return catches, records, err
}

func (d *DB) PublicProfileTrophySpecies(ctx context.Context, uid int64) (int64, error) {
	var count int64
	err := d.readPublicProfileCatch(ctx, uid, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM public_profile_catch WHERE uid=? AND water='' AND fish_key<>'' AND trophy>0`, uid).Scan(&count)
	})
	return count, err
}

// AddPublicProfilePlaytime 只累计前次已入库时刻之后的在线区间。
func (d *DB) AddPublicProfilePlaytime(ctx context.Context, uid, start, end int64) error {
	if end <= start {
		return nil
	}
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO public_profile_playtime(uid,seconds,through_unix) VALUES(?,?,?)
		ON CONFLICT(uid) DO UPDATE SET
		    seconds=seconds+MAX(0,excluded.through_unix-MAX(through_unix,?)),
		    through_unix=MAX(through_unix,excluded.through_unix)`, uid, end-start, end, start)
	return err
}
