package admin

import (
	"encoding/json"
	"errors"
	"net/http"

	"rf4server/internal/store"
)

func (s *Server) handleGameStorePrices(w http.ResponseWriter, r *http.Request) {
	products, err := s.db.GameStoreCatalog(r.Context())
	if err != nil {
		httpError(w, http.StatusInternalServerError, "读取游戏商店失败")
		return
	}
	writeJSON(w, products)
}

func (s *Server) handleGameStorePriceSet(w http.ResponseWriter, r *http.Request) {
	var input struct {
		SKU   string `json:"sku"`
		Price *int64 `json:"priceMinor"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Price == nil {
		httpError(w, http.StatusBadRequest, "请填写商品和价格")
		return
	}
	admin, _ := r.Context().Value(ctxAdmin{}).(string)
	if err := s.db.SetGameStorePrice(r.Context(), input.SKU, *input.Price, admin); err != nil {
		var invalid *store.MembershipError
		if errors.As(err, &invalid) {
			httpError(w, http.StatusBadRequest, invalid.Error())
			return
		}
		httpError(w, http.StatusInternalServerError, "保存游戏商店价格失败")
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
