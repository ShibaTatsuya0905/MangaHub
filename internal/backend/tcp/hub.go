package tcp

import (
	"bufio"
	"encoding/json"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"mangahub/internal/backend/auth"
	"mangahub/internal/models"

	"github.com/google/uuid"
)

type session struct {
	userID    string
	username  string
	sessionID string
	conn      net.Conn
	send      chan []byte
	done      chan struct{}
	once      sync.Once
}

func (s *session) close() {
	s.once.Do(func() {
		close(s.done)
		_ = s.conn.Close()
	})
}

// Hub quản lý kết nối TCP theo user_id -> session_id để push progress sang các máy khác cùng tài khoản
type Hub struct {
	jwtMgr *auth.Manager

	mu     sync.RWMutex
	users  map[string]map[string]*session
	lis    net.Listener
	closed bool
}

func NewHub(jwtMgr *auth.Manager) *Hub {
	return &Hub{
		jwtMgr: jwtMgr,
		users:  make(map[string]map[string]*session),
	}
}

func (h *Hub) ListenAndServe(addr string) error {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.lis = lis
	h.mu.Unlock()

	log.Printf("[TCP] listening on %s", addr)
	for {
		conn, err := lis.Accept()
		if err != nil {
			h.mu.RLock()
			closed := h.closed
			h.mu.RUnlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return nil
			}
			continue
		}
		go h.handleConn(conn)
	}
}

func (h *Hub) Close() error {
	h.mu.Lock()
	h.closed = true
	lis := h.lis
	var all []*session
	for _, m := range h.users {
		for _, s := range m {
			all = append(all, s)
		}
	}
	h.users = make(map[string]map[string]*session)
	h.mu.Unlock()

	for _, s := range all {
		s.close()
	}
	if lis != nil {
		return lis.Close()
	}
	return nil
}

func (h *Hub) ConnectionCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	total := 0
	for _, m := range h.users {
		total += len(m)
	}
	return total
}

// BroadcastProgress đẩy JSON kèm '\n' cho các phiên khác của cùng userID
func (h *Hub) BroadcastProgress(userID, excludeSessionID string, evt models.TCPEvent) int {
	if evt.Type == "" {
		evt.Type = "progress_updated"
	}
	raw, err := json.Marshal(evt)
	if err != nil {
		return 0
	}
	frame := append(raw, '\n')

	h.mu.RLock()
	var targets []*session
	for sid, s := range h.users[userID] {
		if excludeSessionID != "" && sid == excludeSessionID {
			continue
		}
		targets = append(targets, s)
	}
	h.mu.RUnlock()

	sent := 0
	for _, s := range targets {
		select {
		case <-s.done:
		case s.send <- frame:
			sent++
		default:
			// Client đọc quá chậm -> ngắt kết nối tránh nghẽn
			h.unregister(s)
			s.close()
		}
	}
	return sent
}

func (h *Hub) handleConn(conn net.Conn) {
	defer conn.Close()
	scanner := bufio.NewScanner(conn)

	// Gói tin đầu tiên bắt buộc phải là auth trong vòng 10 giây
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if !scanner.Scan() {
		return
	}

	var authMsg models.TCPEvent
	if err := json.Unmarshal(scanner.Bytes(), &authMsg); err != nil || authMsg.Type != "auth" {
		writeLine(conn, models.TCPEvent{Type: "error", Error: "first frame must be auth"})
		return
	}
	claims, err := h.jwtMgr.VerifyToken(authMsg.Token)
	if err != nil {
		writeLine(conn, models.TCPEvent{Type: "error", Error: "invalid token"})
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	sid := strings.TrimSpace(authMsg.SessionID)
	if sid == "" {
		sid = "sess_" + uuid.NewString()[:8]
	}

	s := &session{
		userID:    claims.UserID,
		username:  claims.Username,
		sessionID: sid,
		conn:      conn,
		send:      make(chan []byte, 32),
		done:      make(chan struct{}),
	}

	ack, _ := json.Marshal(models.TCPEvent{Type: "auth_ok", UserID: s.userID, SessionID: s.sessionID})
	s.send <- append(ack, '\n')

	h.register(s)
	defer func() {
		h.unregister(s)
		s.close()
	}()

	go h.writeLoop(s)

	for scanner.Scan() {
		var msg models.TCPEvent
		if json.Unmarshal(scanner.Bytes(), &msg) == nil && msg.Type == "ping" {
			if pong, err := json.Marshal(models.TCPEvent{Type: "pong"}); err == nil {
				select {
				case s.send <- append(pong, '\n'):
				default:
				}
			}
		}
	}
}

func (h *Hub) writeLoop(s *session) {
	for {
		select {
		case <-s.done:
			return
		case frame := <-s.send:
			_ = s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := s.conn.Write(frame); err != nil {
				_ = s.conn.Close()
				return
			}
		}
	}
}

func (h *Hub) register(s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	if h.users[s.userID] == nil {
		h.users[s.userID] = make(map[string]*session)
	}
	if old, ok := h.users[s.userID][s.sessionID]; ok {
		old.close()
	}
	h.users[s.userID][s.sessionID] = s
}

func (h *Hub) unregister(s *session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m, ok := h.users[s.userID]; ok {
		if cur, exists := m[s.sessionID]; exists && cur == s {
			delete(m, s.sessionID)
		}
		if len(m) == 0 {
			delete(h.users, s.userID)
		}
	}
}

func writeLine(conn net.Conn, evt models.TCPEvent) {
	if raw, err := json.Marshal(evt); err == nil {
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, _ = conn.Write(append(raw, '\n'))
	}
}
