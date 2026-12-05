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
# Where admin-cloud listens: not 8484, which a local sibot run may hold.
ADMIN_CLOUD_ADDR ?= 127.0.0.1:8486
# The gcloud config holding admin-cloud's Application Default Credentials,
# which impersonate sibot-admin. Your own (~/.config/gcloud), which OpenTofu
# uses, are left alone.
ADMIN_CLOUD_GCLOUD_CONFIG ?= $(HOME)/.config/sibot/gcloud
ADMIN_ENV_CHECK = grep -qs "^ADMIN_SERVICE_ACCOUNT=." deploy/admin.env || { echo "$@: deploy/admin.env is missing or has no ADMIN_SERVICE_ACCOUNT; make it with: tofu -chdir=deploy output -raw admin_env > deploy/admin.env" >&2; exit 1; }
# Extra flags for tofu-plan and tofu-apply, e.g. TOFU_ARGS=-target=<resource>.
TOFU_ARGS ?=
# What admin-cloud needs and nothing that bills by the hour: the APIs,
# Firestore, the master key's secret, the service accounts and their IAM.
# The Cloud Run services, image repository and build bucket are left out.
LOCAL_ADMIN_TARGETS := \
	google_project_iam_member.firestore \
	google_secret_manager_secret_iam_member.master_key \
	google_service_account_iam_member.local_admins \
	google_firestore_field.seen_events_ttl \
	google_firestore_index.threads_idle \
	google_firestore_index.threads_by_bot \
	google_firestore_index.seen_events_by_bot
# The GCS bucket holding OpenTofu's state; else deploy/backend.hcl names it.
TF_STATE_BUCKET ?=
# Log entries per service for logs.
LOG_LIMIT ?= 50

BIN := bin/sibot
WEB_DEPS := web/node_modules/.make-stamp
WEB_SRC := $(shell find web/src web/public -type f 2> /dev/null) \
	web/index.html web/package.json web/vite.config.ts web/tsconfig.json \
	web/tsconfig.app.json web/tsconfig.node.json

.PHONY: help web build run bot admin admin-cloud-login admin-cloud dev-web keygen test test-firestore lint fmt check \
	tofu-init tofu-plan tofu-apply tofu-apply-local deploy logs clean

help: ## List the targets
	@awk 'BEGIN { FS = ":.*## " } \
		/^##@ / { printf "\n%s\n", substr($$0, 5) } \
		/^[a-z-]+:.*## / { printf "  %-17s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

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

admin-cloud-login: ## Sign in for admin-cloud: credentials that impersonate sibot-admin, apart from your own
	@$(ADMIN_ENV_CHECK)
	@. deploy/admin.env && mkdir -p -m 700 "$(ADMIN_CLOUD_GCLOUD_CONFIG)" && \
	CLOUDSDK_CONFIG="$(ADMIN_CLOUD_GCLOUD_CONFIG)" gcloud auth application-default login \
		--impersonate-service-account="$$ADMIN_SERVICE_ACCOUNT"

# Everything comes from deploy/admin.env and the credentials admin-cloud-login
# made, so a local database's key or an API key in the environment is
# dropped rather than mixed in.
admin-cloud: build ## sibot admin on this machine against the cloud's Firestore, as sibot-admin (deploy/admin.env)
	@$(ADMIN_ENV_CHECK)
	@unset SIBOT_MASTER_KEY_FILE SIBOT_MASTER_KEY SIBOT_ADMIN_ADDR SIBOT_PUBLIC_URL K_SERVICE \
		ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_PROFILE ANTHROPIC_IDENTITY_TOKEN ANTHROPIC_IDENTITY_TOKEN_FILE && \
	set -a && . deploy/admin.env && set +a && \
	export GOOGLE_APPLICATION_CREDENTIALS="$(ADMIN_CLOUD_GCLOUD_CONFIG)/application_default_credentials.json" && \
	if ! grep -qs "serviceAccounts/$$ADMIN_SERVICE_ACCOUNT:" "$$GOOGLE_APPLICATION_CREDENTIALS"; then \
		echo "admin-cloud: no credentials that impersonate $$ADMIN_SERVICE_ACCOUNT in $(ADMIN_CLOUD_GCLOUD_CONFIG); run make admin-cloud-login" >&2; exit 1; \
	fi && \
	exec ./$(BIN) admin -admin-addr $(ADMIN_CLOUD_ADDR) $(ARGS)

dev-web: $(WEB_DEPS) ## Vite dev server, proxying /api to SIBOT_ADMIN_ADDR
	cd web && $(NPM) run dev

keygen: ## Write a new master key to SIBOT_MASTER_KEY_FILE; never overwrites
	@mkdir -p -m 700 "$(dir $(SIBOT_MASTER_KEY_FILE))"
	$(GO) run ./cmd/sibot keygen -o "$(SIBOT_MASTER_KEY_FILE)"

##@ Testing and linting

test: ## Go tests (the Firestore ones are skipped; see test-firestore)
	$(GO) test ./...

test-firestore: ## Store tests against a Firestore emulator, started and stopped here
	scripts/test-firestore.sh

lint: $(WEB_DEPS) ## go vet, golangci-lint, and the admin UI's typecheck and lint
	$(GO) vet ./...
	$(GOLANGCI_LINT) run
	cd web && $(NPM) run typecheck && $(NPM) run lint

fmt: ## gofmt the Go code and tofu fmt deploy/
	$(GO) fmt ./...
	$(TOFU) fmt deploy

check: web lint test ## What CI runs, apart from test-firestore

##@ Infrastructure and deploy (see "Deploying to Google Cloud" in README.md)

tofu-init: ## tofu init with the state bucket from TF_STATE_BUCKET or deploy/backend.hcl
	@if [ -n "$(TF_STATE_BUCKET)" ]; then \
		set -x; cd deploy && $(TOFU) init -backend-config="bucket=$(TF_STATE_BUCKET)"; \
	elif [ -f deploy/backend.hcl ]; then \
		set -x; cd deploy && $(TOFU) init -backend-config=backend.hcl; \
	else \
		echo "tofu-init: set TF_STATE_BUCKET, or write bucket = \"<name>\" to deploy/backend.hcl" >&2; exit 1; \
	fi

tofu-plan: ## tofu plan
	cd deploy && $(TOFU) plan $(TOFU_ARGS)

tofu-apply: ## tofu apply: shows the plan and asks before applying
	cd deploy && $(TOFU) apply $(TOFU_ARGS)

tofu-apply-local: ## tofu apply of only what admin-cloud needs (no Cloud Run services)
	cd deploy && $(TOFU) apply $(addprefix -target=,$(LOCAL_ADMIN_TARGETS)) $(TOFU_ARGS)

deploy: ## Build the image with Cloud Build and deploy both services
	deploy/deploy.sh

logs: ## Recent Cloud Run logs of both services (LOG_LIMIT entries each)
	@[ -f deploy/deploy.env ] || { echo "logs: deploy/deploy.env is missing; see README.md" >&2; exit 1; }
	@. deploy/deploy.env && for s in sibot-bot sibot-admin; do \
		echo "== $$s"; \
		gcloud run services logs read "$$s" --limit $(LOG_LIMIT) --region "$$REGION" --project "$$PROJECT" || exit 1; \
	done

##@ Cleaning

clean: ## Remove build outputs (never the database, keys or OpenTofu state)
	rm -rf bin
	find web/dist -mindepth 1 ! -name .gitkeep -delete
