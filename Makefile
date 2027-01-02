
-include .env
export

# --- Config vars ---
DB_URL=$(POSTGRES_CONN_STR)
MIGRATIONS_DIR=scripts/migrations
COMPOSE_FILE=deployments/docker-compose.yaml
PROTO_DIR=api/proto
PKG_DIR=pkg

# find all .protos
PROTO_FILES=$(shell find ./$(PROTO_DIR) -path ./$(PROTO_DIR)/google -prune -o -name "*.proto" -print)

.PHONY: run gen-proto docker-up docker-down migrate-create migrate-up migrate-down migrate-rollback migrate-version

# --- Run ---
run:
	go run ./cmd/gateway/main.go

# --- gRPC gen ---
# Ищем только наши .proto, игнорируя google/api

SWAGGER_DIR=docs/swagger

gen-proto:
	@echo "🔄 Start..."
	mkdir -p $(PKG_DIR) $(SWAGGER_DIR)
	protoc --proto_path=$(PROTO_DIR) \
	       --openapiv2_out=$(SWAGGER_DIR) \
	       --openapiv2_opt=allow_merge=true,merge_file_name=api \
	       $(PROTO_FILES)
	@for file in $(PROTO_FILES); do \
		echo "📦 Compile $$file..."; \
		protoc --proto_path=$(PROTO_DIR) \
		       --go_out=$(PKG_DIR) --go_opt=paths=source_relative \
		       --go-grpc_out=$(PKG_DIR) --go-grpc_opt=paths=source_relative \
		       --grpc-gateway_out=$(PKG_DIR) --grpc-gateway_opt=paths=source_relative \
		       $$file; \
	done
	@echo "✅ Done!"

# start all services
docker-up:
	docker compose --env-file .env -f $(COMPOSE_FILE) --project-directory . up -d

# down DB
docker-down:
	docker compose --env-file .env -f $(COMPOSE_FILE) --project-directory . down

# new migration (e.g. make migrate-create name=init_schema)
migrate-create:
	migrate create -ext sql -dir $(MIGRATIONS_DIR) -seq $(name)

# apply all
migrate-up:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" up

# reset all migrations
migrate-down:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" down

# rollback last one
migrate-rollback:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" down 1

# current state
migrate-version:
	migrate -path $(MIGRATIONS_DIR) -database "$(DB_URL)" version
