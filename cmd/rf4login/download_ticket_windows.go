//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lxn/walk"
	ui "github.com/lxn/walk/declarative"

	"rf4server/internal/componentupdate"
	"rf4server/internal/launcherauth"
)

type downloadTicket struct {
	Origin string `json:"origin"`
	Token  string `json:"token"`
}

// The downloader passes only origin-scoped Basic credentials to its HTTPS
// transport. Request URLs and normal launcher logs never contain the ticket.
type downloadAuth struct {
	base     http.RoundTripper
	path     string
	owner    *walk.MainWindow
	portal   *http.Client
	progress func(string)

	mu     sync.Mutex
	ticket *downloadTicket
	grant  launcherauth.Grant
}

func (a *downloadAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	origin, err := componentupdate.HTTPSURL(req.URL.String())
	if err != nil {
		return nil, err
	}
	host := strings.ToLower(origin.Host)
	send := func(basic, bearer string) (*http.Response, error) {
		request := req.Clone(req.Context())
		request.Header.Del("Authorization")
		if bearer != "" {
			request.Header.Set("Authorization", "Bearer "+bearer)
		} else if basic != "" {
			request.SetBasicAuth("rf4", basic)
		}
		return a.base.RoundTrip(request)
	}
	if a.grant.Origin == host && a.grant.Expires > time.Now().Add(15*time.Second).Unix() {
		return send("", a.grant.Ticket)
	}
	resp, err := send("", "")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	for _, value := range resp.Header.Values("WWW-Authenticate") {
		if value == launcherauth.Challenge && a.portal != nil {
			_ = resp.Body.Close()
			grant, err := a.accountTicket(req.Context(), host)
			if err != nil {
				return nil, err
			}
			a.grant = grant
			return send("", grant.Ticket)
		}
	}
	if a.ticket == nil {
		a.ticket = &downloadTicket{}
		loadDownloadCredential(a.path, a.ticket)
	}
	if a.ticket.Origin == host && validDownloadTicket(a.ticket.Token) {
		_ = resp.Body.Close()
		resp, err = send(a.ticket.Token, "")
	}
	if err != nil || resp.StatusCode != http.StatusUnauthorized ||
		resp.Header.Get("WWW-Authenticate") != componentupdate.DownloadChallenge {
		return resp, err
	}
	_ = resp.Body.Close()
	newToken, err := a.prompt(req.Context(), host)
	if err != nil {
		return nil, err
	}
	resp, err = send(newToken, "")
	if err == nil && resp.StatusCode == http.StatusOK {
		a.ticket = &downloadTicket{Origin: host, Token: newToken}
		saveDownloadCredential(a.path, a.ticket)
	}
	return resp, err
}

func validDownloadTicket(raw string) bool {
	if len(raw) != 43 {
		return false
	}
	token, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	return err == nil && len(token) == 32
}

func loadDownloadCredential(path string, out any) {
	if encrypted, err := os.ReadFile(path); err == nil && len(encrypted) <= 4096 {
		if plain, err := (dpapiProtector{}).Unprotect(encrypted); err == nil {
			_ = json.Unmarshal(plain, out)
		}
	}
}

func saveDownloadCredential(path string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		return
	}
	encrypted, err := (dpapiProtector{}).Protect(data)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".download-ticket-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(encrypted)
	if errors.Join(writeErr, tmp.Close()) == nil {
		_ = os.Rename(tmp.Name(), path)
	}
}

func (a *downloadAuth) prompt(ctx context.Context, host string) (string, error) {
	if a.owner == nil {
		return "", errors.New("下载站需要访问口令")
	}
	type response struct {
		token string
		err   error
	}
	reply := make(chan response, 1)
	a.owner.Synchronize(func() {
		if ctx.Err() != nil {
			return
		}
		var dialog *walk.Dialog
		var input *walk.LineEdit
		var hint *walk.TextLabel
		var ok, cancel *walk.PushButton
		var token string
		err := (ui.Dialog{
			AssignTo: &dialog, Title: "RF4 下载验证", FixedSize: true,
			Font:   ui.Font{Family: "Microsoft YaHei UI", PointSize: 10},
			Layout: ui.VBox{}, Size: ui.Size{Width: 410, Height: 160},
			DefaultButton: &ok, CancelButton: &cancel,
			Children: []ui.Widget{
				ui.TextLabel{AssignTo: &hint, Text: "请输入管理员提供的下载口令。", NoPrefix: true},
				ui.TextLabel{Text: host, NoPrefix: true},
				ui.LineEdit{AssignTo: &input, PasswordMode: true, MaxLength: 128},
				ui.Composite{Layout: ui.HBox{}, Children: []ui.Widget{
					ui.HSpacer{},
					ui.PushButton{AssignTo: &ok, Text: "继续", OnClicked: func() {
						token = strings.TrimSpace(input.Text())
						if !validDownloadTicket(token) {
							_ = hint.SetText("口令格式有误，请粘贴完整的下载口令。")
							return
						}
						dialog.Accept()
					}},
					ui.PushButton{AssignTo: &cancel, Text: "取消", OnClicked: func() { dialog.Cancel() }},
				}},
			},
		}).Create(a.owner)
		if err != nil {
			reply <- response{err: err}
			return
		}
		if dialog.Run() != walk.DlgCmdOK {
			reply <- response{err: errors.New("已取消下载验证")}
			return
		}
		reply <- response{token: token}
	})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-reply:
		return result.token, result.err
	}
}
