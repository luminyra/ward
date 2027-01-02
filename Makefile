GO ?= go
BUF ?= buf
COVER_MIN ?= 90

# Inside the Luminyra workspace, build against the local libraries in
# ../go.work; a standalone checkout, such as CI, uses published versions.
WORKSPACE := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../go.work)
export GOWORK ?= $(if $(wildcard $(WORKSPACE)),$(WORKSPACE),off)

.DEFAULT_GOAL := help
.PHONY: help generate fmt fmt-check vet fix caskvet lint test test-modules sdk-cover sdk-ward cover check integration dev run image

help: ## List the available targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

generate: ## Generate Go and gateway bindings
	sh scripts/generate.sh "$(GO)" "$(BUF)"

fmt: ## Format Go source files
	gofmt -w .

fmt-check: ## Verify Go source formatting
	@files="$$(gofmt -l .)" || exit 1; \
	test -z "$$files" || { echo "Run gofmt on:"; echo "$$files"; exit 1; }

vet: ## Run Go static analysis
	$(GO) vet ./...
	cd api && $(GO) vet ./...
	cd authz && $(GO) vet ./...
	cd event && $(GO) vet ./...
	cd sdk/go && $(GO) vet ./...

caskvet: ## Check transaction context propagation
	$(GO) tool caskvet ./...

lint: ## Run golangci-lint with .golangci.yml (not part of check)
	golangci-lint run ./...

test: test-modules ## Run unit tests
	$(GO) test -count=1 ./...

# check leaves the other unit tests to the cover targets, which run them with
# the race detector.
test-modules: ## Run the unit tests that no cover target runs
	cd api && $(GO) test -count=1 ./...
	cd authz && $(GO) test -count=1 ./...
	cd event && $(GO) test -count=1 ./...

sdk-cover: ## Test the SDK module with the race detector and check its coverage
	@set -eu; tmp=$$(mktemp -d); trap 'rm -r "$$tmp"' EXIT; \
	cd sdk/go; $(GO) test -race -count=1 -coverprofile="$$tmp/cover" ./...; \
	$(GO) tool cover -func="$$tmp/cover" > "$$tmp/report"; \
	awk -v min="$(COVER_MIN)" '/^total:/ { print "sdk coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }' "$$tmp/report"

sdk-ward: ## Test the SDK in sdk/go/, released or not, against ward's token endpoint
	@set -eu; root=$$(pwd); tmp=$$(mktemp -d); trap 'rm -r "$$tmp"' EXIT; \
	(cd "$$tmp"; unset GOWORK; $(GO) work init "$$root" "$$root/sdk/go"); \
	GOWORK="$$tmp/go.work" $(GO) test -race -count=1 -tags=sdk_source ./test/sdk

fix: ## Fail if go fix would change a file in any module (the CI gate)
	@test -f go.mod && find . -name go.mod -not -path './.git/*' -exec sh -c ' \
		status=0; for mod do \
			dir=$${mod%/*}; out=$$(cd "$$dir" && $(GO) fix -diff ./...) || status=1; \
			if [ -n "$$out" ]; then printf "%s\n" "$$out"; status=1; fi; \
		done; exit $$status' sh {} +

cover: ## Check unit and integration statement coverage with the race detector
	@set -eu; tmp=$$(mktemp -d); trap 'rm -r "$$tmp"' EXIT; \
	./deploy/integration.sh "$(GO)" -shuffle=on -coverpkg=./...,github.com/luminyra/ward/authz -coverprofile="$$tmp/cover"; \
	awk '!/\.pb\.go:/' "$$tmp/cover" > "$$tmp/source"; \
	$(GO) tool cover -func="$$tmp/source" > "$$tmp/report"; \
	awk -v min="$(COVER_MIN)" '/^total:/ { print "source coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }' "$$tmp/report"

check: fmt-check vet fix caskvet test-modules sdk-cover sdk-ward cover ## Run lint, tests, and coverage

integration: ## Run integration tests in a disposable Compose project
	./deploy/integration.sh "$(GO)"

dev: ## Run ward, PostgreSQL, Redis and Mailpit with Compose, with local secrets from deploy/dev.sh
	./deploy/dev.sh
	docker compose --file deploy/compose.yaml --profile dev up --build --wait

run: ## Run ward with the configuration file CONFIG, deploy/ward.local.toml by default
	$(GO) run ./cmd/ward -config $(or $(CONFIG),deploy/ward.local.toml)

image: ## Build the ward image from the workspace root, using go.work
	docker build --build-arg GOPROXY="$$($(GO) env GOPROXY)" -f Dockerfile -t ward:dev ..
