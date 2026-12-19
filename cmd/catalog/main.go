package main

import (
	"context"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mangahub/internal/catalog"
	"mangahub/internal/config"
	"mangahub/proto/catalogpb"

	"google.golang.org/grpc"
)

func main() {
	cfg := config.Load()

	addr := flag.String("addr", cfg.GRPCAddr, "gRPC listen address")
	dbPath := flag.String("db", cfg.CatalogDBPath, "catalog sqlite path")
	seedPath := flag.String("seed", cfg.SeedPath, "seed json path")
	flag.Parse()

	store, err := catalog.NewStore(*dbPath)
	if err != nil {
		log.Fatalf("[Catalog] open store: %v", err)
	}
	defer store.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	seeded, err := store.SeedIfEmpty(ctx, *seedPath)
	cancel()
	if err != nil {
		log.Fatalf("[Catalog] seed database: %v", err)
	}
	if seeded > 0 {
		log.Printf("[Catalog] seeded %d manga records", seeded)
	}

	lis, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("[Catalog] listen %s: %v", *addr, err)
	}

	grpcServer := grpc.NewServer()
	catalogpb.RegisterCatalogServiceServer(grpcServer, catalog.NewServer(store))

	go func() {
		log.Printf("[Catalog] gRPC server listening on %s", *addr)
		if err := grpcServer.Serve(lis); err != nil {
			log.Fatalf("[Catalog] serve error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("[Catalog] shutting down...")
	grpcServer.GracefulStop()
}
