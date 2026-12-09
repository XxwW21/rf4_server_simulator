package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"rf4server/internal/store"
)

func (s *LoginServer) serveGameStore(db *store.DB, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	write := func(status int, value any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(value)
	}
	fail := func(status int, message string) {
		write(status, map[string]string{"error": message})
	}
	secret := r.Header.Get(store.GameStoreSessionHeader)
	if r.TLS == nil || !s.cfg.NativeGameLogin || !store.ValidGameStoreSecret(secret) {
		fail(http.StatusUnauthorized, "请使用带商店补丁的启动器登录游戏")
		return
	}
	timestamp := time.Now()
	now := timestamp.Unix()
	uid, err := db.GameStoreSessionUID(r.Context(), secret, now)
	if errors.Is(err, sql.ErrNoRows) {
		fail(http.StatusUnauthorized, "游戏购买会话已过期，请重新登录")
		return
	}
	if err != nil {
		fail(http.StatusInternalServerError, "商店暂时不可用")
		return
	}
	if r.URL.Path == "/game-store/lucky-junction" || r.URL.Path == "/game-store/lucky-junction-spin" {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			fail(http.StatusMethodNotAllowed, "请求方法无效")
			return
		}
		var request store.LuckyJunctionRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(new(any)) != io.EOF {
			fail(http.StatusBadRequest, "抽奖请求无效")
			return
		}
		var result any
		if r.URL.Path == "/game-store/lucky-junction" {
			if request.Currency != "gold" {
				write(http.StatusConflict, map[string]string{"error": "请更新启动器后使用金币场", "code": "currency_changed"})
				return
			}
			result, err = db.OpenLuckyJunction(r.Context(), uid, request.MixedRewards)
		} else {
			result, err = db.SpinLuckyJunction(r.Context(), uid, secret, request, now)
		}
		var rejected *store.MembershipError
		switch {
		case err == nil:
			write(http.StatusOK, result)
		case errors.As(err, &rejected):
			write(http.StatusConflict, map[string]string{"error": rejected.Error(), "code": rejected.Code})
		default:
			s.log.Warn("老虎机请求失败", "uid", uid, "err", err)
			fail(http.StatusInternalServerError, "暂时无法获取老虎机结果")
		}
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/game-store/gift-pond" {
		location, err := db.GetPlayerLocation(r.Context(), uid)
		if err != nil {
			fail(http.StatusInternalServerError, "暂时无法读取地图")
			return
		}
		deadline := int64(0)
		inPond := location != nil && location.LevelKey == store.GiftPondLevel
		if inPond {
			deadline, err = store.GiftPondDeadline(r.Context(), db.SQL, uid)
			if err != nil {
				fail(http.StatusInternalServerError, "暂时无法读取福袋钓鱼游")
				return
			}
		}
		write(http.StatusOK, map[string]any{
			"inPond": inPond, "remaining": max(0, deadline-now),
			"remainingMs": max(0, deadline*1000-timestamp.UnixMilli()),
		})
		return
	}
	if r.Method != http.MethodPost || (r.URL.Path != "/game-store/quote" && r.URL.Path != "/game-store/purchase") {
		fail(http.StatusNotFound, "接口不存在")
		return
	}
	var request struct {
		store.GameStoreOrder
		RequestID string `json:"requestId"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		fail(http.StatusBadRequest, "购买请求无效")
		return
	}
	var result any
	if r.URL.Path == "/game-store/quote" {
		var quote store.GameStoreProduct
		quote, err = db.QuoteGameStore(r.Context(), request.SKU, request.Quantity)
		result = struct {
			store.GameStoreProduct
			Quantity int64 `json:"quantityHundredths"`
		}{quote, request.Quantity}
	} else {
		result, err = db.BuyGameStore(r.Context(), uid, secret, request.GameStoreOrder, request.RequestID, now)
	}
	var rejected *store.MembershipError
	switch {
	case err == nil:
		write(http.StatusOK, result)
	case errors.As(err, &rejected):
		fail(http.StatusConflict, rejected.Error())
	default:
		s.log.Warn("游戏商店请求失败", "uid", uid, "path", r.URL.Path, "err", err)
		fail(http.StatusInternalServerError, "商店暂时不可用")
	}
}
