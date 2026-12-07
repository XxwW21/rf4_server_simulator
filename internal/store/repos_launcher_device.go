package store

import "context"

type LauncherDevice struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
}

func (d *DB) ApproveLauncherDevice(ctx context.Context, uid int64, id, label string, now, until int64) (bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM launcher_device WHERE expires_ts<=?`, now); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO launcher_device(proof,account_id,label,created_ts,expires_ts)
		SELECT ?,a.id,?,?,? FROM account a WHERE a.userid=? AND a.status='active'
		AND (SELECT COUNT(*) FROM launcher_device WHERE account_id=a.id AND revoked=0 AND expires_ts>?)<5
		ON CONFLICT(proof) DO NOTHING`, id, label, now, until, uid, now)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, tx.Commit()
}

func (d *DB) ActiveLauncherDevice(ctx context.Context, id string, now int64) (accountID, until int64, err error) {
	err = d.SQL.QueryRowContext(ctx, `SELECT g.account_id,g.expires_ts FROM launcher_device g
		JOIN account a ON a.id=g.account_id WHERE g.proof=? AND g.revoked=0 AND g.expires_ts>? AND a.status='active'`,
		id, now).Scan(&accountID, &until)
	return
}

func (d *DB) LauncherDevices(ctx context.Context, uid, now int64) ([]LauncherDevice, error) {
	rows, err := d.SQL.QueryContext(ctx, `SELECT proof,label,created_ts,expires_ts FROM launcher_device
		WHERE account_id=(SELECT id FROM account WHERE userid=? AND status='active') AND revoked=0 AND expires_ts>? ORDER BY created_ts DESC,proof`, uid, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []LauncherDevice{}
	for rows.Next() {
		var device LauncherDevice
		if err := rows.Scan(&device.ID, &device.Label, &device.Created, &device.Expires); err != nil {
			return nil, err
		}
		devices = append(devices, device)
	}
	return devices, rows.Err()
}

func (d *DB) RevokeLauncherDevice(ctx context.Context, uid int64, id string) error {
	_, err := d.SQL.ExecContext(ctx, `UPDATE launcher_device SET revoked=1 WHERE account_id=(SELECT id FROM account WHERE userid=?) AND proof=?`, uid, id)
	return err
}

func (d *DB) ActiveLauncherAccount(ctx context.Context, uid int64) (int64, error) {
	var id int64
	err := d.SQL.QueryRowContext(ctx, `SELECT id FROM account WHERE userid=? AND status='active'`, uid).Scan(&id)
	return id, err
}
