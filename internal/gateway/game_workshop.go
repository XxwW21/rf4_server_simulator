package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"rf4server/internal/store"
)

// SetWorkshopUpstream connects the public TLS request to the game process on this host.
func (s *LoginServer) SetWorkshopUpstream(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("工坊服务地址: %w", err)
	}
	if host != "" && host != "localhost" {
		ip, err := netip.ParseAddr(host)
		if err != nil || (!ip.IsLoopback() && !ip.IsUnspecified()) {
			return fmt.Errorf("工坊需要本机游戏服务地址")
		}
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil || p == 0 {
		return fmt.Errorf("工坊服务端口无效")
	}
	loopback := "127.0.0.1"
	if host == "::" || host == "::1" {
		loopback = "::1"
	}
	base := "http://" + net.JoinHostPort(loopback, port)
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	s.workshop = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/game-workshop/quote" && r.URL.Path != "/game-workshop/confirm") {
			http.NotFound(w, r)
			return
		}
		secret := r.Header.Get(store.GameStoreSessionHeader)
		if r.TLS == nil || !s.cfg.NativeGameLogin || !store.ValidGameStoreSecret(secret) {
			http.Error(w, "请使用最新版启动器登录游戏", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			http.Error(w, "强化请求无效", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		out, err := http.NewRequestWithContext(ctx, http.MethodPost, base+r.URL.Path, bytes.NewReader(body))
		if err != nil {
			http.Error(w, "工坊暂时不可用", http.StatusServiceUnavailable)
			return
		}
		out.Header.Set("Content-Type", "application/json")
		out.Header.Set(store.GameStoreSessionHeader, secret)
		reply, err := client.Do(out)
		if err != nil {
			http.Error(w, "工坊暂时不可用", http.StatusServiceUnavailable)
			return
		}
		defer reply.Body.Close()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", reply.Header.Get("Content-Type"))
		w.WriteHeader(reply.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(reply.Body, 8192))
	})
	return nil
}
