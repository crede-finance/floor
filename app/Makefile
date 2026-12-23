.DEFAULT_GOAL := help

# Node and pnpm versions are pinned in .nvmrc and package.json; run `nvm use` first if node mismatches
PNPM ?= pnpm

.PHONY: help setup dev build preview typecheck lint test fmt check clean

help: ## List targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Install deps from the lockfile exactly (--frozen-lockfile)
	$(PNPM) install --frozen-lockfile

dev: ## Vite dev server with HMR
	$(PNPM) dev

build: ## Typecheck then production build into dist/
	$(PNPM) build

preview: ## Serve the production build locally (run make build first)
	$(PNPM) preview

typecheck: ## tsc -b --noEmit
	$(PNPM) typecheck

lint: ## oxlint
	$(PNPM) lint

test: ## Check the lightpaper examples against the local simulator
	node --test quote.test.mjs

fmt: ## No formatter configured yet; no-op
	@echo "app: no formatter configured"

check: ## CI gate (ci.yml runs this target): frozen install, tests, lint, typechecked build
	$(MAKE) setup test lint build

clean: ## Remove dist/ and node_modules/
	rm -rf dist node_modules
