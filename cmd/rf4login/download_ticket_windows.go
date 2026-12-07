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

	"github.com/lxn/walk"
	ui "github.com/lxn/walk/declarative"

	"rf4server/internal/componentupdate"
)

type downloadTicket struct {
	Origin string `json:"origin"`
	Token  string `json:"token"`
}

// The downloader passes only origin-scoped Basic credentials to its HTTPS
// transport. Request URLs and normal launcher logs never contain the ticket.
type downloadAuth struct {
	base  http.RoundTripper
	path  string
	owner *walk.MainWindow

	mu     sync.Mutex
	ticket *downloadTicket
}

func (a *downloadAuth) RoundTrip(req *http.Request) (*http.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	origin, err := componentupdate.HTTPSURL(req.URL.String())
	if err != nil {
		return nil, err
	}
	host := strings.ToLower(origin.Host)
	if a.ticket == nil {
		a.ticket = &downloadTicket{}
		if encrypted, err := os.ReadFile(a.path); err == nil && len(encrypted) <= 4096 {
			if plain, err := (dpapiProtector{}).Unprotect(encrypted); err == nil {
				_ = json.Unmarshal(plain, a.ticket)
			}
		}
	}
	do := func(token string) (*http.Response, error) {
		request := req.Clone(req.Context())
		request.Header.Del("Authorization")
		if token != "" {
			request.SetBasicAuth("rf4", token)
		}
		return a.base.RoundTrip(request)
	}
	token := ""
	if a.ticket.Origin == host && validDownloadTicket(a.ticket.Token) {
		token = a.ticket.Token
	}
	resp, err := do(token)
	if err != nil || resp.StatusCode != http.StatusUnauthorized ||
		resp.Header.Get("WWW-Authenticate") != componentupdate.DownloadChallenge {
		return resp, err
	}
	_ = resp.Body.Close()
	newToken, err := a.prompt(req.Context(), host)
	if err != nil {
		return nil, err
	}
	resp, err = do(newToken)
	if err == nil && resp.StatusCode == http.StatusOK {
		a.ticket = &downloadTicket{Origin: host, Token: newToken}
		a.saveTicket()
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

func (a *downloadAuth) saveTicket() {
	data, err := json.Marshal(a.ticket)
	if err != nil {
		return
	}
	encrypted, err := (dpapiProtector{}).Protect(data)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(a.path), ".download-ticket-*")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(encrypted)
	if errors.Join(writeErr, tmp.Close()) == nil {
		_ = os.Rename(tmp.Name(), a.path)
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
