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

.PHONY: check
check: lint-docs ## Every local gate; CI runs the same
