# Implementation Plan

Easy Media Share is a household-first, self-hosted application for uploading files and sending one
secure public link. It is a Go and React monorepo packaged as one production container and deployed
as a single-replica k3s workload. The household deployment is the reference environment; avoid
cheap-to-prevent portability blockers, but do not add speculative databases, storage backends, or
authentication systems.

## Product Decisions

- The primary workflow is upload a batch, receive a link, and send it to anonymous recipients.
- Easy Media Share is temporary sharing storage, not an authoritative media library. Owners retain
  their original files.
- Authenticated household members privately manage only their own shares. Authentik owns login
  sessions; the application owns users, content authorization, and public-link authorization.
- A batch belongs to exactly one share. Share contents are immutable and files are not reused across
  shares.
- A share publishes automatically only after its entire batch succeeds. There is no manual publish
  step and no partially visible public share.
- Public recipients need only an unguessable link. Passwords, recipient accounts, collaboration, and
  download analytics are outside the MVP.
- Arbitrary files are accepted and preserved exactly as uploaded. Only explicitly supported media
  types may render inline; other content downloads as an attachment.
- New shares expire after seven days by default. Owners may choose another expiration or explicitly
  select no expiration.
- Upload and lifecycle limits are environment configuration, not administrator-managed settings.
- SQLite stores metadata and the filesystem stores file contents. The application runs one replica
  because both are node-local.
- Production manifests live in `homelab-infra`. This repository owns application code, tests, the
  container image, and its release workflow.
- Static-site publishing remains a future, isolated mode. It must not shape the file-sharing MVP.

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

Status: Complete

### Batch lifecycle

- Create a private pending share and expected file manifest when a batch starts.
- Publish the share automatically only when every expected file completes successfully.
- Retain completed files while failed files retry; never expose a pending share publicly.
- Resume an interrupted batch automatically on the same browser and device.
- Allow owners to cancel pending batches and remove abandoned batches 24 hours after their last
  activity. Reset the deadline whenever upload activity resumes.
- Change the default file-count limit from 20 to 100. Keep the 5 GiB per-file and 20 GiB aggregate
  defaults, and keep all three limits configurable.

### Owner experience

- List the owner's pending, active, revoked, expired, and cleanup-pending shares, newest first, with
  status filters.
- Let owners copy and rotate links, edit an optional plain-text title and message, change expiration,
  revoke or reactivate access, and permanently delete a share.
- Use a neutral default title and never expose Authentik identity fields on the public page.
- Keep a revoked share until its original expiration so its owner can reactivate it.
- Make explicit deletion permanent and remove both metadata and files asynchronously.
- Keep share contents immutable after publication. Content changes require a new upload and link.

### Expiration and cleanup

- Default new shares to seven days without inserting a mandatory configuration step before upload.
- Make expired shares inaccessible immediately and queue their files for deletion after a 24-hour
  grace period.
- Allow an owner to extend an expired share during the grace period and restore access.
- Remove the dashboard entry after automatic or explicit permanent deletion completes.

### Recipient experience

- Serve a public file-list page at `/s/<token>` with title, message, filenames, sizes, and types.
- Serve individual files with safe display names, HTTP range support, and resumable downloads.
- Stream a download-all ZIP without creating a second full-size archive on disk.
- Place files at the ZIP root and resolve duplicate names deterministically, for example
  `photo (2).jpg`.
- Limit each IP to four concurrent individual downloads and one ZIP stream by default. Make the
  limits configurable and return `429 Too Many Requests` with a retry hint when exceeded.
- Support current Chrome, Firefox, Safari, iOS Safari, and Android Chrome with responsive layouts.

### Public-link security

- Generate tokens with at least 128 bits of cryptographic randomness and support immediate rotation.
- Return the same generic not-found page for unknown, expired, revoked, rotated, and deleted tokens.
- Never log share tokens. Disable indexing and caching, set `Referrer-Policy: no-referrer`, and set
  `X-Content-Type-Options: nosniff`.
- Serve unknown or active content with `Content-Disposition: attachment`. Preserve original file
  bytes and embedded metadata; do not add malware scanning or metadata stripping to the MVP.
- Keep recipients read-only. Do not add accounts, uploads, comments, reactions, or analytics.

Acceptance criteria:

- An owner uploads a batch and receives one public URL only after every file succeeds.
- A failed or interrupted batch remains private, retries without retransmitting completed data, and
  is cleaned up after its inactivity deadline.
- A recipient opens a valid link and downloads individual files or a streamed ZIP without logging in.
- Range requests resume an interrupted large-file download without restarting from zero.
- Only the owner can manage a share; another authenticated user receives a concealed not-found
  response.
- Expiration, grace-period restoration, revocation, rotation, reactivation, and deletion enforce the
  documented state transitions.
- Inaccessible tokens are indistinguishable to a public client and absent from application logs.

Completion of Stage 4 defines the first usable application MVP.

## Stage 5: Homelab Deployment

Status: Planned

### Cluster resources

- Add the Argo CD Application and all Kubernetes resources under
  `homelab-infra/manifests/easy-media-share` and `homelab-infra/apps`.
- Deploy to the existing `media-share` namespace and schedule one replica on
  `homelab-desktop-01` using its worker, storage, and taint labels.
- Add a Deployment, Service, probes, resource requests and limits, security context, and a 250 GiB
  persistent volume.
- Use a dedicated or static persistent volume with a `Retain` reclaim policy. Protect stateful
  resources from automatic Argo pruning.
- Alert at 70%, 85%, and 95% storage use.

### Ingress and trust boundary

- Expose owner and public traffic through the existing Cloudflare Tunnel on one application host.
- Require Authentik on the SPA, management APIs, and upload endpoints. Bypass Authentik only for
  `/s/*` and narrowly scoped public download APIs.
- Strip client-supplied `X-Authentik-*` headers before trusted headers are injected.
- Keep the Service unreachable from outside the cluster except through Traefik.

### Release automation

- Extend `homelab-workflows` to support this mixed Go and Node repository, configurable project
  paths, and Docker build arguments.
- Store the release version in a root `VERSION` file. Embed the same value in the binary, tag Git as
  `v<VERSION>`, and publish `ghcr.io/pablomarelli/easy-media-share:<VERSION>`.
- Follow the existing calendar-version convention and append a revision for multiple releases on one
  day. Never deploy `latest`.
- Gate releases on formatting, linting, tests, application builds, and container construction.
- Release checked `main` changes automatically, excluding documentation-only changes. Keep manual
  minor and major release dispatches.
- Update the pinned image tag in `homelab-infra`; let Argo reconcile Git instead of giving GitHub
  Actions direct cluster credentials.
- Verify deployment health after the infrastructure update. Roll back by reverting the image-tag
  commit, and keep migrations compatible with the previous application release.
- Version `homelab-workflows` and pin callers to workflow release tags instead of mutable `main`.

### Trial backups and observability

- Create nightly local snapshots of SQLite and uploaded files on a separate retained backup PVC.
- Keep seven daily copies. State explicitly that these copies do not survive loss of the worker disk.
- Document and test a stopped-application restore into an isolated location.
- Use the existing Alertmanager and Argo notification channels for deployment, backup, storage, and
  application-health failures.
- Monitor the public health endpoint with Uptime Kuma.

Acceptance criteria:

- Argo CD deploys the pinned image to the desktop worker and does not automatically prune retained
  state.
- Authenticated management, public sharing, uploads, ZIP streaming, and range downloads work through
  the Cloudflare Tunnel.
- Spoofed identity headers cannot reach protected routes.
- Data survives pod restarts, nightly backups complete, and the documented local restore succeeds.
- A failed rollout is detected and the previous compatible image can be restored through Git.
- Application health, public availability, resource use, storage thresholds, and backup failures are
  observable through existing homelab systems.

## Stage 6: Household Validation and Lifecycle Hardening

Status: Planned

- Run the deployed MVP as the household's real sharing tool for one month.
- Complete at least ten external shares from upload through recipient download and automatic cleanup
  without direct technical assistance or a data-loss incident.
- Verify expired, revoked, deleted, abandoned, and orphaned data cleanup against production-like
  storage.
- Reconcile metadata and filesystem contents during startup or an operator-invoked repair so orphaned
  files and missing blobs are observable and recoverable where possible.
- Perform a restore drill in an isolated namespace and verify database integrity, file presence,
  health, and sample downloads.
- Use observed storage growth, upload sizes, failures, and recipient behavior to decide which later
  stages are justified. Preserve user privacy; do not add recipient tracking to collect this data.

Acceptance criteria:

- Ten real shares complete over one month without owner-side technical intervention.
- Cleanup never removes active content or leaves unknown storage growth unreported.
- The restore drill produces a working instance with valid sample downloads.
- Observed usage either validates the configured defaults or produces specific evidence for changing
  them.

Completion of Stage 6 is the gate for media expansion and public open-source preparation.

## Stage 7: Media Experience

Status: Future; start only after Stage 6 succeeds

- Add browser-native image galleries and a lightbox.
- Add native video and audio players using the Stage 4 range-download support.
- Preview PDFs and safely render supported plain-text formats.
- Add clipboard copy and native device sharing actions.
- Improve empty, loading, error, and upload-progress states based on household feedback.
- Preserve original files. Defer thumbnail pipelines, transcoding, codec services, media indexing,
  and native applications until observed usage justifies them.

Acceptance criteria:

- Common browser-supported image, audio, video, PDF, and text files preview safely.
- Recipients can seek through browser-supported media without downloading the complete file first.
- Uploading and viewing work cleanly on desktop, tablet, and supported mobile browsers.

## Stage 8: Operational Scaling and Open-Source Readiness

Status: Trigger-gated future work

Start quota or administration work only when household use demonstrates storage contention or the
application is preparing for external multi-user deployments. Start public-release work only after
Stage 6 succeeds.

- Add configurable user and global storage quotas, maximum expiration policies, storage views, and
  administrator authorization when measured usage requires them.
- Add operator cleanup tools for content owned by users no longer present in Authentik.
- Add aggregate metrics and audit events without recording share tokens, recipient IP history, or
  download analytics.
- Add encrypted off-node backups when the application becomes durable storage. The current candidate
  is restic with Cloudflare R2, but select it from measured storage churn and cost rather than treating
  it as committed infrastructure.
- Test off-node restoration quarterly once off-node backups exist.
- Before announcing the project publicly, add an AGPL-3.0 license, installation and upgrade guides,
  a security policy, contribution guidance, generic deployment examples, and versioned release
  artifacts.
- Keep SQLite and single-node filesystem storage as the supported architecture until measured
  concurrency or availability requirements justify changing both persistence layers together.

Acceptance criteria:

- Any introduced quota or administration feature addresses an observed need and preserves private
  ownership by default.
- Operators can bound storage growth, diagnose failures, and restore from the configured durable
  backup destination.
- A new technical self-hoster can install, secure, upgrade, back up, and restore the documented public
  release without knowledge of the reference homelab.

## Stage 9: Static-Site Publishing

Status: Future roadmap; not committed

- Treat static-site publishing as a separate product mode rather than a normal share.
- Accept a folder or ZIP archive containing an `index.html` file.
- Prevent archive path traversal, symlink escapes, and decompression bombs.
- Enforce expanded-size and file-count limits.
- Serve sites from a separate hostname and browser security origin.
- Never execute uploaded server-side code or build scripts.
- Add site replacement, expiration, and deletion without weakening normal-share isolation.

Acceptance criteria:

- An authenticated owner publishes a static site and receives an isolated URL.
- Uploaded JavaScript cannot access application or Authentik cookies.
- Unsafe or oversized archives are rejected without writing outside their deployment directory.

## Verification Baseline

Every stage must keep these commands passing:

```bash
make format-check
make lint
make test
make build
make docker-build
```

Security-sensitive stages must include negative tests for unauthenticated access, ownership
violations, indistinguishable public-link states, invalid input, resource limits, header spoofing,
path traversal, unsafe content serving, and filesystem cleanup behavior.
