package ws

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mangahub/internal/models"

	"github.com/gorilla/websocket"
)

var roomPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)
var DefaultRooms = []string{"general", "one-piece", "attack-on-titan", "berserk"}

func SanitizeRoom(raw string) (string, bool) {
	r := strings.ToLower(strings.TrimSpace(raw))
	if r == "" {
		return "general", true
	}
	return r, roomPattern.MatchString(r)
}

type Client struct {
	hub      *Hub
	conn     *websocket.Conn
	username string
	room     string
	send     chan []byte
	closed   atomic.Bool
}

type switchReq struct {
	c       *Client
	newRoom string
}

type chatReq struct {
	c    *Client
	room string
	text string
}

// Hub dùng 1 goroutine trung tâm điều phối rooms để tránh race condition khi nhiều người chat/thoát
type Hub struct {
	register   chan *Client
	unregister chan *Client
	switchRoom chan switchReq
	broadcast  chan chatReq
	stop       chan struct{}
	stopOnce   sync.Once
	done       chan struct{}
	count      atomic.Int64

	rooms map[string]map[*Client]bool
}

func NewHub() *Hub {
	h := &Hub{
		register:   make(chan *Client),
		unregister: make(chan *Client, 64),
		switchRoom: make(chan switchReq, 64),
		broadcast:  make(chan chatReq, 256),
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
		rooms:      make(map[string]map[*Client]bool),
	}
	for _, r := range DefaultRooms {
		h.rooms[r] = make(map[*Client]bool)
	}
	go h.run()
	return h
}

func (h *Hub) Close() {
	h.stopOnce.Do(func() {
		close(h.stop)
		<-h.done
	})
}

func (h *Hub) ClientCount() int {
	return int(h.count.Load())
}

func (h *Hub) ServeClient(conn *websocket.Conn, username, initialRoom string) {
	room, ok := SanitizeRoom(initialRoom)
	if !ok {
		room = "general"
	}
	c := &Client{
		hub:      h,
		conn:     conn,
		username: username,
		room:     room,
		send:     make(chan []byte, 64),
	}
	select {
	case h.register <- c:
	case <-h.stop:
		_ = conn.Close()
		return
	}
	go c.writePump()
	go c.readPump()
}

func (h *Hub) run() {
	defer close(h.done)
	for {
		select {
		case c := <-h.register:
			h.add(c, c.room)
			h.count.Add(1)
			h.sendDirect(c, models.WSMessage{Type: "joined", Room: c.room, Users: h.usersIn(c.room)})
			h.sendRoom(c.room, models.WSMessage{
				Type:      "system",
				Room:      c.room,
				Text:      c.username + " joined #" + c.room,
				Users:     h.usersIn(c.room),
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			})

		case c := <-h.unregister:
			if h.remove(c) {
				h.count.Add(-1)
				h.sendRoom(c.room, models.WSMessage{
					Type:      "system",
					Room:      c.room,
					Text:      c.username + " left #" + c.room,
					Users:     h.usersIn(c.room),
					Timestamp: time.Now().UTC().Format(time.RFC3339),
				})
			}

		case req := <-h.switchRoom:
			c := req.c
			oldRoom := c.room
			if oldRoom == req.newRoom {
				continue
			}
			h.removeFromMap(c, oldRoom)
			h.sendRoom(oldRoom, models.WSMessage{
				Type:  "system",
				Room:  oldRoom,
				Text:  c.username + " left #" + oldRoom,
				Users: h.usersIn(oldRoom),
			})
			c.room = req.newRoom
			h.add(c, c.room)
			h.sendDirect(c, models.WSMessage{Type: "joined", Room: c.room, Users: h.usersIn(c.room)})
			h.sendRoom(c.room, models.WSMessage{
				Type:  "system",
				Room:  c.room,
				Text:  c.username + " joined #" + c.room,
				Users: h.usersIn(c.room),
			})

		case req := <-h.broadcast:
			// Ép quyền tham gia phòng ở phía server: không cho gửi sang phòng khác khi chưa join
			if req.room != "" && req.room != req.c.room {
				h.sendDirect(req.c, models.WSMessage{
					Type:  "error",
					Room:  req.c.room,
					Error: "cannot send to #" + req.room + " while in #" + req.c.room,
				})
				continue
			}
			h.sendRoom(req.c.room, models.WSMessage{
				Type:      "chat",
				Room:      req.c.room,
				Username:  req.c.username,
				Text:      req.text,
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			})

		case <-h.stop:
			for _, members := range h.rooms {
				for c := range members {
					h.closeClient(c)
				}
			}
			h.rooms = make(map[string]map[*Client]bool)
			h.count.Store(0)
			return
		}
	}
}

func (h *Hub) add(c *Client, room string) {
	if h.rooms[room] == nil {
		h.rooms[room] = make(map[*Client]bool)
	}
	h.rooms[room][c] = true
}

func (h *Hub) removeFromMap(c *Client, room string) bool {
	if m := h.rooms[room]; m != nil && m[c] {
		delete(m, c)
		return true
	}
	return false
}

func (h *Hub) remove(c *Client) bool {
	if !h.removeFromMap(c, c.room) {
		return false
	}
	h.closeClient(c)
	return true
}

func (h *Hub) closeClient(c *Client) {
	if c.closed.CompareAndSwap(false, true) {
		close(c.send)
		_ = c.conn.Close()
	}
}

func (h *Hub) sendDirect(c *Client, msg models.WSMessage) {
	if raw, err := json.Marshal(msg); err == nil {
		h.pushRaw(c, raw)
	}
}

func (h *Hub) sendRoom(room string, msg models.WSMessage) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for c := range h.rooms[room] {
		h.pushRaw(c, raw)
	}
}

func (h *Hub) pushRaw(c *Client, raw []byte) {
	if c.closed.Load() {
		return
	}
	select {
	case c.send <- raw:
	default:
		if h.remove(c) {
			h.count.Add(-1)
		}
	}
}

func (h *Hub) usersIn(room string) []string {
	var out []string
	for c := range h.rooms[room] {
		out = append(out, c.username)
	}
	sort.Strings(out)
	return out
}

func (c *Client) readPump() {
	defer func() {
		select {
		case c.hub.unregister <- c:
		case <-c.hub.stop:
		}
		_ = c.conn.Close()
	}()

	c.conn.SetReadLimit(4096)
	_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	})

	for {
		_, payload, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		var msg models.WSMessage
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}

		switch msg.Type {
		case "chat":
			text := strings.TrimSpace(msg.Text)
			if text == "" {
				continue
			}
			select {
			case c.hub.broadcast <- chatReq{c: c, room: strings.ToLower(strings.TrimSpace(msg.Room)), text: text}:
			case <-c.hub.stop:
				return
			}
		case "join":
			newRoom, ok := SanitizeRoom(msg.Room)
			if !ok {
				errRaw, _ := json.Marshal(models.WSMessage{Type: "error", Error: "invalid room name"})
				select {
				case c.send <- errRaw:
				default:
				}
				continue
			}
			select {
			case c.hub.switchRoom <- switchReq{c: c, newRoom: newRoom}:
			case <-c.hub.stop:
				return
			}
		}
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(25 * time.Second)
	defer func() {
		ticker.Stop()
		_ = c.conn.Close()
	}()

	for {
		select {
		case payload, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
