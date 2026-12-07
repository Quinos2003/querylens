SHELL := /bin/bash
COMPOSE := docker compose -f deploy/docker-compose.yml
# Load .env without overriding variables already set in the environment, so VAR=x make target works.
ENV := set -a; [ -f .env ] && eval "$$(grep -E '^[A-Za-z_][A-Za-z0-9_]*=' .env | sed -E 's/^([A-Za-z_][A-Za-z0-9_]*)=(.*)$$/: "$${\1:=\2}"/')"; set +a;

.PHONY: build up up-ollama pull-llm down reset migrate index run run-http test test-integration vet

build:
	go build -o bin/querylens ./cmd/querylens
	go build -o bin/querylens-index ./cmd/querylens-index

up:
	$(COMPOSE) up -d --wait postgres

up-ollama:
	$(COMPOSE) --profile ollama up -d --wait
	$(COMPOSE) exec ollama ollama pull nomic-embed-text

pull-llm:
	$(COMPOSE) exec ollama ollama pull $${QUERYLENS_LLM_MODEL:-qwen2.5-coder:7b}

down:
	$(COMPOSE) down

reset:
	$(COMPOSE) down -v

migrate: build
	$(ENV) ./bin/querylens-index migrate

index: build
	$(ENV) ./bin/querylens-index all

run: build
	$(ENV) ./bin/querylens

run-http: build
	$(ENV) QUERYLENS_TRANSPORT=http ./bin/querylens

vet:
	go vet ./...

test:
	go test ./...

test-integration:
	$(ENV) go test -tags integration -count=1 ./...
