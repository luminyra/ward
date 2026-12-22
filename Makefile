GO ?= go
BUF ?= buf
COVER_MIN ?= 90

# Inside the Luminyra workspace, build against the local libraries in
# ../go.work; a standalone checkout, such as CI, uses published versions.
WORKSPACE := $(abspath $(dir $(lastword $(MAKEFILE_LIST)))../go.work)
export GOWORK ?= $(if $(wildcard $(WORKSPACE)),$(WORKSPACE),off)

.DEFAULT_GOAL := help
.PHONY: help generate fmt fmt-check vet fix caskvet lint test sdk-cover cover check integration dev run image web web-check

help: ## List the available targets
	@awk 'BEGIN { FS = ":.*## " } /^[a-z-]+:.*## / { printf "  %-12s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

generate: ## Generate Go and gateway bindings
	sh scripts/generate.sh "$(GO)" "$(BUF)"

fmt: ## Format Go source files
	gofmt -w .

fmt-check: ## Verify Go source formatting
	@files="$$(gofmt -l .)"; if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

vet: ## Run Go static analysis
	$(GO) vet ./...
	cd api && $(GO) vet ./...
	cd authz && $(GO) vet ./...
	cd event && $(GO) vet ./...
	cd sdk && $(GO) vet ./...

caskvet: ## Check transaction context propagation
	$(GO) tool caskvet ./...

lint: ## Run golangci-lint with .golangci.yml (not part of check)
	golangci-lint run ./...

test: ## Run unit tests
	$(GO) test -count=1 ./...
	cd api && $(GO) test -count=1 ./...
	cd authz && $(GO) test -count=1 ./...
	cd event && $(GO) test -count=1 ./...

sdk-cover: ## Test the SDK module with the race detector and check its coverage
	@set -eu; out=$$(mktemp); trap 'rm -f "$$out"' EXIT; \
	cd sdk; $(GO) test -race -count=1 -coverprofile="$$out" ./...; \
	$(GO) tool cover -func="$$out" | awk -v min="$(COVER_MIN)" '/^total:/ { print "sdk coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }'

fix: ## Fail if go fix would change a file in any module (the CI gate)
	@status=0; for mod in $$(find . -name go.mod -not -path './.git/*' | sort); do \
		dir=$$(dirname "$$mod"); out=$$(cd "$$dir" && $(GO) fix -diff ./...); \
		if [ -n "$$out" ]; then printf '%s\n' "$$out"; status=1; fi; \
	done; exit $$status

cover: ## Check unit and integration statement coverage with the race detector
	@set -eu; out=$$(mktemp); source=$$(mktemp); trap 'rm -f "$$out" "$$source"' EXIT; \
	./deploy/integration.sh "$(GO)" -shuffle=on -coverpkg=./...,github.com/luminyra/ward/authz -coverprofile="$$out"; \
	awk '!/\.pb\.go:/' "$$out" > "$$source"; \
	$(GO) tool cover -func="$$source" | awk -v min="$(COVER_MIN)" '/^total:/ { print "source coverage: " $$NF " (minimum " min "%)"; found = 1; pass = $$NF+0 >= min } END { exit !(found && pass) }'

check: fmt-check vet fix caskvet test sdk-cover cover ## Run lint, tests, and coverage

integration: ## Run integration tests in a disposable Compose project
	./deploy/integration.sh "$(GO)"

dev: ## Run ward, PostgreSQL, Redis and Mailpit with Compose, with local secrets from deploy/dev.sh
	./deploy/dev.sh
	docker compose --file deploy/compose.yaml --profile dev up --build --wait

run: ## Run ward with the configuration file CONFIG, deploy/ward.local.toml by default
	$(GO) run ./cmd/ward -config $(or $(CONFIG),deploy/ward.local.toml)

image: ## Build the ward image from the workspace root, using go.work
	docker build --build-arg GOPROXY="$$($(GO) env GOPROXY)" -f Dockerfile -t ward:dev ..

web: ## Build the web console into web/dist, a static site deployed apart from ward
	cd web && pnpm install --frozen-lockfile && pnpm build

web-check: ## Lint, type check, test and build the web console
	cd web && pnpm install --frozen-lockfile && pnpm lint && pnpm types:check && pnpm test && pnpm build
