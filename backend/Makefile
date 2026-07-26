GO ?= go

.PHONY: fmt vet test cover build run up down

fmt:
	$(GO)fmt -w ./cmd ./internal

vet:
	$(GO) vet ./...

test:
	$(GO) test ./... -race -cover

cover:
	$(GO) test ./... -coverprofile=coverage.out && $(GO) tool cover -func=coverage.out | tail -1

build:
	$(GO) build -o bin/api ./cmd/api

run:
	$(GO) run ./cmd/api

up:
	docker compose -f ../deploy/docker-compose.yml up -d

down:
	docker compose -f ../deploy/docker-compose.yml down
