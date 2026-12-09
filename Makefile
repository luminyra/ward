GO ?= go
BUF ?= buf
COVER_MIN ?= 90

export GOWORK := off

.DEFAULT_GOAL := help
.PHONY: help generate fmt fmt-check vet caskvet test cover check integration run

help: ## List the available targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

generate: ## Generate Go and gateway bindings
	$(BUF) generate

fmt: ## Format Go source files
	gofmt -w .

fmt-check: ## Verify Go source formatting
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

vet: ## Run Go static analysis
	$(GO) vet ./...

caskvet: ## Check transaction context propagation
	$(GO) tool caskvet ./...

test: ## Run unit tests
	$(GO) test -count=1 ./...

cover: ## Check statement coverage with the race detector
	@set -eu; out=$$(mktemp); trap 'unlink "$$out"' EXIT; \
	$(GO) test -race -count=1 -shuffle=on -coverprofile="$$out" ./...; \
	$(GO) tool cover -func="$$out" | awk -v min="$(COVER_MIN)" '/^total:/ { print "coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }'

check: fmt-check vet caskvet test cover ## Run lint, tests, and coverage

integration: ## Run integration tests in a disposable Compose project
	./deploy/integration.sh "$(GO)"

run: ## Run ward with configuration from the environment
	$(GO) run ./cmd/ward
