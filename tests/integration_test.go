package tests

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"mangahub/internal/backend/auth"
	"mangahub/internal/backend/grpcclient"
	"mangahub/internal/backend/httpapi"
	"mangahub/internal/catalog"
)

func TestEndToEndCatalogAndBackendFlow(t *testing.T) {
	seedPath := filepath.Join("..", "data", "manga_seed.json")
	store, err := catalog.LoadFromFile(seedPath)
	if err != nil {
		t.Fatalf("LoadFromFile failed: %v", err)
	}

	catServer := httptest.NewServer(catalog.NewServer(store).Handler())
	defer catServer.Close()

	backendHandler := httpapi.NewServer(
		auth.NewManager("integration-secret", time.Hour),
		grpcclient.NewClient(catServer.URL, 2*time.Second),
	).Handler()
	backendServer := httptest.NewServer(backendHandler)
	defer backendServer.Close()

	// 1. Login/register flow
	regResp, err := http.Post(
		backendServer.URL+"/auth/register",
		"application/json",
		bytes.NewBufferString(`{"username":"reader1","password":"secret123"}`),
	)
	if err != nil {
		t.Fatalf("register request failed: %v", err)
	}
	defer regResp.Body.Close()
	if regResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", regResp.StatusCode)
	}

	var authOut struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(regResp.Body).Decode(&authOut); err != nil {
		t.Fatalf("decode auth response failed: %v", err)
	}

	// 2. Fetch catalog through backend
	mangaResp, err := http.Get(backendServer.URL + "/manga/manga-1")
	if err != nil {
		t.Fatalf("get manga failed: %v", err)
	}
	defer mangaResp.Body.Close()
	if mangaResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for manga-1, got %d", mangaResp.StatusCode)
	}

	// 3. Update reading progress
	req, err := http.NewRequest(
		http.MethodPut,
		backendServer.URL+"/library/manga-1",
		bytes.NewBufferString(`{"chapter":100}`),
	)
	if err != nil {
		t.Fatalf("new request failed: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+authOut.Token)
	req.Header.Set("Content-Type", "application/json")

	libResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("update progress failed: %v", err)
	}
	defer libResp.Body.Close()
	if libResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on progress update, got %d", libResp.StatusCode)
	}
}
