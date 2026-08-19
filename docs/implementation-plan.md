# Implementation Plan

Easy Media Share is a self-hosted application for uploading and sharing files, media, and static
websites. It is developed as a monorepo with a Go backend and React frontend, packaged as one
production container and ultimately deployed to the homelab Kubernetes desktop worker.

## Product Decisions

- Authenticated users can upload and manage content from any device.
- Public recipients can access random share links without an account.
- Generic files and media are the primary sharing mode.
- Static-site deployment is an explicit, isolated mode.
- Upload and retention limits are configurable rather than hard-coded.
- Authentik owns production login sessions; the application owns users and content authorization.
- SQLite stores metadata while file contents remain on persistent filesystem storage.
- The initial deployment runs one replica because SQLite and storage are node-local.

## Stage 1: Walking Skeleton

Status: Complete

- Create independent `backend/` and `frontend/` applications.
- Add a Go HTTP server and health endpoint.
- Add a React, TypeScript, Vite, and React Router application shell.
- Proxy API traffic to Go during development.
- Serve the compiled SPA and client-side route fallback from Go in production.
- Produce one non-root runtime container without Node.js.
- Add local Compose, Make targets, tests, documentation, and CI.

Acceptance criteria:

- `make dev` runs the backend and frontend development servers.
- One production container serves both `/api/health` and the React SPA.
- Backend, frontend, and container checks pass in CI.

## Stage 2: Identity and Persistence

Status: Complete

- Add SQLite with embedded, idempotent migrations.
- Add initial users, shares, and files tables.
- Enable foreign keys, WAL, and a busy timeout.
- Validate Authentik forward-auth identity headers in the backend.
- Provision and refresh local users from Authentik identities.
- Add an explicitly enabled development identity mode.
- Add `GET /api/me` and display the current user in the frontend.
- Protect management routes while keeping health, assets, and public shares unauthenticated.

Acceptance criteria:

- Requests without Authentik identity cannot access management APIs.
- A valid identity creates one stable local user and refreshes changed profile fields.
- Identity and metadata survive a container restart using the same data volume.
- Development authentication fails closed unless explicitly enabled.

## Stage 3: Resumable Uploads

Status: Complete

- Add Uppy drag-and-drop and mobile file selection.
- Embed a tus-compatible resumable upload handler in Go.
- Store temporary and completed files under the configured data directory.
- Add configurable per-file, per-drop, and file-count limits.
- Use upload chunks below Cloudflare's per-request body limit.
- Support progress, pause, resume, retry, and cancellation.
- Associate uploads with the authenticated owner.
- Clean up abandoned and failed uploads.
- Persist file metadata only after successful completion.

Acceptance criteria:

- An authenticated user can upload multiple files from desktop and mobile browsers.
- An interrupted upload resumes without retransmitting completed chunks.
- Invalid, oversized, unauthenticated, and abandoned uploads are handled safely.
- Completed files and metadata survive a container restart.

## Stage 4: Public Sharing MVP

Status: Planned

- Create cryptographically random public share tokens.
- Add share creation, listing, viewing, revocation, and deletion APIs.
- Add an authenticated share-management dashboard.
- Add a public file-list page under `/s/<token>`.
- Serve individual files with safe filenames and content types.
- Support downloading all files in a share.
- Add expiration dates and optional password protection.
- Ensure only the owner or an administrator can manage a share.

Acceptance criteria:

- A user can upload files and receive a public URL.
- A recipient can open the URL and download files without logging in.
- Expired, password-protected, revoked, and deleted shares enforce their state correctly.

The completion of Stage 4 defines the first usable MVP.

## Stage 5: Media Experience

Status: Planned

- Add image galleries and a lightbox.
- Add native video and audio players.
- Support HTTP range requests for media seeking.
- Preview PDFs and safely render supported text formats.
- Add mobile camera and photo-library selection.
- Add clipboard copy and native device sharing actions.
- Improve empty, loading, error, and upload-progress states.

Acceptance criteria:

- Common image, audio, video, PDF, and text files preview correctly.
- Users can seek through media without downloading the complete file first.
- Uploading and viewing work cleanly on desktop, tablet, and mobile layouts.

## Stage 6: Lifecycle and Administration

Status: Planned

- Add configurable user and global storage quotas.
- Add default and maximum expiration policies.
- Add scheduled cleanup for expired shares and orphaned files.
- Add storage usage and retention views.
- Add administrator authorization and system settings.
- Add structured request logging, Prometheus metrics, and audit events.
- Define and test consistent SQLite and file-storage backups.

Acceptance criteria:

- Disk usage is bounded by enforced quotas and lifecycle policies.
- Cleanup does not remove active content or leave orphaned metadata.
- Operators can observe usage, failures, and cleanup activity.
- A backup can be restored into a working application instance.

## Stage 7: Static-Site Deployment

Status: Planned

- Add an explicit static-site upload mode.
- Accept a folder or ZIP archive containing an `index.html` file.
- Prevent archive path traversal, symlink escapes, and decompression bombs.
- Enforce expanded-size and file-count limits.
- Serve sites from a separate hostname and security origin.
- Never execute uploaded server-side code or build scripts.
- Add site replacement, expiration, and deletion.

Acceptance criteria:

- An authenticated user can publish a static site and receive an isolated URL.
- Uploaded JavaScript cannot access application authentication cookies.
- Unsafe or oversized archives are rejected without writing outside their deployment directory.

## Stage 8: Homelab Deployment

Status: Planned

- Publish versioned container images to GHCR.
- Add Kubernetes Deployment, Service, PVC, probes, and security context.
- Schedule the workload on `homelab-desktop-01` using the worker labels and taint toleration.
- Deploy to the existing `media-share` namespace.
- Add Authentik-protected management ingress and public share ingress.
- Add resource requests and limits.
- Select an initial PVC size and protect it against accidental deletion.
- Add off-node backups for SQLite and uploaded files.
- Add the Argo CD Application, DNS records, monitoring, and uptime checks.

Acceptance criteria:

- Argo CD deploys the application to the desktop worker.
- Authentication, public sharing, uploads, and media streaming work through Cloudflare Tunnel.
- Data survives pod restarts and the documented restore procedure succeeds.
- Application health, resource use, errors, and public availability are observable.

## Verification Baseline

Every stage must keep these commands passing:

```bash
make format-check
make lint
make test
make build
make docker-build
```

Security-sensitive stages must also include negative tests for unauthenticated access, ownership
violations, invalid input, resource limits, and unsafe filesystem behavior.
