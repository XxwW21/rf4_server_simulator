// Package portal serves the player page for authenticated accounts and local devices.
package portal

import (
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

	"rf4server/internal/accountauth"
	"rf4server/internal/store"
)

//go:embed web registration.gohtml
var assets embed.FS

type session struct {
	uid     int64
	host    string
	expires time.Time
}

type Server struct {
	db            *store.DB
	resolve       func(string) int64
	mu            sync.Mutex
	sessions      map[string]session
	failures      map[string]loginFailures
	sprays        map[string]ipSprayWindow
	mux           *http.ServeMux
	registrations chan struct{}
	launchers     *launcherAccess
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

// New creates the player portal. A nil resolve enables HTTPS account-only login.
func New(db *store.DB, resolve func(string) int64) *Server {
	s := &Server{db: db, resolve: resolve, sessions: map[string]session{}, failures: map[string]loginFailures{}, sprays: map[string]ipSprayWindow{}, mux: http.NewServeMux()}
	if resolve == nil {
		s.registrations = make(chan struct{}, 4)
		s.mux.HandleFunc("GET /portal/register", s.showRegistration)
		s.mux.HandleFunc("POST /portal/register", s.registerAccount)
	}
	s.mux.HandleFunc("GET /portal/api/session", s.sessionMode)
	s.mux.HandleFunc("POST /portal/api/session", s.login)
	s.mux.HandleFunc("DELETE /portal/api/session", s.logout)
	s.mux.HandleFunc("POST /portal/api/account/session", s.accountLogin)
	s.mux.HandleFunc("GET /portal/api/profile", s.profile)
	s.mux.HandleFunc("GET /portal/api/membership", s.membership)
	s.mux.HandleFunc("POST /portal/api/membership/purchase", s.purchase)
	s.mux.HandleFunc("/portal/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "接口不存在") })
	files, _ := fs.Sub(assets, "web")
	s.mux.Handle("/portal/", http.StripPrefix("/portal/", http.FileServer(http.FS(files))))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	if s.resolve == nil && r.TLS == nil {
		fail(w, http.StatusForbidden, "请使用 HTTPS 访问个人中心")
		return
	}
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

func (s *Server) sessionMode(w http.ResponseWriter, r *http.Request) {
	mode := map[string]bool{"accountRequired": s.resolve == nil}
	if s.launchers != nil {
		mode["launcherDownloads"] = true
		_, mode["browserSession"] = s.sessionFor(s.sessionToken(r), remoteHost(r))
	}
	write(w, mode)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.resolve == nil {
		fail(w, http.StatusUnauthorized, "请使用账号密码登录个人中心")
		return
	}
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
		// 设备模式复用同一账号和来源的会话。账号模式为每次登录签发独立令牌。
		if host != "" && value.uid == uid && value.host == host {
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

// accountLogin 校验账号密码并准备游戏内凭据。旧模式还会写入来源 IP 绑定。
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
	acc, authErr := s.verifyAccount(r, req.Username, req.Password, false)
	if authErr != nil {
		fail(w, authErr.code, authErr.message)
		return
	}
	if acc.GamePasswordHash == "" {
		gameHash, err := accountauth.HashGamePassword(req.Password)
		if err != nil || s.db.EnrollGameCredential(r.Context(), acc.ID, acc.PasswordHash, gameHash) != nil {
			fail(w, 500, "登录服务暂不可用，请重试")
			return
		}
	}

	host := ""
	if s.resolve != nil {
		host = remoteHost(r)
		if err := s.db.BindAccountIP(r.Context(), acc.ID, host, accountBindingTTL); err != nil {
			fail(w, 500, "登录服务暂不可用，请重试")
			return
		}
	}
	token, serr := s.issueSession(acc.Userid, host)
	if serr != nil {
		fail(w, serr.code, serr.Error())
		return
	}
	if s.launchers != nil && r.TLS != nil {
		s.setBrowserSession(w, token, 3600)
	}
	write(w, map[string]any{"token": token, "uid": acc.Userid})
}

// VerifyGameLogin applies the same rate limits as Portal without creating an IP
// binding or issuing a Portal session. The caller signs a game token for the UID.
func (s *Server) VerifyGameLogin(r *http.Request, username, value string) (int64, int) {
	credential, ok := accountauth.NormalizeGameCredential(value)
	if !ok || username == "" || len(username) > 32 {
		return 0, http.StatusUnauthorized
	}
	acc, err := s.verifyAccount(r, username, credential, true)
	if err != nil {
		return 0, err.code
	}
	return acc.Userid, http.StatusOK
}

func (s *Server) verifyAccount(r *http.Request, username, password string, gameLogin bool) (*store.Account, *portalError) {
	key := remoteHost(r) + "|" + username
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
		return nil, &portalError{429, "尝试过多，请稍后重试"}
	}
	f := s.failures[key]
	if f.lockedUntil.After(now) {
		s.mu.Unlock()
		return nil, &portalError{429, "尝试过多，请稍后重试"}
	}
	s.mu.Unlock()

	acc, err := s.db.AccountByUsername(r.Context(), username)
	hash := dummyPasswordHash
	if err == nil {
		if gameLogin {
			if acc.GamePasswordHash != "" {
				hash = acc.GamePasswordHash
			}
		} else {
			hash = acc.PasswordHash
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, &portalError{500, "登录服务暂不可用，请重试"}
	}
	passwordOK := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	if !passwordOK || acc == nil || acc.Status != "active" || (gameLogin && acc.GamePasswordHash == "") {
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
		return nil, &portalError{401, "账号或密码错误"}
	}
	s.mu.Lock()
	delete(s.failures, key)
	s.mu.Unlock()

	return acc, nil
}

const browserSessionCookie = "__Host-rf4-portal"

func (s *Server) setBrowserSession(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: browserSessionCookie, Value: token, Path: "/", Secure: true,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (s *Server) sessionToken(r *http.Request) string {
	if value := r.Header.Get("Authorization"); value != "" {
		token, _ := strings.CutPrefix(value, "Bearer ")
		return token
	}
	if s.launchers != nil && r.TLS != nil {
		if c, err := r.Cookie(browserSessionCookie); err == nil {
			return c.Value
		}
	}
	return ""
}

func (s *Server) sessionFor(token, host string) (session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.sessions[token]
	if ok && !time.Now().Before(value.expires) {
		delete(s.sessions, token)
		ok = false
	}
	return value, ok && (value.host == "" || value.host == host)
}

func (s *Server) identity(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if s.launchers != nil && r.Header.Get("Authorization") == "" && r.Method != "GET" && r.Method != "HEAD" {
		if r.Header.Get("Origin") != "https://"+r.Host {
			fail(w, 403, "请求来源无效")
			return 0, false
		}
	}
	value, ok := s.sessionFor(s.sessionToken(r), remoteHost(r))
	if !ok {
		fail(w, 401, "请重新登录个人中心")
		return 0, false
	}
	return value.uid, true
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.identity(w, r); !ok {
		return
	}
	s.mu.Lock()
	delete(s.sessions, s.sessionToken(r))
	if s.launchers != nil {
		if c, err := r.Cookie(browserSessionCookie); err == nil && c.Value == s.sessionToken(r) {
			s.setBrowserSession(w, "", -1)
		}
	}
	s.mu.Unlock()
	write(w, map[string]any{"ok": true})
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
	write(w, map[string]any{
		"userId": uid, "username": p.Name, "nickname": p.Name, "level": p.Level,
		"experience": p.XP, "stars": p.Stars, "region": p.Region,
		"premium": m.Active, "premiumUntil": until, "goldMinor": p.Gold, "silverMinor": p.Silver,
	})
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
