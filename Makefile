.PHONY: help test run-catalog run-backend tidy

help:
	@echo "Available targets:"
	@echo "  make test         - Run all Go tests"
	@echo "  make run-catalog  - Run catalog service"
	@echo "  make run-backend  - Run backend service"
	@echo "  make tidy         - Tidy go.mod and go.sum"

test:
	go test -v ./...

run-catalog:
	go run ./cmd/catalog

run-backend:
	go run ./cmd/backend

tidy:
	go mod tidy
