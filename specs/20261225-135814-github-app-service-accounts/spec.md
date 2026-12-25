# Feature Specification: The `github_app` service-account kind

**Feature Branch**: `feat/476-github-app-service-accounts`

**Created**: 2026-12-25

**Status**: Draft

**Input**: GitHub issue #476, "github_app service-account kind", step 6 of the design in #478: "GitHub has no client-credentials grant; machine access is an installation token minted from a GitHub App. Implement the kind with per-agent narrowing through `permissions` and `repositories`, and a ceiling observed from the installation."

This feature builds on three merged steps and on one step that is specified but not merged:

- Step 1, service accounts (#471): `specs/20261125-152113-service-accounts-stored-jwt`, ADR `20261125-154231-service-accounts-stored-jwt`.
- Step 2, agent grants and account links (#472): `specs/20261211-122920-agent-grants-account-links`, ADR `20261211-130600-agent-self-grants-and-service-account-links`.
- Step 3, the agent-subject path in token exchange (#473): `specs/20261218-123735-agent-token-exchange`, ADR `20261218-132438-agent-subject-token-exchange`.
- Step 5, broker-signed assertions (#475), **not merged**: branch `feat/475-signed-assertions-client-credentials`, directory `specs/20261223-194058-signed-assertions-client-credentials`, draft ADR `20261223-223056-broker-signed-assertions-and-client-credentials`.

This feature lands after step 5 and follows its rules. Text marked **(#475)** depends on that step and changes if it changes; [Dependencies on #475](#dependencies-on-475) lists every such point. Text marked **(merged contract)** follows a merged ADR or API contract where it differs from the wording of #476 or #478.

## Clarifications

### Session 2026-12-25

Every answer below comes from #478, #476, a merged contract or the specification of #475. The source is named with the answer.

- Q: What is the `format` of the credential? → A: `github_app_private_key`, a proposal. #478 leaves the name to this step and requires a `format` on every credential. Members keep the names of #478. Source: #478 "Create payloads per kind". Recorded in FR-002, API-002.
- Q: What happens when the declared ceiling exceeds what the installation grants? → A: The overlap applies. The write is not refused, the status names the difference, and an agent that needs a permission from it is denied with `account_ceiling_exceeded`. Source: #478 "Google, GitHub and Linear" ("The broker reads the installation's actual permissions and treats them as the ceiling, so tightening the installation at GitHub tightens every agent"), "Create payloads per kind" (`scopes` is the ceiling of every kind) and Trade-offs ("the broker never asks for more than declared"; "GitHub tells the broker the real ceiling"). Recorded in FR-018, FR-019.
- Q: Does the level order apply outside the ceiling comparison? → A: No. Coverage, agent scope caps and session reuse stay literal. Source: #478 "Minting follows the grant" ("only GitHub App levels are ordered", said of the ceiling); **(merged contract)** ADR `20261218-132438-agent-subject-token-exchange` decisions 3 and 6. Recorded in FR-017.
- Q: Are levels checked per permission? → A: Yes. A level that GitHub does not offer for a permission can never be granted, so it is refused as an unknown value. Source: #476 ("validated against known permissions"). Recorded in FR-007.
- Q: How does "fewer than requested is refused, more is recorded" apply to an answer that states permissions? → A: `permissions` takes the place of `scope`, compared by level. A missing or lower permission refuses the token. An additional or higher one is listed in `excess_scopes`. Source: #478, decision of 2026-12-23; #475 FR-022. Recorded in FR-026.
- Q: What does the broker do when the effective scopes are empty? → A: It denies. #475 sends no `scope` in this case, but GitHub answers a request without `permissions` with all permissions of the app, which breaks "a token with exactly that access". Source: #478 "Minting follows the grant"; GitHub REST description of the token request; Principle I. Recorded in FR-015.
- Q: Where is the Enterprise Server address stated, and which rule applies? → A: In the credential, as the optional `api_base_url`, a proposal. The precedent is `token_endpoint` of the `private_key` format. The rule is the one of #475: HTTPS, host, no user information, no fragment, no address filter, because an administrator supplies it. As part of the credential it cannot change without the key. Source: #475 FR-004, SR-007 and its research R6. Recorded in FR-005, FR-006.
- Q: Is the repository restriction set on the account or on the grant? → A: On the account. Source: #478 "Create payloads per kind" and "Google, GitHub and Linear" ("Splitting repositories between agents needs a second account"). Recorded in FR-008.
- Q: What happens to the repository restriction when an update omits it? → A: It stays; `null` removes it. Source: **(merged contract)** the service-account update keeps an omitted `credential`, `canonical_id` and `metadata`. An omission must not widen access (Principle I). Recorded in FR-009.
- Q: How are GitHub's error answers classified, which carry no OAuth error code? → A: By HTTP status into the classes of #475. A `403` with rate-limit headers counts as unavailable, because GitHub answers rate limits with `403` or `429`. Source: #475 FR-027; GitHub REST documentation on rate limits. Recorded in FR-029.
- Q: Does the delegation check read the installation? → A: No. It makes no outbound call and reads no credential. **(merged contract)** Source: ADR `20261218-132438-agent-subject-token-exchange` decision 5. Recorded in FR-021.
- Q: Is the token renewed before it expires? → A: On demand only, 60 seconds before expiry. #476 says "re-minted on expiry". Source: #478, decision of 2026-12-23; #475 FR-025. Recorded in FR-028.

### Open questions for the maintainer

The design does not decide these points. The specification is drafted with the recommended answer (A) for each.

1. Who reads the installation, and how old may an observation be? (FR-020, FR-021)
   - **A (recommended)**: an exchange reads it when the last observation is older than five minutes. No key is used without an agent request. A new account shows no observed ceiling until its first exchange, and the delegation check can permit what the exchange then denies.
   - B: a background job reads every linked account at a fixed interval. The status and the delegation check are always current, but the broker uses app keys without a request and calls GitHub for idle accounts.
2. Does a failed installation read block a cached token? (FR-022)
   - **A (recommended)**: only a definite rejection does (`401`, `403`, `404`, suspended). In an outage a cached token, at most one hour old, is still handed out within the last observed ceiling.
   - B: every failed read blocks. This is stricter, but a short GitHub API outage stops every agent whose observation is older than five minutes.
3. Is a token that covers more repositories than requested refused or recorded? (FR-027)
   - **A (recommended)**: refused. The restriction belongs to the account and is the only separation between accounts of one installation. The comparison also finds an installation of another owner with repositories of the same name.
   - B: recorded, as for additional permissions. This follows the wording of the 2026-12-23 decision, which speaks of scopes, and needs a new audit member and stored session data.

## User Scenarios & Testing *(mandatory)*

Each acceptance scenario maps to one E2E test in `tests/e2e/` (Principle XIII). The provider is a mock GitHub API. It records every request, verifies the app's signature with the public key of the test key pair, and serves an installation whose permissions the test can change.

### User Story 1 - Two agents share one GitHub App installation and each receives only its own permissions (Priority: P1)

An administrator registers a GitHub App installation once, as a service account, and links two agents to it. When an agent calls a GitHub-backed MCP as itself, the broker authenticates as the app and asks GitHub for a token with exactly the permissions that agent's grant covers. A triage agent never holds a token that can push code.

**Why this priority**: This is the case #478 names as the reason for narrowing: agents share one installation, yet a triage bot must never receive a token that can push to the main branch.

**Independent Test**: Register one `github_app` account, grant two agents different permission sets, exchange each agent's self token, and inspect the requests at the mock GitHub API and the returned tokens.

**Acceptance Scenarios**:

1. **Given** a GitHub service, **When** an administrator creates a `github_app` account with an app ID, an installation ID, a private key and a ceiling, **Then** the account is created, its summary shows the format, both IDs, the API base URL and the key fingerprint, its narrowing is by requested scope, its status is `ready`, no response contains the key, and nothing is sent to GitHub.
2. **Given** an agent whose grant covers `issues:write` and `metadata:read` and which links that account, **When** its self token is exchanged, **Then** GitHub receives one token request for the account's installation, authenticated with a JWT that verifies with the app's public key, is signed RS256, names the app ID as issuer and is valid for less than ten minutes, and asking for exactly `issues: write` and `metadata: read`; and the agent receives the returned token as a `Bearer` token with its remaining lifetime.
3. **Given** a second agent whose grant covers `contents:write`, `issues:read` and `metadata:read` and which links the same account, **When** both agents' self tokens are exchanged, **Then** GitHub receives one token request per agent with that agent's permissions, each agent receives its own token, and neither token is ever returned to the other agent.
4. **Given** an agent that has exchanged once, **When** it exchanges again while its token has more than the renewal margin left, **Then** the same token is returned and GitHub receives no second token request.
5. **Given** an account whose ceiling lists `issues:write` and an agent whose grant covers `issues:read`, **When** the grant is written and the self token is exchanged, **Then** the write and the exchange succeed because `write` includes `read`, and GitHub is asked for `issues: read`, not `issues: write`.
6. **Given** an account whose ceiling lists `issues:read`, **When** an administrator writes a grant that covers `issues:write`, or an agent with such an earlier grant exchanges, **Then** the write is refused with the ceiling reason of step 2, the exchange is denied with `account_ceiling_exceeded`, and GitHub receives nothing.
7. **Given** an account with `repositories` `acme/app` and `acme/infra`, **When** a linked agent's self token is exchanged, **Then** the token request names exactly these two repositories besides the permissions.
8. **Given** a linked agent whose granted capability names the service without any scope, **When** the grant is written or its self token is exchanged, **Then** the write is refused, the exchange is denied with `account_ceiling_exceeded`, and GitHub receives nothing, because GitHub answers a request without permissions with all permissions of the installation.

---

### User Story 2 - Tightening the installation at GitHub tightens every agent (Priority: P1)

The owner of the GitHub organization decides what the installation may do. The broker reads that decision from GitHub, treats it as the real ceiling and shows it to the administrator. When the owner removes a permission, no agent keeps using it through the broker for longer than a short, fixed time, and nobody has to edit the broker.

**Why this priority**: #478 makes the installation the source of the ceiling. Without it, a declared ceiling that no longer matches GitHub shows only as unexplained failures.

**Independent Test**: Exchange once, change the installation's permissions at the mock, let the observation age, exchange again, and compare the result and the account's status.

**Acceptance Scenarios**:

1. **Given** an account that an agent has used, **When** an administrator reads its status, **Then** the status shows the permissions the installation grants, whether it covers all or selected repositories, and when the broker read this.
2. **Given** an account that declares `contents:write` while the installation grants `contents:read`, **When** an agent whose grant covers `contents:write` exchanges, **Then** the exchange is denied with `account_ceiling_exceeded`, GitHub receives no token request, and the status names `contents:write` as declared but not granted.
3. **Given** an agent with a cached token for `issues:write`, **When** the owner reduces the installation to `issues:read` and the agent exchanges after the maximum observation age, **Then** the broker reads the installation again, denies the exchange with `account_ceiling_exceeded` and does not hand out the cached token.
4. **Given** an agent denied because of the installation's permissions, **When** the owner grants the permission at GitHub and the agent exchanges after the maximum observation age, **Then** the exchange succeeds without any change in the broker.
5. **Given** an account whose installation was read less than the maximum observation age ago, **When** linked agents exchange, also through another broker instance, **Then** the installation is not read again.
6. **Given** an agent with a cached token and an observation older than the maximum age, **When** GitHub does not answer the installation read, **Then** the cached token is still handed out within the last observed permissions, and the status shows that the read failed.
7. **Given** an installation that GitHub reports as suspended, or no longer knows, **When** a linked agent exchanges after the maximum observation age, **Then** the exchange fails with a server error whose diagnostic is "provider rejected the request", no cached token is handed out, and the status shows the failure.

---

### User Story 3 - Unusable or unsafe input is refused when it is written (Priority: P1)

An administrator who mistypes a permission, pastes a weak key or writes a repository without its owner learns it from the write, with a message that names the rule and never repeats the key. Nothing is stored.

**Why this priority**: The app key is one of the most valuable secrets the broker holds, and a mistake in the ceiling or the repository list changes what agents can reach.

**Independent Test**: Submit each invalid input to create and to update, and check the answer, the stored state and the logs.

**Acceptance Scenarios**:

1. **Given** a service, **When** an administrator submits a `github_app` credential whose key is an EC key, an RSA key below 2048 bits, an encrypted PEM or no private key, **Then** each write is refused with `400` and a message that names the key rule, nothing is stored, and neither the response nor any log record contains the key or a part of it.
2. **Given** a service, **When** an administrator submits a credential without `format`, without an app ID or an installation ID, or with one that is not a positive decimal number, **Then** each write is refused with `400` and a message that names the member.
3. **Given** a service, **When** an administrator submits a ceiling that contains an unknown permission, a level GitHub does not offer for the permission, a value without a level such as `repo`, or two levels of the same permission, **Then** each write is refused with `400` and a message that names the rule.
4. **Given** a service, **When** an administrator submits `repositories` that is empty, contains a duplicate, a name without an owner, or names of two owners, **Then** each write is refused with `400` and a message that names the rule.
5. **Given** a service, **When** an administrator submits the `github_app` format for another kind, another format for `github_app`, or `repositories` for another kind, **Then** each write is refused with `400` and the stored account is unchanged.
6. **Given** a used account with a repository restriction, **When** an administrator replaces the private key without stating `repositories` and a linked agent exchanges, **Then** the restriction is unchanged, the summary shows the new fingerprint, GitHub receives a JWT that verifies with the new key only, and the token obtained with the earlier key is not returned again.

---

### User Story 4 - Agents use a GitHub Enterprise Server (Priority: P2)

A company runs its own GitHub Enterprise Server. An administrator states its API address with the app's credential, and the broker talks to that server and to no other.

**Why this priority**: The path is the same as for github.com once it exists; only the address differs.

**Independent Test**: Register an account with a base URL of the mock that has a path prefix, exchange, and check where the requests arrive.

**Acceptance Scenarios**:

1. **Given** an account whose credential states an API base URL with a path, **When** a linked agent's self token is exchanged, **Then** the installation read and the token request arrive below that base URL, and github.com receives nothing.
2. **Given** a service, **When** an administrator submits an API base URL that is not HTTPS, has no host, or contains user information, a query or a fragment, **Then** each write is refused with `400` and a message that names the rule.
3. **Given** an account, **When** an administrator tries to change the API base URL without submitting the private key again, **Then** the write is refused with `400`, so that a stored key is never sent as proof to a server that its submitter did not name.

---

### User Story 5 - Expiry, GitHub's behaviour and failures are handled without handing out a wrong token (Priority: P2)

Installation tokens live one hour. The broker obtains a new one when the cached one runs out, checks that GitHub returned what it asked for, and tells an outage, a wrong key and a wrong request apart.

**Why this priority**: The path works on the first request without it. Running it for longer than an hour needs these rules.

**Independent Test**: Let the mock issue short-lived, broader, narrower and malformed answers and error statuses in turn, and check each exchange, its audit record and the account's status.

**Acceptance Scenarios**:

1. **Given** an agent whose cached token has expired or is within the renewal margin, **When** its self token is exchanged, **Then** GitHub receives a new token request and the agent receives the new token.
2. **Given** a token answer whose permissions contain more than was requested, **When** the self token is exchanged, **Then** the exchange succeeds and its audit record lists the additional permissions as `excess_scopes`.
3. **Given** a token answer whose permissions lack a requested permission or state it at a lower level, **When** the self token is exchanged, **Then** the token is neither returned nor cached and the exchange fails with the diagnostic "provider response invalid".
4. **Given** an account with a repository restriction and a token answer that covers a repository outside the restriction, lacks a listed one, or states all repositories, **When** the self token is exchanged, **Then** the token is neither returned nor cached and the exchange fails with the diagnostic "provider response invalid".
5. **Given** a GitHub that is unreachable, times out, answers `429` or `5xx`, or answers `403` as a rate limit, **When** an agent without a usable token exchanges, **Then** the exchange fails with the diagnostic "provider unavailable", nothing is cached, and the next exchange after recovery succeeds.
6. **Given** a GitHub that answers `401`, **When** the self token is exchanged, **Then** the exchange fails with the diagnostic "provider rejected the client", and the audit record names the service account and no credential.
7. **Given** a GitHub that answers the token request with `403` that is no rate limit, `404` or `422`, **When** the self token is exchanged, **Then** the exchange fails with the diagnostic "provider rejected the request", and GitHub's message appears in no response and no log record.
8. **Given** a GitHub that answers success with a malformed or oversized body, without a token, with an expiry in the past, or with a redirect, **When** the self token is exchanged, **Then** the exchange fails with the diagnostic "provider response invalid" and nothing is cached.
9. **Given** a GitHub that is down and an agent with a valid grant, link and ceiling, **When** the gateway asks the delegation check, **Then** the check permits, sends nothing to GitHub and reads no credential; only the exchange fails.
10. **Given** an account whose last token request failed, **When** an administrator reads its status, **Then** the status is `ready` and shows the class and time of the failure, and after the next success no failure.

### Edge Cases

- The effective scopes contain two levels of one permission, because two capabilities name `issues:read` and `issues:write`. The broker asks for the higher one.
- An agent's scope cap at the service names `issues:read` while its capability names `issues:write`. Coverage stays literal (step 3), so the two do not intersect and the exchange is denied with the existing coverage code. Only the comparison with an account's ceiling is ordered.
- A capability names an OAuth scope such as `repo` at a service whose linked account is a `github_app` account. No GitHub permission covers it, so the grant write is refused and the exchange is denied with `account_ceiling_exceeded`.
- GitHub adds a permission the broker does not know yet. It can be neither declared nor granted until a broker release adds it. An unknown permission that an installation already grants is shown in the status and never fails the read.
- The declared ceiling is narrower than the installation. Agents receive at most the declared ceiling; nothing fails.
- The account was never used, or its credential was replaced. No observation exists; the status shows none until the next exchange reads the installation.
- The gateway's delegation check runs while the observation is older than the maximum age. The check uses the declared ceiling alone and can permit what the exchange then denies after a new read.
- One listed repository was deleted, renamed or removed from the installation. GitHub refuses the token request, or the answer does not match the list, and every agent on this account fails until an administrator corrects the list.
- The installation belongs to another owner than the list names. GitHub is asked by repository name only, so a repository of the same name can exist there. The answer names its owner, does not match, and the token is refused.
- Two agents need different repositories. They need two accounts; a grant carries no repository selection (#478).
- Several agents of one account exchange at once with an old observation. The installation is read once.
- The answer states no permissions or no repositories at all. The token then counts as carrying what was requested, as an OAuth answer without `scope` does **(#475)**.
- The answer states no expiry. The token is handed out and not stored **(#475)**.
- GitHub changes the length or form of its tokens. The broker treats a token as opaque text.
- The app's key is deleted at GitHub and not replaced in the broker. The next installation read or token request fails with "provider rejected the client".
- The app or installation ID is wrong. GitHub answers `404`, and the exchange fails with "provider rejected the request".
- A human reaches the same resource. Nothing changes: service accounts are never used for a human (#478, case 6).
- Humans and agents both use GitHub. #478 recommends two services, because OAuth scopes and app permissions are different vocabularies. A protected resource belongs to exactly one service (ADR `030-normalize-protected-resources`), so the two services need different resource URIs.

## Concrete Example Journeys *(mandatory)*

Wire member names in this section that steps 1 to 3 did not define are proposals for API approval at planning (Principles IV and X).

### Cast

| Persona | Who they are | What they want |
| --- | --- | --- |
| **Morgan** | Platform administrator. Works with the broker's Admin API | Give each agent exactly the access it needs |
| **Robin** | Owner of the GitHub organization `acme`. Never touches the broker | Decide at GitHub what software may do there |
| **`triage-bot`** | Agent that labels and answers issues | Change issues, never code |
| **`release-bot`** | Agent that prepares releases | Push release commits and read open issues |

**Conventions.** All times are 2026-12-28 UTC. All IDs, keys and tokens are synthetic. The admin proxy authenticates Morgan and sets `X-Remote-User`. `…` stands for members or values that do not matter for the step. The agents reach their MCP through the company's gateway. This feature adds no configuration key; token exchange is configured as in #473.

### Journey 1 — One GitHub App, two agents (User Story 1, Scenarios 1.1–1.5 and 1.7; User Story 2, Scenario 2.1)

**Step 1 — 09:00: Robin creates the GitHub App.** Robin registers the app `acme-agents` (app ID `123456`) with the repository permissions Contents: write, Issues: write and Metadata: read, installs it in `acme` for selected repositories (installation ID `12345678`), and hands Morgan both IDs and the downloaded private key.

**Step 2 — 09:05: Morgan registers GitHub for agents as a service.** Its scopes are GitHub permissions with a level. `client_id` and the endpoints are required members for human sign-in; the agents do not use them.

```http
POST /api/services HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "github-agents",
  "display_name": "GitHub for agents",
  "client_id": "acme-agents-users",
  "token_endpoint_auth_method": "none",
  "issuer_uri": "https://github.com",
  "discovery": { "enable_discovery": false },
  "endpoints": {
    "authorize_endpoint": "https://github.com/login/oauth/authorize",
    "token_endpoint": "https://github.com/login/oauth/access_token"
  },
  "scopes": [
    { "scope_value": "contents:write", "description": "Push commits and create releases" },
    { "scope_value": "issues:read", "description": "Read issues" },
    { "scope_value": "issues:write", "description": "Change issues" },
    { "scope_value": "metadata:read", "description": "Find repositories" }
  ],
  "protected_resources": ["https://mcp.example.com/github"]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "880e8400-e29b-41d4-a716-446655440060", "canonical_id": "github-agents", … }
```

**Step 3 — 09:07: Morgan describes what an agent may do there.**

```http
POST /api/capability-groups HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "github",
  "name": "GitHub",
  "description": "Work in the acme organization",
  "capabilities": [
    {
      "canonical_id": "issue-triage",
      "name": "Triage issues",
      "description": "Label and answer issues",
      "read_only": false,
      "service_scopes": [{ "service_id": "github-agents", "scopes": ["issues:write", "metadata:read"] }]
    },
    {
      "canonical_id": "release",
      "name": "Prepare releases",
      "description": "Push release commits and read open issues",
      "read_only": false,
      "service_scopes": [{ "service_id": "github-agents", "scopes": ["contents:write", "issues:read", "metadata:read"] }]
    }
  ]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "440e8400-e29b-41d4-a716-446655440006",
  "canonical_id": "github",
  "capabilities": [
    { "id": "660e8400-e29b-41d4-a716-446655440061", "canonical_id": "issue-triage", … },
    { "id": "660e8400-e29b-41d4-a716-446655440062", "canonical_id": "release", … }
  ],
  …
}
```

Morgan bundles each capability into a permission set:

```http
POST /api/permission-sets HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "issue-triage",
  "name": "Issue triage",
  "description": "Label and answer issues",
  "capabilities": [{ "capability_id": "issue-triage", "requirement_type": "mandatory" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "770e8400-e29b-41d4-a716-446655440061", "canonical_id": "issue-triage", … }
```

```http
POST /api/permission-sets HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "release",
  "name": "Release",
  "description": "Prepare releases",
  "capabilities": [{ "capability_id": "release", "requirement_type": "mandatory" }]
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "770e8400-e29b-41d4-a716-446655440062", "canonical_id": "release", … }
```

**Step 4 — 09:10: Morgan registers the app as a service account.** The ceiling lists each permission once, at its highest level. `repositories` limits every token of this account.

```http
POST /api/services/github-agents/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "release-automation",
  "kind": "github_app",
  "scopes": ["contents:write", "issues:write", "metadata:read"],
  "repositories": ["acme/app", "acme/infra"],
  "credential": {
    "format": "github_app_private_key",
    "app_id": "123456",
    "installation_id": "12345678",
    "private_key_pem": "-----BEGIN RSA PRIVATE KEY-----…synthetic RSA 2048…"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json
ETag: "1"

{
  "id": "990e8400-e29b-41d4-a716-446655440060",
  "service_id": "880e8400-e29b-41d4-a716-446655440060",
  "canonical_id": "release-automation",
  "kind": "github_app",
  "scopes": ["contents:write", "issues:write", "metadata:read"],
  "repositories": ["acme/app", "acme/infra"],
  "narrowing": "scope",
  "credential_summary": {
    "format": "github_app_private_key",
    "app_id": "123456",
    "installation_id": "12345678",
    "api_base_url": "https://api.github.com",
    "fingerprint": "SHA256:n4bQ…43 characters…"
  },
  "created_at": "2026-12-28T09:10:00Z",
  "updated_at": "2026-12-28T09:10:00Z"
}
```

Morgan compares the fingerprint with the one GitHub shows in the app's settings. They are the same digest; GitHub adds a trailing `=`. The broker has sent nothing to GitHub yet.

**Step 5 — 09:15: Morgan creates the two agents, linked to the same account, and grants each its access.**

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "triage-bot",
  "display_name": "Triage bot",
  "description": "Labels and answers issues",
  "permission_sets": [{ "permission_set_id": "issue-triage", "requirement_type": "mandatory" }],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440060": "990e8400-e29b-41d4-a716-446655440060"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "550e8400-e29b-41d4-a716-446655440061", "canonical_id": "triage-bot", … }
```

```http
PUT /api/agents/triage-bot/self-grant HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440061/self-grant
ETag: "aa0e8400-e29b-41d4-a716-446655440061:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440061",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440061"]
    }
  ]
}
```

```http
POST /api/agents HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "release-bot",
  "display_name": "Release bot",
  "description": "Prepares releases",
  "permission_sets": [{ "permission_set_id": "release", "requirement_type": "mandatory" }],
  "service_account_links": {
    "880e8400-e29b-41d4-a716-446655440060": "990e8400-e29b-41d4-a716-446655440060"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{ "id": "550e8400-e29b-41d4-a716-446655440062", "canonical_id": "release-bot", … }
```

```http
PUT /api/agents/release-bot/self-grant HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{}

HTTP/1.1 201 Created
Content-Type: application/json
Location: /api/agents/550e8400-e29b-41d4-a716-446655440062/self-grant
ETag: "aa0e8400-e29b-41d4-a716-446655440062:1"

{
  "granted_permission_sets": [
    {
      "permission_set_id": "770e8400-e29b-41d4-a716-446655440062",
      "granted_capability_ids": ["660e8400-e29b-41d4-a716-446655440062"]
    }
  ]
}
```

The second grant needs `issues:read`. The ceiling lists `issues:write`, which includes it, so the write passes.

**Step 6 — 10:00:05: `triage-bot` answers an issue through the gateway.** The agent holds a self token (`eyJ…self-triage`), as in #473, and the gateway's delegation check permits. The gateway exchanges the token:

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn:ietf:params:oauth:grant-type:token-exchange
&subject_token=eyJ…self-triage
&subject_token_type=urn:ietf:params:oauth:token-type:access_token
&client_assertion=eyJ…gateway-assertion
&client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer
&resource=https://mcp.example.com/github
```

The decoded self token says that the agent speaks for itself:

```json
{
  "header": { "alg": "ES256", "typ": "JWT", "kid": "broker-2026-12" },
  "payload": {
    "iss": "https://broker.example.com",
    "sub": "550e8400-e29b-41d4-a716-446655440061",
    "agent_id": "550e8400-e29b-41d4-a716-446655440061",
    "iat": 1798452000,
    "exp": 1798455600
  }
}
```

The broker has never read this installation. It signs a JWT as the app (synthetic marker `eyJ…app-1`) and reads it:

```json
{
  "header": { "alg": "RS256", "typ": "JWT" },
  "payload": { "iss": "123456", "iat": 1798451945, "exp": 1798452305 }
}
```

`iat` lies 60 seconds in the past, as GitHub advises for clock differences, and `exp` five minutes in the future, below GitHub's limit of ten.

```http
GET /app/installations/12345678 HTTP/1.1
Host: api.github.com
Authorization: Bearer eyJ…app-1
Accept: application/vnd.github+json

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": 12345678,
  "app_id": 123456,
  "account": { "login": "acme", … },
  "repository_selection": "selected",
  "permissions": { "contents": "write", "issues": "write", "metadata": "read" },
  "suspended_at": null,
  …
}
```

The agent's scopes are within the declared and the observed ceiling. The broker signs a second JWT and asks for a token with this agent's permissions only:

```http
POST /app/installations/12345678/access_tokens HTTP/1.1
Host: api.github.com
Authorization: Bearer eyJ…app-2
Accept: application/vnd.github+json
Content-Type: application/json

{
  "permissions": { "issues": "write", "metadata": "read" },
  "repositories": ["app", "infra"]
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "token": "ghs_…triage-1",
  "expires_at": "2026-12-28T11:00:05Z",
  "permissions": { "issues": "write", "metadata": "read" },
  "repository_selection": "selected",
  "repositories": [{ "full_name": "acme/app", … }, { "full_name": "acme/infra", … }]
}
```

The broker compares the answer with its request, stores the token encrypted as the service-account session of `triage-bot`, and answers the gateway:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "ghs_…triage-1",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 3600,
  "granted_permission_sets": {
    "770e8400-e29b-41d4-a716-446655440061": ["880e8400-e29b-41d4-a716-446655440060"]
  },
  "agent_id": "550e8400-e29b-41d4-a716-446655440061",
  "subject_category": "agent"
}
```

**Step 7 — 10:01: `release-bot` pushes a release commit.** The gateway makes the same exchange with this agent's self token. The installation was read less than five minutes ago, so the broker sends only a token request with `{"contents": "write", "issues": "read", "metadata": "read"}` and the same repositories. `release-bot` receives `ghs_…release-1`.

**Step 8 — 10:03: Morgan reads the status.**

```http
GET /api/services/github-agents/service-accounts/release-automation/status HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "status": "ready",
  "failure_reason": null,
  "credential_expires_at": null,
  "last_token_request": { "succeeded_at": "2026-12-28T10:01:00Z", "failed_at": null, "failure_class": null },
  "observed_ceiling": {
    "scopes": ["contents:write", "issues:write", "metadata:read"],
    "ungranted_scopes": [],
    "repository_selection": "selected",
    "suspended": false,
    "observed_at": "2026-12-28T10:00:05Z",
    "failed_at": null,
    "failure_class": null
  }
}
```

**Observable result**: one installation serves two agents. If `triage-bot` tries to push, GitHub refuses, because its token has no Contents permission.

### Journey 2 — Robin tightens the installation (User Story 2, Scenarios 2.2–2.4)

This journey continues Journey 1.

**Step 1 — 10:20: Robin reduces the app's permission Contents to read at GitHub** and does not tell Morgan.

**Step 2 — 10:30: `release-bot` calls again.** Its cached token still has 31 minutes left, but the last observation is almost 30 minutes old. The broker reads the installation:

```http
GET /app/installations/12345678 HTTP/1.1
Host: api.github.com
Authorization: Bearer eyJ…app-4
Accept: application/vnd.github+json

HTTP/1.1 200 OK
Content-Type: application/json

{ "id": 12345678, "app_id": 123456, "repository_selection": "selected", "permissions": { "contents": "read", "issues": "write", "metadata": "read" }, "suspended_at": null, … }
```

The agent needs `contents:write`. The broker denies without a consent link and does not hand out the cached token:

```http
HTTP/1.1 403 Forbidden
Content-Type: application/json
Cache-Control: no-store

{ "error": "access_denied", "error_description": "the granted access exceeds the ceiling of the linked service account", "subject_category": "agent" }
```

The audit record of the exchange carries the denial reason `account_ceiling_exceeded`, the service account and the fact that the observed ceiling, not the declared one, was the limit. `triage-bot` is not affected.

**Step 3 — 10:35: Morgan reads the status and sees why.**

```http
GET /api/services/github-agents/service-accounts/release-automation/status HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "status": "ready",
  "failure_reason": null,
  "credential_expires_at": null,
  "last_token_request": { "succeeded_at": "2026-12-28T10:01:00Z", "failed_at": null, "failure_class": null },
  "observed_ceiling": {
    "scopes": ["contents:read", "issues:write", "metadata:read"],
    "ungranted_scopes": ["contents:write"],
    "repository_selection": "selected",
    "suspended": false,
    "observed_at": "2026-12-28T10:30:00Z",
    "failed_at": null,
    "failure_class": null
  }
}
```

**Step 4 — 10:40: Robin agrees to restore Contents: write. 10:45: `release-bot` calls again.** The observation is 15 minutes old, so the broker reads the installation, finds `contents: write` and serves the agent.

**Observable result**: the change at GitHub took effect for every agent within five minutes of its next use, and nobody changed the broker.

### Journey 3 — A GitHub Enterprise Server (User Story 4, Scenario 4.1)

**Step 1 — 11:00: Morgan registers an app of the company's own server.** The service `ghes-agents` (`880e8400-e29b-41d4-a716-446655440061`) exists and was created as in Journey 1, step 2, with the addresses of `github.example.com`.

```http
POST /api/services/ghes-agents/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "internal-automation",
  "kind": "github_app",
  "scopes": ["issues:write", "metadata:read"],
  "credential": {
    "format": "github_app_private_key",
    "app_id": "42",
    "installation_id": "7",
    "api_base_url": "https://github.example.com/api/v3",
    "private_key_pem": "-----BEGIN RSA PRIVATE KEY-----…synthetic RSA 2048…"
  }
}

HTTP/1.1 201 Created
Content-Type: application/json
ETag: "1"

{
  "id": "990e8400-e29b-41d4-a716-446655440061",
  "canonical_id": "internal-automation",
  "kind": "github_app",
  "credential_summary": {
    "format": "github_app_private_key",
    "app_id": "42",
    "installation_id": "7",
    "api_base_url": "https://github.example.com/api/v3",
    "fingerprint": "SHA256:pL9c…43 characters…"
  },
  …
}
```

**Step 2 — 11:10: an agent linked to this account exchanges.** The token request goes to the company's server:

```http
POST /api/v3/app/installations/7/access_tokens HTTP/1.1
Host: github.example.com
Authorization: Bearer eyJ…app-ghes
Accept: application/vnd.github+json
Content-Type: application/json

{ "permissions": { "issues": "write", "metadata": "read" } }

HTTP/1.1 201 Created
Content-Type: application/json

{ "token": "ghs_…ghes-1", "expires_at": "2026-12-28T12:10:00Z", "permissions": { "issues": "write", "metadata": "read" }, "repository_selection": "all" }
```

The account has no `repositories`, so the request names none and the token covers every repository of the installation.

**Observable result**: the agent receives `ghs_…ghes-1`, and nothing was sent to `api.github.com`.

### Journey 4 — A mistyped ceiling (User Story 3, Scenario 3.3)

**Step 1 — Morgan writes an OAuth scope instead of a permission.**

```http
POST /api/services/github-agents/service-accounts HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
Content-Type: application/json

{
  "canonical_id": "docs-automation",
  "kind": "github_app",
  "scopes": ["repo"],
  "credential": {
    "format": "github_app_private_key",
    "app_id": "123456",
    "installation_id": "12345678",
    "private_key_pem": "-----BEGIN RSA PRIVATE KEY-----…synthetic RSA 2048…"
  }
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{ "error": "validation failed", "message": "scopes for kind github_app must be known GitHub permissions with a level the permission offers, such as issues:write" }
```

**Observable result**: nothing is stored, and the response repeats no part of the key.

### Journey 5 — A deleted key, seen and repaired (User Story 5, Scenarios 5.6 and 5.10; User Story 3, Scenario 3.6)

This journey continues Journey 2.

**Step 1 — 12:00: Robin deletes the app's private key at GitHub** and creates a new one.

**Step 2 — 12:05: `triage-bot` calls.** Its token has expired and the observation is old. GitHub answers the installation read with `401`. The broker sends no token request and answers the gateway:

```http
HTTP/1.1 500 Internal Server Error
Content-Type: application/json
Cache-Control: no-store

{ "error": "server_error", "error_description": "internal server error during token exchange" }
```

The audit record names the service account, the detail `provider_client_rejected` and the HTTP status `401`. It contains neither the JWT nor GitHub's message. The status shows `observed_ceiling.failed_at` `2026-12-28T12:05:00Z` with `failure_class` `provider_client_rejected`.

**Step 3 — 12:10: Morgan replaces the key.** The request does not state `repositories`, so the restriction stays.

```http
PUT /api/services/github-agents/service-accounts/release-automation HTTP/1.1
Host: broker-admin.example.com
X-Remote-User: morgan@example.com
If-Match: "1"
Content-Type: application/json

{
  "scopes": ["contents:write", "issues:write", "metadata:read"],
  "credential": {
    "format": "github_app_private_key",
    "app_id": "123456",
    "installation_id": "12345678",
    "private_key_pem": "-----BEGIN RSA PRIVATE KEY-----…second synthetic RSA 2048…"
  }
}

HTTP/1.1 200 OK
Content-Type: application/json
ETag: "2"

{
  "id": "990e8400-e29b-41d4-a716-446655440060",
  "repositories": ["acme/app", "acme/infra"],
  "credential_summary": { "format": "github_app_private_key", "fingerprint": "SHA256:w2Xe…43 characters…", … },
  …
}
```

**Observable result**: at the next call the broker signs with the new key, reads the installation, obtains a token and clears both failures.

## Requirements *(mandatory)*

### Functional Requirements

**Decision record**

- **FR-001**: A new ADR, written with status Accepted, MUST record this feature's decisions. It MUST supersede in part:
  - ADR `20261218-132438-agent-subject-token-exchange` decision 3 (e), only in that a `github_app` account has a second bound beside the declared ceiling, and decision 5, only in that a new installation read is a further difference between the delegation check and the exchange;
  - the ADR of #475 **(#475)**: decision 2, only in that the broker also signs for the two GitHub App endpoints of FR-011; decision 4, only in that the GitHub App JWT carries no key ID and is backdated; decision 5, only in that this kind compares by level and reads from the provider what the credential may obtain; and decision 8, only in the mapping of answers that carry no OAuth error code.

**Kind, credential and validation**

- **FR-002**: The broker MUST accept the kind `github_app` with one credential format. The proposed format name is `github_app_private_key`. **(proposal)** Every credential states its `format`; a format of another kind, or none, is refused. **(#475)**
- **FR-003**: The credential MUST carry `app_id`, `installation_id` and `private_key_pem`, and MAY carry `api_base_url`. `app_id` and `installation_id` MUST be positive decimal numbers, written as strings.
- **FR-004**: `private_key_pem` MUST satisfy the private-key rule of #475 and MUST be an RSA key of at least 2048 bits, because GitHub accepts RS256 only. An EC key is refused. **(#475)**
- **FR-005**: `api_base_url` is the address of the GitHub REST API. It defaults to `https://api.github.com`. It MUST satisfy the rule of #475 for a token endpoint stored with a credential (HTTPS, a host, no user information, no fragment; plain HTTP only for a loopback host or under the existing development setting) and MUST have no query. A path such as `/api/v3` is kept. No address filter is applied, as for every administrator-supplied token endpoint. **(#475)**
- **FR-006**: `api_base_url` is part of the credential. It cannot change without submitting the private key again.
- **FR-007**: The ceiling (`scopes`) of a `github_app` account MUST be a non-empty list of `permission:level` values. The permission MUST be one GitHub publishes for installation tokens, on github.com or a supported Enterprise Server version. The level MUST be `read`, `write` or `admin` and one that GitHub offers for that permission. Each permission MUST appear at most once. The list of permissions and levels is part of a broker release.
- **FR-008**: An account of kind `github_app` MAY carry `repositories`, a list of 1 to 100 unique `owner/name` values with one common owner, compared without regard to case. The member is not secret and is part of the account's representation. An empty list MUST be refused. For any other kind the member MUST be refused.
- **FR-009**: An update that does not state `repositories` MUST keep the stored list, as an omitted `credential` or `metadata` keeps the stored value **(merged contract)**. An explicit `null` MUST remove the restriction. A change MUST raise the account version, so that no token obtained under the earlier list is handed out again.
- **FR-010**: A refused write MUST store nothing and answer with one constant message per rule that contains no submitted value. A write MUST NOT call GitHub.

**Requests to GitHub**

- **FR-011**: The broker MUST send exactly two kinds of request for a `github_app` account, both below `api_base_url`: the installation read `GET /app/installations/{installation_id}` and the token request `POST /app/installations/{installation_id}/access_tokens`. The URLs MUST be built from the stored credential, never from a URL in an answer.
- **FR-012**: Each request MUST be authenticated with its own JWT, signed RS256 with the app's private key. The JWT names the app ID as issuer, is issued 60 seconds in the past and expires five minutes in the future. It MUST NOT be stored, reused, logged or returned.
- **FR-013**: Both requests MUST follow the common rules of #475 for a token request: one attempt, no redirect, bounded in time and size, the existing outbound settings, verified TLS. The size bound MUST admit GitHub's answer for the longest list FR-008 allows. **(#475)**
- **FR-014**: The token request MUST carry `permissions` with exactly the effective scopes of the request, each permission at the highest level the effective scopes name. It MUST carry `repositories` with exactly the names of the account's list, and no such member when the account has none. It MUST NOT ask for the ceiling.
- **FR-015**: A token request without permissions MUST never be sent. When the effective scopes are empty, the ceiling check of this kind MUST fail, at the grant write and at request time, because an unnarrowed token exceeds every declared ceiling.
- **FR-016**: The Token Source interface and registration by kind MUST stay as merged. **(merged contract)** The token type handed out is `Bearer`; GitHub states none.

**Ceiling: declared and observed**

- **FR-017**: A required scope is within a ceiling of kind `github_app` when the ceiling lists the same permission at the same or a higher level: `read` below `write` below `admin`. This order applies only to the comparison with this kind's ceiling. Ceilings of other kinds, agent scope caps, coverage and session reuse stay literal.
- **FR-018**: The installation's actual permissions are a second bound. An agent's effective scopes MUST be within the declared and the observed ceiling; otherwise the request is denied with the existing code `account_ceiling_exceeded`. The audit record MUST state which of the two refused.
- **FR-019**: A declared ceiling that exceeds the observed one MUST NOT be refused, changed or make the account `failed`. The status MUST list the declared scopes the installation does not grant. Agents that do not need them MUST NOT be affected.
- **FR-020**: The broker MUST read the installation inside an exchange that passed every credential-free check, before it considers a cached token, when the last successful observation is missing or older than five minutes. No background job reads installations. All broker instances share the observation, and concurrent exchanges for one account share one read. [NEEDS CLARIFICATION: who reads the installation, and how old may an observation be? Drafted with the recommended answer: on demand in the exchange, five minutes.]
- **FR-021**: The delegation check MUST send nothing to GitHub and read no credential. It MUST apply an observation that is at most five minutes old, and MUST apply the declared ceiling alone otherwise.
- **FR-022**: When an installation read fails because GitHub is unavailable or its answer is invalid, the last observation MUST keep its effect, a cached token within it MUST still be handed out, and the broker MUST wait one minute before it reads this installation again, so that an outage does not delay every request. When GitHub rejects the app or the installation (`401`, `403` that is no rate limit, `404`, or an installation reported as suspended), the exchange MUST fail and no cached token is handed out. When no observation exists and the read fails, the exchange MUST fail. [NEEDS CLARIFICATION: does a failed installation read block a cached token? Drafted with the recommended answer: only a definite rejection does.]
- **FR-023**: An installation answer MUST name the account's installation and app ID and carry `permissions`; otherwise it is invalid. An observation MUST be recorded without changing the account's version, ETag or last-change time, MUST NOT be overwritten by an earlier read, and MUST be cleared when the credential is replaced.
- **FR-024**: The advisory check at agent-grant writes MUST accept linked accounts of this kind and MUST use the declared ceiling only. The authoritative check is the one at request time. **(merged contract)**

**The answer to a token request**

- **FR-025**: A token request succeeds only with a `201` answer that parses and carries a non-empty token. The token's expiry is the stated `expires_at`. An expiry that is not in the future or cannot be parsed makes the answer invalid. For an answer without an expiry the rule of #475 applies: handed out, never stored. **(#475)**
- **FR-026**: The answer's `permissions` MUST take the place of the OAuth `scope`:
  - a requested permission that is missing, or stated at a lower level, makes the answer invalid: the token is not handed out and not stored;
  - a permission that was not requested, or is stated at a higher level, does not fail the exchange and is recorded as `permission:level` in `excess_scopes`, without an exception for a permission GitHub adds by itself;
  - when the answer states no permissions, the token carries the requested ones.
- **FR-027**: For an account with `repositories`, the answer's repositories MUST be compared with the list by owner and name, without regard to case. A listed repository that is missing, a repository outside the list, or an answer that states all repositories makes the answer invalid. When the answer states neither, the token carries the requested ones. For an account without `repositories` nothing is compared. [NEEDS CLARIFICATION: is a token that covers more repositories than requested refused or recorded? Drafted with the recommended answer: refused.]

**Sessions and renewal**

- **FR-028**: Tokens MUST be kept, reused and renewed under the rules of step 3 and #475: one session per agent and service, bound to the account, its version and the effective scopes; renewed on demand with a margin of 60 seconds; never renewed in the background. A cached token MUST be handed out only after the checks of FR-018 passed. **(#475)**

**Failures and status**

- **FR-029**: A failed request to GitHub MUST be a server error of the exchange, never a denial or a permit, with the classes of #475 **(#475)**:

  | Answer | Class |
  | --- | --- |
  | no connection, timeout, `429`, `5xx`, `403` with `Retry-After` or with no remaining rate limit | provider unavailable |
  | `401` | provider rejected the client |
  | any other `4xx`, including other `403`, `404` and `422`; an installation reported as suspended | provider rejected the request |
  | a redirect; a success that fails FR-023, FR-025, FR-026 or FR-027 | provider response invalid |
  | the key cannot be decrypted, decoded or used to sign | the classes of #475 |

  For a rejected client or request the recovery target MUST be the service account.
- **FR-030**: The status resource MUST show the last token request as #475 defines it, and in addition the observed ceiling: the observed permissions, the declared scopes that are not granted, the repository selection, whether the installation is suspended, the time of the observation, and the time and class of a read that failed since. It MUST be absent before the first read. None of this changes the derived `status`. **(#475)**
- **FR-031**: `narrowing` MUST be the value #475 defines for "by requested scope", and the derived status MUST be `ready`, because the credential states no expiry. **(#475)**

**What is visible and recorded**

- **FR-032**: The credential summary MUST show the format, the app ID, the installation ID, the API base URL and the key fingerprint of #475. That fingerprint is the digest GitHub shows for the key, without the trailing `=`. **(#475)**
- **FR-033**: Administration and exchange records MUST follow steps 1 and 3 and #475. A change of `repositories` MUST be recorded as an administrative change with the previous and the new list. `coding-standards/LOGGING.md` § 6.2 MUST be amended in the same change for every new value it does not cover; without an entry the value stays out of log records.
- **FR-034**: From an error answer the broker MAY keep the HTTP status only. GitHub's message, documentation link and body MUST NOT appear in any response, log record, span or metric. Permission names from an answer MUST be recorded in logs only when the broker knows them.
- **FR-035**: Spans and metrics MUST follow `coding-standards/OPENTELEMETRY.md` and MUST carry no app ID, installation ID, repository, permission or credential.

**Documentation**

- **FR-036**: The end-user documentation MUST describe the kind with the example of Journey 1, the level order and its limits, the observed ceiling and its delay, `repositories`, Enterprise Server addresses, the failure classes, and the advice to register GitHub for agents as its own service with its own resource URI.

### Domain Model *(if applicable - document before API or database design)*

**Domain Entity Diagram**:

```mermaid
erDiagram
    ThirdpartyOAuth2Service {
        uuid id PK
    }
    ServiceAccount {
        uuid id PK
        uuid service_id FK
        string kind "github_app"
        string_array scopes "declared ceiling"
        string_array repositories "optional restriction"
        bytes credential "encrypted document"
        json credential_summary
        int version
        json observed_ceiling "not versioned"
    }
    Agent {
        uuid id PK
    }
    ServiceAccountSession {
        uuid id PK
        uuid agent_id FK
        uuid service_account_id FK
        int service_account_version
        string_array requested_scopes
        timestamp access_token_expires_at
    }
    ThirdpartyOAuth2Service ||--o{ ServiceAccount : "holds"
    Agent }o--o{ ServiceAccount : "links"
    Agent ||--o{ ServiceAccountSession : "owns"
    ServiceAccountSession }o--|| ServiceAccount : "obtained from"
```

**Activity / Flow Diagram** (exchange for an agent subject; "bounds" are the declared ceiling and the observed one):

```mermaid
flowchart TD
    A["Grant, staleness, coverage, link pass"] --> B{Within declared ceiling?}
    B -- no --> D["Denied: account_ceiling_exceeded"]
    B -- yes --> C{Observation at most 5 minutes old?}
    C -- no --> R["Read the installation"]
    R -- "rejected or suspended" --> F["Server error"]
    R -- "unavailable, no observation" --> F
    R -- "unavailable, older observation" --> E
    R -- "read" --> E{Within observed ceiling?}
    C -- yes --> E
    E -- no --> D
    E -- yes --> G{Reusable session?}
    G -- yes --> H["Cached token"]
    G -- no --> I["Token request with permissions and repositories"]
    I -- "failed or answer does not match" --> F
    I -- "matches" --> J["Store session, re-check grant and link, return token"]
```

**Entities**:
- **Service Account** (existing): gains the kind `github_app`, one credential format, the optional repository restriction and the observed ceiling.
- **Service Account Session** (existing): unchanged.

**Aggregates**:
- **ThirdpartyOAuth2Service** stays the consistency boundary of its service accounts.

**Value Objects**:
- **GitHub Permission Scope** (new): one `permission:level` value; ordered by level within one permission.
- **Repository Restriction** (new): the repositories every token of an account is limited to. A property of the account, not of a grant.
- **Observed Ceiling** (new): what the installation granted when the broker last read it, with its time. A bound for requests, never a source of access: it can only narrow the declared ceiling.
- **GitHub App JWT** (new): the Signed Assertion **(#475)** that authenticates one request as the app.

**Domain Events**:
- No new typed domain event. Existing administration and exchange records carry the new facts.

The glossary of `ARCHITECTURE.md` and `AGENTS.md` MUST gain the new terms and MUST update Ceiling, Kind, Credential Format, Credential Summary, Token Source and Service Account.

### Configuration Requirements *(if applicable - document before implementation)*

- **CFG-001**: This feature adds no configuration key. The observation age, the JWT lifetime and the renewal margin are fixed values, as in #475. Outbound settings are the existing ones.

### API Requirements *(if applicable - design before database)*

Changes go into `api/admin/openapi.yaml` and are approved by the maintainer before implementation. Member names are proposals unless #478 fixes them.

- **API-001**: `kind` gains `github_app` on requests and representations.
- **API-002**: The credential `oneOf`, discriminated by `format`, gains one schema with `format: github_app_private_key` *(proposal)*, `app_id`, `installation_id`, `private_key_pem` (names from #478) and the optional `api_base_url` *(proposal)*. The summary `oneOf` gains the matching schema. **(#475)**
- **API-003**: The request and the representation gain the optional `repositories` (name from #478) with the rules of FR-008 and FR-009.
- **API-004**: The status gains the optional object `observed_ceiling` *(proposal)* with the members Journey 1, step 8 shows.
- **API-005**: The validation examples gain one example per new rule.
- **API-006**: The Admin API version is the next minor version after the one #475 takes. The End-User API changes in descriptions at most: no member, no denial code. **(#475)**

### Database Requirements *(if applicable)*

- **DB-001**: The credential and its summary use the existing columns. The set of kinds is enforced in the domain. **(merged contract)**
- **DB-002**: One numbered, atomic up/down migration, after the one #475 takes, adds nullable storage for the repository restriction and the observed ceiling. Its down direction MUST refuse while an account has a repository restriction: dropping it would let a later upgrade hand out tokens for every repository. **(#475)**
- **DB-003**: Sessions need no schema change.
- **DB-004**: Every new or changed repository operation and both migration directions are tested against PostgreSQL with the production migrations.

### Security Requirements *(mandatory for security-critical features)*

- **SR-001**: Every step fails closed. No failure produces a token of another account, an earlier credential or a wider permission set.
- **SR-002**: The private key is encrypted under the owning service's context without a plaintext fallback. It is decrypted only inside an exchange that passed every credential-free check, and held no longer than the request needs. **(merged contract)**
- **SR-003**: The private key, the GitHub App JWT and the installation token are credentials under `coding-standards/LOGGING.md`. None appears in a log record, span, metric, error message or audit record, whole or in part. The JWT is sent only below the `api_base_url` stored with the key.
- **SR-004**: No custom cryptography (Principle III). Key parsing, signing and fingerprinting use the functions of #475, which use Go `crypto/*` and the broker's existing JOSE library. RS256 is the only algorithm. **(#475)**
- **SR-005**: The broker never sends a token request that GitHub would answer with more than the agent's effective scopes by design: `permissions` is always present, and `repositories` is present whenever the account restricts them.
- **SR-006**: The observed ceiling can only narrow. A missing, old or failed observation never permits what the declared ceiling refuses.
- **SR-007**: Everything GitHub returns is untrusted input. It is size-bounded and checked for form before it is stored or shown.
- **SR-008**: A token obtained for one agent, account version or scope set is never served for another. **(merged contract)**

### Key Entities *(include if feature involves data)*

- **Service Account**: the machine credential, now also a GitHub App installation, with a declared ceiling, an optional repository restriction and an observed ceiling.
- **Service Account Session**: the installation token obtained for one agent at one service.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An administrator with an app ID, an installation ID and a key registers the account and links an agent in under 5 minutes, and the agent's first request succeeds.
- **SC-002**: In 100% of the token requests of the acceptance tests, GitHub is asked for exactly the permissions of the agent's grant and the repositories of the account.
- **SC-003**: Two agents that share one installation never receive each other's token: 0 occurrences in all acceptance and concurrency tests.
- **SC-004**: When a permission is removed at GitHub, no agent receives a token that needs it, new or cached, from an exchange that starts more than 5 minutes after the removal, while GitHub is reachable.
- **SC-005**: However many agents share an account, GitHub receives at most one successful installation read per account in any 5 minutes.
- **SC-006**: 100% of the invalid inputs of User Story 3 are refused on the write, with a message that names the rule and without key material in any response or log record.
- **SC-007**: From the status alone, an administrator can tell which declared permissions the installation does not grant.
- **SC-008**: A scan of all log records, spans and metrics of the acceptance tests finds no private key, GitHub App JWT or installation token.

## Dependencies on #475

Step 5 is not merged. If one of these points changes there, the named parts of this specification change with it.

| Point in #475 | Used here in |
| --- | --- |
| Every credential and summary states `format`; `kind` selects the accepted formats | FR-002, API-002 |
| Private-key rule (one unencrypted PEM key, 16384 bytes, RSA of at least 2048 bits) | FR-004, SR-004 |
| Key fingerprint over the public key | FR-032, FR-033 |
| URL rule for an endpoint stored with a credential, without an address filter | FR-005 |
| One attempt, no redirect, time and size bounds, outbound settings | FR-013 |
| Failure classes, the function that maps an answer to a class, recovery target `service_account` | FR-029 |
| Renewal on demand with a 60-second margin; a token without a lifetime is never stored | FR-025, FR-028 |
| Fewer scopes than requested is refused, more is recorded; no statement means as requested | FR-026, FR-027 |
| `last_token_request` on the status and the rule that a failure never makes the account `failed` | FR-030, FR-031 |
| `narrowing: scope` | FR-031 |
| Signed Assertion as a term, and the decisions of its ADR named in FR-001 | FR-001, FR-012 |
| Migration number and Admin API version | DB-002, API-006 |

## Assumptions

- #475 merges before this feature is implemented. No number of a migration or an API version is fixed here.
- The permission names, their levels and both endpoints are those of GitHub's published REST API description, read on 2026-12-25 for github.com and for Enterprise Server 3.16.
- The JWT names the app ID as issuer, as #476 lists it. GitHub also accepts the app's client ID and recommends it; supporting it later is additive.
- GitHub limits a token request to 500 repositories. The limit of 100 keeps GitHub's answer, which describes every repository in full, within a small bound.
- The E2E mock is reachable over loopback HTTP, which the URL rule allows.
- Out of scope: repository selection per grant; `repository_ids`; revoking tokens at GitHub; GitHub App user tokens; finding an installation from an organization name; reading the installation on a write; the one-time administrator sign-in (#474); keyless accounts (#477); service-account context in the token-exchange policy (#713); whether an agent grant is usable (#767); a strict mode that refuses excess permissions; the admin UI.
