package tui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mangahub/internal/config"
	"mangahub/internal/models"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type HealthInfo struct {
	Status           string `json:"status"`
	Database         string `json:"database"`
	CatalogGRPC      string `json:"catalog_grpc"`
	TCPConnections   int    `json:"tcp_connections"`
	UDPSubscribers   int    `json:"udp_subscribers"`
	WebSocketClients int    `json:"websocket_clients"`
	Timestamp        string `json:"timestamp"`
}

// Client quản lý kết nối HTTP, TCP, UDP, WebSocket cho 1 phiên TUI.
// Các callback On* chạy từ goroutine mạng nên bên giao diện phải bọc trong QueueUpdateDraw.
type Client struct {
	cfg        config.Config
	httpClient *http.Client
	sessionID  string

	mu    sync.RWMutex
	token string
	user  models.User

	// TCP sync state
	tcpMu        sync.Mutex
	tcpSeq       uint64
	tcpConn      net.Conn
	tcpConnected bool

	// UDP notification state
	udpMu         sync.Mutex
	udpSeq        uint64
	udpConn       *net.UDPConn
	udpRemote     *net.UDPAddr
	udpSubscribed bool
	udpLocalAddr  string

	// WebSocket chat state
	wsMu        sync.Mutex
	wsSeq       uint64
	wsConn      *websocket.Conn
	wsConnected bool
	wsRoom      string

	OnTCPProgress     func(models.TCPEvent)
	OnTCPStatus       func(connected bool, detail string)
	OnUDPNotification func(models.UDPEvent)
	OnUDPStatus       func(subscribed bool, localAddr, detail string)
	OnWSMessage       func(models.WSMessage)
	OnWSStatus        func(connected bool, room, detail string)
}

func NewClient(cfg config.Config, sessionID string) *Client {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "tui_" + uuid.NewString()[:8]
	}
	return &Client{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 6 * time.Second},
		sessionID:  sid,
		wsRoom:     "general",
	}
}

func (c *Client) Config() config.Config { return c.cfg }
func (c *Client) SessionID() string     { return c.sessionID }

func (c *Client) SetSession(token string, user models.User) {
	c.mu.Lock()
	c.token = token
	c.user = user
	c.mu.Unlock()
}

func (c *Client) Token() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

func (c *Client) User() models.User {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.user
}

func (c *Client) CloseAll() {
	c.DisconnectTCP()
	c.UnsubscribeUDP()
	c.DisconnectWS()
}

// ---------------- HTTP REST ----------------

func (c *Client) Register(username, password string) (models.AuthResponse, error) {
	var resp models.AuthResponse
	err := c.doJSON(http.MethodPost, "/api/auth/register", models.AuthRequest{
		Username: username,
		Password: password,
	}, false, "", &resp)
	return resp, err
}

func (c *Client) Login(username, password string) (models.AuthResponse, error) {
	var resp models.AuthResponse
	err := c.doJSON(http.MethodPost, "/api/auth/login", models.AuthRequest{
		Username: username,
		Password: password,
	}, false, "", &resp)
	return resp, err
}

func (c *Client) Health() (HealthInfo, error) {
	var resp HealthInfo
	err := c.doJSON(http.MethodGet, "/api/health", nil, false, "", &resp)
	return resp, err
}

func (c *Client) SearchManga(query, genre, status string) ([]models.Manga, error) {
	vals := url.Values{}
	if strings.TrimSpace(query) != "" {
		vals.Set("q", strings.TrimSpace(query))
	}
	if strings.TrimSpace(genre) != "" {
		vals.Set("genre", strings.TrimSpace(genre))
	}
	if strings.TrimSpace(status) != "" {
		vals.Set("status", strings.TrimSpace(status))
	}
	path := "/api/manga"
	if enc := vals.Encode(); enc != "" {
		path += "?" + enc
	}

	var resp struct {
		Items []models.Manga `json:"items"`
	}
	err := c.doJSON(http.MethodGet, path, nil, false, "", &resp)
	return resp.Items, err
}

func (c *Client) GetManga(id string) (models.Manga, time.Duration, error) {
	start := time.Now()
	var m models.Manga
	err := c.doJSON(http.MethodGet, "/api/manga/"+url.PathEscape(id), nil, false, "", &m)
	return m, time.Since(start), err
}

func (c *Client) ListLibrary() ([]models.LibraryEntry, error) {
	var resp struct {
		Items []models.LibraryEntry `json:"items"`
	}
	err := c.doJSON(http.MethodGet, "/api/library", nil, true, "", &resp)
	return resp.Items, err
}

func (c *Client) AddToLibrary(mangaID, status string, currentChapter int) (models.LibraryEntry, error) {
	var entry models.LibraryEntry
	err := c.doJSON(http.MethodPost, "/api/library", models.AddLibraryRequest{
		MangaID:        mangaID,
		Status:         status,
		CurrentChapter: currentChapter,
	}, true, "", &entry)
	return entry, err
}

func (c *Client) UpdateProgress(mangaID string, chapter int, status string) (models.LibraryEntry, int, error) {
	var resp struct {
		Entry         models.LibraryEntry `json:"entry"`
		NotifiedPeers int                 `json:"notified_peers"`
	}
	err := c.doJSON(http.MethodPut, "/api/library/"+url.PathEscape(mangaID)+"/progress", models.UpdateProgressRequest{
		CurrentChapter: chapter,
		Status:         status,
		SessionID:      c.sessionID,
	}, true, "", &resp)
	return resp.Entry, resp.NotifiedPeers, err
}

func (c *Client) RemoveFromLibrary(mangaID string) error {
	return c.doJSON(http.MethodDelete, "/api/library/"+url.PathEscape(mangaID), nil, true, "", nil)
}

func (c *Client) TriggerAdminRelease(mangaID string, totalChapters int, adminToken string) (models.Manga, int, error) {
	var resp struct {
		Manga             models.Manga `json:"manga"`
		UDPSubscribersHit int          `json:"udp_subscribers_hit"`
	}
	var body any
	if totalChapters > 0 {
		body = models.ReleaseChapterRequest{TotalChapters: totalChapters}
	}
	err := c.doJSON(http.MethodPost, "/api/admin/manga/"+url.PathEscape(mangaID)+"/release", body, false, adminToken, &resp)
	return resp.Manga, resp.UDPSubscribersHit, err
}

func (c *Client) doJSON(method, path string, payload any, authReq bool, adminToken string, out any) error {
	var reader io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, c.cfg.BackendURL+path, reader)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authReq {
		tok := c.Token()
		if tok == "" {
			return errors.New("not authenticated")
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if adminToken != "" {
		req.Header.Set("X-Admin-Token", adminToken)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errObj struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &errObj) == nil && errObj.Error != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, errObj.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil && len(body) > 0 {
		return json.Unmarshal(body, out)
	}
	return nil
}

// ---------------- TCP Progress Sync ----------------

func (c *Client) ConnectTCP() error {
	tok := c.Token()
	if tok == "" {
		return errors.New("login required")
	}

	c.tcpMu.Lock()
	c.tcpSeq++
	mySeq := c.tcpSeq
	oldConn := c.tcpConn
	c.tcpConn = nil
	c.tcpConnected = false
	c.tcpMu.Unlock()
	if oldConn != nil {
		_ = oldConn.Close()
	}

	conn, err := net.DialTimeout("tcp", c.cfg.TCPAddr, 4*time.Second)
	if err != nil {
		c.emitTCPStatus(false, err.Error())
		return err
	}

	// Gửi frame đầu tiên kèm '\n' để xác thực phiên TCP
	authFrame, _ := json.Marshal(models.TCPEvent{
		Type:      "auth",
		Token:     tok,
		SessionID: c.sessionID,
	})
	_ = conn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if _, err := conn.Write(append(authFrame, '\n')); err != nil {
		_ = conn.Close()
		c.emitTCPStatus(false, err.Error())
		return err
	}
	_ = conn.SetWriteDeadline(time.Time{})

	scanner := bufio.NewScanner(conn)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if !scanner.Scan() {
		_ = conn.Close()
		return errors.New("TCP closed during auth")
	}
	_ = conn.SetReadDeadline(time.Time{})

	var ack models.TCPEvent
	if json.Unmarshal(scanner.Bytes(), &ack) != nil || ack.Type != "auth_ok" {
		_ = conn.Close()
		return errors.New("TCP auth failed: " + ack.Error)
	}

	c.tcpMu.Lock()
	if c.tcpSeq != mySeq {
		c.tcpMu.Unlock()
		_ = conn.Close()
		return errors.New("TCP superseded")
	}
	c.tcpConn = conn
	c.tcpConnected = true
	c.tcpMu.Unlock()

	c.emitTCPStatus(true, "Connected ("+c.cfg.TCPAddr+")")

	go func() {
		defer func() {
			c.tcpMu.Lock()
			active := c.tcpConn == conn
			if active {
				c.tcpConn = nil
				c.tcpConnected = false
			}
			c.tcpMu.Unlock()
			_ = conn.Close()
			if active {
				c.emitTCPStatus(false, "Disconnected")
			}
		}()

		for scanner.Scan() {
			var evt models.TCPEvent
			if json.Unmarshal(scanner.Bytes(), &evt) == nil && evt.Type == "progress_updated" {
				if c.OnTCPProgress != nil {
					c.OnTCPProgress(evt)
				}
			}
		}
	}()

	return nil
}

func (c *Client) DisconnectTCP() {
	c.tcpMu.Lock()
	c.tcpSeq++
	conn := c.tcpConn
	was := c.tcpConnected
	c.tcpConn = nil
	c.tcpConnected = false
	c.tcpMu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if was {
		c.emitTCPStatus(false, "Disconnected")
	}
}

func (c *Client) IsTCPConnected() bool {
	c.tcpMu.Lock()
	defer c.tcpMu.Unlock()
	return c.tcpConnected
}

func (c *Client) emitTCPStatus(ok bool, detail string) {
	if c.OnTCPStatus != nil {
		c.OnTCPStatus(ok, detail)
	}
}

// ---------------- UDP Notifications ----------------

func (c *Client) SubscribeUDP() error {
	tok := c.Token()
	if tok == "" {
		return errors.New("login required")
	}

	c.udpMu.Lock()
	c.udpSeq++
	mySeq := c.udpSeq
	oldConn := c.udpConn
	oldRemote := c.udpRemote
	c.udpConn = nil
	c.udpRemote = nil
	c.udpSubscribed = false
	c.udpLocalAddr = ""
	c.udpMu.Unlock()

	if oldConn != nil {
		if oldRemote != nil {
			raw, _ := json.Marshal(models.UDPEvent{Type: "unsubscribe"})
			_, _ = oldConn.WriteToUDP(raw, oldRemote)
		}
		_ = oldConn.Close()
	}

	remote, err := net.ResolveUDPAddr("udp", c.cfg.UDPAddr)
	if err != nil {
		return err
	}
	network := "udp4"
	if remote.IP != nil && remote.IP.To4() == nil {
		network = "udp6"
	}
	conn, err := net.ListenUDP(network, &net.UDPAddr{Port: 0})
	if err != nil {
		return err
	}

	subRaw, _ := json.Marshal(models.UDPEvent{Type: "subscribe", Token: tok})
	if _, err := conn.WriteToUDP(subRaw, remote); err != nil {
		_ = conn.Close()
		return err
	}

	// Chờ gói xác nhận tối đa 2 giây (best-effort)
	buf := make([]byte, 4096)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, _, err := conn.ReadFromUDP(buf)
	_ = conn.SetReadDeadline(time.Time{})

	detail := "Subscribed (best-effort)"
	if err == nil {
		var ack models.UDPEvent
		if json.Unmarshal(buf[:n], &ack) == nil {
			if ack.Type == "error" {
				_ = conn.Close()
				return errors.New(ack.Error)
			}
			if ack.Type == "subscribed" {
				detail = "Subscribed at " + conn.LocalAddr().String()
			}
		}
	}

	localAddr := conn.LocalAddr().String()
	c.udpMu.Lock()
	if c.udpSeq != mySeq {
		c.udpMu.Unlock()
		_ = conn.Close()
		return errors.New("UDP superseded")
	}
	c.udpConn = conn
	c.udpRemote = remote
	c.udpSubscribed = true
	c.udpLocalAddr = localAddr
	c.udpMu.Unlock()

	c.emitUDPStatus(true, localAddr, detail)

	go func() {
		readBuf := make([]byte, 4096)
		for {
			n, _, err := conn.ReadFromUDP(readBuf)
			if err != nil {
				c.udpMu.Lock()
				active := c.udpConn == conn
				if active {
					c.udpConn = nil
					c.udpSubscribed = false
					c.udpLocalAddr = ""
				}
				c.udpMu.Unlock()
				if active {
					c.emitUDPStatus(false, "", "UDP socket closed")
				}
				return
			}
			var evt models.UDPEvent
			if json.Unmarshal(readBuf[:n], &evt) == nil && evt.Type == "new_chapter" {
				if c.OnUDPNotification != nil {
					c.OnUDPNotification(evt)
				}
			}
		}
	}()

	return nil
}

func (c *Client) UnsubscribeUDP() {
	c.udpMu.Lock()
	c.udpSeq++
	conn := c.udpConn
	remote := c.udpRemote
	was := c.udpSubscribed
	c.udpConn = nil
	c.udpRemote = nil
	c.udpSubscribed = false
	c.udpLocalAddr = ""
	c.udpMu.Unlock()

	if conn != nil {
		if remote != nil {
			raw, _ := json.Marshal(models.UDPEvent{Type: "unsubscribe"})
			_, _ = conn.WriteToUDP(raw, remote)
		}
		_ = conn.Close()
	}
	if was {
		c.emitUDPStatus(false, "", "Unsubscribed")
	}
}

func (c *Client) UDPStatus() (bool, string) {
	c.udpMu.Lock()
	defer c.udpMu.Unlock()
	return c.udpSubscribed, c.udpLocalAddr
}

func (c *Client) emitUDPStatus(sub bool, localAddr, detail string) {
	if c.OnUDPStatus != nil {
		c.OnUDPStatus(sub, localAddr, detail)
	}
}

// ---------------- WebSocket Chat ----------------

func (c *Client) ConnectWS(room string) error {
	tok := c.Token()
	if tok == "" {
		return errors.New("login required")
	}
	if strings.TrimSpace(room) == "" {
		room = "general"
	}

	c.wsMu.Lock()
	c.wsSeq++
	mySeq := c.wsSeq
	oldConn := c.wsConn
	c.wsConn = nil
	c.wsConnected = false
	c.wsMu.Unlock()
	if oldConn != nil {
		_ = oldConn.Close()
	}

	u, err := url.Parse(c.cfg.WSURL)
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("room", room)
	u.RawQuery = q.Encode()

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+tok)

	conn, _, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial(u.String(), headers)
	if err != nil {
		c.emitWSStatus(false, room, err.Error())
		return err
	}

	c.wsMu.Lock()
	if c.wsSeq != mySeq {
		c.wsMu.Unlock()
		_ = conn.Close()
		return errors.New("WS superseded")
	}
	c.wsConn = conn
	c.wsConnected = true
	c.wsRoom = room
	c.wsMu.Unlock()

	c.emitWSStatus(true, room, "Connected #"+room)

	go func() {
		defer func() {
			c.wsMu.Lock()
			active := c.wsConn == conn
			if active {
				c.wsConn = nil
				c.wsConnected = false
			}
			curRoom := c.wsRoom
			c.wsMu.Unlock()
			_ = conn.Close()
			if active {
				c.emitWSStatus(false, curRoom, "Disconnected")
			}
		}()

		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var msg models.WSMessage
			if json.Unmarshal(payload, &msg) != nil {
				continue
			}
			if msg.Type == "joined" && msg.Room != "" {
				c.wsMu.Lock()
				if c.wsConn == conn {
					c.wsRoom = msg.Room
				}
				c.wsMu.Unlock()
				c.emitWSStatus(true, msg.Room, "Joined #"+msg.Room)
			}
			if c.OnWSMessage != nil {
				c.OnWSMessage(msg)
			}
		}
	}()

	return nil
}

func (c *Client) JoinRoom(room string) error {
	c.wsMu.Lock()
	connected := c.wsConnected
	c.wsMu.Unlock()
	if !connected {
		return c.ConnectWS(room)
	}
	return c.writeWSJSON(models.WSMessage{Type: "join", Room: room})
}

func (c *Client) SendChat(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	c.wsMu.Lock()
	room := c.wsRoom
	connected := c.wsConnected
	c.wsMu.Unlock()
	if !connected {
		return errors.New("WebSocket not connected")
	}
	return c.writeWSJSON(models.WSMessage{Type: "chat", Room: room, Text: text})
}

func (c *Client) DisconnectWS() {
	c.wsMu.Lock()
	c.wsSeq++
	conn := c.wsConn
	room := c.wsRoom
	was := c.wsConnected
	c.wsConn = nil
	c.wsConnected = false
	c.wsMu.Unlock()
	if conn != nil {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		_ = conn.Close()
	}
	if was {
		c.emitWSStatus(false, room, "Disconnected")
	}
}

func (c *Client) WSStatus() (bool, string) {
	c.wsMu.Lock()
	defer c.wsMu.Unlock()
	return c.wsConnected, c.wsRoom
}

func (c *Client) writeWSJSON(msg models.WSMessage) error {
	c.wsMu.Lock()
	defer c.wsMu.Unlock()
	if c.wsConn == nil || !c.wsConnected {
		return errors.New("WebSocket not connected")
	}
	_ = c.wsConn.SetWriteDeadline(time.Now().Add(4 * time.Second))
	return c.wsConn.WriteJSON(msg)
}

func (c *Client) emitWSStatus(connected bool, room, detail string) {
	if c.OnWSStatus != nil {
		c.OnWSStatus(connected, room, detail)
	}
}
