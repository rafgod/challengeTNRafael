.PHONY: help deps test test-cover run build clean loadtest

help:
	@echo "Comandos:"
	@echo "  make deps       - Descarga dependencias"
	@echo "  make test       - Ejecuta pruebas"
	@echo "  make test-cover - Pruebas con cobertura"
	@echo "  make run        - Inicia API en :8090"
	@echo "  make loadtest   - 1000 POST concurrentes (-n / -c override)"
	@echo "  make build      - Compila binario"
	@echo "  make clean      - Limpia artefactos"

deps:
	go mod download
	go mod tidy

test:
	go test ./... -race -count=1

test-cover:
	go test ./... -race -count=1 -coverprofile=coverage.out
	go tool cover -func=coverage.out

run:
	go run ./cmd/api

loadtest:
	go run ./cmd/loadtest -n 1000 -c 50

build:
	go build -o bin/challengeTNRafael ./cmd/api

clean:
	rm -rf bin coverage.out
