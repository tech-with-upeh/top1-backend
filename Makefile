
.DEFAULT_GOAL := list

-include .env
export

MIGRATE = migrate
MIGRATIONS_PATH = ./migrations

.PHONY: list migrate-up migrate-down migrate-down-all migrate-create migrate-version migrate-force swagger build dev dev-api dev-worker test test-race docker-up docker-down docker-logs docker-reset docker-ps

# Display all available commands
list:
	@echo ""
	@echo "Top1 Backend - Available Commands"
	@echo "================================="
	@echo ""
	@echo "Development:"
	@echo "  make dev              Start API and worker concurrently"
	@echo "  make dev-api          Start API with Air hot reload"
	@echo "  make dev-worker       Start worker with Air hot reload"
	@echo ""
	@echo "Build:"
	@echo "  make build            Build API and worker binaries"
	@echo "  make swagger          Generate Swagger documentation"
	@echo "  make test             Run unit tests"
	@echo "  make test-race        Run unit tests with the race detector"
	@echo ""
	@echo "Database Migrations:"
	@echo "  make migrate-up       Apply all pending migrations"
	@echo "  make migrate-down     Roll back migrations (default: 1)"
	@echo "  make migrate-down STEP=2  Roll back 2 migrations"
	@echo "  make migrate-down-all Roll back all migrations"
	@echo "  make migrate-create NAME=create_users  Create a migration"
	@echo "  make migrate-version  Show current migration version"
	@echo "  make migrate-force VERSION=1  Force migration version"
	@echo ""
	@echo "Docker (dev stack):"
	@echo "  make docker-up        Start Postgres, Redis, Mailpit, Adminer, API and worker"
	@echo "  make docker-down      Stop the stack"
	@echo "  make docker-logs      Follow API and worker logs"
	@echo "  make docker-reset     Stop and delete volumes (fresh database)"
	@echo "  make docker-ps        Show container status"
	@echo ""

# Database migrations
migrate-up:
	$(MIGRATE) -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" up

migrate-down:
	$(MIGRATE) -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down $(or $(STEP),1)

migrate-down-all:
	$(MIGRATE) -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" down -all

migrate-create:
	$(MIGRATE) create -ext sql -dir $(MIGRATIONS_PATH) -seq $(NAME)

migrate-version:
	$(MIGRATE) -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" version

migrate-force:
	$(MIGRATE) -path $(MIGRATIONS_PATH) -database "$(DATABASE_URL)" force $(VERSION)

# Documentation
swagger:
	swag init -g cmd/api/main.go -o docs --parseInternal

# Build
build:
	go build -o bin/api ./cmd/api
	go build -o bin/worker ./cmd/worker

# Tests
test:
	go test ./...

test-race:
	go test -race ./...

# Development
dev-api:
	air -c .air.api.toml

dev-worker:
	air -c .air.worker.toml

dev:
	$(MAKE) -j2 dev-api dev-worker

# Docker (development)
docker-up:
	docker compose up --build

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f api worker

docker-reset:
	docker compose down -v

docker-ps:
	docker compose ps
