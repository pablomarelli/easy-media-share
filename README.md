# Easy Media Share

Self-hosted sharing for files, media, and static sites. The application is being developed for a
two-node k3s homelab and will run on the desktop worker with persistent local storage.

## Architecture

The repository contains two independent applications:

- `backend/` is a Go HTTP API and production web server.
- `frontend/` is a React and TypeScript single-page application built with Vite.

Development runs Go and Vite as separate processes. The production image builds the frontend and
copies its static output beside the Go binary. Only the Go process runs in production.

`VERSION` is the release source of truth. It uses `YYYY.MM.DD` for the first release of a day and
appends `.1`, `.2`, and so on for additional releases that day. Production builds embed that
calendar version in the Go binary and expose it through `/api/health`.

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
| `UPLOAD_DIR` | `../data/uploads` | Resumable upload storage directory |
| `MAX_FILE_SIZE` | `5368709120` | Maximum bytes per file |
| `MAX_DROP_SIZE` | `21474836480` | Maximum aggregate bytes per upload batch |
| `MAX_FILES_PER_DROP` | `100` | Maximum files per upload batch |
| `UPLOAD_CHUNK_SIZE` | `5242880` | Bytes sent in each upload request |
| `ABANDONED_UPLOAD_AGE` | `24h` | Inactivity age after which pending batches and incomplete uploads are removed |
| `UPLOAD_CLEANUP_INTERVAL` | `15m` | Interval for sweeping orphaned and abandoned tus uploads |
| `SHARE_CLEANUP_INTERVAL` | `1m` | Interval for retrying queued share file and metadata cleanup |
| `MAX_CONCURRENT_FILE_DOWNLOADS_PER_IP` | `4` | Concurrent individual file downloads allowed per client IP |
| `MAX_CONCURRENT_ZIP_DOWNLOADS_PER_IP` | `1` | Concurrent download-all ZIP streams allowed per client IP |
| `TRUSTED_PROXY_CIDRS` | unset | Comma-separated proxy CIDRs allowed to supply `X-Forwarded-For` |
| `AUTH_MODE` | `authentik` | `authentik` or `development` |
| `ALLOW_INSECURE_DEV_AUTH` | unset | Required safety switch for development auth |
| `DEV_USER_ID` | `local-development-user` | Development identity subject |
| `DEV_USER_USERNAME` | `developer` | Development username |
| `DEV_USER_EMAIL` | `developer@localhost` | Development email |
| `DEV_USER_NAME` | `Local Developer` | Development display name |

Only list application-facing proxies in `TRUSTED_PROXY_CIDRS`. Forwarded addresses from any other
peer are ignored; with no trusted proxies configured, limits use the direct TCP peer address.

## File previews

Image shares show a small thumbnail in the dashboard list. Completed shares open with a gallery
above the owner's public link, and recipients get the same gallery on public share pages.
Previous/Next controls browse files; the file list can also select a preview. Only the selected
file loads, and switching files releases its player or PDF document. Images, browser-supported
audio/video, and PDFs are supported; other formats remain download-only. PDF pages are rendered
locally with PDF.js, not embedded as active uploaded documents. Files are never sent to an
external preview service.

Dashboard thumbnails are lazy-loaded, re-encoded PNGs with a maximum side of 192 pixels. Image
decoding is bounded to 24 million pixels and 64 MiB of input; images outside those limits use
the file fallback in the list but remain available for full previews and downloads.

The server checks file signatures before allowing inline delivery. HTML, SVG, and unknown
formats cannot be previewed. Preview streams use the existing download concurrency limits and
support byte ranges. Public previews obey link revocation, rotation, deletion, and expiration;
authenticated owners can still inspect revoked or expired files until cleanup removes them.

## Verification

```bash
make format-check
make lint
make test
make build
make build-cli
make build-cli-all
make docker-build
```

## Native CLI (`cli/`)

`cli/` contains a standalone, zero-dependency Go client (`ems`) for macOS, Linux, and Windows that
authenticates via Personal Access Tokens (managed in **Native & Tokens** at `/devices`), uploads
files via the resumable `tus` protocol, copies the public link to the clipboard, sends a native
desktop notification, and optionally installs/uninstalls user-level file manager context menus
(`ems install-integration` / `ems uninstall-integration`). See [cli/README.md](cli/README.md).

Run the production container locally:

```bash
docker compose up --build
```

Then open `http://localhost:8080` or request `http://localhost:8080/api/health`.

## Current Scope

Stage 4 is complete. The MVP provides authenticated resumable batches, same-browser recovery,
public links and downloads, owner lifecycle controls, expiration restoration, and durable automatic
cleanup. Stage 5 adds the homelab deployment, release automation, backups, and observability.
