---
title: "Get started"
description: Run the local stack, grant an agent access, and call an MCP tool through Agentgateway without giving the agent a provider token.
---

# Get started

This tutorial starts with a fresh clone and ends with an agent tool call. You grant access
in the browser, inspect the stored grant, and send a broker token through Agentgateway.
The mock MCP server shows which provider claims it receives after token exchange.

Docker Compose seeds sample agents, services, and permission sets automatically.
The demo uses mock providers, not real GitHub or Google accounts.

## Before you start

You need Docker with Docker Compose v2, Git, curl, and OpenSSL.
The host-side key-generation script requires OpenSSL.
The grant lookup also uses [jq](https://jqlang.org/download/).

The project uses [just](https://github.com/casey/just) as a command runner.
Install it with `brew install just` or `cargo install just`, or use the plain Compose commands in Step 1.

```bash
git clone https://github.com/zalando-incubator/agentic-identity-broker.git
cd agentic-identity-broker
```

You do not need Go, Node.js, PostgreSQL, or cloud credentials on your host.
Docker Compose runs PostgreSQL in a container with a persistent `postgres-data` volume and stores local development encryption keys in `.env.compose`.
This development stack trusts a simulated user identity. Do not expose it to other machines.

Use `http://aib.localhost:3000` for browser consent. Browsers resolve this name
to loopback; Compose resolves it to the frontend. If your host resolver needs
an explicit mapping, add `127.0.0.1 aib.localhost` to your hosts file
(`/etc/hosts` on macOS/Linux or `C:\Windows\System32\drivers\etc\hosts` on Windows).

The Compose OAuth2 issuer is `http://localhost:3000`. Its token endpoint uses the same host
because Claude Code does not send credentials to an HTTP endpoint at `aib.localhost`.

## Step 1: Start the stack

From the repository root:

```bash
just compose-up-detached
```

Without `just`, run:

```bash
(
  umask 077
  test -f .env.compose || cp .env.compose.example .env.compose
  chmod go-rwx .env.compose
  for name in IDENTITY_BROKER_JWE_SIGNING_KEY IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY; do
    val=$(awk -v key="$name" '
      { line=$0; sub(/^[[:space:]]+/,"",line); sub(/^export[[:space:]]+/,"",line)
        if (index(line,key)!=1) next; rest=substr(line,length(key)+1)
        if (rest !~ /^[[:space:]]*=/) next; sub(/^[[:space:]]*=[[:space:]]*/,"",rest)
        if (substr(rest,1,1)=="\"") { rest=substr(rest,2); q=index(rest,"\""); val=(q>0)?substr(rest,1,q-1):rest }
        else if (substr(rest,1,1)=="'"'"'") { rest=substr(rest,2); q=index(rest,"'"'"'"); val=(q>0)?substr(rest,1,q-1):rest }
        else { sub(/[[:space:]]*#.*$/,"",rest); sub(/[[:space:]]+$/,"",rest); val=rest } }
      END { printf "%s", val }' .env.compose)
    if [ -z "$val" ]; then
      printf '\n%s=%s\n' "$name" "$(./scripts/generate-jwe-key.sh)" >> .env.compose
    fi
  done
)
env -u IDENTITY_BROKER_JWE_SIGNING_KEY -u IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY \
  docker compose --env-file .env.compose -f docker-compose.yml up -d --build --wait --wait-timeout 600
```

Keep the same `.env.compose` keys while the `postgres-data` volume exists so the broker can decrypt stored sessions and signing keys across restarts.
The first run builds eight service images, including the Go backend and Vite frontend.
Startup depends on your machine, network, and build cache. A clean-machine cold-start time is not yet measured.
Startup waits for service health, including the frontend. The frontend runs `npm ci` to synchronize its dependency volume before Vite starts.
Broker health alone does not mean that sample-data seeding has finished.
Wait for the agents in Step 2 and enabled login buttons on the sample client.

The `just` command prints these URLs after its health summary:

```text
Service URLs:
  - Browser UI (Vite proxy includes development identity): http://aib.localhost:3000/
  - End-user broker (protected API requires upstream auth): http://localhost:8000/
  - Admin API: http://localhost:14000/api/agents
  - Admin health: http://localhost:14000/health
  - Sample OAuth2 client: http://localhost:9002/
  - Agentgateway MCP endpoint: http://localhost:4000/mcp
```

| Service | URL | Role |
|---|---|---|
| Consent UI | http://aib.localhost:3000/ | Browser interface and development identity proxy |
| Broker — end-user API | http://localhost:8000/ | Consent, provider sessions, and OAuth2 endpoints |
| Broker — admin API | http://localhost:14000/ | Agent and service configuration |
| Sample agent | http://localhost:9002/ | OAuth2 client and broker-token display |
| Agentgateway | http://localhost:4000/mcp | JWT validation and transparent token exchange |
| Mock MCP server | http://localhost:9003/mcp | Tool backend; call it through the gateway |
| Mock OAuth2 providers | http://localhost:9000/, http://localhost:9001/ | Provider tokens and upstream authorization |

:::note
The Vite proxy adds `X-Remote-User: dev@example.com` to browser requests.
It simulates an authenticating reverse proxy. The broker trusts that asserted identity; it does not authenticate users itself.
:::

## Step 2: Review the seeded data

List the agents through the admin API:

```bash
curl --fail-with-body http://localhost:14000/api/agents
```

The response is a JSON array. Wait until it includes **Local Research Agent**.
If startup fails, inspect `docker compose --env-file .env.compose -f docker-compose.yml logs`.

The **Local Client** flow uses **Local Research Agent**. Get its consent page URL:

```bash
LOCAL_AGENT_ID=$(curl --fail --silent http://localhost:14000/api/agents \
  | jq -er '.[] | select(.display_name == "Local Research Agent") | .id')
printf 'http://aib.localhost:3000/agents/%s\n' "$LOCAL_AGENT_ID"
```

Open the URL. If **Research Data** is off, turn it on. Expand it to see both capabilities.
Turn on **Read-only mode** to uncheck **Write research data**.
An existing Compose database keeps its grants and sessions when the unchanged seeded agent gains this screen.

## Step 3: Start the sample agent's authorization request

Open `http://localhost:9002/` in your browser. Select **Login as Local Client**.
This flow returns a broker-issued token. **Proxy Client** instead returns a token from the mock upstream authorization server.

The sample client redirects you to the broker's consent interface at `http://aib.localhost:3000`.
The interface shows **Local Research Agent** with optional **Identity Access** and **Research Data** permission sets.

## Step 4: Review and grant consent

Keep **Identity Access** selected. For the basic `whoami` journey, leave **Research Data** off.
Connect **Mock OAuth2 Service (Dev)** before you submit consent.
The service shows the Zalando icon in the consent interface.
Complete the mock provider authorization in the browser. This stores the provider token in the broker, not the agent.

Review your selection, then submit consent.
The broker redirects you to the sample client. Its **Access Token Claims** table describes the broker-issued token.

## Step 5: View the stored delegation

The admin API lists agent configuration, not user grants. Find the agent UUID there,
then read the grant from the authenticated end-user API through the development proxy:

```bash
AGENT_ID=$(curl --fail --silent http://localhost:14000/api/agents \
  | jq -er '.[] | select(.display_name == "Local Research Agent") | .id')
curl --fail-with-body "http://aib.localhost:3000/api/consent/agents/$AGENT_ID/grants"
```

The response's `data` array contains grant objects. Each grant contains its ID,
`principal`, `agent_id`, `granted_permission_sets`, and timestamps.
The principal is `dev@example.com`.
A grant with an expiry also includes `valid_until`.
The response does not contain provider credentials.

## Step 6: Call a tool through the gateway

On the sample client page, select **Call MCP Tool: whoami (allowed)**.
The sample client sends your logged-in Local Client token through the configured gateway.
It handles MCP initialization and session headers automatically. You do not need to copy the token into a shell.

The result shows **Token Exchange Successful!**, the tool response, the gateway URL, and **JWT Claims**.
The tool response contains `auth_scheme=Bearer` and `jwt_claims=...` from the token visible to the MCP server.
Compare those provider claims with the **Access Token Claims** table on the same page.

| Claim | Broker token sent by the agent | Provider token received by the MCP server |
|---|---|---|
| `iss` | `http://localhost:3000` | `http://third-party-oauth2:9000` |
| `aud` | `token-exchange-broker` | `mcp-server` |
| `azp` | The Local Research Agent UUID | `mock-oauth2-client-dev` |

The gateway validates the broker JWT; ExtProc exchanges it for the stored provider token before forwarding the request.
The mock returns decoded claims for inspection, not the reusable provider token. Its claim decoder is not a signature verifier.

A 401 indicates a JWT validation problem, such as an expired token or the wrong client flow.
A session-recovery error means that the broker needs a usable provider session in addition to the grant.
Return to the consent UI to connect the mock provider, then retry.

## Step 7: Tear down

```bash
just compose-down
```

Without `just`:

```bash
docker compose --env-file .env.compose -f docker-compose.yml down
```

Normal teardown keeps the `postgres-data` volume and `.env.compose` keys, so seeded data, grants, and sessions remain on the next start. Run `just compose-down-volumes` (or `docker compose --env-file .env.compose -f docker-compose.yml down -v`) to erase the database volume.

## Where to go next

- **[Delegation and consent](/docs/concepts/delegation-and-consent)** — Principals, agents, permission sets, grants, and sessions.
- **[Manage agents and services](/docs/guides/manage-agents-and-services)** — Register your own services and agents.
- **[Gateway token exchange](/docs/guides/token-exchange-gateway)** — Configure the validation and exchange boundary.
- **[Deploy on Kubernetes](/docs/guides/deploy-on-kubernetes)** — Deploy beyond the local demo.
