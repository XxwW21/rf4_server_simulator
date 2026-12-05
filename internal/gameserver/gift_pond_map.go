package gameserver

import (
	"context"
	"errors"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

var errGiftPondPrice = errors.New("福袋地图只接受当前金币票价，请重新登录刷新票价")
var errGiftPondExpired = errors.New("本次福袋钓鱼游已结束")

func (s *Server) startGiftPondTrip(ctx context.Context, uid, price int64, gold bool) error {
	if !gold || price <= 0 {
		return errGiftPondPrice
	}
	tx, err := beginEconomyTx(ctx, s.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureProfileTx(ctx, tx, uid); err != nil {
		return err
	}
	now := time.Now().Unix()
	deadline, err := store.GiftPondDeadline(ctx, tx, uid)
	if err != nil {
		return err
	}
	if deadline > now {
		return nil
	}
	want, err := store.GiftPondPrice(ctx, tx)
	if err != nil {
		return err
	}
	if want <= 0 || price != want {
		return errGiftPondPrice
	}
	duration, err := store.GiftPondDuration(ctx, tx)
	if err != nil {
		return err
	}
	if err := applyWalletTx(ctx, tx, uid, 0, -want, "buy", store.GiftPondLevel, "", "gift_pond_trip"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO trip_state(uid,place,remaining_sec,last_consume_ts,purchases,updated_ts)
		VALUES(?,?,?,?,1,?) ON CONFLICT(uid,place) DO UPDATE SET
		remaining_sec=excluded.remaining_sec, last_consume_ts=excluded.last_consume_ts,
		purchases=1, updated_ts=excluded.updated_ts`, uid, store.GiftPondLevel, duration, now, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO place_access(uid,place,kind,ts)
		VALUES(?,?,'trip',?) ON CONFLICT(uid,place,kind) DO UPDATE SET ts=excluded.ts`, uid, store.GiftPondLevel, now); err != nil {
		return err
	}
	return tx.Commit()
}

func hGiftPondTrip(ctx *Ctx, gold bool, price int64) ([]byte, bool) {
	sess := ctx.Sess
	cctx := sess.pushCtx()
	if err := sess.Srv.startGiftPondTrip(cctx, sess.Userid, price, gold); err != nil {
		if errors.Is(err, errGiftPondPrice) {
			ctx.ReplyFailure("System.InvalidOperationException", err.Error())
			return nil, true
		}
		return tripWalletFail(ctx, store.GiftPondLevel, price, err)
	}
	p, err := sess.Srv.BuildProfile307W(cctx, sess.Userid, worldTotalGameMin(time.Now()))
	if err != nil {
		return nil, false
	}
	body, err := proto.EncodeValue(p, sess.Table())
	return body, err == nil
}

func (s *Server) giftPondTackle(ctx context.Context, uid int64, gear string, rigType int64) bool {
	tackle := s.captureLeaderboardTackle(ctx, uid, gear)
	return tackle != nil && tackle.RodType == rodTypeTelescope && hookPositionsIn(rigType, s.storedRigComponents(ctx, gear)) == 1
}

func (s *Server) allowGiftPondCast(ctx *Ctx, gear string) bool {
	uid := ctx.Sess.Userid
	if s.currentLevel(uid) != store.GiftPondLevel {
		return true
	}
	cctx := ctx.Sess.pushCtx()
	deadline, _ := store.GiftPondDeadline(cctx, s.DB.SQL, uid)
	if deadline <= time.Now().Unix() {
		ctx.ReplyFailure("System.InvalidOperationException", errGiftPondExpired.Error())
		return false
	}
	row, _ := s.DB.GetItemByGUID(cctx, gear)
	if row == nil || row.UID != uid || !s.giftPondTackle(cctx, uid, gear, s.rigTypeOfItem(cctx, row)) {
		ctx.ReplyOperationResult(136) // kOperationResult_WrongRegion
		return false
	}
	return true
}
