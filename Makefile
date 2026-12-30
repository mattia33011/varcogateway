# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0

.PHONY: generate check-generated test test-go test-postgresql test-cluster test-browser envtest-version test-web lint lint-contract lint-go lint-web lint-chart lint-release build build-web build-bin image

# Installed again when the lockfile changes.
WEB_DEPS := web/node_modules/.package-lock.json
REDOCLY_DEPS := tools/redocly/node_modules/.package-lock.json

REDOCLY := REDOCLY_TELEMETRY=off REDOCLY_SUPPRESS_UPDATE_NOTICE=true tools/redocly/node_modules/.bin/redocly

# Kubernetes version of the API server and etcd started by the envtest tests,
# that of the local cluster in dev/cluster. setup-envtest downloads them once
# into a directory ignored by git; CI caches it.
ENVTEST_K8S_VERSION := 1.35.0
ENVTEST_DIR := $(CURDIR)/.local/envtest

# Version printed by 'varco -version'. The release sets it from the tag.
VERSION ?= dev

# Name of the local container image. Nothing pushes it.
IMAGE ?= varco:dev

$(WEB_DEPS): web/package.json web/package-lock.json
	cd web && npm ci

$(REDOCLY_DEPS): tools/redocly/package.json tools/redocly/package-lock.json
	cd tools/redocly && npm ci

generate: $(WEB_DEPS)
	go generate ./...
	cd web && npm run generate

# Fails when the committed generated code is stale. Needs a clean work tree.
check-generated: generate
	@changes=$$(git status --porcelain) || exit 1; \
	if [ -n "$$changes" ]; then \
		echo "The work tree is not clean after 'make generate':"; \
		echo "$$changes"; \
		git diff; \
		exit 1; \
	fi

test: test-go test-web

test-go:
	@assets="$$(go tool setup-envtest use $(ENVTEST_K8S_VERSION) --bin-dir '$(ENVTEST_DIR)' -p path)" && \
	echo "KUBEBUILDER_ASSETS=$$assets" && \
	KUBEBUILDER_ASSETS="$$assets" go test -race ./...

# The tests that use the database again, on the PostgreSQL that dev/postgresql.sh
# started in Docker: eval "$(dev/postgresql.sh start)". 'make test-go' has them on
# SQLite, and leaves out those of PostgreSQL alone unless it is there.
test-postgresql:
	@test -n "$$VARCO_TEST_POSTGRESQL" || { echo 'no PostgreSQL: eval "$$(dev/postgresql.sh start)"'; exit 1; }
	@assets="$$(go tool setup-envtest use $(ENVTEST_K8S_VERSION) --bin-dir '$(ENVTEST_DIR)' -p path)" && \
	KUBEBUILDER_ASSETS="$$assets" go test -race -count=1 ./internal/database/... ./internal/history ./internal/replicas ./internal/session && \
	KUBEBUILDER_ASSETS="$$assets" go test -race -count=1 -run 'TwoReplicas|CopyHistory' ./cmd/varco

# End to end test on a k3d cluster with agentgateway (dev/cluster/e2e.sh). Needs
# Docker, k3d, kubectl and helm, and takes minutes: it is not part of 'make test'.
test-cluster:
	dev/cluster/e2e.sh

# Browser checks of the built panel with the mocks (web/e2e-browser): real
# Chromium, axe with contrast, keyboard flows, screenshots in web/screenshots.
# Needs the browser once ('cd web && npx playwright install chromium') and is not
# part of 'make test' or 'make lint'.
test-browser: $(WEB_DEPS)
	cd web && npm run test:browser

# Printed for the key of the CI cache.
envtest-version:
	@echo $(ENVTEST_K8S_VERSION)

test-web: $(WEB_DEPS)
	cd web && npm test

lint: lint-contract lint-go lint-web lint-chart lint-release

lint-contract: $(REDOCLY_DEPS)
	$(REDOCLY) lint --config tools/redocly/redocly.yaml api/openapi.yaml

lint-go:
	go vet ./...
	go tool golangci-lint config verify
	go tool golangci-lint run

# Lint, render and check the Helm chart without a cluster (needs helm).
lint-chart:
	dev/chart/check.sh

# Tests of the scripts of the release workflow (dev/release), no network needed.
lint-release:
	dev/release/test.sh

# Type check, ESLint and Prettier.
lint-web: $(WEB_DEPS)
	cd web && npm run lint

build: build-web
	$(MAKE) build-bin

build-web: $(WEB_DEPS)
	cd web && npm run build

# Embeds web/dist as it is, which must hold a build of the panel.
build-bin:
	@test -f web/dist/index.html || { echo "web/dist holds no build of the panel: run 'make build'"; exit 1; }
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/varco ./cmd/varco

image:
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE) .
