package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	"mangahub/internal/models"
	"mangahub/proto/catalogpb"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"
)

type testEnv struct {
	router  *gin.Engine
	grpcSrv *grpc.Server
}

func setupHTTPTestEnv(t *testing.T) *testEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	tmp := t.TempDir()

	catStore, err := catalog.NewStore(filepath.Join(tmp, "catalog.db"))
	if err != nil {
		t.Fatalf("catalog store: %v", err)
	}
	t.Cleanup(func() { _ = catStore.Close() })
	if _, err := catStore.SeedIfEmpty(context.Background(), filepath.Join("..", "..", "..", "data", "manga_seed.json")); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("grpc listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(grpcSrv, catalog.NewServer(catStore))
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(func() { grpcSrv.Stop() })

	beStore, err := backend.NewStore(filepath.Join(tmp, "backend.db"))
	if err != nil {
		t.Fatalf("backend store: %v", err)
	}
	t.Cleanup(func() { _ = beStore.Close() })

	mgr := auth.NewManager("http-test-secret", time.Hour)
	catClient, err := grpcclient.NewCatalogClient(lis.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("grpc client: %v", err)
	}
	t.Cleanup(func() { _ = catClient.Close() })

	tcpHub := tcp.NewHub(mgr)
	t.Cleanup(func() { _ = tcpHub.Close() })
	udpSrv := udp.NewServer(mgr)
	t.Cleanup(func() { _ = udpSrv.Close() })
	wsHub := ws.NewHub()
	t.Cleanup(func() { wsHub.Close() })

	srv := httpapi.NewServer(beStore, mgr, catClient, tcpHub, udpSrv, wsHub, "admin-secret")
	return &testEnv{router: srv.Router(), grpcSrv: grpcSrv}
}

func doReq(r *gin.Engine, method, path string, body any, token, adminTok string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if adminTok != "" {
		req.Header.Set("X-Admin-Token", adminTok)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestHTTPEndpointsStatusCodesAndCatalogDown(t *testing.T) {
	env := setupHTTPTestEnv(t)

	w := doReq(env.router, http.MethodPost, "/api/auth/register", models.AuthRequest{Username: "alice", Password: "password123"}, "", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("register expected 201, got %d (%s)", w.Code, w.Body.String())
	}
	var authResp models.AuthResponse
	_ = json.Unmarshal(w.Body.Bytes(), &authResp)

	w = doReq(env.router, http.MethodPost, "/api/auth/register", models.AuthRequest{Username: "alice", Password: "password123"}, "", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate register expected 409, got %d", w.Code)
	}

	w = doReq(env.router, http.MethodPost, "/api/auth/login", models.AuthRequest{Username: "alice", Password: "wrong"}, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong login expected 401, got %d", w.Code)
	}

	w = doReq(env.router, http.MethodGet, "/api/library", nil, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated library expected 401, got %d", w.Code)
	}

	w = doReq(env.router, http.MethodPost, "/api/library", models.AddLibraryRequest{MangaID: "unknown-id", Status: "reading"}, authResp.Token, "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown manga expected 404, got %d", w.Code)
	}
	w = doReq(env.router, http.MethodPost, "/api/library", models.AddLibraryRequest{MangaID: "one-piece", Status: "reading"}, authResp.Token, "")
	if w.Code != http.StatusCreated {
		t.Fatalf("add library expected 201, got %d (%s)", w.Code, w.Body.String())
	}
	w = doReq(env.router, http.MethodPost, "/api/library", models.AddLibraryRequest{MangaID: "one-piece", Status: "reading"}, authResp.Token, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate library expected 409, got %d", w.Code)
	}

	w = doReq(env.router, http.MethodPut, "/api/library/one-piece/progress", models.UpdateProgressRequest{CurrentChapter: 99999}, authResp.Token, "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("chapter out of range expected 400, got %d", w.Code)
	}
	w = doReq(env.router, http.MethodPut, "/api/library/one-piece/progress", models.UpdateProgressRequest{CurrentChapter: 50}, authResp.Token, "")
	if w.Code != http.StatusOK {
		t.Fatalf("valid progress expected 200, got %d", w.Code)
	}

	env.grpcSrv.Stop()
	w = doReq(env.router, http.MethodGet, "/api/manga/one-piece", nil, "", "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("stopped catalog expected 503, got %d", w.Code)
	}
}
