//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

func (b *storeBridge) syncPlayerPresence(ctx context.Context, conn net.Conn, pose json.RawMessage, level string, world bool) {
	ctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	write := func(snapshot any) {
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = json.NewEncoder(conn).Encode(snapshot)
	}
	fail := func(reason string) { write(map[string]string{"syncError": reason}) }
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+b.upstream+"/player-presence/update", bytes.NewReader(pose))
	if err != nil {
		fail("联机网关请求无法创建")
		return
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-RF4-Store-Session", b.secret)
	if level != "" {
		request.Header.Set("X-RF4-Presence-Level", level)
	}
	if world {
		request.Header.Set("X-RF4-Presence-World", "1")
	}
	response, err := b.client.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			fail("联机网关响应超时")
		} else {
			fail("联机网关连接失败")
		}
		return
	}
	defer response.Body.Close()
	var snapshot json.RawMessage
	switch response.StatusCode {
	case http.StatusOK:
		if json.NewDecoder(io.LimitReader(response.Body, 128<<10)).Decode(&snapshot) != nil {
			fail("联机网关返回无效或不完整的快照")
			return
		}
	case http.StatusNotFound:
		snapshot = json.RawMessage(`{"disabled":true,"peers":[]}`)
	case http.StatusConflict:
		snapshot = json.RawMessage(`{"unavailable":true,"peers":[]}`)
	default:
		fail(fmt.Sprintf("联机网关返回 HTTP %d", response.StatusCode))
		return
	}
	write(snapshot)
}
