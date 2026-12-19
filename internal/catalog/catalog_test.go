package catalog_test

import (
	"context"
	"path/filepath"
	"testing"

	"mangahub/internal/catalog"
	"mangahub/proto/catalogpb"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestStoreSeedSearchAndUpdate(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "catalog.db")
	seedPath := filepath.Join("..", "..", "data", "manga_seed.json")

	store, err := catalog.NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	n, err := store.SeedIfEmpty(ctx, seedPath)
	if err != nil {
		t.Fatalf("SeedIfEmpty: %v", err)
	}
	if n < 30 {
		t.Fatalf("expected >= 30 seeded manga, got %d", n)
	}

	n2, err := store.SeedIfEmpty(ctx, seedPath)
	if err != nil || n2 != 0 {
		t.Fatalf("expected 0 on second seed, got n=%d err=%v", n2, err)
	}

	items, err := store.SearchManga(ctx, "one piece", "", "")
	if err != nil || len(items) == 0 || items[0].ID != "one-piece" {
		t.Fatalf("SearchManga failed: items=%+v err=%v", items, err)
	}

	none, err := store.SearchManga(ctx, "nonexistent-xyz-manga", "", "")
	if err != nil || len(none) != 0 {
		t.Fatalf("expected empty search result, got %+v err=%v", none, err)
	}

	srv := catalog.NewServer(store)

	_, err = srv.GetManga(ctx, &catalogpb.GetMangaRequest{Id: "does-not-exist"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound, got %v", err)
	}

	before, err := srv.GetManga(ctx, &catalogpb.GetMangaRequest{Id: "one-piece"})
	if err != nil {
		t.Fatalf("GetManga: %v", err)
	}
	updated, err := srv.UpdateChapters(ctx, &catalogpb.UpdateChaptersRequest{Id: "one-piece", TotalChapters: 0})
	if err != nil {
		t.Fatalf("UpdateChapters: %v", err)
	}
	if updated.Manga.TotalChapters != before.Manga.TotalChapters+1 {
		t.Fatalf("expected %d chapters, got %d", before.Manga.TotalChapters+1, updated.Manga.TotalChapters)
	}

	_, err = srv.UpdateChapters(ctx, &catalogpb.UpdateChaptersRequest{Id: "one-piece", TotalChapters: 1})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}
}
