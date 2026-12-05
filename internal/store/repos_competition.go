package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// gpdlbgpjhac 表示竞赛状态。
const (
	CompetitionAborted      int64 = 0
	CompetitionRegistration int64 = 1
	CompetitionRunning      int64 = 2
	CompetitionFinished     int64 = 3
	CompetitionCreated      int64 = 5
)

var (
	ErrCompetitionNotFound      = errors.New("比赛不存在")
	ErrCompetitionFull          = errors.New("比赛名额已满")
	ErrCompetitionForbidden     = errors.New("只有房主可以执行此操作")
	ErrCompetitionState         = errors.New("当前比赛状态不允许此操作")
	ErrCompetitionNotMember     = errors.New("玩家尚未加入此比赛")
	ErrCompetitionOwnerCannotGo = errors.New("房主可以直接取消比赛")
)

type Competition struct {
	ID          string
	Name        string
	State       int64
	Owner       int64
	MapKey      string
	MaxMembers  int64
	CondJSON    string
	CreatedTS   float64
	DurationSec int64
	StartedTS   float64
	FinishedTS  float64
	Members     []CompetitionMember
}

type CompetitionMember struct {
	UID   int64
	Team  int64
	Ready bool
}

type CompetitionResult struct {
	CompID    string
	UID       int64
	Rank      int64
	Score     int64
	WeightG   int64
	Grade     int64
	UpdatedTS float64
}

type CompetitionPatch struct {
	Name        *string
	MapKey      *string
	MaxMembers  *int64
	CondJSON    *string
	DurationSec *int64
}

const competitionCols = `id, COALESCE(name,''), state, owner, COALESCE(map_key,''),
	COALESCE(max_members,0), COALESCE(cond_json,''), COALESCE(created_ts,0),
	COALESCE(duration_sec,3600), COALESCE(started_ts,0), COALESCE(finished_ts,0)`

type competitionScanner interface {
	Scan(dest ...any) error
}

func scanCompetition(scanner competitionScanner, c *Competition) error {
	return scanner.Scan(&c.ID, &c.Name, &c.State, &c.Owner, &c.MapKey,
		&c.MaxMembers, &c.CondJSON, &c.CreatedTS, &c.DurationSec, &c.StartedTS, &c.FinishedTS)
}

func (d *DB) ListCompetitions(ctx context.Context, state *int64) ([]*Competition, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if state == nil {
		rows, err = d.SQL.QueryContext(ctx, `SELECT `+competitionCols+` FROM competition ORDER BY created_ts, id`)
	} else {
		rows, err = d.SQL.QueryContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE state=? ORDER BY created_ts, id`, *state)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*Competition, 0)
	for rows.Next() {
		c := &Competition{}
		if err := scanCompetition(rows, c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

type competitionQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (d *DB) GetCompetition(ctx context.Context, compID string) (*Competition, error) {
	return readCompetition(ctx, d.SQL, compID)
}

func readCompetition(ctx context.Context, q competitionQueryer, compID string) (*Competition, error) {
	row := q.QueryRowContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE id=?`, compID)
	c := &Competition{}
	if err := scanCompetition(row, c); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrCompetitionNotFound
		}
		return nil, err
	}
	members, err := readCompetitionMembers(ctx, q, compID)
	if err != nil {
		return nil, err
	}
	c.Members = members
	return c, nil
}

func readCompetitionMembers(ctx context.Context, q competitionQueryer, compID string) ([]CompetitionMember, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT uid, team, ready FROM competition_member WHERE comp_id=? ORDER BY uid`, compID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCompetitionMembers(rows)
}

func scanCompetitionMembers(rows *sql.Rows) ([]CompetitionMember, error) {
	out := make([]CompetitionMember, 0)
	for rows.Next() {
		var m CompetitionMember
		var ready int64
		if err := rows.Scan(&m.UID, &m.Team, &ready); err != nil {
			return nil, err
		}
		m.Ready = ready != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func (d *DB) CompetitionForUser(ctx context.Context, uid int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var compID string
	err = tx.QueryRowContext(ctx, `
		SELECT c.id FROM competition_member m JOIN competition c ON c.id=m.comp_id WHERE m.uid=?
		AND (c.state IN (1,2,5) OR (c.state=3 AND NOT EXISTS (
		    SELECT 1 FROM competition_ack a WHERE a.comp_id=c.id AND a.uid=m.uid)))
		ORDER BY c.state=3,c.created_ts DESC,c.id LIMIT 1`, uid).Scan(&compID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return readCompetition(ctx, tx, compID)
}

// CreateCompetition 在同一事务中写竞赛与创建者成员关系；autoJoin 时直接进入报名态。
func (d *DB) CreateCompetition(ctx context.Context, c *Competition, autoJoin bool) error {
	if c == nil || c.ID == "" {
		return fmt.Errorf("create competition: empty id")
	}
	if c.State == CompetitionAborted || c.State == 0 {
		c.State = CompetitionCreated
	}
	if c.CreatedTS <= 0 {
		c.CreatedTS = float64(time.Now().Unix())
	}
	if c.DurationSec <= 0 {
		c.DurationSec = 3600
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO competition(id,name,state,owner,map_key,max_members,cond_json,created_ts,
		                       duration_sec,started_ts,finished_ts)
		VALUES(?,?,?,?,?,?,?,?,?,0,0)`,
		c.ID, c.Name, c.State, c.Owner, c.MapKey, c.MaxMembers, c.CondJSON, c.CreatedTS,
		c.DurationSec); err != nil {
		return err
	}
	if autoJoin {
		rules := c.Rules()
		team := int64(0)
		ready := rules.Version > 0
		if rules.Version > 0 {
			if err := authorizeCompetitionEntry(ctx, tx, c, rules, c.Owner, time.Now(), true); err != nil {
				return err
			}
			if rules.Teams() {
				team = 1
			}
		} else if err := ensureNoOtherCompetition(ctx, tx, c.ID, c.Owner); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO competition_member(comp_id,uid,team,ready) VALUES(?,?,?,?)`,
			c.ID, c.Owner, team, ready); err != nil {
			return err
		}
		c.Members = []CompetitionMember{{UID: c.Owner, Team: team, Ready: ready}}
		if c.State == CompetitionCreated {
			if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=? WHERE id=?`,
				CompetitionRegistration, c.ID); err != nil {
				return err
			}
			c.State = CompetitionRegistration
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}

func getCompetitionCoreTx(ctx context.Context, tx *sql.Tx, compID string) (*Competition, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+competitionCols+` FROM competition WHERE id=?`, compID)
	c := &Competition{}
	if err := scanCompetition(row, c); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrCompetitionNotFound
		}
		return nil, err
	}
	return c, nil
}

// JoinCompetition 幂等加入；满员、已开始或不存在分别返回明确错误。
func (d *DB) JoinCompetition(ctx context.Context, compID string, uid, team int64, password ...string) (*Competition, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State == CompetitionAborted {
		return nil, false, ErrCompetitionState
	}
	var ready int64
	err = tx.QueryRowContext(ctx, `SELECT ready FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid).Scan(&ready)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		out, err := d.GetCompetition(ctx, compID)
		return out, false, err
	}
	if err != sql.ErrNoRows {
		return nil, false, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, false, ErrCompetitionState
	}
	var count int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=?`, compID).Scan(&count); err != nil {
		return nil, false, err
	}
	if c.MaxMembers > 0 && count >= c.MaxMembers {
		return nil, false, ErrCompetitionFull
	}
	rules := c.Rules()
	if rules.Version > 0 {
		var provided string
		if len(password) > 0 {
			provided = password[0]
		}
		if !competitionHasPassword(c, rules, provided) {
			return nil, false, ErrCompetitionPassword
		}
		if !rules.Teams() {
			team = 0
		} else {
			var first, second int
			if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(team=1),0),COALESCE(SUM(team=2),0)
				FROM competition_member WHERE comp_id=?`, compID).Scan(&first, &second); err != nil {
				return nil, false, err
			}
			team = 1
			if second < first {
				team = 2
			}
		}
		if err := authorizeCompetitionEntry(ctx, tx, c, rules, uid, time.Now(), false); err != nil {
			return nil, false, err
		}
	} else if err := ensureNoOtherCompetition(ctx, tx, c.ID, uid); err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO competition_member(comp_id,uid,team,ready) VALUES(?,?,?,0)`,
		compID, uid, team); err != nil {
		return nil, false, err
	}
	if c.State == CompetitionCreated {
		if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=? WHERE id=?`,
			CompetitionRegistration, compID); err != nil {
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	out, err := d.GetCompetition(ctx, compID)
	return out, true, err
}

// SetCompetitionReady 幂等更新准备标记，不把准备标记误写成竞赛状态。
func (d *DB) SetCompetitionReady(ctx context.Context, compID string, uid int64, ready bool) (*Competition, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, false, ErrCompetitionState
	}
	var old int64
	if err := tx.QueryRowContext(ctx, `SELECT ready FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid).Scan(&old); err != nil {
		if err == sql.ErrNoRows {
			return nil, false, ErrCompetitionNotMember
		}
		return nil, false, err
	}
	newReady := int64(0)
	if ready {
		newReady = 1
	}
	if old == newReady {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		out, err := d.GetCompetition(ctx, compID)
		return out, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE competition_member SET ready=? WHERE comp_id=? AND uid=?`,
		newReady, compID, uid); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	out, err := d.GetCompetition(ctx, compID)
	return out, true, err
}

func (d *DB) SetCompetitionTeam(ctx context.Context, compID string, uid, team int64) (*Competition, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, false, ErrCompetitionState
	}
	rules := c.Rules()
	if rules.Version > 0 && (!rules.Teams() || team < 1 || team > 2) {
		return nil, false, ErrCompetitionTeam
	}
	res, err := tx.ExecContext(ctx, `UPDATE competition_member SET team=?,ready=? WHERE comp_id=? AND uid=? AND team<>?`,
		team, c.Owner == uid && rules.Version > 0, compID, uid, team)
	if err != nil {
		return nil, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, false, err
	}
	if n == 0 {
		// 查询失败必须上抛：吞掉会让数据库故障伪装成「非成员」。
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=? AND uid=?`,
			compID, uid).Scan(&exists); err != nil {
			return nil, false, err
		}
		if exists == 0 {
			return nil, false, ErrCompetitionNotMember
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	out, err := d.GetCompetition(ctx, compID)
	return out, n > 0, err
}

// LeaveCompetition 允许报名阶段退出；队长退出时事务内确定性地转移给最小 uid 成员。
func (d *DB) LeaveCompetition(ctx context.Context, compID string, uid int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, ErrCompetitionNotMember
	}
	if c.State == CompetitionFinished {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO competition_ack(comp_id,uid) VALUES(?,?)`, compID, uid); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, ErrCompetitionState
	}
	if c.Rules().Version > 0 {
		if c.Owner == uid {
			if err := refundCompetitionTickets(ctx, tx, compID, 0); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=?, finished_ts=? WHERE id=?`,
				CompetitionAborted, unixCompetitionTime(time.Now()), compID); err != nil {
				return nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, err
			}
			return d.GetCompetition(ctx, compID)
		}
		if err := refundCompetitionTickets(ctx, tx, compID, uid); err != nil {
			return nil, err
		}
	}
	var count int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM competition_member WHERE comp_id=?`, compID).Scan(&count); err != nil {
		return nil, err
	}
	if count <= 1 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM competition_result WHERE comp_id=?`, compID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM competition_member WHERE comp_id=?`, compID); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM competition WHERE id=?`, compID); err != nil {
			return nil, err
		}
		return nil, tx.Commit()
	}
	if c.Owner == uid {
		var next int64
		if err := tx.QueryRowContext(ctx, `
			SELECT uid FROM competition_member WHERE comp_id=? AND uid<>? ORDER BY uid LIMIT 1`,
			compID, uid).Scan(&next); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE competition SET owner=? WHERE id=?`, next, compID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM competition_member WHERE comp_id=? AND uid=?`,
		compID, uid); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// UpdateCompetition 只允许队长在报名阶段修改。
func (d *DB) UpdateCompetition(ctx context.Context, compID string, actor int64, patch CompetitionPatch) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.Owner != actor {
		return nil, ErrCompetitionForbidden
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, ErrCompetitionState
	}
	previous := c.Rules()
	if patch.Name != nil {
		c.Name = *patch.Name
	}
	if patch.MapKey != nil {
		c.MapKey = *patch.MapKey
	}
	if patch.MaxMembers != nil {
		c.MaxMembers = *patch.MaxMembers
	}
	if patch.CondJSON != nil {
		c.CondJSON = *patch.CondJSON
	}
	if patch.DurationSec != nil && *patch.DurationSec > 0 {
		c.DurationSec = *patch.DurationSec
	}
	rules := c.Rules()
	if previous.Version > 0 {
		if rules.Fee != previous.Fee || rules.Currency != previous.Currency || rules.PasswordHash != previous.PasswordHash {
			return nil, ErrCompetitionTermsLocked
		}
		var count, invalidLevels int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(p.level NOT BETWEEN ? AND ?),0)
			FROM competition_member m JOIN profile p ON p.uid=m.uid WHERE m.comp_id=?`, rules.MinLevel,
			rules.MaxLevel, compID).Scan(&count, &invalidLevels); err != nil {
			return nil, err
		}
		if c.MaxMembers < count {
			return nil, ErrCompetitionFull
		}
		if invalidLevels > 0 {
			return nil, ErrCompetitionLevel
		}
		if _, err := tx.ExecContext(ctx, `UPDATE competition_member SET ready=(uid=?),
			team=CASE WHEN ?=0 THEN 0 WHEN team=0 THEN 1 ELSE team END WHERE comp_id=?`, c.Owner, rules.Teams(), compID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE competition SET name=?, map_key=?, max_members=?, cond_json=?, duration_sec=?
		WHERE id=?`, c.Name, c.MapKey, c.MaxMembers, c.CondJSON, c.DurationSec, compID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// KickCompetitionMember 只允许房主移除当前比赛的其他选手。
func (d *DB) KickCompetitionMember(ctx context.Context, compID string, actor, target int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.Owner != actor {
		return nil, ErrCompetitionForbidden
	}
	if target == actor {
		return nil, ErrCompetitionOwnerCannotGo
	}
	if c.State != CompetitionCreated && c.State != CompetitionRegistration {
		return nil, ErrCompetitionState
	}
	removed, err := tx.ExecContext(ctx, `DELETE FROM competition_member WHERE comp_id=? AND uid=?`, compID, target)
	if err != nil {
		return nil, err
	}
	n, err := removed.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrCompetitionNotMember
	}
	if err := refundCompetitionTickets(ctx, tx, compID, target); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// StartCompetition 只允许队长开始，并从报名态原子切到进行态。
func (d *DB) StartCompetition(ctx context.Context, compID string, actor int64) (*Competition, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := getCompetitionCoreTx(ctx, tx, compID)
	if err != nil {
		return nil, err
	}
	if c.Owner != actor {
		return nil, ErrCompetitionForbidden
	}
	if c.State != CompetitionRegistration && c.State != CompetitionCreated {
		return nil, ErrCompetitionState
	}
	rules := c.Rules()
	if rules.Version > 0 {
		members, err := readCompetitionMembers(ctx, tx, compID)
		if err != nil {
			return nil, err
		}
		if err := rules.CheckStart(members); err != nil {
			return nil, err
		}
	}
	now := unixCompetitionTime(time.Now())
	if _, err := tx.ExecContext(ctx, `UPDATE competition SET state=?, started_ts=? WHERE id=?`,
		CompetitionRunning, now, compID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetCompetition(ctx, compID)
}

// FinishCompetition 是内部结算入口，不暴露给非队长客户端。
func (d *DB) FinishCompetition(ctx context.Context, compID string) (*Competition, error) {
	now := float64(time.Now().Unix())
	res, err := d.SQL.ExecContext(ctx, `
		UPDATE competition SET state=?, finished_ts=?
		WHERE id=? AND state=?`, CompetitionFinished, now, compID, CompetitionRunning)
	if err != nil {
		return nil, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n == 0 {
		c, err := d.GetCompetition(ctx, compID)
		if err != nil {
			return nil, err
		}
		if c.State != CompetitionFinished {
			return nil, ErrCompetitionState
		}
		return c, nil
	}
	return d.GetCompetition(ctx, compID)
}

// FinishCompetitionIfDue 在读取结果时结算已到期的进行中竞赛。
func (d *DB) FinishCompetitionIfDue(ctx context.Context, compID string, now float64) (*Competition, bool, error) {
	c, err := d.GetCompetition(ctx, compID)
	if err != nil {
		return nil, false, err
	}
	if c.State != CompetitionRunning || c.StartedTS <= 0 || c.DurationSec <= 0 ||
		now < c.StartedTS+float64(c.DurationSec) {
		return c, false, nil
	}
	c, err = d.FinishCompetition(ctx, compID)
	return c, err == nil, err
}

func (d *DB) SaveCompetitionResults(ctx context.Context, compID string, rows []CompetitionResult) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM competition_result WHERE comp_id=?`, compID); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO competition_result(comp_id,uid,rank,score,weight_g,grade,updated_ts)
			VALUES(?,?,?,?,?,?,?)`,
			compID, r.UID, r.Rank, r.Score, r.WeightG, r.Grade, r.UpdatedTS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) ListCompetitionResults(ctx context.Context, compID string) ([]CompetitionResult, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT comp_id, uid, rank, score, weight_g, grade, updated_ts
		FROM competition_result WHERE comp_id=? ORDER BY rank, uid`, compID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CompetitionResult, 0)
	for rows.Next() {
		var r CompetitionResult
		if err := rows.Scan(&r.CompID, &r.UID, &r.Rank, &r.Score, &r.WeightG,
			&r.Grade, &r.UpdatedTS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
