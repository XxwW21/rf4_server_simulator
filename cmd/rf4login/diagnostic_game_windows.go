//go:build windows && rf4logindiag

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/gameserver"
	"rf4server/internal/gateway"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

func startDiagnosticGame(db *store.DB, storage gateway.Store, cfg config.Gateway, uid int64, report *log.Logger) (string, func(), error) {
	logger := logging.Discard()
	tunnel, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	var secret [32]byte
	rand.Read(secret[:])
	cfg.Tunnel = config.Tunnel{Addr: tunnel.Addr().String(), PSK: hex.EncodeToString(secret[:])}
	cfg.RealtimeAddr = "127.0.0.1:0"
	cfg.MaxConns = 8
	cfg.AckClientFrames = true
	cfg.TransportKeepaliveSec = 5
	game := gameserver.NewServer(config.Game{Tunnel: cfg.Tunnel, DefaultUserid: uid, KeepaliveIntervalSec: 5}, logger, nil)
	game.SetDB(db)
	if err := game.EnsurePlayer(context.Background(), uid); err != nil {
		tunnel.Close()
		return "", nil, fmt.Errorf("初始化隔离测试玩家: %w", err)
	}
	manager := gateway.NewTunnelManager(cfg.Tunnel.Addr, cfg.Tunnel.PSK, logger, nil, nil)
	realtime := gateway.NewRealtimeServer(cfg, storage, logger, manager, nil)
	manager.SetGateway(realtime)
	if err := realtime.Listen(); err != nil {
		tunnel.Close()
		manager.Close()
		return "", nil, err
	}

	stopped := make(chan struct{})
	go func() { _ = game.Serve(tunnel) }()
	go func() { _ = realtime.Serve() }()
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopped:
				return
			case <-ticker.C:
				if game.SessionCount() > 0 {
					report.Print("realtime=game_session_open")
					return
				}
			}
		}
	}()
	return realtime.RealAddr(), func() {
		close(stopped)
		_ = realtime.Close()
		manager.Close()
		game.CloseAll()
		_ = tunnel.Close()
	}, nil
}
