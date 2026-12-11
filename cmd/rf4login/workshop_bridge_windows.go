//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
)

type workshopBridgeOrder struct {
	Action string `json:"action"`
	ItemID string `json:"itemId"`
	Ticket string `json:"ticket,omitempty"`
}

type workshopBridgeDialog struct {
	Title            string `json:"title"`
	Detail           string `json:"detail"`
	Error            bool   `json:"error,omitempty"`
	Confirm          bool   `json:"confirm,omitempty"`
	Ticket           string `json:"ticket,omitempty"`
	ReturnToWorkshop bool   `json:"returnToWorkshop,omitempty"`
}

func (b *storeBridge) workshopRequest(ctx context.Context, conn net.Conn, order *workshopBridgeOrder) {
	fallback := workshopBridgeDialog{Title: "无法强化", Detail: "工坊暂时不可用，请重新打开工坊。", Error: true}
	req := struct {
		ItemID string `json:"itemId"`
		Ticket string `json:"ticket,omitempty"`
	}{order.ItemID, order.Ticket}
	var dialog workshopBridgeDialog
	if (order.Action != "quote" && order.Action != "confirm") || len(order.ItemID) > 100 || len(order.Ticket) > 2048 {
		dialog = fallback
	} else if payload, err := json.Marshal(req); err != nil {
		dialog = fallback
	} else {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+b.upstream+"/game-workshop/"+order.Action, bytes.NewReader(payload))
		if err == nil {
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-RF4-Store-Session", b.secret)
			var reply *http.Response
			reply, err = b.client.Do(request)
			if err == nil {
				defer reply.Body.Close()
				err = json.NewDecoder(io.LimitReader(reply.Body, 8192)).Decode(&dialog)
			}
		}
		if err != nil || dialog.Title == "" {
			dialog = fallback
		}
	}
	_ = json.NewEncoder(conn).Encode(dialog)
}
