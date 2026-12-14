.PHONY: test build build-web install run dev

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildDate=$(DATE)
INSTALL_DIR ?= $(HOME)/.local/bin

test:
	go test -race ./...

build-web:
	cd web && pnpm install && pnpm build
	rm -rf internal/server/webdist/*
	cp -R web/dist/* internal/server/webdist/

build: build-web
	mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/clowder ./cmd/clowder

install: build
	mkdir -p "$(INSTALL_DIR)"
	cp bin/clowder "$(INSTALL_DIR)/.clowder.tmp"
	chmod 0755 "$(INSTALL_DIR)/.clowder.tmp"
	mv -f "$(INSTALL_DIR)/.clowder.tmp" "$(INSTALL_DIR)/clowder"
	@echo "Installed $(VERSION) to $(INSTALL_DIR)/clowder"

run:
	go run ./cmd/clowder
