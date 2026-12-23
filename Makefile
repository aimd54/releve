# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0

SHELL := bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

.PHONY: help
help: ## List the targets
	@grep -hE '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | \
	  awk 'BEGIN {FS = ":.*?## "}; {printf "%-16s %s\n", $$1, $$2}'

.PHONY: hooks
hooks: ## Run the publication gate before every push to the public repository
	git config core.hooksPath ci/hooks

.PHONY: lint-docs
lint-docs: ## Lint the Markdown files
	markdownlint-cli2 "**/*.md"

# The shell scripts: the tests' drivers, CI's scripts and hooks, and
# session-init's bats tests with their helpers and stubs.
SHELL_SCRIPTS = 'hack/*.sh' ci/public-gate 'ci/hooks/*' 'ci/scripts/*' \
  'tests/session-init/*.bash' 'tests/session-init/*.bats' 'tests/session-init/stubs/*'

.PHONY: shellcheck
shellcheck: ## Run shellcheck on the shell scripts
	@files=$$(git ls-files $(SHELL_SCRIPTS)); \
	  if [ -z "$$files" ]; then echo "no shell scripts matched"; exit 1; fi; \
	  echo "shellcheck $$(shellcheck --version | sed -n 's/^version: //p') on:"; \
	  printf '  %s\n' $$files; \
	  shellcheck $$files

.PHONY: fmt-check
fmt-check: ## Fail if any Go file needs gofmt
	@out=$$(gofmt -l $$(git ls-files '*.go')); if [ -n "$$out" ]; then echo "gofmt needed on:"; echo "$$out"; exit 1; fi

.PHONY: vet
vet: ## Run go vet
	go vet ./...
	go vet -tags testgate ./internal/sessioninit/

.PHONY: lint
lint: ## Run golangci-lint
	golangci-lint run

.PHONY: tidy-check
tidy-check: ## Fail if go.mod or go.sum are not tidy
	go mod tidy -diff

.PHONY: test
test: ## Run the Go tests with the race detector
	go test -race -timeout 10m ./...

.PHONY: build
build: ## Build the command-line tool into bin/releve
	go build -trimpath -o bin/releve ./cmd/releve

.PHONY: test-chart
test-chart: ## Render the chart and check it: lint, kubeconform, rendered fields, refused values
	hack/test-chart.sh

.PHONY: test-chart-cluster
test-chart-cluster: ## Check the chart on kind: strict server-side dry run, restricted Pod Security admission
	hack/test-chart-cluster.sh

.PHONY: test-e2e
test-e2e: image-gate image-proxy image-session-e2e ## End to end on kind: the lifecycle against Agent Sandbox and Forgejo
	hack/test-e2e.sh

.PHONY: test-public-gate
test-public-gate: ## Check which sign-offs the publication gate accepts
	hack/test-public-gate.sh

GATE_IMAGE ?= releve-gate:dev

.PHONY: image-gate
image-gate: ## Build the push gate's image
	docker build -f images/gate/Dockerfile -t $(GATE_IMAGE) .

.PHONY: test-image-gate
test-image-gate: image-gate ## Build the push gate's image and check it
	hack/test-gate-image.sh $(GATE_IMAGE)

SESSION_IMAGE ?= releve-session
SESSION_TAG ?= dev

.PHONY: image-session
image-session: ## Build the session images, one per agent
	docker build -f images/session/Dockerfile --target claude-code -t $(SESSION_IMAGE):claude-code-$(SESSION_TAG) .
	docker build -f images/session/Dockerfile --target opencode -t $(SESSION_IMAGE):opencode-$(SESSION_TAG) .

.PHONY: image-session-e2e
image-session-e2e: ## Build the end to end test's session image, the stub agent in opencode's place
	docker build -f images/session/Dockerfile --target e2e -t $(SESSION_IMAGE):e2e-$(SESSION_TAG) .

.PHONY: test-image-session
test-image-session: image-session ## Build the session images and check them
	hack/test-session-image.sh $(SESSION_IMAGE):claude-code-$(SESSION_TAG) $(SESSION_IMAGE):opencode-$(SESSION_TAG)

.PHONY: test-session-init
test-session-init: ## Run session-init's bats tests in the session image's test target
	docker build -f images/session/Dockerfile --target test -t $(SESSION_IMAGE):test-$(SESSION_TAG) .
	docker run --rm $(SESSION_IMAGE):test-$(SESSION_TAG)

PROXY_IMAGE ?= releve-proxy:dev

.PHONY: image-proxy
image-proxy: ## Build the egress proxy's image, Smokescreen from its tag
	docker build -f images/proxy/Dockerfile -t $(PROXY_IMAGE) images/proxy

.PHONY: test-image-proxy
test-image-proxy: image-proxy ## Build the egress proxy's image and check its decisions
	hack/test-proxy-image.sh $(PROXY_IMAGE)

.PHONY: test-release
test-release: ## The release on a local registry: signed images with an SBOM, the chart by digest, the binaries
	hack/test-release.sh

.PHONY: test-refuse-published
test-refuse-published: ## Check that a published release refuses a re-run of the release workflow
	hack/test-refuse-published.sh

.PHONY: check
check: fmt-check vet lint tidy-check test test-public-gate test-refuse-published test-chart lint-docs shellcheck ## Every local gate; CI runs the same
