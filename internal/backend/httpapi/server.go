package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"mangahub/internal/backend"
	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/grpcclient"
	"mangahub/internal/backend/tcp"
	"mangahub/internal/backend/udp"
	"mangahub/internal/backend/ws"
	"mangahub/internal/models"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

type Server struct {
	store      *backend.Store
	jwtMgr     *auth.Manager
	catalog    *grpcclient.CatalogClient
	tcpHub     *tcp.Hub
	udpSrv     *udp.Server
	wsHub      *ws.Hub
	adminToken string
	upgrader   websocket.Upgrader
}

func NewServer(
	store *backend.Store,
	jwtMgr *auth.Manager,
	catalog *grpcclient.CatalogClient,
	tcpHub *tcp.Hub,
	udpSrv *udp.Server,
	wsHub *ws.Hub,
	adminToken string,
) *Server {
	return &Server{
		store:      store,
		jwtMgr:     jwtMgr,
		catalog:    catalog,
		tcpHub:     tcpHub,
		udpSrv:     udpSrv,
		wsHub:      wsHub,
		adminToken: adminToken,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool { return true },
		},
	}
}

func (s *Server) Router() *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger(), gin.Recovery())

	r.GET("/api/health", s.health)
	r.POST("/api/auth/register", s.register)
	r.POST("/api/auth/login", s.login)
	r.GET("/api/manga", s.searchManga)
	r.GET("/api/manga/:id", s.getManga)

	authed := r.Group("/api/library", s.jwtMgr.RequireAuth())
	{
		authed.GET("", s.listLibrary)
		authed.POST("", s.addToLibrary)
		authed.PUT("/:mangaId/progress", s.updateProgress)
		authed.DELETE("/:mangaId", s.deleteLibraryEntry)
	}

	r.POST("/api/admin/manga/:id/release", auth.RequireAdmin(s.adminToken), s.adminRelease)
	r.GET("/ws", s.serveWS)

	return r
}

func (s *Server) register(c *gin.Context) {
	var req models.AuthRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	username := strings.TrimSpace(req.Username)
	if len(username) < 3 || len(req.Password) < 6 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "username >= 3 chars and password >= 6 chars required"})
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "hash password failed"})
		return
	}
	user, err := s.store.CreateUser(c.Request.Context(), "usr_"+uuid.NewString()[:8], username, hash)
	if err != nil {
		if errors.Is(err, backend.ErrUserExists) {
			c.JSON(http.StatusConflict, gin.H{"error": "username already exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "create user failed"})
		return
	}
	tok, err := s.jwtMgr.GenerateToken(user.ID, user.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "generate token failed"})
		return
	}
	c.JSON(http.StatusCreated, models.AuthResponse{Token: tok, User: user})
}

func (s *Server) login(c *gin.Context) {
	var req models.AuthRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}
	user, hash, err := s.store.GetUserByUsername(c.Request.Context(), strings.TrimSpace(req.Username))
	if err != nil || auth.VerifyPassword(hash, req.Password) != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid username or password"})
		return
	}
	tok, err := s.jwtMgr.GenerateToken(user.ID, user.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "generate token failed"})
		return
	}
	c.JSON(http.StatusOK, models.AuthResponse{Token: tok, User: user})
}

func (s *Server) searchManga(c *gin.Context) {
	items, err := s.catalog.SearchManga(c.Request.Context(), c.Query("q"), c.Query("genre"), c.Query("status"))
	if err != nil {
		code, msg := grpcclient.MapGRPCError(err)
		c.JSON(code, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
}

func (s *Server) getManga(c *gin.Context) {
	m, err := s.catalog.GetManga(c.Request.Context(), c.Param("id"))
	if err != nil {
		code, msg := grpcclient.MapGRPCError(err)
		c.JSON(code, gin.H{"error": msg})
		return
	}
	c.JSON(http.StatusOK, m)
}

func (s *Server) listLibrary(c *gin.Context) {
	userID := c.GetString("user_id")
	entries, err := s.store.ListLibrary(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load library"})
		return
	}
	for i := range entries {
		if m, err := s.catalog.GetManga(c.Request.Context(), entries[i].MangaID); err == nil {
			entries[i].Title = m.Title
			entries[i].TotalChapters = m.TotalChapters
		}
	}
	c.JSON(http.StatusOK, gin.H{"items": entries, "total": len(entries)})
}

func (s *Server) addToLibrary(c *gin.Context) {
	var req models.AddLibraryRequest
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.MangaID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "manga_id and status are required"})
		return
	}
	if req.Status == "" {
		req.Status = models.StatusPlanToRead
	}
	m, err := s.catalog.GetManga(c.Request.Context(), req.MangaID)
	if err != nil {
		code, msg := grpcclient.MapGRPCError(err)
		c.JSON(code, gin.H{"error": msg})
		return
	}
	if req.CurrentChapter < 0 || req.CurrentChapter > m.TotalChapters {
		c.JSON(http.StatusBadRequest, gin.H{"error": "current_chapter must be between 0 and total_chapters"})
		return
	}

	userID := c.GetString("user_id")
	entry, err := s.store.AddToLibrary(c.Request.Context(), userID, m.ID, req.Status, req.CurrentChapter)
	if err != nil {
		if errors.Is(err, backend.ErrLibraryExists) {
			c.JSON(http.StatusConflict, gin.H{"error": "manga already in library"})
			return
		}
		if errors.Is(err, backend.ErrInvalidStatus) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to add library entry"})
		return
	}
	entry.Title = m.Title
	entry.TotalChapters = m.TotalChapters
	c.JSON(http.StatusCreated, entry)
}

func (s *Server) updateProgress(c *gin.Context) {
	mangaID := c.Param("mangaId")
	var req models.UpdateProgressRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
		return
	}

	m, err := s.catalog.GetManga(c.Request.Context(), mangaID)
	if err != nil {
		code, msg := grpcclient.MapGRPCError(err)
		c.JSON(code, gin.H{"error": msg})
		return
	}
	if req.CurrentChapter < 0 || req.CurrentChapter > m.TotalChapters {
		c.JSON(http.StatusBadRequest, gin.H{"error": "current_chapter out of valid range"})
		return
	}

	userID := c.GetString("user_id")
	entry, err := s.store.UpdateProgress(c.Request.Context(), userID, mangaID, req.CurrentChapter, req.Status)
	if err != nil {
		if errors.Is(err, backend.ErrLibraryNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "manga not in user library"})
			return
		}
		if errors.Is(err, backend.ErrInvalidStatus) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update progress"})
		return
	}
	entry.Title = m.Title
	entry.TotalChapters = m.TotalChapters

	notified := s.tcpHub.BroadcastProgress(userID, req.SessionID, models.TCPEvent{
		Type:    "progress_updated",
		UserID:  userID,
		MangaID: entry.MangaID,
		Chapter: entry.CurrentChapter,
		Status:  entry.Status,
		Version: entry.Version,
	})

	c.JSON(http.StatusOK, gin.H{"entry": entry, "notified_peers": notified})
}

func (s *Server) deleteLibraryEntry(c *gin.Context) {
	if err := s.store.DeleteLibraryEntry(c.Request.Context(), c.GetString("user_id"), c.Param("mangaId")); err != nil {
		if errors.Is(err, backend.ErrLibraryNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "manga not in user library"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "delete failed"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (s *Server) adminRelease(c *gin.Context) {
	mangaID := c.Param("id")
	var req models.ReleaseChapterRequest
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON body"})
			return
		}
	}

	m, err := s.catalog.UpdateChapters(c.Request.Context(), mangaID, req.TotalChapters)
	if err != nil {
		code, msg := grpcclient.MapGRPCError(err)
		c.JSON(code, gin.H{"error": msg})
		return
	}

	sent := s.udpSrv.BroadcastNewChapter(models.UDPEvent{
		Type:    "new_chapter",
		MangaID: m.ID,
		Chapter: m.TotalChapters,
		Message: m.Title + " chapter released",
	})

	c.JSON(http.StatusOK, gin.H{"manga": m, "udp_subscribers_hit": sent})
}

func (s *Server) health(c *gin.Context) {
	dbStatus := "ok"
	if err := s.store.Ping(c.Request.Context()); err != nil {
		dbStatus = "error"
	}
	grpcStatus := "ok"
	overall := "ok"
	if err := s.catalog.Ping(c.Request.Context()); err != nil {
		grpcStatus = "unavailable"
		overall = "degraded"
	}
	c.JSON(http.StatusOK, gin.H{
		"status":            overall,
		"database":          dbStatus,
		"catalog_grpc":      grpcStatus,
		"tcp_connections":   s.tcpHub.ConnectionCount(),
		"udp_subscribers":   s.udpSrv.SubscriberCount(),
		"websocket_clients": s.wsHub.ClientCount(),
		"timestamp":         time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) serveWS(c *gin.Context) {
	tok := auth.ExtractBearer(c.GetHeader("Authorization"))
	if tok == "" {
		tok = strings.TrimSpace(c.Query("token"))
	}
	claims, err := s.jwtMgr.VerifyToken(tok)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthenticated websocket connection"})
		return
	}

	conn, err := s.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	s.wsHub.ServeClient(conn, claims.Username, c.Query("room"))
}
