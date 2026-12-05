.PHONY: generate css build test test-integration e2e lint ci clean

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "0.1.0-dev")
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "dev")
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)

PATH := $(HOME)/.local/bin:$(HOME)/.local/go/bin:$(PATH)
export PATH

generate:
	templ generate

css:
	tailwindcss -i web/css/input.css -o web/assets/app.css --minify

build: generate css
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/woodev ./cmd/woodev

test: generate css
	go test -race ./...

test-integration: generate css
	go test -tags=integration -race -v ./...

e2e: build
	cd e2e && npx --no-install playwright test

lint: generate css
	golangci-lint run ./...

ci:
	./scripts/ci-local.sh

clean:
	rm -rf bin/ web/assets/app.css
