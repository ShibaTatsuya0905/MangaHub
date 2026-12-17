package ws_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mangahub/internal/backend/ws"
	"mangahub/internal/models"

	"github.com/gorilla/websocket"
)

func dialTestWS(t *testing.T, baseURL, user, room string) *websocket.Conn {
	t.Helper()
	u := "ws" + strings.TrimPrefix(baseURL, "http") + "?user=" + user + "&room=" + room
	conn, _, err := websocket.DefaultDialer.Dial(u, nil)
	if err != nil {
		t.Fatalf("dial ws (%s): %v", user, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func readUntilType(t *testing.T, conn *websocket.Conn, wantType string) (models.WSMessage, bool) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	for {
		var msg models.WSMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return models.WSMessage{}, false
		}
		if msg.Type == wantType {
			return msg, true
		}
	}
}

func TestWebSocketRoomIsolationAndDisconnect(t *testing.T) {
	hub := ws.NewHub()
	defer hub.Close()

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		hub.ServeClient(conn, r.URL.Query().Get("user"), r.URL.Query().Get("room"))
	}))
	defer srv.Close()

	alice := dialTestWS(t, srv.URL, "alice", "general")
	bob := dialTestWS(t, srv.URL, "bob", "general")
	charlie := dialTestWS(t, srv.URL, "charlie", "one-piece")

	if _, ok := readUntilType(t, alice, "joined"); !ok {
		t.Fatal("alice missed joined")
	}
	if _, ok := readUntilType(t, bob, "joined"); !ok {
		t.Fatal("bob missed joined")
	}
	if _, ok := readUntilType(t, charlie, "joined"); !ok {
		t.Fatal("charlie missed joined")
	}

	if err := alice.WriteJSON(models.WSMessage{Type: "chat", Room: "general", Text: "hello general"}); err != nil {
		t.Fatalf("alice write: %v", err)
	}
	got, ok := readUntilType(t, bob, "chat")
	if !ok || got.Text != "hello general" || got.Username != "alice" {
		t.Fatalf("bob expected alice chat, got %+v ok=%v", got, ok)
	}

	_ = charlie.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
	for {
		var m models.WSMessage
		if err := charlie.ReadJSON(&m); err != nil {
			break
		}
		if m.Type == "chat" {
			t.Fatalf("charlie in #one-piece leaked chat from #general: %+v", m)
		}
	}

	_ = bob.Close()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && hub.ClientCount() != 2 {
		time.Sleep(20 * time.Millisecond)
	}
	if hub.ClientCount() != 2 {
		t.Fatalf("expected 2 clients after bob disconnect, got %d", hub.ClientCount())
	}
}
