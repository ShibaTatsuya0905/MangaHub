package main

import (
	"log"
	"net/http"
	"os"

	"mangahub/internal/catalog"
)

func main() {
	addr := envOrDefault("CATALOG_ADDR", ":9090")
	seedPath := envOrDefault("MANGA_SEED_PATH", "data/manga_seed.json")

	store, err := catalog.LoadFromFile(seedPath)
	if err != nil {
		log.Printf("warning: could not load seed (%v), starting empty catalog", err)
		store = catalog.NewStore()
	}

	srv := catalog.NewServer(store)
	log.Printf("Catalog service listening on %s", addr)
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func envOrDefault(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}
