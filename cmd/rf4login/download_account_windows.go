//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"rf4server/internal/launcherauth"
)

func (a *downloadAuth) accountTicket(ctx context.Context, origin string) (launcherauth.Grant, error) {
	var grant launcherauth.Grant
	statePath := filepath.Join(filepath.Dir(a.path), "download-device.dat")
	var stored struct{ Secret string }
	loadDownloadCredential(statePath, &stored)
	if launcherauth.ValidID(stored.Secret) {
		status, err := a.gatewayRequest(ctx, "ticket", stored.Secret, nil, &grant)
		if err != nil {
			return grant, err
		}
		if status == http.StatusOK {
			return grant, checkDownloadGrant(grant, origin)
		}
		if status != http.StatusUnauthorized {
			return grant, fmt.Errorf("获取下载授权失败（HTTP %d）", status)
		}
	}
	secret, err := launcherauth.RandomID()
	if err != nil {
		return grant, err
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "Windows 启动器"
	}
	proof := launcherauth.Proof(secret)
	var pairing struct {
		URL  string `json:"authorize_url"`
		Code string `json:"code"`
	}
	status, err := a.gatewayRequest(ctx, "pair", "", map[string]string{"id": proof, "label": host}, &pairing)
	if err != nil {
		return grant, err
	}
	browser, urlErr := url.Parse(pairing.URL)
	if status != http.StatusOK || urlErr != nil || browser.Scheme != "https" || browser.Host == "" ||
		browser.Path != "/portal/" || browser.User != nil || browser.RawQuery != "" ||
		!strings.HasPrefix(browser.Fragment, "launcher=") || pairing.Code != proof[:8] {
		return grant, errors.New("网关返回的浏览器授权地址无效")
	}
	if a.progress != nil {
		a.progress("请在浏览器确认此设备，识别码 " + pairing.Code)
	}
	address, err := windows.UTF16PtrFromString(browser.String())
	if err != nil {
		return grant, err
	}
	if err := windows.ShellExecute(0, nil, address, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return grant, fmt.Errorf("打开个人中心：%w", err)
	}

	pairCtx, cancel := context.WithTimeout(ctx, launcherauth.PairLife)
	defer cancel()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-pairCtx.Done():
			return grant, errors.New("设备授权等待结束，请重新启动并在浏览器确认")
		case <-ticker.C:
		}
		status, err = a.gatewayRequest(pairCtx, "ticket", secret, nil, &grant)
		if err != nil {
			return grant, err
		}
		switch status {
		case http.StatusUnauthorized:
			continue
		case http.StatusOK:
			if err := checkDownloadGrant(grant, origin); err != nil {
				return grant, err
			}
			stored.Secret = secret
			saveDownloadCredential(statePath, stored)
			return grant, nil
		default:
			return grant, fmt.Errorf("获取下载授权失败（HTTP %d）", status)
		}
	}
}

func checkDownloadGrant(grant launcherauth.Grant, origin string) error {
	if grant.Origin != origin || grant.Ticket == "" || grant.Expires <= time.Now().Unix() {
		return errors.New("下载票据的站点或有效期无效")
	}
	return nil
}

func (a *downloadAuth) gatewayRequest(ctx context.Context, route, secret string, input, output any) (int, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+upstreamServer+launcherauth.API+route, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	client := *a.portal
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(output); err != nil {
			return 0, err
		}
	}
	return resp.StatusCode, nil
}
