package gameserver

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"rf4server/internal/store"
)

type workshopHTTPDialog struct {
	Title            string `json:"title"`
	Detail           string `json:"detail"`
	Error            bool   `json:"error,omitempty"`
	Confirm          bool   `json:"confirm,omitempty"`
	Ticket           string `json:"ticket,omitempty"`
	ReturnToWorkshop bool   `json:"returnToWorkshop,omitempty"`
}

type workshopHTTPOrder struct {
	ID      string
	GUID    string
	ItemID  string
	Session [32]byte
	Expiry  int64
	Terms   WorkshopEnhanceTerms
}

// WorkshopHTTPHandler handles launcher requests forwarded by the local gateway.
func (s *Server) WorkshopHTTPHandler() http.Handler {
	signing := []byte(rand.Text())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !peer.Addr().Unmap().IsLoopback() ||
			r.Method != http.MethodPost ||
			(r.URL.Path != "/game-workshop/quote" && r.URL.Path != "/game-workshop/confirm") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		write := func(status int, result workshopHTTPDialog) {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(result)
		}
		rejected := func(detail string) workshopHTTPDialog {
			return workshopHTTPDialog{Title: "无法强化", Detail: detail, Error: true}
		}
		ctx := r.Context()
		now := time.Now()
		secret := r.Header.Get(store.GameStoreSessionHeader)
		if !store.ValidGameStoreSecret(secret) || s.DB == nil {
			write(http.StatusUnauthorized, rejected("请使用最新版启动器登录游戏。"))
			return
		}
		uid, err := s.DB.GameStoreSessionUID(ctx, secret, now.Unix())
		if err != nil {
			write(http.StatusUnauthorized, rejected("游戏会话已结束，请重新登录。"))
			return
		}
		sess, err := s.equipmentSession(uid)
		if err != nil {
			write(http.StatusConflict, rejected("请在当前游戏会话中打开工坊。"))
			return
		}
		if ok, err := s.DB.MatchGameStoreSession(ctx, uid, secret, sess.Token, now.Unix()); err != nil || !ok {
			write(http.StatusUnauthorized, rejected("游戏会话已结束，请重新登录。"))
			return
		}

		var request struct {
			ItemID string `json:"itemId"`
			Ticket string `json:"ticket,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&request); err != nil || dec.Decode(new(any)) != io.EOF {
			write(http.StatusBadRequest, rejected("强化请求无效。"))
			return
		}
		if _, _, ok := workshopUpgradeSource(request.ItemID); !ok {
			write(http.StatusBadRequest, rejected("此装备无法强化。"))
			return
		}

		session := sha256.Sum256([]byte(secret))
		if r.URL.Path == "/game-workshop/quote" {
			quote, err := s.workshopEquipmentQuote(ctx, sess, "")
			if err != nil || quote.ItemID != request.ItemID {
				write(http.StatusConflict, rejected("请重新选中要强化的装备。"))
				return
			}
			if !quote.Eligible {
				write(http.StatusOK, rejected(quote.Reason))
				return
			}
			order := workshopHTTPOrder{
				ID: rand.Text(), GUID: quote.ItemGUID, ItemID: quote.ItemID,
				Session: session, Expiry: now.Add(2 * time.Minute).Unix(), Terms: quote.Terms,
			}
			write(http.StatusOK, workshopHTTPDialog{
				Title: fmt.Sprintf("%s → +%d", quote.Name, quote.Terms.TargetLevel),
				Detail: fmt.Sprintf("成功消耗 %d 颗强化石、%.2f 银币。\n成功率 %d%%。失败保留材料和银币，增加 %d 个百分点磨损。修至 100%% 后可重试。",
					quote.Terms.Stones, float64(quote.Terms.SilverCents)/100, quote.Terms.SuccessPercent, quote.Terms.FailureWearPercent),
				Confirm: true, Ticket: order.seal(signing),
			})
			return
		}

		order, ok := readWorkshopHTTPOrder(request.Ticket, signing)
		if !ok || order.Session != session || order.ItemID != request.ItemID || order.Expiry <= now.Unix() {
			write(http.StatusConflict, rejected("强化报价已失效，请重新查看。"))
			return
		}
		result, err := s.workshopEquipmentConfirm(ctx, sess, order.GUID, order.ID, order.Terms)
		if err != nil {
			s.log.Info("正式工坊强化确认未执行", "uid", uid, "err", err)
			quote, quoteErr := s.workshopEquipmentQuote(ctx, sess, order.GUID)
			detail := "装备状态或规则已改变，请重新查看报价。"
			if quoteErr == nil && quote.Reason != "" {
				detail = quote.Reason
			}
			write(http.StatusConflict, rejected(detail))
			return
		}
		switch result.Status {
		case "success":
			write(http.StatusOK, workshopHTTPDialog{Title: "强化成功", ReturnToWorkshop: true})
		case "failed":
			write(http.StatusOK, workshopHTTPDialog{
				Title: "强化失败", Detail: "强化石和银币已保留。请先维修装备，修至 100% 完好后再试。",
				Error: true, ReturnToWorkshop: true,
			})
		default:
			write(http.StatusInternalServerError, rejected("暂时无法读取强化结果，请刷新背包。"))
		}
	})
}

func (order workshopHTTPOrder) seal(key []byte) string {
	payload, _ := json.Marshal(order)
	hash := hmac.New(sha256.New, key)
	hash.Write(payload)
	encode := base64.RawURLEncoding.EncodeToString
	return encode(payload) + "." + encode(hash.Sum(nil))
}

func readWorkshopHTTPOrder(ticket string, key []byte) (workshopHTTPOrder, bool) {
	var order workshopHTTPOrder
	raw, rawSignature, ok := strings.Cut(ticket, ".")
	if !ok {
		return order, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(raw)
	signature, sigErr := base64.RawURLEncoding.DecodeString(rawSignature)
	if err != nil || sigErr != nil {
		return order, false
	}
	hash := hmac.New(sha256.New, key)
	hash.Write(payload)
	if !hmac.Equal(signature, hash.Sum(nil)) {
		return order, false
	}
	err = json.Unmarshal(payload, &order)
	return order, err == nil
}
