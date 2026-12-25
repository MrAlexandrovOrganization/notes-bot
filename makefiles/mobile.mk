MOBILE_COMPOSE = $(DOCKER_COMPOSE_BASE) $(COMPOSE_FLAGS) -f compose/compose.mobile.yml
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
