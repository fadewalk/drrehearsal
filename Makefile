BINARY := drrehearsal
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/fadewalk/drrehearsal/internal/cli.Version=$(VERSION)

.PHONY: build test lint fmt clean demo docs diagrams release-check

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/drrehearsal

test:
	go test ./...

lint:
	go vet ./...

fmt:
	gofmt -s -w .

clean:
	rm -rf bin dist

# The five-minute path: no infrastructure, no credentials.
demo: build
	./bin/$(BINARY) run examples/01-hello.yaml --yes

# Architecture and lifecycle SVGs shipped with the docs site and README.
diagrams:
	python3 docs/diagrams/build_diagrams.py

# Build the documentation site into docs/.vitepress/dist.
docs: diagrams
	cd docs && npm ci && npm run build

release-check:
	goreleaser check
