.DEFAULT_GOAL := help

.PHONY: help setup dev dev-backend dev-frontend format format-check lint test build docker-build clean

help:
	@printf '%s\n' \
		'Usage: make <target>' \
		'' \
		'setup          Install frontend dependencies' \
		'dev            Run Go and Vite development servers' \
		'format         Format Go and frontend sources' \
		'format-check   Check frontend formatting' \
		'lint           Run Go vet and TypeScript checks' \
		'test           Run backend and frontend tests' \
		'build          Build the frontend and Go binary' \
		'docker-build   Build the production container' \
		'clean          Remove generated build output'

setup:
	cd frontend && npm install

dev:
	@set -eu; \
	trap 'kill $${backend_pid:-} $${frontend_pid:-} 2>/dev/null || true' EXIT INT TERM; \
	$(MAKE) dev-backend & backend_pid=$$!; \
	$(MAKE) dev-frontend & frontend_pid=$$!; \
	wait

dev-backend:
	cd backend && AUTH_MODE=development ALLOW_INSECURE_DEV_AUTH=true go run ./cmd/server

dev-frontend:
	cd frontend && npm run dev

format:
	cd backend && gofmt -w $$(find . -name '*.go' -type f)
	cd frontend && npm run format

format-check:
	cd frontend && npm run format:check

lint:
	cd backend && go vet ./...
	cd frontend && npm run check

test:
	cd backend && go test ./...
	cd frontend && npm test

build:
	cd frontend && npm run build
	mkdir -p bin
	cd backend && CGO_ENABLED=0 go build -trimpath -o ../bin/easy-media-share ./cmd/server

docker-build:
	docker build --build-arg VERSION=local -t easy-media-share:local .

clean:
	rm -rf bin frontend/dist frontend/coverage
