package udp

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"sync"

	"mangahub/internal/backend/auth"
	"mangahub/internal/models"
)

type Server struct {
	jwtMgr *auth.Manager

	mu          sync.RWMutex
	conn        *net.UDPConn
	subscribers map[string]*net.UDPAddr
	closed      bool
}

func NewServer(jwtMgr *auth.Manager) *Server {
	return &Server{
		jwtMgr:      jwtMgr,
		subscribers: make(map[string]*net.UDPAddr),
	}
}

func (s *Server) ListenAndServe(addr string) error {
	udpAddr, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		return err
	}

	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()

	log.Printf("[UDP] listening on %s", addr)
	buf := make([]byte, 4096)

	for {
		n, remoteAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			s.mu.RLock()
			closed := s.closed
			s.mu.RUnlock()
			if closed || errors.Is(err, net.ErrClosed) {
				return nil
			}
			// Trên Windows, gửi tới client UDP đã tắt có thể gây lỗi ICMP WSAECONNRESET ở lần đọc tiếp theo.
			// Bỏ qua để tiếp tục chạy, đảm bảo không làm sập server.
			continue
		}

		payload := make([]byte, n)
		copy(payload, buf[:n])
		s.handleDatagram(remoteAddr, payload)
	}
}

func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	conn := s.conn
	s.subscribers = make(map[string]*net.UDPAddr)
	s.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}

func (s *Server) SubscriberCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.subscribers)
}

func (s *Server) BroadcastNewChapter(evt models.UDPEvent) int {
	if evt.Type == "" {
		evt.Type = "new_chapter"
	}
	raw, err := json.Marshal(evt)
	if err != nil {
		return 0
	}

	s.mu.RLock()
	conn := s.conn
	targets := make([]*net.UDPAddr, 0, len(s.subscribers))
	for _, addr := range s.subscribers {
		targets = append(targets, addr)
	}
	s.mu.RUnlock()

	if conn == nil {
		return 0
	}

	sent := 0
	for _, addr := range targets {
		if _, err := conn.WriteToUDP(raw, addr); err != nil {
			log.Printf("[UDP] best-effort send to %s failed: %v", addr.String(), err)
			continue
		}
		sent++
	}
	return sent
}

func (s *Server) handleDatagram(remote *net.UDPAddr, payload []byte) {
	if remote == nil {
		return
	}
	var msg models.UDPEvent
	if err := json.Unmarshal(payload, &msg); err != nil {
		s.reply(remote, models.UDPEvent{Type: "error", Error: "invalid JSON"})
		return
	}

	switch msg.Type {
	case "subscribe":
		if _, err := s.jwtMgr.VerifyToken(msg.Token); err != nil {
			s.reply(remote, models.UDPEvent{Type: "error", Error: "invalid JWT"})
			return
		}
		s.mu.Lock()
		if !s.closed {
			s.subscribers[remote.String()] = remote
		}
		s.mu.Unlock()
		s.reply(remote, models.UDPEvent{Type: "subscribed", Message: "subscribed"})

	case "unsubscribe":
		s.mu.Lock()
		delete(s.subscribers, remote.String())
		s.mu.Unlock()
		s.reply(remote, models.UDPEvent{Type: "unsubscribed", Message: "unsubscribed"})

	default:
		s.reply(remote, models.UDPEvent{Type: "error", Error: "unsupported UDP message"})
	}
}

func (s *Server) reply(addr *net.UDPAddr, msg models.UDPEvent) {
	s.mu.RLock()
	conn := s.conn
	s.mu.RUnlock()
	if conn == nil {
		return
	}
	if raw, err := json.Marshal(msg); err == nil {
		_, _ = conn.WriteToUDP(raw, addr)
	}
}
