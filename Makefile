.PHONY: test build build-web run dev

test:
	go test -race ./...

build-web:
	cd web && pnpm install && pnpm build
	rm -rf internal/server/webdist/*
	cp -R web/dist/* internal/server/webdist/

build: build-web
	mkdir -p bin
	go build -o bin/clowder ./cmd/clowder

run:
	go run ./cmd/clowder
