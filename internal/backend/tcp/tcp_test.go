package tcp_test

import (
	"bufio"
	"encoding/json"
	"net"
	"testing"
	"time"

	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/tcp"
	"mangahub/internal/models"
)

func reserveTCPPort(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve tcp port: %v", err)
	}
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

func dialAndAuthTCP(t *testing.T, addr, tok, sessionID string) (net.Conn, *bufio.Scanner) {
	t.Helper()
	var conn net.Conn
	var err error
	for i := 0; i < 20; i++ {
		conn, err = net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial tcp %s: %v", addr, err)
	}

	frame, _ := json.Marshal(models.TCPEvent{Type: "auth", Token: tok, SessionID: sessionID})
	if _, err := conn.Write(append(frame, '\n')); err != nil {
		t.Fatalf("write auth: %v", err)
	}

	sc := bufio.NewScanner(conn)
	if !sc.Scan() {
		t.Fatalf("missing auth_ok frame: %v", sc.Err())
	}
	var ack models.TCPEvent
	if err := json.Unmarshal(sc.Bytes(), &ack); err != nil || ack.Type != "auth_ok" {
		t.Fatalf("expected auth_ok, got %s", sc.Text())
	}
	return conn, sc
}

func TestTCPProgressSyncAndIsolation(t *testing.T) {
	mgr := auth.NewManager("tcp-secret", time.Hour)
	hub := tcp.NewHub(mgr)
	addr := reserveTCPPort(t)

	go func() { _ = hub.ListenAndServe(addr) }()
	t.Cleanup(func() { _ = hub.Close() })

	tokAlice, _ := mgr.GenerateToken("usr_alice", "alice")
	tokBob, _ := mgr.GenerateToken("usr_bob", "bob")

	connA, _ := dialAndAuthTCP(t, addr, tokAlice, "sess-A")
	defer connA.Close()
	connB, scB := dialAndAuthTCP(t, addr, tokAlice, "sess-B")
	defer connB.Close()
	connBob, scBob := dialAndAuthTCP(t, addr, tokBob, "sess-Bob")
	defer connBob.Close()

	if hub.ConnectionCount() != 3 {
		t.Fatalf("expected 3 connections, got %d", hub.ConnectionCount())
	}

	delivered := hub.BroadcastProgress("usr_alice", "sess-A", models.TCPEvent{
		Type:    "progress_updated",
		UserID:  "usr_alice",
		MangaID: "one-piece",
		Chapter: 25,
		Version: 2,
	})
	if delivered != 1 {
		t.Fatalf("expected 1 peer notified, got %d", delivered)
	}

	_ = connB.SetReadDeadline(time.Now().Add(time.Second))
	if !scB.Scan() {
		t.Fatalf("sess-B did not receive update: %v", scB.Err())
	}
	var got models.TCPEvent
	if err := json.Unmarshal(scB.Bytes(), &got); err != nil || got.Chapter != 25 || got.Version != 2 {
		t.Fatalf("unexpected TCP payload on sess-B: %+v", got)
	}

	_ = connBob.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if scBob.Scan() {
		t.Fatalf("bob should not receive alice's private event, got %s", scBob.Text())
	}
}
