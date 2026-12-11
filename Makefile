# Development tasks. Integration tests need Docker (testcontainers).
.PHONY: run build test test-unit test-ext lint fmt sqlc up down logs

run:
	set -a && . ./.env && set +a && go run ./cmd/trilhas serve

build:
	CGO_ENABLED=0 go build -trimpath -o bin/trilhas ./cmd/trilhas

test:
	go test -tags=integration -count=1 ./...

test-unit:
	go test ./...

# The Udemy extension's pure helpers (needs Node 18+).
test-ext:
	node --test extensions/udemy-sync/lib.test.js

lint:
	golangci-lint run --build-tags=integration ./...

fmt:
	gofmt -w cmd internal

sqlc:
	sqlc generate

# Local development: compose.dev.yaml also publishes PostgreSQL on
# 127.0.0.1:5433 for `make run`. On the server, use plain `docker compose`.
DEV_COMPOSE = docker compose -f compose.yaml -f compose.dev.yaml

up:
	$(DEV_COMPOSE) up -d --build

down:
	$(DEV_COMPOSE) down

logs:
	$(DEV_COMPOSE) logs -f app
