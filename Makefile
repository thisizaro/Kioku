# Kioku build, test and quality gates. See AGENTS.md "Build and test" and docs/ARCHITECTURE.md section 16.
# Targets that need code under cmd/ or internal/ work once T0.1 has scaffolded the module.

SHELL := /usr/bin/env bash
GO ?= go
export GOTOOLCHAIN ?= local
BIN := bin/kioku
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

.PHONY: help fmt fmt-check vet lint test test-integration test-defect cover build vuln decisions check run migrate-up migrate-down docker-build tools clean

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

fmt: ## format code (gofmt + goimports via golangci-lint)
	golangci-lint fmt ./...

fmt-check: ## fail if any Go file is not gofmt-formatted
	@out="$$(gofmt -l $$(git ls-files '*.go' 2>/dev/null))"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet: ## go vet
	$(GO) vet ./...

lint: ## golangci-lint v2 (config in .golangci.yml)
	golangci-lint run --build-tags integration ./...

test: ## unit tests, no database
	$(GO) test -race -count=1 ./...

test-integration: ## store + e2e tests against Postgres (needs DATABASE_URL)
	@if [ -z "$$DATABASE_URL" ]; then echo "DATABASE_URL is not set (dev container sets it; see .devcontainer/compose.yaml)"; exit 1; fi
	$(GO) test -race -count=1 -tags integration ./...

test-defect: ## failing tests for known, unfixed defects (expected to fail)
	-$(GO) test -count=1 -tags defect -run TestDefect ./...

cover: ## coverage gates (85% core packages, 75% total), unit + integration
	@if [ -z "$$DATABASE_URL" ]; then echo "DATABASE_URL is not set"; exit 1; fi
	$(GO) test -count=1 -tags integration -coverpkg=./internal/... -coverprofile=coverage.out ./...
	scripts/cover-gate.sh coverage.out

build: ## static binary in bin/
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/kioku

vuln: ## known vulnerabilities in dependencies and stdlib
	govulncheck ./...

decisions: ## validate docs/decisions.jsonl
	scripts/check-decisions.sh

check: fmt-check vet lint test build vuln decisions ## everything a commit must pass

run: ## run the server locally on :8080
	$(GO) run ./cmd/kioku serve

migrate-up: ## apply migrations to DATABASE_URL
	$(GO) run ./cmd/kioku migrate up

migrate-down: ## roll back one migration
	$(GO) run ./cmd/kioku migrate down

docker-build: ## build the production image (needs Docker)
	docker build --build-arg VERSION=$(VERSION) -t kioku:$(VERSION) .

tools: ## install dev tools (the dev container does this on create)
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
	$(GO) install golang.org/x/vuln/cmd/govulncheck@latest
	$(GO) install golang.org/x/tools/gopls@latest

clean:
	rm -rf bin coverage.out
