# Prefer the active web release over a stale .env value. Explicit operator
# overrides still win and initial installations may use .env before activation.
MOBILE_COMPOSE = if test -z "$${NOTES_MOBILE_IMAGE:-}" && test -f .images/current.json; then \
    NOTES_MOBILE_IMAGE=$$(python3 -B scripts/images.py mobile-image) || exit 1; \
    export NOTES_MOBILE_IMAGE; fi; \
    $(DOCKER_COMPOSE_BASE) $(COMPOSE_FLAGS) -f compose/compose.mobile.yml
.PHONY: mobile-config-check mobile-up mobile-status mobile-stop
mobile-config-check:
	$(MOBILE_COMPOSE) config --quiet
.PHONY: migrate-pomodoro
migrate-pomodoro: assert-active mobile-config-check
	$(MOBILE_COMPOSE) run --rm --no-deps --pull missing mobile /web migrate-pomodoro
mobile-up: migrate-pomodoro
	$(MOBILE_COMPOSE) up -d --no-deps --no-build --pull missing --wait --wait-timeout 180 mobile
mobile-status:
	$(MOBILE_COMPOSE) ps mobile
mobile-stop: assert-active
	$(MOBILE_COMPOSE) stop mobile

.PHONY: mobile-release-check
mobile-release-check:
	PYTHONDONTWRITEBYTECODE=1 python3 scripts/test_mobile_release.py
check: mobile-release-check

# Opt in explicitly. Never migrate learning as part of normal mobile startup.
.PHONY: migrate-learning
migrate-learning: assert-active mobile-config-check
	$(MOBILE_COMPOSE) run --rm --no-deps --pull missing mobile /web migrate-learning

# No automatic backfill. The token must be the exact plan checked by the operator.
.PHONY: diary-metadata-plan diary-metadata-apply diary-metadata-rollback
diary-metadata-plan:
	$(MOBILE_COMPOSE) exec -T mobile /web diary-metadata plan
diary-metadata-apply diary-metadata-rollback: assert-active
	@printf '%s\n' "$$DIARY_BATCH" | grep -Eq '^[0-9a-f]{64}$$' && test "$${#DIARY_BATCH}" = 64
	$(MOBILE_COMPOSE) exec -T mobile /web diary-metadata $(@:diary-metadata-%=%) "$$DIARY_BATCH"
