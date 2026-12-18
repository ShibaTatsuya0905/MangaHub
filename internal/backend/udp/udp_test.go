package udp_test

import (
	"encoding/json"
	"net"
	"testing"
	"time"

	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/udp"
	"mangahub/internal/models"
)

func reserveUDPPort(t *testing.T) string {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("reserve udp port: %v", err)
	}
	addr := conn.LocalAddr().String()
	_ = conn.Close()
	return addr
}

func waitUDPServerReady(t *testing.T, serverAddr string) *net.UDPAddr {
	t.Helper()
	remote, err := net.ResolveUDPAddr("udp4", serverAddr)
	if err != nil {
		t.Fatalf("resolve udp: %v", err)
	}
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("probe udp: %v", err)
	}
	defer probe.Close()

	buf := make([]byte, 1024)
	for i := 0; i < 20; i++ {
		_, _ = probe.WriteToUDP([]byte(`{"type":"ping"}`), remote)
		_ = probe.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		if _, _, err := probe.ReadFromUDP(buf); err == nil {
			return remote
		}
	}
	t.Fatalf("udp server at %s did not become ready", serverAddr)
	return nil
}

func subscribeUDP(t *testing.T, remote *net.UDPAddr, tok string) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen client udp: %v", err)
	}
	sub, _ := json.Marshal(models.UDPEvent{Type: "subscribe", Token: tok})
	if _, err := conn.WriteToUDP(sub, remote); err != nil {
		t.Fatalf("send subscribe: %v", err)
	}
	buf := make([]byte, 2048)
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("read subscribe ack: %v", err)
	}
	var ack models.UDPEvent
	if err := json.Unmarshal(buf[:n], &ack); err != nil || ack.Type != "subscribed" {
		t.Fatalf("expected subscribed ack, got %s", string(buf[:n]))
	}
	return conn
}

func TestUDPBroadcastAndUnavailableReceiver(t *testing.T) {
	mgr := auth.NewManager("udp-secret", time.Hour)
	srv := udp.NewServer(mgr)
	addr := reserveUDPPort(t)

	go func() { _ = srv.ListenAndServe(addr) }()
	t.Cleanup(func() { _ = srv.Close() })

	remote := waitUDPServerReady(t, addr)
	tok1, _ := mgr.GenerateToken("u1", "alice")
	tok2, _ := mgr.GenerateToken("u2", "bob")

	sub1 := subscribeUDP(t, remote, tok1)
	defer sub1.Close()
	sub2 := subscribeUDP(t, remote, tok2)
	_ = sub2.Close() // Mô phỏng receiver bị ngắt trước khi nhận tin

	unsub, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen unsub udp: %v", err)
	}
	defer unsub.Close()

	if srv.SubscriberCount() != 2 {
		t.Fatalf("expected 2 subscribers, got %d", srv.SubscriberCount())
	}

	srv.BroadcastNewChapter(models.UDPEvent{
		Type:    "new_chapter",
		MangaID: "one-piece",
		Chapter: 1121,
		Message: "One Piece Ch.1121",
	})

	buf := make([]byte, 2048)
	_ = sub1.SetReadDeadline(time.Now().Add(time.Second))
	n, _, err := sub1.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("sub1 did not receive broadcast: %v", err)
	}
	var got models.UDPEvent
	if err := json.Unmarshal(buf[:n], &got); err != nil || got.Chapter != 1121 {
		t.Fatalf("unexpected UDP event: %+v", got)
	}

	_ = unsub.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, _, err := unsub.ReadFromUDP(buf); err == nil {
		t.Fatal("unsubscribed client should not receive UDP alert")
	}
}
