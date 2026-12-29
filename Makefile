DOCKER ?= docker
DOCKER_COMPOSE_BASE = docker compose --project-directory "$(CURDIR)"
include makefiles/compose.mk
DOCKER_COMPOSE = docker compose --project-directory "$(CURDIR)" $(COMPOSE_FLAGS)
MONITORING_DATA_DIR ?= $(HOME)/.monitoring
NOTES_ROLE ?= $(or $(shell sed -n 's/^NOTES_ROLE=//p' .env 2>/dev/null),application)
ifneq ($(filter-out application search-worker,$(strip $(NOTES_ROLE))),)
$(error NOTES_ROLE must be application or search-worker)
endif
export IMAGE_RUNTIME_ROLE = $(NOTES_ROLE)
include makefiles/versions.mk

# Per-service targets live in makefiles/ to keep this file focused on
# top-level workflows (build, test, deploy).
include makefiles/search.mk
include makefiles/backup.mk
include makefiles/mobile.mk
include makefiles/health.mk

# Canonical source of whisper.proto (shared with backends/transcriber).
# For remote fetch (e.g. in CI without access to the backend repo):
#   make proto-whisper WHISPER_PROTO_SRC=https://raw.githubusercontent.com/org/transcriber/main/proto/whisper.proto
WHISPER_PROTO_SRC ?= ../../backends/transcriber/proto/whisper.proto

# Install all dev tools: buf + Go protoc plugins.
# buf install: https://buf.build/docs/installation
#   macOS: brew install bufbuild/buf/buf
install:
	go install github.com/bufbuild/buf/cmd/buf@v$(BUF_VERSION)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v$(PROTOC_GEN_GO_GRPC_VERSION)
	go install github.com/a-h/templ/cmd/templ@$(TEMPL_VERSION)

# Regenerate *_templ.go from frontends/web/views/*.templ (gitignored, like the
# proto stubs — run this after checkout or after editing a .templ file).
templ:
	templ generate ./frontends/web/views

# All Go unit test packages (no integration)
GO_UNIT_PKGS = ./cmd/... ./core/... ./core/features/... ./notifications/... ./search/... \
		       ./internal/... \
               ./frontends/telegram/tghandlers/... \
               ./frontends/telegram/tgkeyboards/... \
               ./frontends/telegram/tgstates/... \
		       ./frontends/telegram/clients/... \
		       ./frontends/telegram/bot/... \
		       ./frontends/telegram/config/... \
		       ./frontends/telegram/tgfmt/... \
               ./frontends/web/...

# All packages to instrument for coverage
TELEGRAM_COVERPKGS = notes-bot/frontends/telegram/tghandlers,notes-bot/frontends/telegram/tgkeyboards,notes-bot/frontends/telegram/tgstates,notes-bot/frontends/telegram/clients,notes-bot/frontends/telegram/bot,notes-bot/frontends/telegram/config,notes-bot/frontends/telegram/tgfmt
WEB_COVERPKGS = notes-bot/frontends/web/webapp
GO_COVERPKGS_UNIT = notes-bot/core,notes-bot/core/features,notes-bot/notifications,notes-bot/search,notes-bot/internal/searchquery,$(TELEGRAM_COVERPKGS),$(WEB_COVERPKGS)

test-go:
	go test $(GO_UNIT_PKGS)

test-race:
	CGO_ENABLED=1 go test -race $(GO_UNIT_PKGS)

test-go-cover:
	go test -coverprofile=coverage.out -coverpkg=$(GO_COVERPKGS_UNIT) $(GO_UNIT_PKGS)
	go tool cover -func=coverage.out
	@rm -f coverage.out

test-go-cover-html:
	go test -coverprofile=coverage.out -coverpkg=$(GO_COVERPKGS_UNIT) $(GO_UNIT_PKGS)
	go tool cover -html=coverage.out
	@rm -f coverage.out

cover:
	go test -coverprofile=unit.out -coverpkg=$(GO_COVERPKGS_UNIT) $(GO_UNIT_PKGS)
	go test -coverprofile=integration.out -coverpkg=notes-bot/core,notes-bot/core/features ./integration/...
	@{ cat unit.out; tail -n +2 integration.out; } > combined.out
	go tool cover -func=combined.out
	@rm -f unit.out integration.out combined.out

cover-html:
	go test -coverprofile=unit.out -coverpkg=$(GO_COVERPKGS_UNIT) $(GO_UNIT_PKGS)
	go test -coverprofile=integration.out -coverpkg=notes-bot/core,notes-bot/core/features ./integration/...
	@{ cat unit.out; tail -n +2 integration.out; } > combined.out
	@mkdir -p htmlcov
	go tool cover -html=combined.out -o htmlcov/go_coverage.html
	@rm -f unit.out integration.out combined.out
	@echo "Coverage report saved to htmlcov/go_coverage.html"

test-integration:
	go test ./integration/... -v

# CI-friendly integration tests: self-contained, no external services needed.
test-integration-ci:
	go test ./integration/...

test-notifications:
	go test ./notifications/... -v

test:
	go test -race -coverprofile=coverage.out -coverpkg=$(GO_COVERPKGS_UNIT) $(GO_UNIT_PKGS)
	go tool cover -func=coverage.out
	@rm -f coverage.out

build-notifications:
	$(DOCKER_COMPOSE) build notifications

build-telegram:
	$(DOCKER_COMPOSE) build telegram

build-search:
	$(DOCKER_COMPOSE) build search

build-web:
	$(DOCKER_COMPOSE) build web

test-search:
	go test ./search/... -v

GO_DIRS = ./core/ ./notifications/ ./search/ ./internal/ ./integration/ ./frontends/telegram/ ./frontends/web/ ./cmd/

fmt:
	gofmt -w $(GO_DIRS)

fmt-check:
	@files=$$(gofmt -l $(GO_DIRS)); status=$$?; \
	if [ $$status -ne 0 ]; then exit $$status; fi; \
	if [ -n "$$files" ]; then echo "gofmt found unformatted files:"; printf '%s\n' "$$files"; exit 1; fi

format: fmt
	buf format -w proto
	golangci-lint run --fix ./...

lint:
	$(MAKE) fmt-check
	go vet ./...

# Full static analysis (staticcheck, unused, ineffassign, …).
# Install: make install-linters
lint-golangci:
	golangci-lint run ./...

install-linters: install-golangci-lint
	go install golang.org/x/vuln/cmd/govulncheck@v$(GOVULNCHECK_VERSION)

install-golangci-lint:
	go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_LINT_VERSION)

vulncheck:
	govulncheck ./...

# Print helpers for CI / scripts
versions:
	@$(foreach var,$(VERSION_VARS),printf '%s=%s\n' '$(var)' '$($(var))';)

build:
	$(DOCKER_COMPOSE) build

print-unit-pkgs:
	@echo $(GO_UNIT_PKGS)

print-coverpkgs:
	@echo $(GO_COVERPKGS_UNIT)

clean:
	@rm -f coverage.out unit.out integration.out combined.out
	@rm -rf htmlcov

.PHONY: assert-active
assert-active:
	@test ! -e .retired || { echo 'This checkout is retired; use the active host.' >&2; exit 1; }

up: assert-active monitoring-register migrate-voice migrate-geo migrate-automations migrate-english migrate-reminder-schedules
	$(DOCKER_COMPOSE) up --build -d

# Explicit Telegram and mobile voice migration; normal startup checks the schema.
migrate-voice: assert-active
	$(DOCKER_COMPOSE) up -d postgres
	$(DOCKER_COMPOSE) build telegram
	$(DOCKER_COMPOSE) run --rm --no-deps telegram /telegram migrate-voice

.PHONY: migrate-reminder-schedules
migrate-reminder-schedules: assert-active
	$(DOCKER_COMPOSE) up -d --wait postgres
	$(DOCKER_COMPOSE) build notifications
	$(DOCKER_COMPOSE) run --rm --no-deps notifications /notifications migrate-reminder-schedules

.PHONY: migrate-english
migrate-english: assert-active
	$(DOCKER_COMPOSE) up -d --build --wait core postgres-english
	$(DOCKER_COMPOSE) build english
	$(DOCKER_COMPOSE) -f compose/compose.english-migration.yml run --rm --no-deps english /english migrate

.PHONY: move-english-dictionary
move-english-dictionary: assert-active
	$(DOCKER_COMPOSE) exec -T english /english move-dictionary

.PHONY: test-english-db
test-english-db:
	@test -n "$(TEST_ENGLISH_DATABASE_URL)" || { echo 'Set TEST_ENGLISH_DATABASE_URL to an isolated PostgreSQL database'; exit 1; }
	go test -race ./internal/english -v

check: proto-generate templ proto-check
	@files=$$(gofmt -l $(GO_DIRS)); test -z "$$files" || { echo "$$files"; exit 1; }
	go vet ./...
	$(MAKE) test test-integration-ci

proto-check: proto-lint proto-breaking
	buf format --diff --exit-code proto --path proto/english
	buf build proto -o /dev/null

test-voice-db:
	@test -n "$(TEST_VOICE_DATABASE_URL)" || { echo 'Set TEST_VOICE_DATABASE_URL to an isolated local PostgreSQL database'; exit 1; }
	go test -race ./internal/voicejobs ./internal/mobilevoice ./internal/pomodoro ./internal/commandstore -v
	TEST_DIARY_REVIEW_DATABASE_URL="$$TEST_VOICE_DATABASE_URL" go test -race ./internal/diaryreview -v
	TEST_DIARY_REVIEW_DATABASE_URL="$$TEST_VOICE_DATABASE_URL" go test -race ./frontends/web/webapp -run '^TestMobilePersonRoundTrip$$' -v

test-voice-db-up:
	docker run --detach --rm --name notes-bot-voice-ci-db --label app=notes-bot-voice-ci-db --tmpfs /var/lib/postgresql/data:rw,size=256m --memory=512m -p 127.0.0.1:55442:5432 -e POSTGRES_USER=voicejobs_test -e POSTGRES_PASSWORD=synthetic-voicejobs-test -e POSTGRES_DB=voicejobs_test postgres:$(POSTGRES_VERSION)
	@for attempt in $$(seq 1 30); do docker exec notes-bot-voice-ci-db pg_isready -h 127.0.0.1 -U voicejobs_test -d voicejobs_test >/dev/null && exit 0; sleep 1; done; exit 1

test-voice-db-down:
	@if [ "$$(docker inspect -f '{{index .Config.Labels "app"}}' notes-bot-voice-ci-db 2>/dev/null)" = notes-bot-voice-ci-db ]; then docker stop notes-bot-voice-ci-db; fi

deploy: assert-active proto monitoring-register migrate-reminder-schedules
	$(DOCKER_COMPOSE) build --no-cache
	$(DOCKER_COMPOSE) up -d

down:
	$(DOCKER_COMPOSE) down

logs:
	$(DOCKER_COMPOSE) logs -f

restart: assert-active migrate-reminder-schedules
	$(DOCKER_COMPOSE) up --build --force-recreate -d
	$(DOCKER_COMPOSE) logs -f

build-core:
	$(DOCKER_COMPOSE) build core

docker-clean:
	$(DOCKER_COMPOSE) down --rmi all --remove-orphans
	docker system prune -f

# Sync whisper.proto from the canonical source (backends/transcriber), then regenerate.
# The go_package in whisper.proto is not patched — buf.gen.yaml overrides it via the M mapping.
proto:
	@echo "Syncing whisper.proto from $(WHISPER_PROTO_SRC)..."
	@if echo "$(WHISPER_PROTO_SRC)" | grep -qE "^https?://"; then \
		curl -sSfL "$(WHISPER_PROTO_SRC)" -o proto/whisper/whisper.proto; \
	else \
		cp "$(WHISPER_PROTO_SRC)" proto/whisper/whisper.proto; \
	fi
	$(MAKE) proto-generate

proto-generate:
	buf generate

PROTO_BREAKING_AGAINST ?= .git\#branch=main,subdir=proto
proto-breaking:
	buf breaking proto --against "$(PROTO_BREAKING_AGAINST)"

# Same as proto but runs buf inside Docker — no local buf installation required.
proto-docker:
	docker run --rm \
		-v $(PWD):/workspace \
		-w /workspace \
		bufbuild/buf:$(BUF_VERSION) \
		generate

proto-lint:
	buf lint proto

monitoring-register:
	mkdir -p $(MONITORING_DATA_DIR)/prometheus-targets
	cp monitoring/prometheus-targets.yml $(MONITORING_DATA_DIR)/prometheus-targets/notes-bot.yml
	python3 scripts/register_monitoring_dashboards.py --directory "$(MONITORING_DATA_DIR)/grafana-dashboards"
	@echo "notes-bot: monitoring registered at $(MONITORING_DATA_DIR)"

monitoring-unregister:
	rm -f $(MONITORING_DATA_DIR)/prometheus-targets/notes-bot.yml
	python3 scripts/register_monitoring_dashboards.py --unregister --directory "$(MONITORING_DATA_DIR)/grafana-dashboards"
	@echo "notes-bot: monitoring unregistered"

.PHONY: versions build install-golangci-lint proto-generate proto-breaking test-integration-ci check proto-check migrate-voice test-voice-db test-voice-db-up test-voice-db-down build-voice-archive

VOICE_ARCHIVE_BIN ?= .bin/notes-voice-archive
build-voice-archive: proto-generate
	mkdir -p "$(dir $(VOICE_ARCHIVE_BIN))"
	CGO_ENABLED=0 go build -trimpath -o "$(VOICE_ARCHIVE_BIN)" ./cmd/voice-archive

.PHONY: install templ test-go test-go-cover test-go-cover-html test-race cover cover-html test-integration test-notifications test-search test clean build-core build-notifications build-telegram build-search build-web up deploy down logs restart docker-clean proto proto-docker proto-lint fmt fmt-check format lint lint-golangci install-linters vulncheck print-unit-pkgs print-coverpkgs monitoring-register monitoring-unregister

# CI builds/publishes once; VM activates immutable digests (Python 3 + Docker required).
export IMAGE_COMPOSE_FILE := compose/docker-compose.yml
# Make resolves .env COMPOSE_FILE once; digest activation must use the same overlays.
export IMAGE_RUNTIME_COMPOSE_FILES = $(COMPOSE_FILES)
.PHONY: image-build image-publish image-deploy image-activate
image-build:
	python3 scripts/images.py build
.PHONY: image-verify
image-verify:
	python3 -B scripts/images.py verify
image-publish:
	python3 scripts/images.py publish
image-deploy:
	python3 scripts/images.py deploy
ci-deploy-search:
	python3 scripts/search_worker_deploy.py
.PHONY: ci-deploy-search search-tailnet-up
search-tailnet-up:
	@test '$(NOTES_ROLE)' = search-worker || { echo 'Requires search-worker role'; exit 1; }
	$(DOCKER_COMPOSE) up -d --wait --wait-timeout 90 search-tailnet
image-activate: assert-active
ifeq ($(strip $(NOTES_ROLE)),search-worker)
	$(IMAGE_COMPOSE) up -d --no-build --pull never --wait --wait-timeout 180
else
	$(MAKE) monitoring-register
	$(IMAGE_COMPOSE) up -d --no-build --pull never --wait --wait-timeout 180 postgres postgres-english core
	$(IMAGE_COMPOSE) -f compose/compose.english-migration.yml run --rm --no-deps --pull never english /english migrate
	$(IMAGE_COMPOSE) run --rm --no-deps --pull never notifications /notifications migrate-geo
	$(IMAGE_COMPOSE) run --rm --no-deps --pull never notifications /notifications migrate-automations
	$(IMAGE_COMPOSE) run --rm --no-deps --pull never notifications /notifications migrate-reminder-schedules
	$(IMAGE_COMPOSE) run --rm --no-deps --pull never telegram /telegram migrate-voice
	$(IMAGE_COMPOSE) up -d --no-build --pull never --wait --wait-timeout 180
endif

.PHONY: release-plan release-prepare private-release-plan
# The router has checked [web-base] against production and pinned its own
# reviewed transition. Only compute dependencies relative to that pin here.
private-release-plan:
	python3 -B scripts/release_plan.py private-plan
release-plan:
	python3 -B scripts/release_plan.py plan
release-prepare:
	python3 -B scripts/release_plan.py prepare

.PHONY: image-check
image-check:
	python3 -B scripts/test_images.py
	python3 -B scripts/test_release_plan.py

.PHONY: image-compose
export IMAGE_ARGS
image-compose:
	python3 scripts/images.py compose

include makefiles/ci-deploy.mk

.PHONY: compose
compose:
	$(DOCKER_COMPOSE) $(ARGS)

# Read-only validation of every tracked Compose combination, without runtime secrets.
.PHONY: compose-layout-check
compose-layout-check:
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.russia.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.russia.yml -f compose/compose.english-migration.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.mobile.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.russia.yml -f compose/compose.mobile.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.russia.yml -f compose/compose.huawei.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.russia.yml -f compose/compose.remote-search.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/docker-compose.yml -f compose/compose.russia.yml -f compose/compose.geo-push.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/compose.search-worker.yml --profile '*' config --no-interpolate --no-env-resolution --quiet
	$(DOCKER_COMPOSE_BASE) --env-file /dev/null -f compose/compose.search-worker.yml -f compose/compose.search-models.yml --profile '*' config --no-interpolate --no-env-resolution --quiet

.PHONY: search-router-check
search-router-check:
	$(DOCKER) run --rm --network none -e SEARCH_WORKER_ADDRESS=127.0.0.1 -v "$(CURDIR)/ops/search/router.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro" haproxy:$(HAPROXY_VERSION) haproxy -c -f /usr/local/etc/haproxy/haproxy.cfg
	$(DOCKER) run --rm --network none -e SEARCH_EMBEDDING_ADDRESS=127.0.0.1:11434 -e SEARCH_GENERATION_ADDRESS=127.0.0.1:11434 -e SEARCH_GENERATION_HTTP_HOST=localhost:11434 -v "$(CURDIR)/ops/search/model-router.cfg:/usr/local/etc/haproxy/haproxy.cfg:ro" haproxy:$(HAPROXY_VERSION) haproxy -c -f /usr/local/etc/haproxy/haproxy.cfg

check: search-router-check

check: compose-layout-check

include makefiles/monitoring.mk

include makefiles/observability.mk

include makefiles/geo.mk

include makefiles/automations.mk

# Isolated synthetic review. Never linked into a production router.
.PHONY: review-demo review-check review-views
review-views: proto-generate
	templ generate -path frontends/web/views

review-demo: review-views
	go run ./cmd/reviewdemo $(if $(REVIEW_DEMO_STATE),-state "$(REVIEW_DEMO_STATE)")

review-check: review-views
	go vet ./cmd/reviewdemo ./internal/reviewdemo ./frontends/web/views
	go test -race ./cmd/reviewdemo ./internal/reviewdemo ./frontends/web/views

.PHONY: review-diary
review-diary: review-views
	go run ./cmd/reviewdemo -diary

.PHONY: test-release-db
test-release-db:
	python3 -B scripts/test_release_db.py

.PHONY: release-graph release-smoke
release-graph:
	@python3 -B scripts/release_graph.py
release-smoke:
	@python3 -B scripts/release_smoke.py
