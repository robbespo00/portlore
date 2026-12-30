.PHONY: build run check test fmt

build:
	go build -o bin/portlore ./cmd/portlore

run:
	PORTLORE_MEMORY=bin/dev-memory.json go run ./cmd/portlore serve --port 7118

test:
	go test -race ./...
	node --test internal/server/view_test.mjs

check: test
	go vet ./...
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "run make fmt"; exit 1; }

fmt:
	gofmt -w .
