package catalog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestCatalogStoreAndHandlers(t *testing.T) {
	seedPath := filepath.Join("..", "..", "data", "manga_seed.json")
	store, err := LoadFromFile(seedPath)
	if err != nil {
		t.Fatalf("LoadFromFile failed: %v", err)
	}

	srv := NewServer(store).Handler()

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/catalog/manga?genre=Action", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	var listResp struct {
		Items []Manga `json:"items"`
		Total int     `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if listResp.Total < 2 {
		t.Fatalf("expected at least 2 action manga, got %d", listResp.Total)
	}

	recItem := httptest.NewRecorder()
	srv.ServeHTTP(recItem, httptest.NewRequest(http.MethodGet, "/catalog/manga/manga-1", nil))
	if recItem.Code != http.StatusOK {
		t.Fatalf("expected 200 for manga-1, got %d", recItem.Code)
	}

	recMissing := httptest.NewRecorder()
	srv.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/catalog/manga/unknown-id", nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown id, got %d", recMissing.Code)
	}
}
