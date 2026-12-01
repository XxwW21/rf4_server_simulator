// Package portal serves the player page using the gateway's existing device identity.
package portal

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"rf4server/internal/giftpond"
	"rf4server/internal/store"
)

//go:embed web
var assets embed.FS

type session struct {
	uid     int64
	host    string
	expires time.Time
}

type Server struct {
	db       *store.DB
	resolve  func(string) int64
	mu       sync.Mutex
	sessions map[string]session
	failures map[string]loginFailures
	sprays   map[string]ipSprayWindow
	mux      *http.ServeMux
}

// ipSprayWindow 来源 IP 级失败总量窗口（与用户名无关）。
type ipSprayWindow struct {
	start time.Time
	count int
}

// loginFailures 账号登录限流：同一 来源IP|用户名 连续失败达到上限后锁定一段时间。
type loginFailures struct {
	count       int
	lockedUntil time.Time
}

const (
	// accountBindingTTL 账号↔来源 IP 绑定的滑动有效期；每次认证成功刷新。
	accountBindingTTL = 24 * time.Hour
	loginFailLimit    = 5
	loginLockDuration = 10 * time.Minute
	// loginSprayLimit 单来源 IP 的登录失败总量窗口：密码喷洒（固定弱密码遍历
	// 用户名）不触碰 账号|IP 级限流，必须另有与用户名无关的总量闸门。
	loginSprayLimit = 20
)

// dummyPasswordHash 用户名不存在时也做一次 bcrypt 比较，避免时间侧信道区分
// 「用户不存在」与「密码错误」。包初始化时生成一次即可。
var dummyPasswordHash = func() string {
	h, err := bcrypt.GenerateFromPassword([]byte("dummy"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return string(h)
}()

// New uses the same source-address identity as game login; callers cannot choose a UID.
func New(db *store.DB, resolve func(string) int64) *Server {
	s := &Server{db: db, resolve: resolve, sessions: map[string]session{}, failures: map[string]loginFailures{}, sprays: map[string]ipSprayWindow{}, mux: http.NewServeMux()}
	s.mux.HandleFunc("POST /portal/api/session", s.login)
	s.mux.HandleFunc("DELETE /portal/api/session", s.logout)
	s.mux.HandleFunc("POST /portal/api/account/session", s.accountLogin)
	s.mux.HandleFunc("GET /portal/api/profile", s.profile)
	s.mux.HandleFunc("GET /portal/api/membership", s.membership)
	s.mux.HandleFunc("POST /portal/api/membership/purchase", s.purchase)
	s.mux.HandleFunc("GET /portal/api/giftpond/pending", s.giftPondPending)
	s.mux.HandleFunc("POST /portal/api/giftpond/purchase", s.giftPondPurchase)
	s.mux.HandleFunc("/portal/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "接口不存在") })
	files, _ := fs.Sub(assets, "web")
	s.mux.Handle("/portal/", http.StripPrefix("/portal/", http.FileServer(http.FS(files))))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || (u.Scheme != "https" && u.Scheme != "http") {
			fail(w, 403, "请求来源无效")
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
func write(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	uid := s.resolve(r.RemoteAddr)
	if _, err := s.db.GetProfile(r.Context(), uid); err != nil {
		fail(w, 404, "请先从当前设备进入游戏，创建角色后再打开个人中心")
		return
	}
	token, serr := s.issueSession(uid, remoteHost(r))
	if serr != nil {
		fail(w, serr.code, serr.Error())
		return
	}
	write(w, map[string]any{"token": token})
}

// issueSession 创建会话并清理过期会话；与 login/accountLogin 共用同一会话表。
func (s *Server) issueSession(uid int64, host string) (string, *portalError) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", &portalError{code: 500, message: "会话创建失败"}
	}
	token := hex.EncodeToString(b[:])
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, value := range s.sessions {
		if !now.Before(value.expires) {
			delete(s.sessions, key)
			continue
		}
		// 同一账号在同一出口 IP 上只保留一个 Portal 会话。登录器启动、
		// 重试和机票监听刷新都会重复调用账号登录；若每次都新增 token，
		// 长时间运行后会堆满内存会话表并让所有登录返回 503。
		if value.uid == uid && value.host == host {
			value.expires = now.Add(time.Hour)
			s.sessions[key] = value
			return key, nil
		}
	}
	if len(s.sessions) >= 1024 {
		// 极端多设备/攻击下也不能把正常登录永久卡死：淘汰最早到期的会话，
		// 保持硬上限内继续服务。
		oldestKey := ""
		var oldestExpiry time.Time
		for key, value := range s.sessions {
			if oldestKey == "" || value.expires.Before(oldestExpiry) {
				oldestKey = key
				oldestExpiry = value.expires
			}
		}
		if oldestKey != "" {
			delete(s.sessions, oldestKey)
		}
	}
	s.sessions[token] = session{uid: uid, host: host, expires: now.Add(time.Hour)}
	return token, nil
}

type portalError struct {
	code    int
	message string
}

func (e *portalError) Error() string { return e.message }

// accountLogin 账号密码登录（公网账号模式）：校验成功即把来源 IP 绑定到账号，
// 网关登录闸门据此放行。错误响应统一 401，不区分「用户不存在/密码错误/账号禁用」。
func (s *Server) accountLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := d.Decode(&req); err != nil || req.Username == "" || req.Password == "" {
		fail(w, 400, "请求格式无效")
		return
	}
	key := remoteHost(r) + "|" + req.Username
	s.mu.Lock()
	// 来源 IP 总量窗口（抗喷洒）：窗口内失败过多，直接锁该 IP 一段时间。
	ip := remoteHost(r)
	sw := s.sprays[ip]
	now := time.Now()
	if now.Sub(sw.start) > loginLockDuration {
		sw = ipSprayWindow{start: now}
	}
	if sw.count >= loginSprayLimit {
		s.sprays[ip] = sw
		s.mu.Unlock()
		fail(w, 429, "尝试过多，请稍后重试")
		return
	}
	f := s.failures[key]
	if f.lockedUntil.After(now) {
		s.mu.Unlock()
		fail(w, 429, "尝试过多，请稍后重试")
		return
	}
	s.mu.Unlock()

	acc, err := s.db.AccountByUsername(r.Context(), req.Username)
	hash := dummyPasswordHash
	if err == nil {
		hash = acc.PasswordHash
	} else if !errors.Is(err, sql.ErrNoRows) {
		fail(w, 500, "登录服务暂不可用，请重试")
		return
	}
	passwordOK := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) == nil
	if !passwordOK || acc == nil || acc.Status != "active" {
		s.mu.Lock()
		f := s.failures[key]
		f.count++
		if f.count >= loginFailLimit {
			f.count = 0
			f.lockedUntil = time.Now().Add(loginLockDuration)
		}
		s.failures[key] = f
		// IP 总量窗口计数；两表超过上限时顺手清扫过期条目，避免长期运行无界增长。
		sw.count++
		s.sprays[ip] = sw
		if len(s.failures)+len(s.sprays) > 1024 {
			for k, v := range s.failures {
				if v.count == 0 && !v.lockedUntil.After(now) {
					delete(s.failures, k)
				}
			}
			for k, v := range s.sprays {
				if now.Sub(v.start) > loginLockDuration {
					delete(s.sprays, k)
				}
			}
		}
		s.mu.Unlock()
		fail(w, 401, "账号或密码错误")
		return
	}
	s.mu.Lock()
	delete(s.failures, key)
	s.mu.Unlock()

	if err := s.db.BindAccountIP(r.Context(), acc.ID, remoteHost(r), accountBindingTTL); err != nil {
		fail(w, 500, "登录服务暂不可用，请重试")
		return
	}
	token, serr := s.issueSession(acc.Userid, remoteHost(r))
	if serr != nil {
		fail(w, serr.code, serr.Error())
		return
	}
	write(w, map[string]any{"token": token, "uid": acc.Userid})
}

func (s *Server) identity(w http.ResponseWriter, r *http.Request) (int64, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	value, ok := s.sessions[token]
	if ok && !time.Now().Before(value.expires) {
		delete(s.sessions, token)
		ok = false
	}
	s.mu.Unlock()
	if !ok || value.host != remoteHost(r) {
		fail(w, 401, "请重新进入当前设备的个人中心")
		return 0, false
	}
	return value.uid, true
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.identity(w, r); !ok {
		return
	}
	s.mu.Lock()
	delete(s.sessions, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	s.mu.Unlock()
	write(w, map[string]bool{"ok": true})
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	p, err := s.db.GetProfile(r.Context(), uid)
	if err != nil {
		fail(w, 500, "角色资料未能读取，请重试")
		return
	}
	m := store.MembershipAt(p.Membership, p.MembershipExp, time.Now().Unix())
	var until any
	if m.ExpiresAt > 0 {
		until = m.ExpiresAt * 1000
	}
	write(w, map[string]any{"userId": uid, "username": p.Name, "nickname": p.Name, "level": p.Level, "stars": p.Stars, "region": p.Region, "premium": m.Active, "premiumUntil": until, "goldMinor": p.Gold, "silverMinor": p.Silver})
}

func (s *Server) membership(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	state, err := s.db.GetMembershipStatus(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "会员状态未能读取，请重试")
		return
	}
	write(w, state)
}

func (s *Server) purchase(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		PlanID    string `json:"planID"`
		RequestID string `json:"requestID"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "购买参数无效")
		return
	}
	purchase, err := s.db.PurchaseMembership(r.Context(), uid, req.PlanID, req.RequestID, time.Now().Unix())
	if err != nil {
		var business *store.MembershipError
		if errors.As(err, &business) {
			fail(w, 400, business.Message)
		} else {
			fail(w, 500, "购买未能确认，请重试本次订单")
		}
		return
	}
	state, err := s.db.GetMembershipStatus(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "购买已保存，请重试本次订单查询结果")
		return
	}
	write(w, map[string]any{"membership": state.Membership, "balance": state.Balance, "plans": state.Plans, "purchase": purchase})
}

func (s *Server) giftPondPending(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	raw, found, err := s.db.KVGet(r.Context(), giftpond.PendingKey(uid))
	if errors.Is(err, sql.ErrNoRows) {
		found = false
	} else if err != nil {
		fail(w, 500, "福袋机票确认状态读取失败")
		return
	}
	response := map[string]any{"pending": false}
	if notification := s.takeGiftPondNotification(r.Context(), uid); notification != nil {
		response["notification"] = notification
	}
	if !found {
		write(w, response)
		return
	}
	var pending giftpond.Pending
	if json.Unmarshal([]byte(raw), &pending) != nil ||
		pending.Status != giftpond.PendingStatusPending ||
		time.Now().Unix()-pending.CreatedAt > giftpond.PendingSeconds {
		write(w, response)
		return
	}
	response["pending"] = true
	response["requestID"] = pending.ID
	response["silver"] = 100_000
	response["gold"] = 5
	response["durationSeconds"] = giftpond.DurationSeconds
	write(w, response)
}

func (s *Server) takeGiftPondNotification(ctx context.Context, uid int64) *giftpond.Notification {
	key := giftpond.NotificationKey(uid)
	raw, found, err := s.db.KVGet(ctx, key)
	if err != nil || !found {
		return nil
	}
	// Notifications are one-shot. Delete even malformed/stale rows so a bad
	// record cannot be replayed by every launcher poll.
	_, _ = s.db.SQL.ExecContext(ctx, `DELETE FROM kv WHERE k=?`, key)
	var notification giftpond.Notification
	if json.Unmarshal([]byte(raw), &notification) != nil ||
		notification.ID == "" ||
		notification.Text == "" ||
		time.Now().Unix()-notification.CreatedAt > giftpond.NotifySeconds {
		return nil
	}
	return &notification
}

func (s *Server) giftPondPurchase(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		RequestID string `json:"requestID"`
		Currency  string `json:"currency"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil || req.RequestID == "" {
		fail(w, 400, "福袋机票参数无效")
		return
	}
	if req.Currency != "silver" && req.Currency != "gold" && req.Currency != "cancel" {
		fail(w, 400, "请选择银币、金币或取消")
		return
	}
	if req.Currency != "cancel" {
		enabled, _, err := s.db.TunableGet(r.Context(), "giftpond_enabled")
		if err != nil || enabled != "1" {
			fail(w, 409, "福袋池塘活动未开放")
			return
		}
	}
	if _, err := s.db.EnsureProfile(r.Context(), uid); err != nil {
		fail(w, 500, "角色资料读取失败")
		return
	}
	tx, err := s.db.SQL.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, 500, "购买事务开启失败")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(), `UPDATE profile SET uid=uid WHERE uid=?`, uid); err != nil {
		fail(w, 500, "购买事务锁定失败")
		return
	}
	var raw string
	if err := tx.QueryRowContext(r.Context(),
		`SELECT v FROM kv WHERE k=?`, giftpond.PendingKey(uid)).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 409, "购票确认已过期，请重新点击前往")
		} else {
			fail(w, 500, "购票确认读取失败")
		}
		return
	}
	var pending giftpond.Pending
	if err := json.Unmarshal([]byte(raw), &pending); err != nil ||
		pending.ID != req.RequestID ||
		time.Now().Unix()-pending.CreatedAt > giftpond.PendingSeconds {
		fail(w, 409, "购票确认已过期，请重新点击前往")
		return
	}
	if pending.Status == giftpond.PendingStatusPurchased {
		write(w, map[string]any{"ok": true, "replayed": true})
		return
	}
	if pending.Status != giftpond.PendingStatusPending {
		fail(w, 409, "本次购票已取消")
		return
	}
	if req.Currency == "cancel" {
		pending.Status = giftpond.PendingStatusCancelled
		next, _ := json.Marshal(pending)
		if _, err := tx.ExecContext(r.Context(), `UPDATE kv SET v=? WHERE k=?`, string(next), giftpond.PendingKey(uid)); err != nil {
			fail(w, 500, "取消购票失败")
			return
		}
		if err := tx.Commit(); err != nil {
			fail(w, 500, "取消购票失败")
			return
		}
		write(w, map[string]any{"ok": true, "cancelled": true})
		return
	}

	silverDelta, goldDelta := int64(0), int64(0)
	if req.Currency == "silver" {
		silverDelta = -giftpond.SilverCostCents
	} else {
		goldDelta = -giftpond.GoldCostCents
	}
	res, err := tx.ExecContext(r.Context(), `
		UPDATE profile SET silver=silver+?, gold=gold+?, updated_ts=?
		WHERE uid=? AND silver+?>=0 AND gold+?>=0`,
		silverDelta, goldDelta, float64(time.Now().Unix()), uid, silverDelta, goldDelta)
	if err != nil {
		fail(w, 500, "余额扣除失败")
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		if req.Currency == "silver" {
			fail(w, 400, "银币不足 100000，无法购买福袋机票")
		} else {
			fail(w, 400, "金币不足 5，无法购买福袋机票")
		}
		return
	}
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO txn(uid,ts,kind,item_id,silver_delta,gold_delta,note)
		VALUES(?,?,'buy',?,?,?,'place_trip')`,
		uid, float64(time.Now().Unix()), giftpond.MapKey, silverDelta, goldDelta); err != nil {
		fail(w, 500, "机票流水写入失败")
		return
	}
	now := float64(time.Now().Unix())
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO trip_state(uid,place,remaining_sec,last_consume_ts,purchases,updated_ts)
		VALUES(?,?,?,?,1,?)
		ON CONFLICT(uid,place) DO UPDATE SET
			remaining_sec=remaining_sec+excluded.remaining_sec,
			last_consume_ts=excluded.last_consume_ts,
			purchases=purchases+1,
			updated_ts=excluded.updated_ts`,
		uid, giftpond.MapKey, float64(giftpond.DurationSeconds), now, now); err != nil {
		fail(w, 500, "机票状态写入失败")
		return
	}
	if _, err := tx.ExecContext(r.Context(), `
		INSERT INTO place_access(uid,place,kind,ts) VALUES(?,?, 'trip', ?)
		ON CONFLICT(uid,place,kind) DO NOTHING`,
		uid, giftpond.MapKey, now); err != nil {
		fail(w, 500, "机票访问资格写入失败")
		return
	}
	pending.Status = giftpond.PendingStatusPurchased
	next, _ := json.Marshal(pending)
	if _, err := tx.ExecContext(r.Context(), `UPDATE kv SET v=? WHERE k=?`, string(next), giftpond.PendingKey(uid)); err != nil {
		fail(w, 500, "机票确认状态写入失败")
		return
	}
	if err := tx.Commit(); err != nil {
		fail(w, 500, "机票购买提交失败")
		return
	}
	write(w, map[string]any{"ok": true, "currency": req.Currency})
}
