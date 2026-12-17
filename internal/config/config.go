package config

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	HTTPAddr      string
	TCPAddr       string
	UDPAddr       string
	GRPCAddr      string
	BackendDBPath string
	CatalogDBPath string
	SeedPath      string
	JWTSecret     string
	AdminToken    string
	GRPCTimeout   time.Duration
	BackendURL    string
	WSURL         string
}

func Load() Config {
	_ = godotenv.Load()

	timeoutMS := getEnvInt("GRPC_TIMEOUT_MS", 3000)

	return Config{
		HTTPAddr:      getEnv("HTTP_ADDR", "127.0.0.1:8080"),
		TCPAddr:       getEnv("TCP_ADDR", "127.0.0.1:9090"),
		UDPAddr:       getEnv("UDP_ADDR", "127.0.0.1:9091"),
		GRPCAddr:      getEnv("GRPC_ADDR", "127.0.0.1:9092"),
		BackendDBPath: getEnv("BACKEND_DB_PATH", "./data/backend.db"),
		CatalogDBPath: getEnv("CATALOG_DB_PATH", "./data/catalog.db"),
		SeedPath:      getEnv("SEED_PATH", "./data/manga_seed.json"),
		JWTSecret:     getEnv("JWT_SECRET", "dev-jwt-secret"),
		AdminToken:    getEnv("ADMIN_TOKEN", "dev-admin-token"),
		GRPCTimeout:   time.Duration(timeoutMS) * time.Millisecond,
		BackendURL:    getEnv("BACKEND_URL", "http://127.0.0.1:8080"),
		WSURL:         getEnv("WS_URL", "ws://127.0.0.1:8080/ws"),
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
