//go:build windows && !rf4logindiag && !rf4loginenroll

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFishDisplayBridgeRequiresGatewayAuthorization(t *testing.T) {
	for _, tt := range []struct {
		name string
		code int
		body string
		want string
	}{
		{"member", 200, "{\"rods\":[{\"slot\":1,\"fish\":[{\"grade\":4}]}]}", "{\"status\":200,\"rods\":[{\"slot\":1,\"fish\":[{\"grade\":4}]}]}\n"},
		{"empty", 200, "{\"rods\":[]}", "{\"status\":200}\n"},
		{"unauthorized", 401, "{\"rods\":[{\"slot\":1}]}", "{\"status\":401}\n"},
		{"expired", 403, "{\"rods\":[{\"slot\":1}]}", "{\"status\":403}\n"},
		{"invalid snapshot", 200, "{\"rods\":null}", "{\"status\":503}\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != fishDisplaySnapshotPath || r.Method != http.MethodGet ||
					r.Header.Get("X-RF4-Store-Session") != "game-session" {
					t.Error("gateway request was missing the game session or fish display route")
				}
				rods, sent := r.URL.Query()["deployed"]
				if !sent || len(rods) != 1 || rods[0] != strings.Repeat("a", 32) {
					t.Errorf("gateway did not receive the currently deployed rod: %v", rods)
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer upstream.Close()
			b := &storeBridge{
				key: "local-key", secret: "game-session", client: upstream.Client(),
				upstream: strings.TrimPrefix(upstream.URL, "https://"),
			}
			for _, key := range []string{"invalid", b.key} {
				launcher, game := net.Pipe()
				_ = game.SetDeadline(time.Now().Add(3 * time.Second))
				go b.handle(t.Context(), launcher)
				event := map[string]any{"key": key, "fishDisplay": true, "fishDisplayRods": []string{strings.Repeat("a", 32)}}
				if err := json.NewEncoder(game).Encode(event); err != nil {
					_ = game.Close()
					t.Fatal(err)
				}
				var reply json.RawMessage
				err := json.NewDecoder(game).Decode(&reply)
				_ = game.Close()
				if key != b.key {
					if err == nil {
						t.Fatal("invalid game process key received a reply")
					}
				} else if err != nil || string(reply)+"\n" != tt.want {
					t.Fatalf("reply %s (%v), want %s", reply, err, tt.want)
				}
			}
		})
	}
}
