# Docker Compose Development Setup

This guide explains how to start the complete Agentic Identity Broker stack with Docker
Compose. It includes hot reload for the backend and frontend.

## Quick Start (5 minutes)

### Prerequisites

- Docker installed and running, with Docker Compose v2 (`docker compose`)
- OpenSSL for host-side key generation
- [just](https://github.com/casey/just), installed with `brew install just` or `cargo install just`
- `jq` for PostgreSQL Compose mode

For plain Docker Compose commands and a complete consent-to-tool journey,
see [Get started](get-started/index.md).

### Shared development hostname

Browsers resolve `aib.localhost` to loopback and treat it as a trustworthy local
origin, preserving the secure-context APIs used by the consent UI. If your host
resolver needs an explicit entry, add `127.0.0.1 aib.localhost` to its hosts file
(`/etc/hosts` on macOS/Linux, `C:\Windows\System32\drivers\etc\hosts` on Windows). Compose gives the frontend
that same network alias. Use `http://aib.localhost:3000` for browser consent so the browser
and ExtProc use the same AuthZEN PDP identifier. Keep this development stack private.

### Step 1: Start All Services

```bash
just compose-up
```

This command does the following:

1. Creates `.env.compose` when required.
2. Builds images for the local services.
3. Starts the in-memory development stack.
4. Runs seed-data scripts.

The command shows service startup messages and container logs. Seed-data scripts finish after
the broker health check.

The sample-agent health check allows a 60-second startup grace period.
Slow or stalled seeding can still cause startup to fail.

### Step 2: Access Services

Open in your browser:

- **Frontend**: http://aib.localhost:3000
- **Backend API**: http://localhost:8000
- **Admin API**: http://localhost:14000
- **Upstream OAuth2**: http://localhost:9001
- **Third-Party OAuth2**: http://localhost:9000
- **Sample Agent**: http://localhost:9002

### Examine service status

```bash
# Check all services are healthy
just compose-health

# View logs from any service
just compose-logs-backend
just compose-logs-frontend

# Make a code change (modify a Go file)
# → Air rebuilds in ~1-2 seconds
# → Check logs: just compose-logs-backend
```

### Step 4: Stop All Services

Press `Ctrl+C` in the terminal, or:

```bash
just compose-down
```

`just compose-down` preserves PostgreSQL data when you started the PostgreSQL mode. Use `just compose-down-volumes` only when you intend to delete local database data.

---

## Services Overview

| Service | Port | Purpose | Notes |
|---------|------|---------|-------|
| `identity-broker` | 8000, 14000 | Main backend API | Hot reload with Air |
| `postgres` | 5433 | Optional broker PostgreSQL database | Enabled with the `postgres` startup argument |
| `broker-migrate` | - | Applies schema migrations | One-shot service, only in PostgreSQL mode |
| `frontend` | 3000 | React UI (Vite dev server) | HMR enabled |
| `upstream-oauth2` | 9001 | Mock upstream OAuth2 provider | Fixed build |
| `third-party-oauth2` | 9000 | Mock third-party service | Fixed build |
| `sample-agent` | 9002 | Sample OAuth2 client | Fixed build |
| `seed-broker-data` | - | Runs seed script once | Auto-seed agents/services |
| `seed-third-party` | - | Registers mock service once | Auto-seed mock OAuth2 service |

### Optional PostgreSQL mode

Pass `postgres` to the usual startup recipe to use persistent local storage:

```bash
just compose-up postgres             # foreground with logs
just compose-up-detached postgres     # background, then print service URLs
```

This adds a dedicated PostgreSQL service and runs migrations before the broker starts. Host clients connect on `localhost:5433` by default; Compose services use `postgres:5432`. Credentials are in `.env.compose` and are for local development only.

Use only letters, digits, dots, underscores, tildes, and hyphens in the PostgreSQL database name, user, and password. The startup recipe rejects other characters because it uses these values in connection URLs.

`just compose-down` preserves the database volume. `just compose-down-volumes` and `just compose-clean` delete it. The encryption key in `.env.compose.key` must be kept while the database volume exists.

---

## Configuration Files

The project uses different configuration files for Docker Compose and native development.

### `config.yaml` (Native development)

Use this configuration file when the broker runs directly on your host with `just run` or
`just dev`. It uses `localhost` and `127.0.0.1` addresses:

```yaml
oauth2_authorization_server:
  upstream_issuer_uri: http://127.0.0.1:9001
  upstream_authorize_endpoint: http://127.0.0.1:9001/oauth/authorize
  upstream_token_endpoint: http://127.0.0.1:9001/oauth/token
```

Use this mode for native debugging or profiling. You can use it when you do not require the
complete stack.

### `configs/config.docker.yaml` (Docker Compose)

Docker Compose uses this file for container-to-container communication. It uses internal
container DNS names:

```yaml
oauth2_authorization_server:
  upstream_issuer_uri: http://upstream-oauth2:9001
  upstream_authorize_endpoint: http://upstream-oauth2:9001/oauth/authorize
  upstream_token_endpoint: http://upstream-oauth2:9001/oauth/token
```

Use it with `just dev-docker` or `just compose-up`. `docker-compose.yml` sets
`IDENTITY_BROKER_CONFIG_PATH=configs/config.docker.yaml`.

### `configs/config.extproc.docker.yaml` (ExtProc)

The standalone ExtProc service owns its `EXTPROC_` configuration (ADR 011); Compose mounts this
file at `/app/config.yaml`. It contains a commented `grant_context` block for the opt-in
broker grant context ([ADR 048](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/adrs/048-authzen-delegation-pip.md)). The broker adds no
configuration keys for the AuthZEN endpoints, and `charts/agentic-identity-broker/` is unchanged
because it does not deploy ExtProc. Enabling grant context requires the broker's
`server.enduser.public_url` to equal the identifier ExtProc expects and to be reachable from the
ExtProc container. See [ExtProc grant context configuration](configuration.md#extproc-grant-context-configuration).

### Enable ExtProc grant context

Uncomment the `grant_context` block in `configs/config.extproc.docker.yaml`, including
`policy_decision_point: "http://aib.localhost:3000"`, then start the stack normally.
Keep `oauth2.token_endpoint` at `http://identity-broker:8000/oauth2/token`.
The explicit PDP identifies the frontend origin; Vite proxies both discovery and
`/access/v1/evaluation` to the broker. Vite retains its default localhost/IP host
allowlist; no wildcard exception is needed.

After changing the configuration, recreate ExtProc:

```bash
docker compose --env-file .env.compose -f docker-compose.yml up -d --no-deps --force-recreate extproc-token-exchange
curl --fail http://aib.localhost:3000/.well-known/authzen-configuration
docker compose --env-file .env.compose -f docker-compose.yml exec frontend \
  curl --fail http://aib.localhost:3000/.well-known/authzen-configuration
```

Both responses must advertise `policy_decision_point` as `http://aib.localhost:3000` and
`access_evaluation_endpoint` as `http://aib.localhost:3000/access/v1/evaluation`.
Follow [Get started](get-started/index.md) to grant access and call `whoami` through
the gateway, using the Local Client token for `dev@example.com`, the same principal
the Vite development proxy supplies. Revoke the agent's grant in the consent UI,
wait beyond the configured `max_staleness` (60 seconds by default), and repeat the
call. It must fail with HTTP 403 and a consent URL on the same `aib.localhost` origin.
Grant context remains disabled by default. Do not relax PDP equality or enable an
unrestricted Vite host allowlist to make discovery work.

### Why the files differ

- **Native development:** `just run` uses `localhost` or `127.0.0.1`. Services are not in a
  Docker network.
- **Docker Compose:** Services use container DNS names such as `upstream-oauth2`. These names
  resolve only in the Docker network.
- **No manual switch:** The environment selects the configuration based on the start command.

---

## Hot Reload Development

### Backend (Go with Air)

When you change a `.go` file in `./cmd` or `./internal`, Air responds:

1. Air detects the change.
2. Air compiles `tmp/agentic-identity-broker`.
3. Air restarts the server.
4. The server provides the new behavior after restart.

**View logs:**
```bash
just compose-logs-backend
```

**Manual restart:**
```bash
just compose-restart-backend
```

### Frontend (React with Vite HMR)

The frontend runs `npm ci` at startup to synchronize its dependency volume with `web/package-lock.json`.
This prevents stale dependencies after an image rebuild or branch change.

When you change a file in `./web/src`, Vite responds:

1. Vite detects the change.
2. The browser receives an HMR update.
3. Vite replaces the component without a full page reload.
4. The change is visible in about 500ms.

**View logs:**
```bash
just compose-logs-frontend
```

**Manual restart:**
```bash
just compose-restart-frontend
```

### Configuration Changes

If you change `build/air/.air.docker.toml` or `vite.config.ts`, restart the affected service:

```bash
just compose-restart-backend    # For Air config changes
just compose-restart-frontend   # For Vite config changes
```

---

## Seed Data

The docker-compose setup automatically seeds sample data on startup:

### Seed Broker Data (seed-broker-data service)

Creates sample agents and services via `tests/fixtures/seed-sample-data.sh`:
- **Weather Assistant** agent
- **Task Manager Pro** agent
- **OAuth2 Test Client** agent
- **Weather API** service
- **Calendar API** service
- **Email API** service

Access via Admin API:
```bash
curl http://localhost:14000/api/agents
```

### Seed Third-Party Service (seed-third-party service)

Registers the mock OAuth2 service via `scripts/register-mock-thirdparty-service.sh`:
- Registers mock OAuth2 service with identity broker
- Creates OAuth2 endpoints for testing
- Registers scopes (profile, email, read, write)

### Manual Seed Execution

If automatic seeding fails, or you want to seed the stack again, run:

```bash
# Seed broker data
just compose-seed-data

# Register third-party service
just compose-register-third-party
```

---

## Common Workflows

### View All Logs in Real-Time

```bash
just compose-logs
```

### View Logs from One Service

```bash
just compose-logs-backend
just compose-logs-frontend
just compose-logs-service upstream-oauth2
```

### Restart a service after code changes

```bash
just compose-restart-backend
just compose-restart-frontend
```

### Examine service health

```bash
just compose-health
```

This command shows:
- Running containers and their state
- Health state for each service
- Connectivity test results

### Start services in the background

```bash
just compose-up-detached

# Later, stop them:
just compose-down
```

### Clean containers, volumes, and temporary files

```bash
just compose-clean
```

`just compose-clean` also removes Compose volumes, including PostgreSQL data. Use `just compose-down` for an ordinary stop.

---

## Troubleshooting

### "Address already in use" Error

One or more ports (8000, 3000, 9000, 9001, 9002) are already in use.

**Solution 1: Stop conflicting processes**
```bash
# Find what's using port 8000
lsof -i :8000

# Kill the process (example PID 12345)
kill -9 12345
```

**Solution 2: Use different ports**
Edit `docker-compose.yml` and change port mappings:
```yaml
identity-broker:
  ports:
    - "8001:8000"    # Maps container 8000 to host 8001
    - "14001:14000"
```

### Frontend cannot access the backend

The backend API proxy returned a connection error.

**Examine:**
```bash
# 1. Backend is running
curl http://localhost:8000/health

# 2. Inside frontend container, can reach backend
just compose-logs-frontend  # Look for proxy errors

# 3. Check Vite proxy config
# Edit: web/vite.config.ts
# The proxy target should be http://localhost:8000 (host) or http://identity-broker:8000 (container)
```

**Examine the proxy:**
```bash
curl -s http://aib.localhost:3000/api/health  # Should proxy to backend
```

### Seed data did not start

Seed services can fail when the broker is unhealthy.

**Read seed logs:**
```bash
# In one terminal:
just compose-logs-service seed-broker-data

# In another terminal:
just compose-logs-service seed-third-party
```

**Manual reseed:**
```bash
just compose-seed-data
just compose-register-third-party
```

### File changes are not detected

Air uses polling for changes in bind-mounted files.

**Expected behavior:**
- Go changes are detected in about 1–2 seconds.
- React changes are detected in about 500ms.

**Make sure that polling is enabled:**
```bash
grep "poll = " build/air/.air.docker.toml
# Should show: poll = true
```

**Manual restart:**
```bash
just compose-restart-backend
```

### Slow container startup

The first startup builds Docker images and takes about 1–2 minutes. Later starts are faster.

To reduce startup time:
- Use an SSD for Docker storage.
- Allocate more Docker Desktop resources.
- Build images with `docker compose build` before you start the stack.

### "health check: too many retries"

Slow startup can cause health-check failures.

**Read logs:**
```bash
just compose-logs

# Increase startup delay in docker-compose.yml:
# identity-broker:
#   healthcheck:
#     start_period: 20s  # Increase from 10s
```

---

## VS Code Devcontainer

For unified development experience inside a container:

### Setup

1. Install **Remote - Containers** extension in VS Code
2. Open project: `code .`
3. Click **"Reopen in Container"** (notification bottom right)
4. Wait for devcontainer to build (~2 min first time)

### Usage

Inside devcontainer:

```bash
# All commands work the same
just dev-docker     # Start all services
just compose-logs   # View logs
just compose-health # Check health
just verify         # Run the full verification gate
just fmt            # Format code
```

### Port Forwarding

All ports (8000, 3000, 9000-9002) auto-forward to host:

- From host browser: `http://aib.localhost:3000` (works)
- From devcontainer terminal: `http://identity-broker:3000` (inside container network)

### Benefits

- No local setup needed (Go, Node.js, tools all in container)
- Consistent environment across team
- Services defined in `docker-compose.yml` auto-start
- Full terminal access inside container

---

## Environment Variables

### Backend (.env.compose)

```bash
IDENTITY_BROKER_LOG_LEVEL=debug              # Log verbosity
IDENTITY_BROKER_LOG_FORMAT=text               # text or json
IDENTITY_BROKER_STORAGE_BACKEND=memory
IDENTITY_BROKER_POSTGRES_DB=agentic_identity_broker
IDENTITY_BROKER_POSTGRES_USER=aib_dev
IDENTITY_BROKER_POSTGRES_PASSWORD=aib_dev_password  # Local development only
IDENTITY_BROKER_POSTGRES_HOST_PORT=5433
```
The PostgreSQL settings are used when you pass `postgres` to `just compose-up` or `just compose-up-detached`. This mode stores its stable encryption key in the ignored `.env.compose.key` file.
The broker connects to `postgres:5432` inside Compose; host clients connect to `localhost:5433`.


### Frontend (.env.compose)

```bash
VITE_API_URL=http://localhost:8000           # Backend URL
VITE_LOG_LEVEL=debug                          # Vite logging
```

### Seed Scripts (.env.compose)

```bash
ADMIN_API=http://identity-broker:14000/api   # Admin endpoint (container DNS)
BROKER_HEALTH_URL=http://identity-broker:14000/health  # Health check endpoint
MOCK_SERVER_URL=http://third-party-oauth2:9000        # Mock server DNS name
```

---

## Production Docker Image

For production deployment (not for development):

### Build Production Image

```bash
just build-all           # Build Go backend + React frontend
just docker-build-prod   # Create production Docker image
```

The `just` broker and ExtProc build recipes use `-trimpath` and strip debug
symbols by default. To keep DWARF, run `LDFLAGS="" just build` (or set the
same variable for an architecture-specific or ExtProc recipe). The CIMD,
mock-service, and ExtProc development Docker builds support
`--build-arg LDFLAGS=""`. The release workflow passes the tagged commit's
`SOURCE_DATE_EPOCH` to Buildx and checks each image's amd64 and arm64 OCI config
creation timestamp against that commit.

### Run Production Image

```bash
just docker-run-prod
# Runs at http://localhost:8000
# Frontend at http://localhost:8000/
```

### Key Differences from Dev

- Pre-built binaries (no hot reload)
- Production-optimized (minified, no source maps)
- Alpine Linux base (10x smaller)
- Single container (no compose orchestration)

---

## Tips & Tricks

### Quick Local Testing

```bash
# Full test: build, start, verify health, cleanup
just quick-test
```

### Monitor All Logs

```bash
# Terminal 1: Stream all logs
just compose-logs

# Terminal 2: Work on code
# Services auto-rebuild and logs appear in Terminal 1
```

### Debug a Specific Service

```bash
# Get into running container
docker exec -it aib-broker /bin/sh

# Then run commands directly
curl http://localhost:8000/health
ps aux | grep air
```

### Validate Configuration

```bash
# Check docker-compose.yml syntax
just compose-validate

# Check all environment variables are set
cat .env.compose | grep -v "^#"
```

### Network Isolation Testing

All services are on custom bridge network `aib-network`:

```bash
# List network
docker network inspect aib-network

# Test service DNS resolution
docker exec aib-broker ping upstream-oauth2  # Should work
```

---

## Architecture Diagram

```
┌─────────────────────────────────────────────────────────────────┐
│                         Host Machine                             │
│  http://aib.localhost:3000  http://localhost:8000                   │
│            ↓                        ↓                             │
├─────────────────────────────────────────────────────────────────┤
│                      Docker Compose Network                      │
│                        (aib-network)                              │
│                                                                   │
│  ┌──────────────────┐  ┌──────────────────┐  ┌──────────────┐  │
│  │  Frontend (3000) │  │  Backend (8000)  │  │  Upstream    │  │
│  │  - React + Vite  │  │  - Go + Air       │  │  OAuth2      │  │
│  │  - HMR enabled   │  │  - Hot reload    │  │  (9001)      │  │
│  │                  │  │                  │  │              │  │
│  └──────────────────┘  └──────────────────┘  └──────────────┘  │
│         ↑                        ↑                                │
│         │ Vite proxy            │ API calls                      │
│         └────────────────────────┘                               │
│                                                                   │
│  ┌──────────────────┐  ┌──────────────────┐  ┌──────────────┐  │
│  │ Third-Party      │  │  Sample Agent    │  │  Seed        │  │
│  │ OAuth2 (9000)    │  │  (9002)          │  │  Services    │  │
│  │                  │  │                  │  │  (one-shot)  │  │
│  └──────────────────┘  └──────────────────┘  └──────────────┘  │
│                                                                   │
└─────────────────────────────────────────────────────────────────┘

Key Features:
  ✓ Hot reload: Go changes rebuild in 1-2s (Air)
  ✓ HMR: React changes apply in ~500ms (Vite)
  ✓ Auto-seed: Sample data created on startup
  ✓ Service DNS: Services communicate via names
  ✓ Port mapping: All ports forwarded to host
```

---


## Next steps

- **Edit code:** Edit a `.go` or `.tsx` file. The relevant service rebuilds.
- **View logs:** Use `just compose-logs` to debug.
- **Run tests:** Use `just verify` in the devcontainer or on the host.
- **Build for production:** Use `just docker-build-prod`.
