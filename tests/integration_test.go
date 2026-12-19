package tests

import (
	"context"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mangahub/internal/backend"
	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/grpcclient"
	"mangahub/internal/backend/httpapi"
	"mangahub/internal/backend/tcp"
	"mangahub/internal/backend/udp"
	"mangahub/internal/backend/ws"
	"mangahub/internal/catalog"
	"mangahub/internal/config"
	"mangahub/internal/models"
	"mangahub/internal/tui"
	"mangahub/proto/catalogpb"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
)

func freePort(t *testing.T, network string) string {
	t.Helper()
	if network == "udp4" {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			t.Fatalf("free udp port: %v", err)
		}
		addr := c.LocalAddr().String()
		_ = c.Close()
		return addr
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("free tcp port: %v", err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func TestEndToEndAndRestartPersistence(t *testing.T) {
	gin.SetMode(gin.TestMode)
	tmp := t.TempDir()
	catDB := filepath.Join(tmp, "catalog.db")
	beDB := filepath.Join(tmp, "backend.db")
	seedPath := filepath.Join("..", "data", "manga_seed.json")

	catStore, err := catalog.NewStore(catDB)
	if err != nil {
		t.Fatalf("catalog store: %v", err)
	}
	if _, err := catStore.SeedIfEmpty(context.Background(), seedPath); err != nil {
		t.Fatalf("seed: %v", err)
	}

	grpcLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("grpc listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(grpcSrv, catalog.NewServer(catStore))
	go func() { _ = grpcSrv.Serve(grpcLis) }()

	beStore, err := backend.NewStore(beDB)
	if err != nil {
		t.Fatalf("backend store: %v", err)
	}

	mgr := auth.NewManager("integration-secret", time.Hour)
	catClient, err := grpcclient.NewCatalogClient(grpcLis.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatalf("grpc client: %v", err)
	}

	tcpAddr := freePort(t, "tcp")
	udpAddr := freePort(t, "udp4")
	tcpHub := tcp.NewHub(mgr)
	udpSrv := udp.NewServer(mgr)
	wsHub := ws.NewHub()

	go func() { _ = tcpHub.ListenAndServe(tcpAddr) }()
	go func() { _ = udpSrv.ListenAndServe(udpAddr) }()

	apiSrv := httpapi.NewServer(beStore, mgr, catClient, tcpHub, udpSrv, wsHub, "admin-tok")
	httpSrv := httptest.NewServer(apiSrv.Router())

	time.Sleep(80 * time.Millisecond)

	cfg := config.Config{
		BackendURL: httpSrv.URL,
		TCPAddr:    tcpAddr,
		UDPAddr:    udpAddr,
		WSURL:      "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/ws",
		AdminToken: "admin-tok",
	}

	tuiA := tui.NewClient(cfg, "tui-A")
	tuiB := tui.NewClient(cfg, "tui-B")

	reg, err := tuiA.Register("alice", "password123")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	tuiA.SetSession(reg.Token, reg.User)

	logB, err := tuiB.Login("alice", "password123")
	if err != nil {
		t.Fatalf("login B: %v", err)
	}
	tuiB.SetSession(logB.Token, logB.User)

	if _, err := tuiA.AddToLibrary("one-piece", models.StatusReading, 10); err != nil {
		t.Fatalf("add library: %v", err)
	}
	tcpCh := make(chan models.TCPEvent, 1)
	tuiB.OnTCPProgress = func(evt models.TCPEvent) { tcpCh <- evt }

	if err := tuiA.ConnectTCP(); err != nil {
		t.Fatalf("tuiA TCP: %v", err)
	}
	if err := tuiB.ConnectTCP(); err != nil {
		t.Fatalf("tuiB TCP: %v", err)
	}
	if _, _, err := tuiA.UpdateProgress("one-piece", 42, models.StatusReading); err != nil {
		t.Fatalf("UpdateProgress: %v", err)
	}
	select {
	case evt := <-tcpCh:
		if evt.Chapter != 42 || evt.Version != 2 {
			t.Fatalf("unexpected TCP event: %+v", evt)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting TCP push")
	}

	udpCh := make(chan models.UDPEvent, 1)
	tuiB.OnUDPNotification = func(evt models.UDPEvent) { udpCh <- evt }
	if err := tuiB.SubscribeUDP(); err != nil {
		t.Fatalf("SubscribeUDP: %v", err)
	}
	if _, _, err := tuiA.TriggerAdminRelease("one-piece", 0, "admin-tok"); err != nil {
		t.Fatalf("TriggerAdminRelease: %v", err)
	}
	select {
	case alert := <-udpCh:
		if alert.Chapter != 1121 {
			t.Fatalf("expected ch 1121, got %+v", alert)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting UDP alert")
	}

	wsCh := make(chan models.WSMessage, 4)
	tuiB.OnWSMessage = func(m models.WSMessage) {
		if m.Type == "chat" {
			wsCh <- m
		}
	}
	if err := tuiA.ConnectWS("general"); err != nil {
		t.Fatalf("tuiA WS: %v", err)
	}
	if err := tuiB.ConnectWS("general"); err != nil {
		t.Fatalf("tuiB WS: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if err := tuiA.SendChat("hello from integration"); err != nil {
		t.Fatalf("SendChat: %v", err)
	}
	select {
	case m := <-wsCh:
		if m.Text != "hello from integration" {
			t.Fatalf("unexpected chat msg: %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting WS chat")
	}

	tuiA.CloseAll()
	tuiB.CloseAll()
	httpSrv.Close()
	wsHub.Close()
	_ = tcpHub.Close()
	_ = udpSrv.Close()
	_ = catClient.Close()
	grpcSrv.Stop()
	_ = beStore.Close()
	_ = catStore.Close()

	catStore2, err := catalog.NewStore(catDB)
	if err != nil {
		t.Fatalf("reopen catalog: %v", err)
	}
	defer catStore2.Close()
	beStore2, err := backend.NewStore(beDB)
	if err != nil {
		t.Fatalf("reopen backend: %v", err)
	}
	defer beStore2.Close()

	m, err := catStore2.GetManga(context.Background(), "one-piece")
	if err != nil || m.TotalChapters != 1121 {
		t.Fatalf("expected persisted chapter 1121 after restart, got %+v err=%v", m, err)
	}
	entries, err := beStore2.ListLibrary(context.Background(), reg.User.ID)
	if err != nil || len(entries) != 1 || entries[0].CurrentChapter != 42 || entries[0].Version != 2 {
		t.Fatalf("expected persisted library entry after restart, got %+v err=%v", entries, err)
	}
}
