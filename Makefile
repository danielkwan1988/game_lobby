BINARY := lobby-server
DEV_MYSQL_PORT ?= 3307
VERSION ?= 0.1.0-dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: help test test-mysql run dev seed dev-up dev-down build build-windows build-macos build-linux build-all docker-build release clean

help:
	@echo "test          运行单元测试（SQLite 夹具，无需外部依赖）"
	@echo "test-mysql    对真 MySQL 跑同一套测试（需先 make dev-up）"
	@echo "dev-up        启动本地 MySQL + Redis"
	@echo "dev-down      停止本地依赖"
	@echo "dev           零依赖本地启动（SQLite，无需 MySQL/Docker）"
	@echo "seed          向本地库播种游戏（SEED_PACKAGE=xxx.zip 指定真实游戏包）"
	@echo "run           本地启动服务（MySQL 模式，需先 dev-up）"
	@echo "build-all     编译 windows/macos/linux 三平台产物"
	@echo "docker-build  构建 Docker 镜像"

test:
	go test ./...

test-mysql:
	TEST_MYSQL_DSN='root:rootpass@tcp(127.0.0.1:$(DEV_MYSQL_PORT))/mysql?charset=utf8mb4&parseTime=true&loc=Local' go test -p 1 ./...

dev-up:
	MYSQL_PORT=$(DEV_MYSQL_PORT) docker compose -f deploy/docker-compose.dev.yml up -d
	@echo "等待 MySQL 就绪…"
	@until docker exec lobby-mysql mysqladmin ping -h127.0.0.1 -uroot -prootpass --silent >/dev/null 2>&1; do sleep 2; done
	@echo "MySQL + Redis 就绪"

dev-down:
	MYSQL_PORT=$(DEV_MYSQL_PORT) docker compose -f deploy/docker-compose.dev.yml down

run:
	DATABASE_DSN='lobby:lobby@tcp(127.0.0.1:$(DEV_MYSQL_PORT))/game_lobby?charset=utf8mb4&parseTime=true&loc=Local' go run ./cmd/server

# Zero-dependency local run: SQLite file database, no MySQL/Redis/Docker.
dev:
	mkdir -p data
	DATABASE_DRIVER=sqlite DATABASE_DSN=./data/lobby.db \
	SECURITY_JWT_SECRET=local-dev-secret \
	SECURITY_SUPER_ADMIN_EMAIL=admin@lobby.local \
	SECURITY_SUPER_ADMIN_PASSWORD=admin12345 \
	go run ./cmd/server

# Seed demo games into the local SQLite database (server may be running).
seed:
	go run ./cmd/e2eseed -db ./data/lobby.db -package $(SEED_PACKAGE)

build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o release/$(BINARY) ./cmd/server

build-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o release/$(BINARY)-windows-amd64.exe ./cmd/server

build-macos:
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags "$(LDFLAGS)" -o release/$(BINARY)-darwin-arm64 ./cmd/server
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o release/$(BINARY)-darwin-amd64 ./cmd/server

build-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$(LDFLAGS)" -o release/$(BINARY)-linux-amd64 ./cmd/server

build-all: build-windows build-macos build-linux

# The image is runtime-only: cross-compile on this machine first, then pack.
# No Go/npm downloads happen inside the build, so it works behind restricted
# networks and matches exactly what was tested.
docker-build: build-linux
	docker build -t upside-down-lobby:$(VERSION) .

# One command for a full release: web bundle + all platform binaries + image.
release: build-all docker-build

clean:
	rm -rf release data
