package portal

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"rf4server/internal/componentupdate"
	"rf4server/internal/launcherauth"
)

type launcherAccess struct {
	key          ed25519.PrivateKey
	origin, path string
	portal       *url.URL
}

func (s *Server) ConfigureLauncher(keyFile, manifest, filename, portalURL string) error {
	if s.resolve != nil {
		return errors.New("launcher authorization requires account-only portal")
	}
	feed, err := componentupdate.HTTPSURL(manifest)
	if err != nil {
		return err
	}
	browser, err := componentupdate.HTTPSURL(portalURL)
	if err != nil || browser.Path != "/portal/" || strings.EqualFold(browser.Host, feed.Host) {
		return errors.New("launcher authorization requires a separate HTTPS portal URL ending in /portal/")
	}
	path := "/launchers/" + filename
	if !launcherauth.LauncherPath.MatchString(path) {
		return errors.New("invalid launcher file name")
	}
	seed, err := launcherauth.ReadKey(keyFile)
	if err != nil {
		return err
	}
	s.launchers = &launcherAccess{key: ed25519.NewKeyFromSeed(seed), origin: strings.ToLower(feed.Host), path: path, portal: browser}
	s.mux.HandleFunc("POST "+launcherauth.API+"pair", s.launcherPair)
	s.mux.HandleFunc("POST "+launcherauth.API+"approve", s.launcherApprove)
	s.mux.HandleFunc("POST "+launcherauth.API+"ticket", s.launcherTicket)
	s.mux.HandleFunc("POST "+launcherauth.API+"download", s.launcherDownload)
	s.mux.HandleFunc("GET "+launcherauth.API+"devices", s.launcherDevices)
	s.mux.HandleFunc("DELETE "+launcherauth.API+"devices/{id}", s.launcherRevoke)
	return nil
}

func launcherJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(out) != nil {
		fail(w, http.StatusBadRequest, "授权请求格式无效")
		return false
	}
	return true
}

func (s *Server) launcherPair(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID, Label string
	}
	if !launcherJSON(w, r, &body) {
		return
	}
	body.Label = strings.TrimSpace(body.Label)
	if !launcherauth.ValidID(body.ID) || len(body.Label) == 0 || len(body.Label) > 144 ||
		strings.IndexFunc(body.Label, unicode.IsControl) >= 0 {
		fail(w, 400, "设备信息无效")
		return
	}
	claims := launcherauth.Claims{Kind: launcherauth.Pair, Audience: strings.ToLower(s.launchers.portal.Host),
		ID: body.ID, Label: body.Label, Until: time.Now().Add(launcherauth.PairLife).Unix()}
	pair, err := launcherauth.Seal(s.launchers.key, claims)
	if err != nil {
		fail(w, 500, "暂时无法创建授权")
		return
	}
	browser := *s.launchers.portal
	browser.Fragment = "launcher=" + pair
	write(w, map[string]string{"authorize_url": browser.String(), "code": body.ID[:8]})
}

func (s *Server) launcherApprove(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var body struct{ Pair string }
	if !launcherJSON(w, r, &body) {
		return
	}
	now := time.Now()
	pub := s.launchers.key.Public().(ed25519.PublicKey)
	claims, err := launcherauth.Open(pub, body.Pair, launcherauth.Pair, strings.ToLower(r.Host), now)
	if err != nil || !launcherauth.ValidID(claims.ID) || claims.Label == "" {
		fail(w, 400, "授权链接失效，请从启动器重新打开")
		return
	}
	inserted, err := s.db.ApproveLauncherDevice(r.Context(), uid, claims.ID, claims.Label, now.Unix(), now.Add(launcherauth.DeviceLife).Unix())
	if err != nil {
		fail(w, 500, "暂时无法保存设备授权")
		return
	}
	if !inserted {
		fail(w, 409, "设备已经处理、已达五台上限，或账号不可用")
		return
	}
	write(w, map[string]bool{"ok": true})
}

func (s *Server) launcherTicket(w http.ResponseWriter, r *http.Request) {
	secret, has := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	proof := launcherauth.Proof(secret)
	if !has || proof == "" {
		fail(w, 401, "设备需要授权")
		return
	}
	now := time.Now()
	accountID, until, err := s.db.ActiveLauncherDevice(r.Context(), proof, now.Unix())
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 401, "设备需要授权")
		return
	}
	if err != nil {
		fail(w, 500, "暂时无法读取设备授权")
		return
	}
	expires := min(now.Add(launcherauth.FileLife).Unix(), until)
	s.writeLauncherGrant(w, launcherauth.Claims{Kind: launcherauth.Files, AccountID: accountID, Until: expires})
}

func (s *Server) launcherDownload(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	accountID, err := s.db.ActiveLauncherAccount(r.Context(), uid)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 403, "账号暂不可下载")
		return
	}
	if err != nil {
		fail(w, 500, "暂时无法确认账号状态")
		return
	}
	nonce, err := launcherauth.RandomID()
	if err != nil {
		fail(w, 500, "暂时无法签发下载授权")
		return
	}
	s.writeLauncherGrant(w, launcherauth.Claims{Kind: launcherauth.Web, AccountID: accountID, ID: nonce,
		Path: s.launchers.path, Until: time.Now().Add(launcherauth.WebLife).Unix()})
}

func (s *Server) writeLauncherGrant(w http.ResponseWriter, claims launcherauth.Claims) {
	claims.Audience = s.launchers.origin
	ticket, err := launcherauth.Seal(s.launchers.key, claims)
	if err != nil {
		fail(w, 500, "暂时无法签发下载授权")
		return
	}
	write(w, launcherauth.Grant{
		Origin: s.launchers.origin, Path: claims.Path, Ticket: ticket, Expires: claims.Until,
	})
}

func (s *Server) launcherDevices(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	devices, err := s.db.LauncherDevices(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "暂时无法读取设备")
		return
	}
	write(w, devices)
}

func (s *Server) launcherRevoke(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !launcherauth.ValidID(id) {
		fail(w, 400, "设备标识无效")
		return
	}
	if err := s.db.RevokeLauncherDevice(r.Context(), uid, id); err != nil {
		fail(w, 500, "暂时无法撤销设备")
		return
	}
	write(w, map[string]bool{"ok": true})
}
