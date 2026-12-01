package gameserver

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 福袋池塘本机 HTTP 接口（与「福袋池塘」桌面工具 v1.2.2 对齐的兼容层）。
//
// 定位：运维/工具的调试面，只绑回环（默认 127.0.0.1:9345，game.localapi_addr 可配，
// 空串关闭）。公网部署不要把该端口暴露出去；日常开关请走管理后台 tunables
//（giftpond_enabled 与这里的 state 是同一个键，30 秒热更缓存后全网生效）。
//
// 路由（均返回 JSON）：
//   GET  /api/dev/giftpond/state          开关与当日计数展示
//   POST /api/dev/giftpond/state          ?enabled=1|0 或 {"enabled":true}
//   GET  /api/dev/giftpond/weights        {"weights":{"1":1,...}}
//   POST /api/dev/giftpond/weights?w=1=2,2=0   空 w 恢复等权
//   GET  /api/dev/giftpond/config         地图/载体/袋表/上限
//   GET  /api/dev/giftpond/spawn          当前「下一杆必出袋」覆盖
//   POST /api/dev/giftpond/spawn?uid=&bag=7   设置覆盖（bag=0 清除）
//   GET  /api/fishing/giftbag             当前搏鱼中是福袋的条目 [{rod_guid,species,item_id}]
//   GET  /api/giftbag/status?uid=         今日已钓/上限（uid 缺省取任一在线玩家）

// StartLocalAPI 启动本机调试接口；addr 为空直接禁用。重复调用先关后开。
func (s *Server) StartLocalAPI(addr string) error {
	if strings.TrimSpace(addr) == "" {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/dev/giftpond/state", s.apiDevGiftState)
	mux.HandleFunc("/api/dev/giftpond/weights", s.apiDevGiftWeights)
	mux.HandleFunc("/api/dev/giftpond/config", s.apiDevGiftConfig)
	mux.HandleFunc("/api/dev/giftpond/spawn", s.apiDevGiftSpawn)
	mux.HandleFunc("/api/fishing/giftbag", s.apiFishingGiftBag)
	mux.HandleFunc("/api/giftbag/status", s.apiGiftBagStatus)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("localapi 监听 %s: %w", addr, err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	s.log.Info("localapi 已监听", "addr", addr)
	return nil
}

// writeJSON 统一 JSON 响应。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiDevGiftState 读/写福袋池塘开关（tunable giftpond_enabled）。
func (s *Server) apiDevGiftState(w http.ResponseWriter, r *http.Request) {
	if s.DB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "database unavailable"})
		return
	}
	if r.Method == http.MethodPost {
		enabled := r.URL.Query().Get("enabled")
		if enabled == "" {
			var body struct {
				Enabled *bool `json:"enabled"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil && body.Enabled != nil {
				if *body.Enabled {
					enabled = "1"
				} else {
					enabled = "0"
				}
			}
		}
		if enabled != "0" && enabled != "1" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "enabled 取值 0/1"})
			return
		}
		if err := s.DB.TunableSet(r.Context(), giftPondEnabledKey, enabled, "localapi"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.invalidateTunables()
		s.log.Info("福袋池塘开关已更新", "enabled", enabled, "via", "localapi")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"enabled":     s.giftPondEnabled(),
		"map":         giftPondMapKey,
		"daily_limit": s.giftPondDailyLimit(),
	})
}

// apiDevGiftWeights 读/写袋型权重（tunable dev_gift_bag_weights）。
// 工具契约：GET 返回 {"weights":{"1":n,...}}；POST ?w=1=2,2=0,...；空 w 恢复等权。
func (s *Server) apiDevGiftWeights(w http.ResponseWriter, r *http.Request) {
	if s.DB == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "database unavailable"})
		return
	}
	if r.Method == http.MethodPost {
		spec := r.URL.Query().Get("w")
		if spec != "" && parseGiftBagWeights(spec) == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "权重格式无效，应为 1=2,2=0,...（袋号 1..15，权重 >=0）"})
			return
		}
		if err := s.DB.TunableSet(r.Context(), giftPondWeightsKey, spec, "localapi"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.invalidateTunables()
		s.log.Info("福袋权重已更新", "weights", spec, "via", "localapi")
	}
	weights := s.devGiftBagWeights()
	out := map[string]int{}
	for i := 1; i <= giftBagCount; i++ {
		out[strconv.Itoa(i)] = weights[i]
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "weights": out})
}

// apiDevGiftConfig 返回福袋池塘的静态配置与运行状态。
func (s *Server) apiDevGiftConfig(w http.ResponseWriter, r *http.Request) {
	bags := make([]string, 0, giftBagCount)
	for i := 1; i <= giftBagCount; i++ {
		bags = append(bags, fmt.Sprintf("gift_bag_%d", i))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"map":         giftPondMapKey,
		"carrier":     giftCarrierSpecies,
		"bags":        bags,
		"daily_limit": s.giftPondDailyLimit(),
		"enabled":     s.giftPondEnabled(),
	})
}

// apiDevGiftSpawn 「下一杆必出袋 N」调试覆盖（内存态，重启失效；仍需开关开启且人在池塘）。
func (s *Server) apiDevGiftSpawn(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		uid, err1 := strconv.ParseInt(r.URL.Query().Get("uid"), 10, 64)
		bag, err2 := strconv.Atoi(r.URL.Query().Get("bag"))
		if err1 != nil || uid <= 0 || err2 != nil || bag < 0 || bag > giftBagCount {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "需要 uid（玩家 ID）与 bag（0=清除，1..15=袋号）"})
			return
		}
		giftPondSpawnMu.Lock()
		if bag == 0 {
			delete(giftPondSpawnNext, uid)
		} else {
			giftPondSpawnNext[uid] = bag
		}
		giftPondSpawnMu.Unlock()
		s.log.Info("福袋调试覆盖已更新", "uid", uid, "bag", bag, "via", "localapi")
	}
	giftPondSpawnMu.Lock()
	out := map[string]int{}
	for uid, bag := range giftPondSpawnNext {
		out[strconv.FormatInt(uid, 10)] = bag
	}
	giftPondSpawnMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "spawn": out})
}

// apiFishingGiftBag 返回当前各玩家搏鱼中的福袋条目（旧版客户端 MOD 的识别通道，工具也读它）。
func (s *Server) apiFishingGiftBag(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		RodGUID string `json:"rod_guid"`
		Species string `json:"species"`
		ItemID  string `json:"item_id"`
	}
	out := []entry{}
	s.fishMu.Lock()
	states := make([]*FishState, 0)
	for _, perRod := range s.fishStates {
		for _, st := range perRod {
			states = append(states, st)
		}
	}
	s.fishMu.Unlock()
	for _, st := range states {
		st.mu.Lock()
		f := st.Pending
		rod := st.GearGuid
		if rod == "" {
			rod = st.persist.rodGUID
		}
		st.mu.Unlock()
		if f == nil || f.GiftBagID == "" {
			continue
		}
		out = append(out, entry{RodGUID: rod, Species: f.Species, ItemID: f.GiftBagID})
	}
	writeJSON(w, http.StatusOK, out)
}

// apiGiftBagStatus 今日已钓/上限展示（工具状态栏）。uid 缺省时取任一在线玩家。
func (s *Server) apiGiftBagStatus(w http.ResponseWriter, r *http.Request) {
	uid, _ := strconv.ParseInt(r.URL.Query().Get("uid"), 10, 64)
	if uid <= 0 {
		s.mu.Lock()
		for _, sess := range s.sessions {
			if sess != nil && sess.Userid > 0 {
				uid = sess.Userid
				break
			}
		}
		s.mu.Unlock()
	}
	today, limit := 0, s.giftPondDailyLimit()
	if uid > 0 {
		today = s.giftPondDailyCount(r.Context(), uid)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"enabled": s.giftPondEnabled(),
		"uid":     uid,
		"today":   today,
		"limit":   limit,
	})
}
