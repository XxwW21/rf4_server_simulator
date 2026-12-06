//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const fishDisplaySnapshotPath = "/fish-display/snapshot"

func (b *storeBridge) fishDisplay(ctx context.Context, conn net.Conn, deployed *[]string) {
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	type reply struct {
		Status int               `json:"status"`
		Rods   []json.RawMessage `json:"rods,omitempty"`
	}
	result := reply{Status: http.StatusServiceUnavailable}
	defer func() {
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = json.NewEncoder(conn).Encode(result)
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.upstream+fishDisplaySnapshotPath, nil)
	if err != nil {
		return
	}
	if deployed != nil {
		query := req.URL.Query()
		query.Set("deployed", strings.Join(*deployed, ","))
		req.URL.RawQuery = query.Encode()
	}
	req.Header.Set("X-RF4-Store-Session", b.secret)
	res, err := b.client.Do(req)
	if err != nil {
		return
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		result.Status = res.StatusCode
		return
	}
	var snapshot struct {
		Rods []json.RawMessage `json:"rods"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&snapshot); err != nil || snapshot.Rods == nil {
		return
	}
	result.Status, result.Rods = http.StatusOK, snapshot.Rods
}
