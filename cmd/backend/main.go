package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mangahub/internal/backend"
	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/grpcclient"
	"mangahub/internal/backend/httpapi"
	"mangahub/internal/backend/tcp"
	"mangahub/internal/backend/udp"
	"mangahub/internal/backend/ws"
	"mangahub/internal/config"

	"github.com/gin-gonic/gin"
)

func main() {
	cfg := config.Load()

	store, err := backend.NewStore(cfg.BackendDBPath)
	if err != nil {
		log.Fatalf("[Backend] sqlite error: %v", err)
	}
	defer store.Close()

	jwtMgr := auth.NewManager(cfg.JWTSecret, 24*time.Hour)

	catalogClient, err := grpcclient.NewCatalogClient(cfg.GRPCAddr, cfg.GRPCTimeout)
	if err != nil {
		log.Fatalf("[Backend] grpc client error: %v", err)
	}
	defer catalogClient.Close()

	tcpHub := tcp.NewHub(jwtMgr)
	udpSrv := udp.NewServer(jwtMgr)
	wsHub := ws.NewHub()

	errCh := make(chan error, 3)
	go func() {
		if err := tcpHub.ListenAndServe(cfg.TCPAddr); err != nil {
			errCh <- err
		}
	}()
	go func() {
		if err := udpSrv.ListenAndServe(cfg.UDPAddr); err != nil {
			errCh <- err
		}
	}()

	gin.SetMode(gin.ReleaseMode)
	apiSrv := httpapi.NewServer(store, jwtMgr, catalogClient, tcpHub, udpSrv, wsHub, cfg.AdminToken)
	httpSrv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           apiSrv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("[HTTP+WS] listening on %s", cfg.HTTPAddr)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case <-sigCh:
	case err := <-errCh:
		log.Printf("[Backend] listener error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	wsHub.Close()
	_ = tcpHub.Close()
	_ = udpSrv.Close()
	log.Println("[Backend] shutdown complete")
}
