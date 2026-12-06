package gameserver

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	nicknameChangeKind     = "nickname_change"
	nicknameChangeGold     = int64(500)   // 钱包使用百分位。
	profileFreeNicknameBit = uint32(0x10) // 307.f15：改名窗口的免费标志。
	nicknameChangedQuery   = `SELECT EXISTS(SELECT 1 FROM txn WHERE uid=? AND kind=?)`
)

var (
	errNicknamePriceChanged = errors.New("改名报价已变更，请刷新档案后重试")
	errNicknameRequestClash = errors.New("重复改名请求的内容不一致")
)

func hChangeName(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	name := strings.TrimSpace(argFirstStr(ctx.Tree))
	if name == "" {
		ctx.ReplyFailure("System.ArgumentException", "请输入游戏昵称")
		return nil, true
	}
	switch err := changeNickname(ctx, name); {
	case err == nil:
		return replyProfile307(ctx)
	case errors.Is(err, errInsufficientFunds):
		ctx.ReplyFailure("System.InvalidOperationException", "金币不足，改名需要 5 金币")
	case errors.Is(err, errNicknamePriceChanged), errors.Is(err, errNicknameRequestClash):
		ctx.ReplyFailure("System.InvalidOperationException", err.Error())
	default:
		ctx.Log.Warn("3/20 改名未提交", "err", err)
		ctx.ReplyFailure("System.IO.IOException", "改名未完成，请重试")
	}
	return nil, true
}

func changeNickname(ctx *Ctx, name string) error {
	sess := ctx.Sess
	cctx, uid := sess.pushCtx(), sess.Userid
	key, sha := requestReceiptKey(ctx)
	requestID := fmt.Sprintf("%s:%d:%d:%d", key.TokenHash, key.Main, key.Sub, key.CallID)

	tx, err := beginEconomyTx(cctx, sess.Srv.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureProfileTx(cctx, tx, uid); err != nil {
		return err
	}
	// 流水与改名一同提交。即使通用回执尚未落库，重放也不会再扣费或改回旧名。
	var savedSHA string
	err = tx.QueryRowContext(cctx, `SELECT note FROM txn WHERE uid=? AND kind=? AND guid=?`,
		uid, nicknameChangeKind, requestID).Scan(&savedSHA)
	switch {
	case err == nil:
		if savedSHA != sha {
			return errNicknameRequestClash
		}
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}

	var current string
	if err := tx.QueryRowContext(cctx, `SELECT name FROM profile WHERE uid=?`, uid).Scan(&current); err != nil {
		return err
	}
	if name == current {
		return nil
	}
	var changedBefore bool
	if err := tx.QueryRowContext(cctx, nicknameChangedQuery, uid, nicknameChangeKind).Scan(&changedBefore); err != nil {
		return err
	}
	var fee int64
	if changedBefore {
		fee = nicknameChangeGold
	}
	if quote, ok := ctx.ArgInt(1); ok && quote != uint64(fee) {
		return errNicknamePriceChanged
	}

	if fee > 0 {
		err = applyWalletTx(cctx, tx, uid, 0, -fee, nicknameChangeKind, "", requestID, sha)
	} else {
		err = addTxnTx(cctx, tx, uid, nicknameChangeKind, "", requestID, 0, 0, sha)
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(cctx, `UPDATE profile SET name=?, updated_ts=? WHERE uid=?`,
		name, float64(time.Now().Unix()), uid); err != nil {
		return err
	}
	return tx.Commit()
}
