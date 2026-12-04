package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	LakeHouse         = "level_001_lake_house"
	AmericanPondHouse = "level_019_american_pond_house"
)

var ErrHouseNotOwned = errors.New("未拥有该房屋")

// PublicHouse returns the stored selection when the owner can still access it.
func (d *DB) PublicHouse(ctx context.Context, uid int64) (string, error) {
	var house string
	err := d.SQL.QueryRowContext(ctx, `
		SELECT p.place FROM place_access p WHERE p.uid=? AND p.kind='public_house'
		AND (p.place IN (?,?) OR EXISTS (SELECT 1 FROM place_access h
		    WHERE h.uid=p.uid AND h.place=p.place AND h.kind='house'))
		ORDER BY p.ts DESC,p.place LIMIT 1`, uid, LakeHouse, AmericanPondHouse).Scan(&house)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return house, err
}

func (d *DB) SetPublicHouse(ctx context.Context, uid int64, house string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Acquire the write lock before checking ownership. A failed selection
	// restores the prior one when this transaction rolls back.
	if _, err := tx.ExecContext(ctx, `DELETE FROM place_access WHERE uid=? AND kind='public_house'`, uid); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO place_access(uid,place,kind,ts)
		SELECT ?,?,'public_house',? WHERE ? IN (?,?) OR EXISTS
		    (SELECT 1 FROM place_access WHERE uid=? AND place=? AND kind='house')`,
		uid, house, float64(time.Now().Unix()), house, LakeHouse, AmericanPondHouse, uid, house)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrHouseNotOwned
	}
	return tx.Commit()
}

type HouseDisplay struct {
	Slot int64
	Item *Item
}

// HouseDisplays resolves room slots against the owner's existing shortcut bindings.
func (d *DB) HouseDisplays(ctx context.Context, uid int64, slots map[int64]int64) ([]HouseDisplay, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	bindings, err := loadShortcutBindings(ctx, tx, uid, func(slot int64) bool {
		_, ok := slots[slot]
		return ok
	})
	if err != nil {
		return nil, err
	}
	var displays []HouseDisplay
	for _, binding := range sortedShortcuts(bindings) {
		item, err := d.GetItemByGUIDTx(ctx, tx, binding.GUID)
		if err != nil {
			return nil, err
		}
		if item.UID == uid && item.Qty > 0 && item.ItemID != "" {
			switch item.Container {
			case "backpack", "rig", "tent", "car", "boat", "scooter", "house":
				displays = append(displays, HouseDisplay{Slot: binding.Slot, Item: item})
			}
		}
	}
	return displays, nil
}
