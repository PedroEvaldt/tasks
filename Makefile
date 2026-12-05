# Development tasks. Integration tests need Docker (testcontainers).
.PHONY: run build test test-unit lint fmt sqlc up down logs

run:
	set -a && . ./.env && set +a && go run ./cmd/trilhas serve

build:
	CGO_ENABLED=0 go build -trimpath -o bin/trilhas ./cmd/trilhas

test:
	go test -tags=integration -count=1 ./...

test-unit:
	go test ./...

lint:
	golangci-lint run --build-tags=integration ./...

fmt:
	gofmt -w cmd internal

sqlc:
	sqlc generate

up:
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f app
