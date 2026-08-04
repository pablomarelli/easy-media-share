# Easy Media Share

Self-hosted sharing for files, media, and static sites. The application is being developed for a
two-node k3s homelab and will run on the desktop worker with persistent local storage.

## Architecture

The repository contains two independent applications:

- `backend/` is a Go HTTP API and production web server.
- `frontend/` is a React and TypeScript single-page application built with Vite.

Development runs Go and Vite as separate processes. The production image builds the frontend and
copies its static output beside the Go binary. Only the Go process runs in production.

SQLite stores application users and ownership metadata. Authentik owns production login sessions
and forwards verified identity headers through Traefik; the backend provisions or refreshes the
matching local user on every protected request.

## Requirements

- Go 1.26+
- Node.js 26+
- npm 11+
- Docker 29+ for container builds

## Development

Install frontend dependencies:

```bash
make setup
```

Run both development servers:

```bash
make dev
```

Open `http://localhost:5173`. Vite proxies `/api` requests to Go on port `8080`.

`make dev` explicitly enables the local development identity. Production defaults to Authentik and
rejects requests without `X-Authentik-Uid`, `X-Authentik-Username`, and `X-Authentik-Email` headers.
Development auth refuses to start unless `ALLOW_INSECURE_DEV_AUTH=true` is also set.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `ADDR` | `:8080` | HTTP listen address |
| `FRONTEND_DIR` | `../frontend/dist` | Compiled SPA directory |
| `DATABASE_PATH` | `../data/app.db` | SQLite database path |
| `AUTH_MODE` | `authentik` | `authentik` or `development` |
| `ALLOW_INSECURE_DEV_AUTH` | unset | Required safety switch for development auth |
| `DEV_USER_ID` | `local-development-user` | Development identity subject |
| `DEV_USER_USERNAME` | `developer` | Development username |
| `DEV_USER_EMAIL` | `developer@localhost` | Development email |
| `DEV_USER_NAME` | `Local Developer` | Development display name |

## Verification

```bash
make format-check
make lint
make test
make build
make docker-build
```

Run the production container locally:

```bash
docker compose up --build
```

Then open `http://localhost:8080` or request `http://localhost:8080/api/health`.

## Current Scope

Stage 2 provides SQLite migrations, Authentik identity validation, development-only local identity,
user provisioning, protected management routes, and explicit public route boundaries. Uploads and
public sharing are implemented in later stages.
