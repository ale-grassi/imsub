# ImSub

[![CI](https://github.com/ale-grassi/imsub/actions/workflows/ci.yml/badge.svg)](https://github.com/ale-grassi/imsub/actions/workflows/ci.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/ale-grassi/imsub)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Gate your Telegram groups with Twitch subscriptions — automatically.**

ImSub is a Telegram bot that manages access to private Telegram groups based on active Twitch subscriptions. Viewers link their Twitch account and get one-click invite links to groups they're subscribed to. Creators link their Twitch channel, bind a Telegram group, and the bot handles join and revoke from there — no manual moderation needed.

Access is enforced continuously: Twitch EventSub webhooks trigger grants and kicks within seconds, and a background reconciler re-syncs every 15 minutes as a safety net. The whole system is a single Go binary backed by Redis, with no external queues or workers.

---

## Table of Contents

- [Features](#features)
- [How It Works](#how-it-works)
- [Quick Start](#quick-start)
- [Bot Commands](#bot-commands)
- [Configuration](#configuration)
- [Deployment](#deployment)
- [Local Development](#local-development)
- [Observability](#observability)
- [Security](#security)
- [Architecture](#architecture)
- [Next Steps](#next-steps)
- [Contributing](#contributing)
- [License](#license)

---

## Features

- **Real-time access control** — EventSub webhooks grant and revoke group access within seconds of subscription changes.
- **Immediate invite delivery** — when a `channel.subscribe` EventSub arrives for a linked viewer, ImSub can proactively DM fresh Telegram join links without waiting for `/start`.
- **Background reconciliation** — a periodic job re-syncs every active creator's subscriber list every 15 minutes as a safety net.
- **Creator blocklist sync** — creators can sync permanent Twitch bans into ImSub so blocked users stop receiving invites, have join requests declined, and are removed from managed groups.
- **OAuth-based linking** — both viewers and creators securely link their Twitch accounts through standard OAuth flows.
- **Self-contained** — single Go binary with Redis; no message queues, external workers, or additional databases.
- **Prometheus metrics** — built-in `/metrics` endpoint for monitoring with Grafana or any Prometheus-compatible stack.
- **Internationalization** — localized bot messages (currently English and Italian).
- **Production-ready** — multi-stage Docker build, Fly.io deployment config, health checks, rate limiting, and security headers included.

---

## How It Works

1. A **Creator** links their Twitch channel via `/creator` and links a Telegram group with `/linkgroup`.
2. ImSub subscribes to Twitch EventSub events (`channel.subscribe`, `channel.subscription.end`) for that channel.
3. A **Viewer** runs `/start`, links their Twitch account, and sees join buttons for any group where they have an active subscription.
4. When a subscription ends, the bot automatically kicks the viewer from the group and notifies them with a resubscribe link.
5. Every 15 minutes, a reconciler re-syncs subscriptions to catch any missed events.

---

## Quick Start

### Prerequisites

- **Go 1.26+**
- **Redis** — reachable from the machine running ImSub
- **Telegram Bot Token** — create one via [@BotFather](https://t.me/BotFather)
- **Twitch OAuth Credentials** — register an application in the [Twitch Developer Console](https://dev.twitch.tv/console/apps)
- **Public HTTPS URL** — reachable by Twitch for OAuth callbacks and EventSub webhooks

### Setup

1. Clone the repository:

   ```bash
   git clone https://github.com/ale-grassi/imsub.git
   cd imsub
   ```

2. Copy the example environment file and fill in the required values (see [Configuration](#configuration)):

   ```bash
   cp .env.example .env
   ```

3. In the [Twitch Developer Console](https://dev.twitch.tv/console/apps), set the OAuth redirect URI to:

   ```
   <IMSUB_PUBLIC_BASE_URL>/auth/callback
   ```

   For example: `https://imsub.fly.dev/auth/callback`

4. Ensure `IMSUB_PUBLIC_BASE_URL` points to a public HTTPS endpoint that Twitch can reach for:

   - OAuth callback: `/auth/callback`
   - EventSub webhooks: `IMSUB_TWITCH_WEBHOOK_PATH` (default `/webhooks/twitch`)

5. Run the bot:

   ```bash
   go run ./cmd/imsub
   ```

   If `IMSUB_TELEGRAM_WEBHOOK_SECRET` is set, ImSub registers a Telegram webhook at `IMSUB_TELEGRAM_WEBHOOK_PATH`. If it is unset, ImSub uses Telegram long polling instead.

For production deployments, see [Deployment](#deployment).

---

## Bot Commands

| Command | Context | Description |
|---------|---------|-------------|
| `/start` | Private chat | Link a Twitch account and see available groups |
| `/creator` | Private chat | Link a Twitch creator account or view creator status |
| `/reset` | Private chat | Guided deletion or export of viewer data, creator data, or both |
| `/info` | Private chat | About screen with how it works, commands, and project link |
| `/linkgroup` | Group chat | Link the current group to your creator account (admin only) |
| `/unlinkgroup` | Group chat | Unlink the current group from your creator account (owner only) |

See [docs/reference.md](docs/reference.md) for the auto-generated table of registered handlers, advertised commands, callbacks, enums, job schedules, HTTP routes, Redis keys, and TTLs, and [docs/flows.md](docs/flows.md) for end-to-end state diagrams.

---

## Configuration

All configuration is done through environment variables. See `.env.example` for the full template.

### Required

| Variable | Description |
|----------|-------------|
| `IMSUB_TELEGRAM_BOT_TOKEN` | Telegram bot token from @BotFather |
| `IMSUB_TELEGRAM_MTPROTO_API_ID` | Telegram MTProto application ID for the operator-managed user session |
| `IMSUB_TELEGRAM_MTPROTO_API_HASH` | Telegram MTProto application hash for the operator-managed user session |
| `IMSUB_TELEGRAM_MTPROTO_SESSION` | Base64-encoded serialized MTProto session for the operator-managed user account |
| `IMSUB_GOD_TELEGRAM_USER_IDS` | Optional comma-separated Telegram user IDs with global access to every managed group and suppressed access-control notifications |
| `IMSUB_TWITCH_CLIENT_ID` | Twitch application client ID |
| `IMSUB_TWITCH_CLIENT_SECRET` | Twitch application client secret |
| `IMSUB_TWITCH_EVENTSUB_SECRET` | Shared secret for Twitch EventSub HMAC verification |
| `IMSUB_PUBLIC_BASE_URL` | Public URL where the bot is reachable (e.g. `https://imsub.fly.dev`) |
| `IMSUB_REDIS_URL` | Redis connection URL (e.g. `rediss://default:pw@host:port`) |

### Optional

| Variable | Default | Description |
|----------|---------|-------------|
| `IMSUB_TELEGRAM_WEBHOOK_SECRET` | — | Secret for Telegram webhook validation |
| `IMSUB_TELEGRAM_WEBHOOK_PATH` | `/webhooks/telegram` | Telegram webhook endpoint path |
| `IMSUB_TWITCH_WEBHOOK_PATH` | `/webhooks/twitch` | Twitch EventSub webhook endpoint path |
| `IMSUB_LISTEN_ADDR` | `:8080` | HTTP listen address |
| `IMSUB_DEBUG_LOGS` | `false` | Enable debug logging (`true`, `1`, `yes`, `on`, `debug`) |
| `IMSUB_METRICS_ENABLED` | `true` | Enable Prometheus metrics endpoint |
| `IMSUB_METRICS_PATH` | `/metrics` | Path for the metrics endpoint |
| `IMSUB_METRICS_LISTEN_ADDR` | — | Optional dedicated listen address for `/metrics` (e.g. `:9091`) to keep metrics off the public HTTP listener |
| `IMSUB_OPERATOR_ALERT_CHAT_ID` | — | Optional Telegram chat/channel ID (e.g. `-1001234567890`) to receive throttled high-signal operational alerts (failed jobs, EventSub revocations/errors, reconnect-required transitions, failed kicks) |
| `IMSUB_OPERATOR_ALERT_THREAD_ID` | — | Optional Telegram forum topic thread ID within `IMSUB_OPERATOR_ALERT_CHAT_ID` |
| `IMSUB_S3_ENDPOINT` | — | S3-compatible endpoint for periodic Redis backups, such as `fly.storage.tigris.dev` |
| `IMSUB_S3_BUCKET` | — | Dedicated Tigris/S3 bucket used only for backup objects |
| `IMSUB_S3_ACCESS_KEY_ID` | — | Access key for the backup bucket |
| `IMSUB_S3_SECRET_ACCESS_KEY` | — | Secret key for the backup bucket |
| `IMSUB_S3_REGION` | `auto` | Region passed to the S3-compatible client |
| `IMSUB_BACKUP_INTERVAL` | `6h` | Periodic Redis incremental backup cadence when S3 backup config is set |
| `IMSUB_FULL_BACKUP_INTERVAL` | `168h` | Full Redis backup baseline cadence when S3 backup config is set |
| `IMSUB_BACKUP_RETENTION` | `720h` | Retention window for S3 backup pruning (always preserves the latest full baseline and any baseline needed by retained incrementals; set `0` to disable app-side pruning) |
| `IMSUB_UNLINKED_CREATOR_RETENTION` | `720h` | How long a creator with no linked groups is kept before `cleanup_stale_creators` removes it (`0` disables) |
| `IMSUB_RECONNECT_CREATOR_RETENTION` | `1440h` | How long a `reconnect_required` creator with linked groups is kept before `cleanup_stale_creators` clears it without kicking group members; sends one final warning at half the window (`0` disables) |
| `IMSUB_ORPHAN_CONSENT_RETENTION` | `720h` | How long unlinked privacy consent records are kept before `privacy_retention` removes them (`0` disables) |

---

When any backup variable is set, the full backup configuration must be present or startup fails. The backup bucket should be dedicated to ImSub backups; app-side pruning (`IMSUB_BACKUP_RETENTION`, default 30 days) can be disabled (`0`) if you prefer a Tigris/S3 bucket lifecycle rule.

## Deployment

ImSub ships with everything needed for [Fly.io](https://fly.io) deployment.

### Included Files

- `Dockerfile` — multi-stage build producing a minimal Alpine image
- `fly.toml` — HTTP service configuration, health checks, and metrics scraping

### GitHub Actions Deploy Flow

Pushes to `main` run the `Main` GitHub Actions workflow. Deployment happens only after Fly config validation, checks, linting, vulnerability scanning, and secret scanning pass. There is no local `make deploy` target.

### Production Utility Commands

These commands are intentionally prefixed with `prod-` and require an exact confirmation string:

```bash
make prod-logs CONFIRM=prod-logs
make prod-redis-proxy CONFIRM=prod-redis-proxy
```

### Health Check

- **Endpoint:** `GET /healthz` (includes Redis connectivity check)
- **Service check:** Fly polls `/healthz` every 30 seconds
- **Machine check:** Verifies `/healthz` before completing a rollout

---

## Local Development

### Prerequisites

- Go 1.26+
- `pre-commit` (optional, for local secret scanning hook)

### Getting Started

```bash
# Open the repository in the devcontainer first.

# Copy the local development environment file
cp .env.dev.example .env.dev

# Fill in the dev bot token and Twitch credentials in .env.dev

# Run format + test + build
make check

# Start the bot in long polling mode
make run
```

For webhook tunnel mode, use the same `.env.dev` file and run `make run-tunnel`.

### Devcontainer

The repository includes a local-build devcontainer image. Rebuilding the container builds [`.devcontainer/Dockerfile`](/workspace/.devcontainer/Dockerfile), which bakes in the stable toolchain layers: Go, `gopls`, `dlv`, Node.js, `flyctl`, `golangci-lint`, `govulncheck`, `gitleaks`, `pre-commit`, `actionlint`, `xdg-open`, `twitch`, `ngrok`, `bubblewrap`, and the AI coding CLIs (`codex`, `claude`, `gemini`). Host directories for CLI state (`~/.claude`, `~/.fly`, `~/.codex`, `~/.gemini`, `~/.config/ngrok`) are bind-mounted so login state persists across rebuilds. The `initializeCommand` creates placeholder host paths if missing.

The local Redis service lives at `redis://default:@redis:6379/0` from inside the devcontainer and keeps its data in a named Docker volume so seeded data survives rebuilds and restarts.

The post-create step is intentionally small now. It only applies workspace-specific setup such as Git config inclusion, commit-signing integration, `pre-commit install`, and `go mod download`.

If Codex reports `could not find bubblewrap on PATH`, rebuild the devcontainer so the packaged `bubblewrap` binary from the image is present inside the container.

**1Password SSH signing:** If you require signed commits, the host must provide `/opt/1Password/op-ssh-sign` and the relevant Git signer configuration. Without that signer, signed commits in the container will not work.

### Make Targets

| Target | Description |
|--------|-------------|
| `make fmt` | Format Go source files |
| `make test` | Run unit tests with race detector |
| `make test-integration` | Run integration-tagged tests (`IMSUB_TEST_REDIS_URL=redis://localhost:6379/0 make test-integration` enables the real Redis backup round-trip test) |
| `make build` | Build all packages |
| `make lint` | Run golangci-lint |
| `make cover` | Generate `coverage.out` and `coverage.html` |
| `make cover-open` | Open interactive coverage report in browser |
| `make vuln` | Run govulncheck against all packages |
| `make secrets-scan` | Scan for leaked secrets with gitleaks |
| `make run` | Run ImSub locally in long polling mode using `.env.dev` and the devcontainer Redis |
| `make run-tunnel [PUBLIC_BASE_URL=https://...]` | Run ImSub in local webhook mode using `.env.dev` and the devcontainer Redis |
| `make tunnel` | Start or reuse a cached ngrok HTTPS tunnel for `http://localhost:8080` |
| `make attach-tunnel URL=https://... [PID=<pid>]` | Cache an already-running tunnel URL for `make run-tunnel` |
| `make stop-tunnel` | Stop the cached ngrok tunnel and remove its temp files |
| `make seed CONFIRM=seed` | Download the latest production backup and load it into the local devcontainer Redis |
| `make prod-logs CONFIRM=prod-logs` | Show recent production Fly logs |
| `make prod-redis-proxy CONFIRM=prod-redis-proxy` | Open an interactive production Fly Redis proxy |
| `make check` | Run `fmt` + `test` + `build` |
| `make ci-check` | Run the full local equivalent of CI checks |

### Local Webhook Testing

Use `.env.dev` and `make run` for the fast local loop. Telegram stays in long polling mode, while Twitch EventSub requests can be generated directly against the local HTTP server.

Verify the webhook challenge handler:

```bash
set -a; . ./.env.dev; set +a
twitch event verify-subscription subscribe \
  -F http://localhost:8080/webhooks/twitch \
  -s "$IMSUB_TWITCH_EVENTSUB_SECRET"
```

Send synthetic EventSub notifications to the local webhook:

```bash
set -a; . ./.env.dev; set +a
twitch event trigger subscribe \
  -F http://localhost:8080/webhooks/twitch \
  -s "$IMSUB_TWITCH_EVENTSUB_SECRET"
twitch event trigger unsubscribe \
  -F http://localhost:8080/webhooks/twitch \
  -s "$IMSUB_TWITCH_EVENTSUB_SECRET"
twitch event trigger ban \
  -F http://localhost:8080/webhooks/twitch \
  -s "$IMSUB_TWITCH_EVENTSUB_SECRET"
twitch event trigger unban \
  -F http://localhost:8080/webhooks/twitch \
  -s "$IMSUB_TWITCH_EVENTSUB_SECRET"
```

### Tunnel Testing

Use the same `.env.dev` file when you need the local app reachable from Twitch and Telegram over public HTTPS.

```bash
# Set IMSUB_TELEGRAM_WEBHOOK_SECRET in .env.dev first.
# Authenticate ngrok once inside the devcontainer if needed.
ngrok config add-authtoken <your-token>

make run-tunnel
```

`make run-tunnel` reuses the cached ngrok URL from `tmp/ngrok-url` when available. If no live tunnel is cached, it starts one automatically, stores its URL and PID under `tmp/`, and uses that public URL for Telegram webhooks and Twitch callbacks.

If your ngrok account has an assigned stable domain, set `IMSUB_PUBLIC_BASE_URL` in `.env.dev` to that `https://...ngrok...` value. `make tunnel` will bind ngrok to the same host so Twitch and Telegram callback URLs stay stable across restarts.

If you started `ngrok` manually outside `make`, adopt it with:

```bash
make attach-tunnel URL=https://<your-ngrok-url> PID=<optional-pid>
make run-tunnel
```

Passing `PUBLIC_BASE_URL=https://...` to `make run-tunnel` also updates the cached tunnel URL for future runs.

### Download or Load a Backup

ImSub includes operator-only backup commands that read Tigris credentials directly from `.env` via `godotenv`.

Download the latest available backup without touching Redis:

```bash
go run ./cmd/imsub-admin backup-download -env .env -out tmp/backups/latest.jsonl.gz
```

Download a specific object key:

```bash
go run ./cmd/imsub-admin backup-download -env .env -key backups/full/imsub-full-2026-03-12T12-00-00Z.jsonl.gz -out tmp/backups/imsub-full-2026-03-12T12-00-00Z.jsonl.gz
```

Load a downloaded backup into the local Redis:

```bash
go run ./cmd/imsub-admin backup-load -from-file tmp/backups/latest.jsonl.gz -redis-url redis://default:@redis:6379/0 -confirm=backup-load
```

Load directly from object storage into the configured Redis:

```bash
go run ./cmd/imsub-admin backup-load -env .env -key backups/incremental/imsub-incremental-2026-03-12T18-00-00Z.jsonl.gz -confirm=backup-load
```

For the common local flow, use:

```bash
make seed CONFIRM=seed
```

Periodic backups write weekly full baselines under `backups/full/` and incremental backups under `backups/incremental/`. Loading an incremental directly from object storage automatically applies its full baseline first, then later incrementals in timestamp order. The backup-load flow uses `RESTORE REPLACE` for key records and deletes tombstoned keys, so it keeps the explicit confirmation requirement. The backup-download flow is read-only and does not require confirmation. When loading a backup into the Redis instance of a live deployment, restart the app afterwards so its in-process read caches drop immediately.

### Pre-commit Hooks

```bash
pre-commit run --all-files
```

In the devcontainer, `pre-commit` is installed in the image and the git hook is registered automatically by the post-create step. The pre-commit gate runs `make ci-check-parallel`, which fans out `make ci-check` using the detected CPU count. `ci-check` remains the canonical local equivalent of CI, including `actionlint`, Fly config validation, and the repository security checks.

---

## Observability

### Logging

- **Library:** Go `log/slog` (JSON format)
- **Levels:** `INFO` by default, `DEBUG` when `IMSUB_DEBUG_LOGS=true`
- **Per-request access logs** include `request_id`, `method`, `route`, `status`, `duration_ms`, `client_ip`, `bytes`

### Metrics

Prometheus metrics are exposed at `GET /metrics` when `IMSUB_METRICS_ENABLED=true` (default). The path is configurable via `IMSUB_METRICS_PATH`, and setting `IMSUB_METRICS_LISTEN_ADDR` (for example `:9091` in `fly.toml`) serves metrics on a dedicated internal-only listener instead of the public HTTP port.

The app exposes Prometheus metrics for:

- HTTP traffic and latency
- OAuth, EventSub, and Telegram workflow outcomes
- linked-account and managed-group product state
- background job execution counts, durations, schedule metadata, and work summaries
- creator maintenance, reconciliation, reset, and moderation workflows

For the full set of series, inspect the `/metrics` endpoint directly or use the committed Grafana dashboard below as the primary reference.

Fly.io's managed Prometheus can scrape this endpoint for Grafana dashboards.

The canonical committed dashboard is:

- `grafana/imsub-canonical-dashboard.json` for product, Telegram, application health, Fly runtime, and log context in one board

---

## Security

### Implemented Protections

- **EventSub HMAC verification** — validates Twitch webhook signatures
- **Replay protection** — timestamp tolerance + Redis-based deduplication (1h TTL)
- **Telegram webhook secret** — validates webhook requests when using webhook mode
- **HTTP rate limiting** — fixed-window rate limiter on sensitive endpoints
- **Security headers** — baseline security headers middleware

### Operational Requirements

The bot must have sufficient permissions in creator-linked groups for invite link generation and kick/unban operations.

---

## Architecture

### Project Layout

The executable entrypoint is `cmd/imsub/main.go`. All internal packages are under `internal/`:

```
internal/
  app/             → process startup and top-level dependency wiring
  core/            → unified domain entities, use-case orchestration, and service contracts
  usecase/         → transport-facing workflows built on core services
  jobs/            → background schedulers and periodic runtime jobs
  events/          → shared event model used across use cases and workflows
  operator/        → operator-facing read models projected from shared events
  adapter/
    redis/         → persistence adapter
    twitch/        → Twitch API/EventSub adapter
  transport/
    http/          → server, middleware, controllers, pages
    telegram/      → Telegram client helpers, bot handlers, group ops, UI helpers
  platform/
    config/        → env loading + validation
    observability/ → metrics + HTTP observability middleware
    i18n/          → localization catalogs + translation utilities
    httputil/      → shared HTTP utilities (request ID, client IP, status recording)
    ratelimit/     → keyed rate-limit coordination
```

**In short:** `app` boots the process, `core` holds all business logic and storage interfaces, `usecase` coordinates transport-facing workflows, `jobs` handles periodic reconciliation, `transport` manages inputs and outputs (Telegram flows and HTTP webhooks), and `adapter` connects the interfaces to Redis and Twitch.

### Request Model

The bot is mostly state-driven. User actions from Telegram callbacks/commands read current state from Redis, compute the next valid state transition, and then render the corresponding UI update. External signals from Twitch EventSub also mutate the same state model, keeping user-facing behavior consistent even if events arrive out of order or users retry actions.

### Flows, Data Model & Reference

The full Redis key schema, HTTP routes, background job schedules, TTLs, enums, and callback grammar are generated directly from source code in [docs/reference.md](docs/reference.md).

End-to-end sequence and state-machine diagrams (viewer OAuth & join requests, creator onboarding & reconnect, group linking & MTProto bootstrap, per-member tracked/untracked states, subscription-end grace windows, blocklist sync, policy sweeps, token revocations, reset/privacy, and bot capability health) live in [docs/flows.md](docs/flows.md).

### Known Constraints

- OAuth state TTL is 30 minutes (`OAuthStateTTL` in `internal/core/link_ttl.go`); viewer invite links expire after 60 minutes.
- EventSub bootstrap runs shortly after startup; if Redis has no active creators, no EventSub sync work is needed.
- Localization currently supports English and Italian.

---

## Next Steps

Planned improvements and open design questions, roughly ordered by impact.

### Operational visibility

- **Creator moderation log channel**: let each creator optionally bind one Telegram channel where ImSub posts member-access actions for that creator's groups, such as approved joins, declined joins, kicks, grace-expiry removals, and ban-sync removals, with the affected user and reason.
- **Dashboard refinement**: keep expanding Grafana panels and alerting around product health, Telegram API errors, reconciliation drift, and creator reconnect state so operator action is obvious without reading logs.

### Subscription lifecycle

- **EventSub secret rotation key-ring**: replace single static `IMSUB_TWITCH_EVENTSUB_SECRET` usage with a shared persisted key-ring (`current` + `previous`) so all app instances verify with dual-secret during a bounded grace period. Rotate on schedule (not every restart), explicitly migrate EventSub subscriptions to the new secret (create/verify/delete old), and retire the previous key after migration completes.
- **Subscription tier awareness**: different tiers could map to different groups or roles within the same group (e.g. Tier 3 gets a VIP group).

### Multi-entity support

- **Other platforms integration**: support other platforms (like YouTube and Patreon) alongside Twitch to gather subscriptions from multiple sources.
- **Multiple Twitch accounts per viewer**: let a Telegram user link more than one Twitch account and merge subscription eligibility across them.
- **Multiple creator accounts per owner**: let a single Telegram user own more than one creator record.

### Access control

- **Global god list**: let the operator configure Telegram user IDs that can access every managed group, bypass subscription and blocklist checks, and avoid access-related notifications. When MTProto bootstrap is enabled, the validated MTProto service user is also included automatically.
- **Creator allowlist**: let creators manually grant group access to specific users (e.g. mods, friends) who aren't subscribers, bypassing the subscription check.
- **Sub-only channel mode**: let a creator flag a Telegram channel as sub-only so that only verified subscribers can view its posts. The bot would manage channel membership the same way it manages group membership — granting access on `channel.subscribe`, revoking on `channel.subscription.end`, and reconciling periodically. This extends the existing group flow to Telegram channels, which have different invite-link and kick semantics.

### GDPR compliance

- **Privacy surface polish**: surface the privacy policy link in `/help` and `/info`, not just the onboarding flows, and keep the `/reset` export/delete copy aligned with the final policy wording.

### Support and info

- **Localization**: add more languages beyond English and Italian.
- **Inline status refresh**: let viewers check their subscription status without going through the full `/start` flow again.

---

## Contributing

Contributions are welcome! Here's how to get started:

1. Fork the repository and create a feature branch.
2. Run `make check` (format + test + build) before committing.
3. Ensure that `make lint` passes with no issues.
4. Open a pull request with a clear description of your changes.

CI will automatically run format checks, vet, build, unit tests, integration tests, linting, vulnerability scanning, and secret detection on your PR.

---

## License

This project is licensed under the [MIT License](LICENSE).
