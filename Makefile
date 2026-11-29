# AI-Web. "make help" lists the targets.

.PHONY: help run build test vet web web-install web-build docker-up docker-down docker-logs

help:
	@grep -E '^[a-z-]+:.*## ' Makefile | sed -e 's/:.*## /\t/'

run: build ## BFF on :8080 with .env (mock unless BFF_MODE=live)
	./bin/bff

build: ## BFF binary into bin/
	go build -o bin/bff ./cmd/bff

test: ## BFF tests with the race detector
	go test -race ./...

vet: ## gofmt check and go vet
	gofmt -l cmd internal
	go vet ./...

web-install: ## install the screens' packages
	npm --prefix web install

web: ## screens dev server on :5173 (/api goes to :8080)
	npm --prefix web run dev

web-build: ## type check and bundle the screens into web/dist
	npm --prefix web run build

docker-up: ## build and start the container (docker compose up -d --build)
	docker compose up -d --build

docker-down: ## stop and remove the container
	docker compose down

docker-logs: ## follow the container log
	docker compose logs -f
