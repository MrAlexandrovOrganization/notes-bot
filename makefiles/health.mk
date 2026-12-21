HUAWEI_DIR ?= $(HOME)/.config/notes-huawei
export HUAWEI_DIR
HUAWEI_COMPOSE = $(DOCKER_COMPOSE_BASE) $(COMPOSE_FLAGS) -f compose/compose.huawei.yml

.PHONY: provision-health migrate-health huawei-auth huawei-connect huawei-up huawei-stop test-health-db
provision-health: assert-active
	@umask 077; python3 ops/health/provision.py

migrate-health: assert-active
	$(DOCKER_COMPOSE) exec -T postgres-english psql -X -v ON_ERROR_STOP=1 -U english -d notes_health < ops/health/001.sql

huawei-auth:
	@test -t 0 && test -t 1 || { echo "Use a private interactive terminal"; exit 1; }
	@set -e; trap 'stty echo' EXIT; stty -echo; go run ./cmd/web huawei-auth "$$HUAWEI_DIR"

huawei-connect: huawei-auth
	@python3 ops/health/connect.py send

huawei-up: assert-active
	$(HUAWEI_COMPOSE) config --quiet
	$(HUAWEI_COMPOSE) up -d --no-deps --no-build --pull missing health-huawei

huawei-stop: assert-active
	$(HUAWEI_COMPOSE) stop health-huawei

HEALTH_TEST_PSQL = docker exec -i notes-bot-voice-ci-db psql -X -v ON_ERROR_STOP=1 -U voicejobs_test
test-health-db:
	@test "$$(docker inspect -f '{{index .Config.Labels "app"}}' notes-bot-voice-ci-db)" = notes-bot-voice-ci-db
	$(HEALTH_TEST_PSQL) -d postgres -v apple=synthetic-apple -v huawei=synthetic-huawei -v grafana=synthetic-grafana < ops/health/provision.sql
	$(HEALTH_TEST_PSQL) -d notes_health < ops/health/001.sql
	$(HEALTH_TEST_PSQL) -d notes_health < ops/health/001.sql
	NOTES_HEALTH_TEST=1 go test -count=1 -race ./internal/health ./frontends/web/webapp -run Health
	bash -o pipefail -c 'python3 -B scripts/test_health_dashboard.py | $(HEALTH_TEST_PSQL) -d notes_health'
