package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/grpcclient"
	"mangahub/internal/catalog"
)

func TestAuthAndLibraryEndpoints(t *testing.T) {
	store := catalog.NewStore()
	store.Upsert(catalog.Manga{
		ID:            "manga-1",
		Title:         "One Piece",
		Author:        "Eiichiro Oda",
		Status:        "ongoing",
		TotalChapters: 1130,
		Genres:        []string{"Action"},
	})

	catSrv := httptest.NewServer(catalog.NewServer(store).Handler())
	defer catSrv.Close()

	api := NewServer(
		auth.NewManager("test-secret", time.Hour),
		grpcclient.NewClient(catSrv.URL, 2*time.Second),
	).Handler()

	// Register
	regBody := []byte(`{"username":"seira","password":"password123"}`)
	regRec := httptest.NewRecorder()
	api.ServeHTTP(regRec, httptest.NewRequest(http.MethodPost, "/auth/register", bytes.NewReader(regBody)))
	if regRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on register, got %d: %s", regRec.Code, regRec.Body.String())
	}

	var regResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(regRec.Body.Bytes(), &regResp)
	if regResp.Token == "" {
		t.Fatal("expected non-empty token")
	}

	// List manga via catalog client
	listRec := httptest.NewRecorder()
	api.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/manga", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /manga, got %d", listRec.Code)
	}

	// Update progress with Bearer token
	putReq := httptest.NewRequest(http.MethodPut, "/library/manga-1", bytes.NewReader([]byte(`{"chapter":42}`)))
	putReq.Header.Set("Authorization", "Bearer "+regResp.Token)
	putRec := httptest.NewRecorder()
	api.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /library/manga-1, got %d", putRec.Code)
	}

	// Read library
	getLibReq := httptest.NewRequest(http.MethodGet, "/library", nil)
	getLibReq.Header.Set("Authorization", "Bearer "+regResp.Token)
	getLibRec := httptest.NewRecorder()
	api.ServeHTTP(getLibRec, getLibReq)
	if getLibRec.Code != http.StatusOK || !bytes.Contains(getLibRec.Body.Bytes(), []byte(`"manga-1":42`)) {
		t.Fatalf("unexpected library response: %d %s", getLibRec.Code, getLibRec.Body.String())
	}
}
