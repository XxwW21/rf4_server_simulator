//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"time"
)

func (b *storeBridge) syncPlayerPresence(ctx context.Context, conn net.Conn, pose json.RawMessage, level string, world bool) {
	ctx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+b.upstream+"/player-presence/update", bytes.NewReader(pose))
	if err != nil {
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
		return
	}
	defer response.Body.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	var snapshot json.RawMessage
	switch response.StatusCode {
	case http.StatusOK:
		if json.NewDecoder(io.LimitReader(response.Body, 128<<10)).Decode(&snapshot) != nil {
			return
		}
	case http.StatusNotFound:
		snapshot = json.RawMessage(`{"disabled":true,"peers":[]}`)
	case http.StatusConflict:
		snapshot = json.RawMessage(`{"unavailable":true,"peers":[]}`)
	default:
		snapshot = json.RawMessage(`{"peers":[]}`)
	}
	_ = json.NewEncoder(conn).Encode(snapshot)
}
