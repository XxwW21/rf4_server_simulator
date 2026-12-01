package gameserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 福袋池塘本机 HTTP 接口（工具兼容层）契约测试。

func TestDevGiftStateEndpoint(t *testing.T) {
	srv, db := newBundleTestServer(t)
	// GET：默认关。
	req := httptest.NewRequest(http.MethodGet, "/api/dev/giftpond/state", nil)
	rec := httptest.NewRecorder()
	srv.apiDevGiftState(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET state 应 200, got %d", rec.Code)
	}
	var st struct {
		OK      bool `json:"ok"`
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.OK || st.Enabled {
		t.Fatalf("默认应关闭: %+v", st)
	}
	// POST 开启 → tunable 落库。
	req = httptest.NewRequest(http.MethodPost, "/api/dev/giftpond/state?enabled=1", nil)
	rec = httptest.NewRecorder()
	srv.apiDevGiftState(rec, req)
	var st2 struct {
		OK      bool `json:"ok"`
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st2); err != nil {
		t.Fatal(err)
	}
	if !st2.OK || !st2.Enabled {
		t.Fatalf("POST 后应开启: %+v", st2)
	}
	v, ok, err := db.TunableGet(t.Context(), giftPondEnabledKey)
	if err != nil || !ok || v != "1" {
		t.Fatalf("tunable 应写入 giftpond_enabled=1, got %q ok=%v err=%v", v, ok, err)
	}
}

func TestDevGiftWeightsEndpoint(t *testing.T) {
	srv, _ := newBundleTestServer(t)
	// GET 返回唯一固定袋型。
	req := httptest.NewRequest(http.MethodGet, "/api/dev/giftpond/weights", nil)
	rec := httptest.NewRecorder()
	srv.apiDevGiftWeights(rec, req)
	var resp struct {
		OK       bool           `json:"ok"`
		FixedBag string         `json:"fixed_bag"`
		Weights  map[string]int `json:"weights"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || resp.FixedBag != "gift_bag_4" || len(resp.Weights) != 1 || resp.Weights["4"] != 1 {
		t.Fatalf("应固定为 gift_bag_4: %+v", resp)
	}
	// POST 权重不再可用。
	req = httptest.NewRequest(http.MethodPost, "/api/dev/giftpond/weights?w=4=1", nil)
	rec = httptest.NewRecorder()
	srv.apiDevGiftWeights(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("固定袋型后 POST weights 应 409, got %d", rec.Code)
	}
}

func TestDevGiftSpawnEndpoint(t *testing.T) {
	srv, _ := newBundleTestServer(t)
	// 非固定袋型拒绝。
	req := httptest.NewRequest(http.MethodPost, "/api/dev/giftpond/spawn?uid=42&bag=7", nil)
	rec := httptest.NewRecorder()
	srv.apiDevGiftSpawn(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bag=7 应 400, got %d", rec.Code)
	}
	// bag=4 作为无操作兼容。
	req = httptest.NewRequest(http.MethodPost, "/api/dev/giftpond/spawn?uid=42&bag=4", nil)
	rec = httptest.NewRecorder()
	srv.apiDevGiftSpawn(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bag=4 应 200, got %d", rec.Code)
	}
	// 参数非法。
	req = httptest.NewRequest(http.MethodPost, "/api/dev/giftpond/spawn?uid=42&bag=99", nil)
	rec = httptest.NewRecorder()
	srv.apiDevGiftSpawn(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("袋号越界应 400, got %d", rec.Code)
	}
}

func TestFishingGiftBagEndpointListsPending(t *testing.T) {
	srv, db := newBundleTestServer(t)
	ctx := context.Background()
	const uid = int64(8840)
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	rod, err := srv.CreateItem(ctx, uid, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	st := srv.stateFor(uid)
	st.mu.Lock()
	st.GearGuid = rod.GUID
	st.Pending = &RolledFish{FishGUID: "99999999999999999999999999999999", Species: giftCarrierSpecies,
		GiftBagID: "gift_bag_3", WeightG: 900, LocLevel: giftPondMapKey}
	st.mu.Unlock()
	req := httptest.NewRequest(http.MethodGet, "/api/fishing/giftbag", nil)
	rec := httptest.NewRecorder()
	srv.apiFishingGiftBag(rec, req)
	var out []struct {
		RodGUID string `json:"rod_guid"`
		Species string `json:"species"`
		ItemID  string `json:"item_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].ItemID != "gift_bag_3" || out[0].RodGUID != rod.GUID {
		t.Fatalf("应列出当前福袋条目: %+v", out)
	}
	// 清理后为空。
	st.mu.Lock()
	st.Pending = nil
	st.mu.Unlock()
	rec = httptest.NewRecorder()
	srv.apiFishingGiftBag(rec, req)
	out = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("无福袋时应为空数组: %+v", out)
	}
}
