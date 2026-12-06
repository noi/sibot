# Every sibot command, for people and CI alike. `make` lists the targets.
# Written for GNU Make 3.81, the one macOS ships.

.DEFAULT_GOAL := help
SHELL := /bin/sh

GO ?= go
NPM ?= npm
TOFU ?= tofu
GOLANGCI_LINT ?= golangci-lint

# Flags passed to sibot by run, bot and admin, e.g. ARGS='-db /tmp/x.db'.
# sibot reads SIBOT_DB, SIBOT_ADMIN_ADDR, SIBOT_MASTER_KEY_FILE,
# SIBOT_SLACK_TRANSPORT and the rest from the environment itself.
ARGS ?=
# Where keygen writes a new master key.
SIBOT_MASTER_KEY_FILE ?= $(HOME)/.config/sibot/master.key
# Extra flags for tofu-plan and tofu-apply, e.g. TOFU_ARGS=-target=<resource>.
TOFU_ARGS ?=
# The GCS bucket holding OpenTofu's state; else deploy/backend.hcl names it.
TF_STATE_BUCKET ?=
# Log entries per service for logs.
LOG_LIMIT ?= 50

BIN := bin/sibot
WEB_DEPS := web/node_modules/.make-stamp
WEB_SRC := $(shell find web/src web/public -type f 2> /dev/null) \
	web/index.html web/package.json web/vite.config.ts web/tsconfig.json \
	web/tsconfig.app.json web/tsconfig.node.json

.PHONY: help setup deploy teardown web build run bot admin dev-web storybook storybook-build keygen \
	test probe-vault test-firestore lint fmt check tofu-init tofu-plan tofu-apply logs clean

help: ## List the targets
	@awk 'BEGIN { FS = ":.*## " } \
		/^##@ / { printf "\n%s\n", substr($$0, 5) } \
		/^[a-z-]+:.*## / { printf "  %-15s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

##@ Deploying to Google Cloud (see README.md)

setup: ## Once: the Google Cloud base and Anthropic federation; asks as it goes, resumes when run again
	GO=$(GO) TOFU=$(TOFU) deploy/setup.sh

deploy: ## Build HEAD with Cloud Build (unless built) and deploy both services; the first one creates them
	GO=$(GO) TOFU=$(TOFU) deploy/deploy.sh

teardown: ## Delete the Google Cloud project, once you type its ID
	GO=$(GO) TOFU=$(TOFU) deploy/teardown.sh

##@ Admin UI and binary

$(WEB_DEPS): web/package.json web/package-lock.json
	cd web && $(NPM) ci
	@touch $@

web/dist/index.html: $(WEB_DEPS) $(WEB_SRC)
	cd web && $(NPM) run build

web: web/dist/index.html ## Build the admin UI (npm ci first if the lockfile changed)

build: web ## Build bin/sibot with the admin UI embedded
	$(GO) build -o $(BIN) ./cmd/sibot

##@ Running locally (sibot reads SIBOT_* from the environment; flags go in ARGS)

run: build ## sibot run: the bots and the admin UI in one process
	./$(BIN) run $(ARGS)

bot: build ## sibot bot: the bots only
	./$(BIN) bot $(ARGS)

admin: build ## sibot admin: the admin UI and API only
	./$(BIN) admin $(ARGS)

dev-web: $(WEB_DEPS) ## Vite dev server, proxying /api to SIBOT_ADMIN_ADDR
	cd web && $(NPM) run dev

storybook: $(WEB_DEPS) ## Storybook on 127.0.0.1:6006: every screen on mock data, no sibot needed
	cd web && $(NPM) run storybook

storybook-build: $(WEB_DEPS) ## Build Storybook into web/storybook-static; fails when a story doesn't compile
	cd web && $(NPM) run build-storybook

keygen: ## Write a new master key to SIBOT_MASTER_KEY_FILE; never overwrites
	@mkdir -p -m 700 "$(dir $(SIBOT_MASTER_KEY_FILE))"
	$(GO) run ./cmd/sibot keygen -o "$(SIBOT_MASTER_KEY_FILE)"

##@ Testing and linting

test: ## Go tests (the Firestore ones are skipped; see test-firestore)
	$(GO) test ./...

probe-vault: ## Probe Vault credentials against the real API (needs ANTHROPIC_API_KEY; makes and deletes its own resources)
	$(GO) test -tags live -run TestVaultProbe -v -count=1 -timeout 30m ./internal/client/agent/claude/

test-firestore: ## Store tests against a Firestore emulator, started and stopped here
	scripts/test-firestore.sh

lint: $(WEB_DEPS) ## go vet, golangci-lint, and the admin UI's typecheck and lint
	$(GO) vet ./...
	$(GOLANGCI_LINT) run
	cd web && $(NPM) run typecheck && $(NPM) run lint

fmt: ## gofmt the Go code and tofu fmt deploy/
	$(GO) fmt ./...
	$(TOFU) fmt deploy

check: web lint test storybook-build ## What CI runs, apart from test-firestore

##@ Infrastructure, advanced (make setup and make deploy run these steps themselves)

# deploy/tofu.sh bills tofu's API calls to the sibot project, not to the
# quota project of your Application Default Credentials.
tofu-init: ## tofu init with the state bucket from TF_STATE_BUCKET or deploy/backend.hcl
	@if [ -n "$(TF_STATE_BUCKET)" ]; then \
		set -x; GO=$(GO) TOFU=$(TOFU) deploy/tofu.sh init -backend-config="bucket=$(TF_STATE_BUCKET)"; \
	elif [ -f deploy/backend.hcl ]; then \
		set -x; GO=$(GO) TOFU=$(TOFU) deploy/tofu.sh init -backend-config=backend.hcl; \
	else \
		echo "tofu-init: set TF_STATE_BUCKET, or write bucket = \"<name>\" to deploy/backend.hcl" >&2; exit 1; \
	fi

tofu-plan: ## tofu plan, keeping the deployed image (deploy/image.auto.tfvars)
	GO=$(GO) TOFU=$(TOFU) deploy/tofu.sh plan $(TOFU_ARGS)

tofu-apply: ## tofu apply, keeping the deployed image: shows the plan and asks before applying
	GO=$(GO) TOFU=$(TOFU) deploy/tofu.sh apply $(TOFU_ARGS)

logs: ## Recent Cloud Run logs of both services (LOG_LIMIT entries each)
	@[ -f deploy/deploy.env ] || { echo "logs: deploy/deploy.env is missing; see README.md" >&2; exit 1; }
	@. deploy/deploy.env && for s in sibot-bot sibot-admin; do \
		echo "== $$s"; \
		gcloud run services logs read "$$s" --limit $(LOG_LIMIT) --region "$$REGION" --project "$$PROJECT" || exit 1; \
	done

##@ Cleaning

clean: ## Remove build outputs (never the database, keys or OpenTofu state)
	rm -rf bin web/storybook-static
	find web/dist -mindepth 1 ! -name .gitkeep -delete
