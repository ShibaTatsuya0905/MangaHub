package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/grpcclient"
	"mangahub/internal/catalog"
)

type contextKey string

const userClaimsKey contextKey = "user_claims"

type userRecord struct {
	ID           string
	Username     string
	PasswordHash string
}

type Server struct {
	authMgr       *auth.Manager
	catalogClient *grpcclient.Client

	mu          sync.RWMutex
	usersByName map[string]userRecord
	nextUserID  int
	library     map[string]map[string]int // userID -> mangaID -> chapter
}

func NewServer(authMgr *auth.Manager, catalogClient *grpcclient.Client) *Server {
	if authMgr == nil {
		authMgr = auth.NewManager("", 0)
	}
	if catalogClient == nil {
		catalogClient = grpcclient.NewClient("http://localhost:9090", 0)
	}
	return &Server{
		authMgr:       authMgr,
		catalogClient: catalogClient,
		usersByName:   make(map[string]userRecord),
		nextUserID:    1,
		library:       make(map[string]map[string]int),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/auth/register", s.handleRegister)
	mux.HandleFunc("/auth/login", s.handleLogin)
	mux.HandleFunc("/manga", s.handleListManga)
	mux.HandleFunc("/manga/", s.handleGetManga)
	mux.Handle("/library", s.requireAuth(http.HandlerFunc(s.handleLibrary)))
	mux.Handle("/library/", s.requireAuth(http.HandlerFunc(s.handleUpdateProgress)))
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": "backend-http"})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 6 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "username required and password >= 6 chars"})
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to hash password"})
		return
	}

	s.mu.Lock()
	if _, exists := s.usersByName[req.Username]; exists {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "username already exists"})
		return
	}
	userID := "usr-" + strconv.Itoa(s.nextUserID)
	s.nextUserID++
	s.usersByName[req.Username] = userRecord{
		ID:           userID,
		Username:     req.Username,
		PasswordHash: hash,
	}
	s.mu.Unlock()

	token, err := s.authMgr.GenerateToken(userID, req.Username)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"user_id":  userID,
		"username": req.Username,
		"token":    token,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}

	s.mu.RLock()
	user, ok := s.usersByName[strings.TrimSpace(req.Username)]
	s.mu.RUnlock()
	if !ok || !auth.VerifyPassword(req.Password, user.PasswordHash) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
		return
	}

	token, err := s.authMgr.GenerateToken(user.ID, user.Username)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate token"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":  user.ID,
		"username": user.Username,
		"token":    token,
	})
}

func (s *Server) handleListManga(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	res, err := s.catalogClient.ListManga(r.Context(), q.Get("q"), q.Get("genre"), q.Get("status"), limit, offset)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "catalog unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetManga(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/manga/")
	m, err := s.catalogClient.GetManga(r.Context(), id)
	if err != nil {
		if errors.Is(err, catalog.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "catalog unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleLibrary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	claims, _ := r.Context().Value(userClaimsKey).(auth.Claims)

	s.mu.RLock()
	entries := make(map[string]int)
	for k, v := range s.library[claims.UserID] {
		entries[k] = v
	}
	s.mu.RUnlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"user_id": claims.UserID,
		"items":   entries,
	})
}

func (s *Server) handleUpdateProgress(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	claims, _ := r.Context().Value(userClaimsKey).(auth.Claims)
	mangaID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/library/"))
	if mangaID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing manga id"})
		return
	}

	var req struct {
		Chapter int `json:"chapter"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Chapter < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "chapter must be a non-negative integer"})
		return
	}

	s.mu.Lock()
	if s.library[claims.UserID] == nil {
		s.library[claims.UserID] = make(map[string]int)
	}
	s.library[claims.UserID][mangaID] = req.Chapter
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"user_id":  claims.UserID,
		"manga_id": mangaID,
		"chapter":  req.Chapter,
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawAuth := r.Header.Get("Authorization")
		if !strings.HasPrefix(rawAuth, "Bearer ") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing bearer token"})
			return
		}
		tokenStr := strings.TrimSpace(strings.TrimPrefix(rawAuth, "Bearer "))
		claims, err := s.authMgr.ParseToken(tokenStr)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
			return
		}
		ctx := context.WithValue(r.Context(), userClaimsKey, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
