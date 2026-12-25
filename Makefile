.DEFAULT_GOAL := help

override VERSION := $(strip $(shell sh scripts/check-version.sh VERSION))

.PHONY: help setup dev dev-backend dev-frontend format format-check check-version lint test build build-cli build-cli-all docker-build clean

help:
	@printf '%s\n' \
		'Usage: make <target>' \
		'' \
		'setup          Install frontend dependencies' \
		'dev            Run Go and Vite development servers' \
		'format         Format Go and frontend sources' \
		'format-check   Check frontend formatting' \
		'check-version  Validate the release calendar version' \
		'lint           Run Go vet and TypeScript checks' \
		'test           Run backend, CLI, and frontend tests' \
		'build          Build the frontend and Go binary' \
		'build-cli      Build the native ems CLI for the current platform' \
		'build-cli-all  Cross-compile ems CLI for macOS, Linux, and Windows' \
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
	cd cli && gofmt -w $$(find . -name '*.go' -type f)
	cd frontend && npm run format

format-check:
	cd frontend && npm run format:check

check-version:
	@sh scripts/check-version.sh VERSION >/dev/null || { echo 'VERSION must contain one valid YYYY.MM.DD or YYYY.MM.DD.REVISION'; exit 1; }

lint: check-version
	cd backend && go vet ./...
	cd cli && go vet ./...
	cd frontend && npm run check

test:
	cd backend && go test ./...
	cd cli && go test ./...
	cd frontend && npm test

build: check-version
	cd frontend && npm run build
	mkdir -p bin
	cd backend && CGO_ENABLED=0 go build -trimpath -ldflags="-X main.version=$(VERSION)" -o ../bin/easy-media-share ./cmd/server

build-cli: check-version
	mkdir -p bin
	cd cli && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o ../bin/ems ./cmd/ems

build-cli-all: check-version
	mkdir -p bin/cli
	cd cli && GOOS=darwin  GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o ../bin/cli/ems-darwin-arm64 ./cmd/ems
	cd cli && GOOS=darwin  GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o ../bin/cli/ems-darwin-amd64 ./cmd/ems
	cd cli && GOOS=linux   GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o ../bin/cli/ems-linux-amd64 ./cmd/ems
	cd cli && GOOS=linux   GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o ../bin/cli/ems-linux-arm64 ./cmd/ems
	cd cli && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o ../bin/cli/ems-windows-amd64.exe ./cmd/ems

docker-build: check-version
	docker build -t easy-media-share:$(VERSION) .

clean:
	rm -rf bin frontend/dist frontend/coverage
