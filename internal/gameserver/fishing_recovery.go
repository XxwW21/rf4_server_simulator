package gameserver

import (
	"errors"
	"rf4server/internal/store"
)

func completedCatchPending(st *FishState) bool {
	return st.Pending != nil && st.Hooked && !st.CastActive && !st.Resolved
}

func (s *Server) pendingCatchAllowsCast(ctx *Ctx, st *FishState) bool {
	if err := s.recoverCompletedCatch(ctx.Sess.Userid, ctx.Sess); err != nil {
		message := "待处理渔获尚未入护，请稍后重试"
		if errors.Is(err, store.ErrKeepnetFull) {
			message = "护网已满，请先腾出位置，待处理渔获会自动入护"
		}
		ctx.ReplyFailure("System.InvalidOperationException", message)
		return false
	}
	blocked := false
	for _, rod := range s.fishingStatesFor(ctx.Sess.Userid) {
		rod.finishMu.Lock()
		rod.mu.Lock()
		// A new cast can follow a fresh login that lost the previous bag's dialog.
		// Abandon that unconfirmed preview without making it an inventory item.
		if completedCatchPending(rod) {
			if !rod.Pending.BagAwaitingConfirmation {
				blocked = true
			} else if ctx.Main == 14 && ctx.Sub == 2 {
				clearFishingBagLocked(rod)
			}
		}
		rod.mu.Unlock()
		rod.finishMu.Unlock()
	}
	if blocked {
		ctx.ReplyFailure("System.InvalidOperationException", "请先将本次渔获入护或放生")
	}
	return !blocked
}
