ENV_FILE := nylepay-go/.env
COMPOSE := docker compose --env-file $(ENV_FILE) -f compose.yaml
FLUTTER ?= $(CURDIR)/flutter/bin/flutter
API_HOST ?= http://localhost:8080

.PHONY: check-env check app-build build up down restart logs ps

check-env:
	@test -f "$(ENV_FILE)" || { echo "Missing $(ENV_FILE); copy nylepay-go/.env.example and configure it first." >&2; exit 1; }

check: check-env
	$(COMPOSE) config -q

app-build:
	@test -x "$(FLUTTER)" || { echo "Flutter SDK not found at $(FLUTTER)." >&2; exit 1; }
	cd nylepay_app && $(FLUTTER) pub get && $(FLUTTER) build web --release --dart-define=API_HOST=$(API_HOST)

build: check-env app-build
	$(COMPOSE) build

up: check-env app-build
	$(COMPOSE) up --build -d

down: check-env
	$(COMPOSE) down

restart: check-env
	$(COMPOSE) restart

logs: check-env
	$(COMPOSE) logs --follow --tail=100

ps: check-env
	$(COMPOSE) ps
