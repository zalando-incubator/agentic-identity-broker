# Feature Specification: RFC 8693 OAuth 2.0 Token Exchange

**Feature Branch**: `013-token-exchange`  
**Created**: 2026-01-15  
**Status**: Draft  
**Input**: User description: "Implement RFC 8693 OAuth 2.0 Token Exchange via /oauth2/token endpoint enabling exchange of tokens issued by the Upstream OAuth2 Server to third-party OAuth2 tokens. Both subject_token and client_assertion are issued by the Upstream OAuth2 Server. Token retrieval from token vault with principal from subject_token 'sub' claim. Use resource parameter to identify target service. Allow adding protected resources URIs to services via admin API. Configuration should contain authorization options to validate the client assertion with CEL support and future OPA support."

## Clarifications

### Session 2026-01-16

- Q: Who initiates the token exchange request? → A: A privileged client (e.g., API gateway, reverse proxy) triggers the token exchange on behalf of agents, not agents directly
- Q: Which endpoint handles token exchange? → A: The existing `/oauth2/token` endpoint, detecting token exchange via grant_type parameter
- Q: What authorization checks are required beyond session existence? → A: System must verify user has granted the specific service to the specific agent (UserGrant check)
- Q: What is the naming for resource URIs on services? → A: `protected_resources` (not expected_resources)
- Q: What token_type value should be returned in RFC 8693 response? → A: Return the stored token_type from the third-party service's original token response (pass-through)
- Q: What level of detail for principal in audit logs? → A: Log full principal in plaintext (enables full audit trail and incident investigation)
- Q: How are privileged client and agent identities represented in tokens? → A: client_assertion identifies the privileged client only; subject_token contains both user principal ('sub' claim) and agent identifier (configurable claim mapping to agent's client_id)
- Q: How are principal and agent claims extracted from subject_token? → A: Both extractions are configurable via CEL expressions (e.g., `subject_token.sub` for principal, `subject_token.azp` or custom claim for agent_client_id)
- Q: Should token_exchange feature be toggleable? → A: No, token exchange is always enabled; no configuration toggle needed
- Q: How should upstream OAuth2 config be handled? → A: Reuse existing root-level upstream_oauth2 configuration directly (no duplication in token_exchange section)
- Q: Should rate limiting be implemented? → A: Deferred to future iteration
- Q: How should resource URIs be stored and compared? → A: Normalize URIs (remove trailing slashes) before storing and comparison

### Session 2026-12-09

- Q: What `expires_in` does the exchange report? → A: The access token's remaining lifetime, minus the refresh lookahead when the session has a usable refresh token, and `0` for a token already within the lookahead ([spec 029](../029-proactive-token-refresh/spec.md) FR-016). A caller that keeps the token no longer than `expires_in` stops using it before the broker can refresh it. This matters for providers that invalidate the previous access token on refresh.

## User Scenarios & Testing *(mandatory)*

<!--
  E2E ACCEPTANCE TESTING (Constitution Principle XIII):
  Each acceptance scenario below MUST have a corresponding end-to-end (E2E) test in tests/e2e/.
  - Each scenario maps 1:1 to one It() block in E2E tests
  - E2E tests MUST be written BEFORE implementation begins (red-green development)
  - E2E tests MUST FAIL initially, proving they test actual functionality
  - Test file naming: tests/e2e/token_exchange_test.go
-->

### User Story 1 - Privileged Client Exchanges Upstream Token for Third-Party Token (Priority: P1)

A privileged client (API gateway or reverse proxy) needs to exchange a token issued by the Upstream OAuth2 Server for a third-party OAuth2 token stored in the token vault. The privileged client authenticates itself using client_assertion (JWT) and presents a subject_token (JWT) that contains both the user principal ('sub' claim) and the agent identifier (configurable claim, e.g., 'azp' or custom claim mapping to agent's client_id). The system validates both tokens, extracts user and agent identifiers via configurable CEL expressions, verifies the user has granted the agent access to the target service, looks up the third-party service by the resource parameter, retrieves the user's stored third-party token from the vault, and returns it to the privileged client.

**Why this priority**: This is the core capability that enables privileged clients to obtain delegated third-party tokens for agents. Without this, agents cannot access third-party services on behalf of users.

**Independent Test**: Privileged client sends token exchange request with valid subject_token (containing user's sub claim and agent's client_id in configurable claim) and client_assertion (identifying privileged client) to `/oauth2/token`, system validates tokens, extracts principal and agent_client_id via CEL, verifies user grant exists for agent+service, looks up service by resource URI, retrieves stored third-party token, and returns the token in RFC 8693 response format.

**Acceptance Scenarios**:

1. **Given** a privileged client with valid client_assertion JWT (identifying the privileged client) and subject_token JWT (containing user principal and agent identifier) both issued by Upstream OAuth2 Server, **When** privileged client sends POST to `/oauth2/token` with grant_type=urn:ietf:params:oauth:grant-type:token-exchange, **Then** system detects token exchange request and processes it
2. **Given** valid token exchange request with resource parameter, **When** system processes request, **Then** system looks up ThirdpartyOAuth2Service by matching resource URI against configured protected_resources
3. **Given** service is found, user has active session with stored tokens, and user has granted the agent access to this service, **When** system retrieves tokens, **Then** system returns the third-party access_token in RFC 8693 response format with token_type and issued_token_type fields
4. **Given** stored third-party access_token has expired but refresh_token is valid, **When** system processes exchange, **Then** system automatically refreshes the token using the refresh_token, stores the new token, and returns the fresh access_token
5. **Given** privileged client sends request without valid client_assertion, **When** system validates request, **Then** system returns 401 Unauthorized with error=invalid_client
6. **Given** privileged client sends request with invalid or expired subject_token, **When** system validates request, **Then** system returns 400 Bad Request with error=invalid_grant and a credential-free description; diagnostic outcome is authentication_failed at subject_validation
7. **Given** a still-valid stored third-party access_token expires within `token_refresh.lookahead_duration` (default `5m`) and a usable refresh_token exists, **When** the system processes exchange, **Then** it refreshes the access_token and returns the new one, waiting at most `token_refresh.exchange_wait` (default `3s`). When the wait runs out, no refresh slot is free, or the refresh fails transiently, it returns the current access_token with `expires_in` `0`, and a refresh that outlasts the wait still stores the new tokens ([spec 029](../029-proactive-token-refresh/spec.md) FR-002, FR-016).
8. **Given** the third-party token endpoint encodes `expires_in` as a JSON string, **When** system refreshes the token, **Then** system accepts the value and records the expiry

---

### User Story 2 - Resource-Based Service Discovery (Priority: P1)

The system needs to determine which third-party service to exchange tokens for based on the resource parameter in the token exchange request. Administrators configure protected resource URIs on each service, and the system matches incoming resource parameters against these configurations.

**Why this priority**: This is essential for the token exchange to work - the system must know which service's token to return. Without resource-based lookup, the endpoint cannot route requests.

**Independent Test**: Administrator configures service with protected_resources URIs via admin API, privileged client sends token exchange request with matching resource parameter, system correctly identifies the target service.

**Acceptance Scenarios**:

1. **Given** admin creates/updates a service with protected_resources array containing URIs, **When** service is saved, **Then** system stores the protected_resources and makes them available for lookup
2. **Given** token exchange request contains resource parameter, **When** system processes request, **Then** system normalizes the resource URI (removes trailing slashes) and searches services where protected_resources contains the normalized URI
3. **Given** multiple services exist but only one matches the resource, **When** system performs lookup, **Then** system returns tokens for the matching service
4. **Given** no service matches the resource parameter, **When** system processes request, **Then** system returns 400 Bad Request with error=invalid_target and error_description="No service configured for the requested resource"
5. **Given** multiple services match the same resource URI (misconfiguration), **When** system performs lookup, **Then** system returns 500 Internal Server Error with error=server_error and credential-free description; diagnostic outcome is configuration_error at resource_resolution

---

### User Story 3 - User Grant Verification (Priority: P1)

The system must verify that the user (identified by subject_token 'sub' claim) has explicitly granted the agent (identified by configurable claim in subject_token, e.g., 'azp') permission to access the target third-party service. This prevents agents from accessing services the user has not authorized.

**Why this priority**: This is a critical security control. Without grant verification, any agent could potentially access any user's third-party tokens, violating the consent model.

**Independent Test**: User has granted Agent A access to GitHub but not Agent B. Agent A's privileged client can exchange for GitHub tokens. Agent B's privileged client receives access_denied error.

**Acceptance Scenarios**:

1. **Given** user has an active UserGrant for the agent and target service, **When** privileged client requests token exchange, **Then** system proceeds with token retrieval
2. **Given** user has NOT granted the agent access to the target service, **When** privileged client requests token exchange, **Then** system returns 403 Forbidden with error=access_denied and error_description="User has not granted this agent access to the requested service"
3. **Given** user's grant for the agent+service has been revoked, **When** privileged client requests token exchange, **Then** system returns 403 Forbidden with error=access_denied
4. **Given** user's grant exists but has expired, **When** privileged client requests token exchange, **Then** system returns 403 Forbidden with error=access_denied and error_description="User grant has expired"
5. **Given** user has an active UserGrant for the agent whose permission-set entries do not include the requested service, **When** privileged client requests token exchange, **Then** system denies the request before any token-vault lookup and returns 403 Forbidden with error=access_denied and error_uri set to the agent consent-management page (`<public URL>/agents/{agent-id}`); no token or credential is forwarded

### Grant Denial Classification

**GD-C1**: A registered agent has an active grant and a defined target service, but the user has no stored sessions.
Signed token-exchange requests exercise these three authorization limits independently:

- The grant omits the target service: `grant_service_omitted`.
- The grant includes the defined target service, but the agent requirements exclude it: `grant_service_requirement_excluded`.
- The grant includes the defined target service, but the explicit agent ceiling removes every scope: `grant_scope_intersection_empty`.

Each request returns HTTP 403 with `error=access_denied` and `error_description="User authorization is insufficient. Please re-consent."`.
The response retains `error_uri=<public URL>/agents/{agent-id}` and contains no token fields.
JSON observation logs and request spans contain the corresponding detail, `authorization_denied` outcome, and `grant_authorization` stage.
Recovery remains `reconsent` targeting `consent`.
No upstream token or refresh request occurs.
Observations exclude credentials, raw JWTs, unprojected claims, raw errors, sensitive URIs, and provider response material.

### Grant Observation Context

**GD-O1**: Each scenario uses fresh production memory storage, signed token-exchange requests, and real HTTP observation logs and spans. State is seeded directly, without lifecycle audit actions.

- A missing-grant denial records the resolved service and registered agent ID, but no grant metadata.
- A successful exchange using an encrypted, unexpired session records the registered agent ID, found grant ID, and stored grant timestamps. The established token response identity and granted-permission-set provenance remain unchanged.
- An expired-grant denial retains the found grant ID and timestamps without permitting access.
- A missing-session failure retains the previously resolved agent, service, and grant metadata.
- An unregistered agent candidate records the resolved service, but does not export the candidate ID or any grant metadata.

Both JSON logs and spans use `token_exchange.agent.id`, `token_exchange.grant.id`, `token_exchange.grant.updated_at`, and, for a grant with an expiry, `token_exchange.grant.valid_until`. Timestamps use UTC RFC3339Nano and match the stored grant. An indefinite grant omits `token_exchange.grant.valid_until`.
Authorization observation context is excluded from the HTTP JSON schema and metric labels. Existing OAuth status, fixed denial description, configured-public-URL recovery links, and authorization decisions stay unchanged.
Observations preserve authenticated actor and calling-peer correlation and exclude credentials, raw JWTs, unprojected claims, raw errors, sensitive URIs, and provider response material.

### Grant Deletion Outcomes

**GD-D1**: Each scenario uses fresh production memory storage and real HTTP requests through the end-user and admin servers.

- DELETE `/api/consent/agents/{agent-id}/grants` returns HTTP 204, then HTTP 404 for the same user-agent pair. Only the first request records `grant revoked`.
- DELETE `/api/agents/{agent-id}` returns HTTP 204 for both an existing agent and its absent ID. Only the first request records the domain message `agent deleted`.
- DELETE `/api/permission-sets/{id}` returns HTTP 204 for both an existing unused permission set and its absent ID. Only the first request records `PermissionSetDeleted`.

Successful deletes retain an empty HTTP 204 response. A repeated grant DELETE retains the existing HTTP 404 error schema and description.

The grant revoke record uses `event=consent.grant.revoked` and retains the owner `principal`, `agent_id`, and the ID of the deleted grant in `grant_id`.
The agent record retains `agent_id`. The permission-set record retains `action=permission_set_deleted` and `permission_set_id`.
HTTP handlers emit no duplicate successful deletion records. Absent deletes emit no successful deletion records.
Scenarios revoke grants and remove agent references before deleting a permission set. They do not change storage cascade behavior.
Only these deletion messages enter the log-count and privacy assertions. Bootstrap and access logs do not enter those assertions.
Deletion records exclude credentials, raw JWTs, unprojected claims, raw errors, sensitive URIs, and provider response material.

### Grant Diagnostic Lifecycle

Each journey uses fresh production memory storage and real end-user and admin HTTP requests.
S1 and S2 have encrypted, unexpired read sessions. S0 has an encrypted, unexpired session with no scopes.
The initial permission set defines read for S1/S2 and no scopes for S0.
The agent has explicit read ceilings for S1/S2 and an empty ceiling for S0.

**GD-S1** covers missing consent, creation, and successful exchange:

- With no grant, a signed exchange returns HTTP 403 and `grant_missing`. Logs and spans include registered agent/service context but no grant fields.
- POST `/api/consent/agents/{agent-id}/grants` returns HTTP 201 and emits exactly one domain `grant_created` record.
- A subsequent exchange returns HTTP 200. Logs and spans contain the winning stored grant ID and timestamps.
- The audit and exchange have the same authenticated user actor. The exchange also retains its authenticated calling peer. Audit trace IDs match the request context.

**GD-S2** distinguishes coverage changes from unchanged and rejected consent:

- A consent POST removes optional S2 and emits exactly one `grant_updated` record. The record contains typed observed-before/new inclusions, expiry, and persisted timestamps.
- S2 exchange returns HTTP 403 with `grant_service_omitted` and the same grant ID.
- An identical sequential POST returns HTTP 201 without a mutation record or stored-state change.
- A rejected empty-map POST returns HTTP 400. The valid grant remains intact and no successful mutation record appears.

**GD-S3** covers definition edits for a grant that includes S1/S2/S0:

- Authenticated operator POSTs creating unused permission-set and agent definitions return 201 and each emit exactly one domain-owned creation record with typed definitions, that operator's actor, and the request trace ID; no handler duplicate is emitted.
- Authenticated permission-set updates likewise preserve the operator actor and request trace ID. An actual successful update with unchanged definition values is still audited with observed-before/new fields.
- A real admin agent update excludes S2 and emits one `agent_updated` record with typed observed-before/new definitions. S2 exchange returns `grant_service_requirement_excluded`.
- An admin update restores the read ceiling. A permission-set update then changes S2 scopes to write and emits one `permission_set_updated` record with typed observed-before/new service scopes.
- S2 exchange returns `grant_scope_intersection_empty`. S0's originally empty scope union still permits exchange.
- Definition edits leave the stored user grant ID, inclusions, and metadata unchanged.
- Admin requests without an authenticated principal record the truthful `anonymous` actor. They never infer the grant owner or an operator from raw identity headers.
- Invalid agent or permission-set definitions retain HTTP 400 and their existing error messages. Rejected edits emit no successful mutation record.

**GD-S4** distinguishes successful revocation from rejected consent and absent deletes:

- DELETE consent returns HTTP 204 and emits exactly one `event=consent.grant.revoked` record. The record contains the atomically deleted snapshot and UTC RFC3339Nano revocation time.
- A later exchange returns `grant_missing` without grant metadata.
- Repeated DELETE returns HTTP 404 without another revoke record.
- A rejected empty-map POST cannot revoke a valid grant.
- Existing and absent agent/unused permission-set deletes retain HTTP 204. Each actual deletion emits one audit. Absent deletes emit none.

The domain mutation service owns lifecycle records. Handlers emit no duplicate successes. Unchanged consent, absent deletes, and rejected requests emit no successful mutation record.

Grant audits contain the owner principal, registered IDs, typed `{permission_set_id,included_service_ids}` entries, and UTC RFC3339Nano operational timestamps.
The revoke record also contains a `references` list with operator-defined display-name snapshots of the agent, the granted permission sets, and their included services (`20261202-115313-domain-event-references`).
An indefinite expiry is JSON null. `previous_observed_*` describes state read before an update, not a guaranteed transactional predecessor.

Definition audits contain only typed permission-set declarations, service requirements, or service scopes. They preserve declaration order and omit names, descriptions, profile text, credentials, and URIs.
HTTP grant timestamps retain RFC3339 second precision. Comparisons normalize them to UTC and use the corresponding stored timestamp representation.
Timestamps do not determine creation, update, or no-op outcomes.

The lifecycle privacy oracle inspects only implemented lifecycle action/message records and exchange observations.
It permits authenticated actor/calling peer, owner principal, registered IDs, operational times, and declared definition metadata.
In the revoke record it also permits operator-defined display names, only inside `references`.
It rejects raw tokens/JWTs, unprojected claims, raw errors/causes, sensitive request/recovery/provider URIs, provider response material, and unrelated profile fields.
No token-bearing HTTP response body is printed. No audit identity or snapshot becomes a metric label.

---

### User Story 4 - Privileged Client Authorization via CEL (Priority: P2)

Administrators need to configure authorization rules that validate client_assertion JWTs beyond basic signature verification. The system uses Common Expression Language (CEL) to express authorization policies that determine whether a privileged client is authorized to perform token exchange. Note: The client_assertion identifies the privileged client; the agent is identified via claims in the subject_token.

**Why this priority**: This provides fine-grained access control for which privileged clients can exchange tokens. It depends on P1 (basic exchange must work) and adds security controls.

**Independent Test**: Administrator configures CEL authorization expression, privileged client sends token exchange request, system evaluates CEL expression against client_assertion claims, and request is allowed or denied based on expression result.

**Acceptance Scenarios**:

1. **Given** configuration contains CEL authorization expression, **When** token exchange request is received, **Then** system compiles and evaluates CEL expression with client_assertion claims as input context
2. **Given** CEL expression evaluates to true, **When** system processes authorization, **Then** token exchange proceeds normally
3. **Given** CEL expression evaluates to false, **When** system processes authorization, **Then** system returns 403 Forbidden with error=access_denied and error_description from CEL context
4. **Given** CEL expression contains syntax error, **When** system starts up, **Then** system fails to start with clear error message indicating invalid CEL expression
5. **Given** CEL expression references client_assertion claims, **When** system builds context, **Then** system provides claims.sub, claims.aud, claims.iss, claims.exp, claims.iat, and any custom claims
6. **Given** CEL expression references request context, **When** system builds context, **Then** system provides request.resource, request.grant_type, and request.scope

---

### User Story 5 - No Valid Session Returns Appropriate Error (Priority: P2)

When a user has not established a session with a third-party service (no tokens in vault), or their session requires reauthentication because the access token expired without a refresh token or because the provider rejected the stored refresh token, the system must return an appropriate error that privileged clients/agents can handle programmatically to trigger re-authentication flows.

**Why this priority**: This enables agents to detect when users need to re-authenticate with third-party services. It depends on P1 (basic exchange) and provides essential error handling.

**Independent Test**: Privileged client requests token exchange for a user who has no session with the target service, system returns error indicating no valid session exists.

**Acceptance Scenarios**:

1. **Given** the user has no session for the resolved service, **When** a privileged client exchanges a token, **Then** the broker returns `400 invalid_grant`. Its `error_uri` starts that service's third-party OAuth2 flow with an encoded `/sessions` return URI.
2. **Given** the stored access token expired and no usable refresh token remains, **When** a privileged client exchanges a token, **Then** the broker returns `400 invalid_grant` with the same service-specific `error_uri`.
3. **Given** a user opens the recoverable provider-session `error_uri`, **When** the browser requests it, **Then** the service-specific authorization GET starts provider login with PKCE. The provider callback returns to `/sessions`; the link is not broker `/oauth2/authorize` or a raw provider URL.
4. **Given** the provider rejects a stored refresh token with `invalid_grant` and an HTTP 4xx status other than 429 (for example HTTP 400), **When** a privileged client exchanges a token, **Then** the broker returns `400 invalid_grant` with the same service-specific `error_uri` and does not return the provider's description. It keeps the stored tokens unchanged and records the rejection. Later exchanges return the recovery error without contacting the provider, even while the stored access token has not expired, until the user reconnects the service.
5. **Given** user's stored access_token has expired and the third-party service rejects the refresh request with error=invalid_client (or any non-invalid_grant code, provider 5xx, or unparseable response), **When** privileged client requests token exchange, **Then** system returns 500 Internal Server Error with error=server_error and no error_uri, and records the safe third-party HTTP status and OAuth error code in telemetry
6. **Given** user's stored access_token has expired and the third-party service answers the refresh with a transient failure (5xx, 429, or a network error) followed by success, **When** privileged client requests token exchange, **Then** system retries the refresh with exponential backoff (at most 3 attempts, honouring a `Retry-After` of up to 10 seconds) and returns the refreshed token without signalling re-authentication

### User Story 5 Amendment - Service-Specific Session Recovery (2026-10-26)

This amendment supersedes the October 8 sessions-landing-page decision in merged PR #186. The user approved the service-specific browser URL on 2026-10-26. It changes only `error_uri` for recoverable provider-session failures. Grant recovery still links to `/agents/{agent-id}`. Non-recoverable errors still omit `error_uri`; `/oauth2/token` still sends no `WWW-Authenticate` header.

For a broker configured with `PublicURL=https://broker.example.com` and a resolved service UUID `550e8400-e29b-41d4-a716-446655440000`, the exact URI is:

```text
https://broker.example.com/api/third-party/550e8400-e29b-41d4-a716-446655440000/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions
```

The broker builds the link from its configured public URL and the resolved service UUID. It encodes `<public URL>/sessions` with `url.QueryEscape` as the `redirect_uri` query value. It never uses a caller-provided origin or service identifier to build this link. The GET initiates third-party OAuth with PKCE and validates the return URI's public origin. After the provider callback, the browser returns to `/sessions`.

**Acceptance Scenarios**:

1. **Given** a missing session, expired session without usable refresh, insufficient session scope, provider refresh `invalid_grant`, or established client-identity mismatch, **When** token exchange returns `400 invalid_grant`, **Then** `error_uri` is the exact service-specific link above for the resolved service and configured public URL.
2. **Given** a user opens that link, **When** the service's provider completes authorization, **Then** the PKCE-backed callback returns the browser to `/sessions`.
3. **Given** a grant failure or a non-recoverable exchange error, **When** token exchange fails, **Then** grant failures retain the agent consent-page URI and non-recoverable errors have no `error_uri`.

**Concrete example journey (Scenarios 1–2)**: Alice's Research Assistant requests a token for the service above. Alice has no usable provider session. At 10:00, the broker responds:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error":"invalid_grant","error_description":"User session is unavailable. Please re-authenticate.","error_uri":"https://broker.example.com/api/third-party/550e8400-e29b-41d4-a716-446655440000/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions"}
```

At 10:01, Alice opens `error_uri` in her authenticated browser. The broker starts that service's PKCE authorization and redirects her to its provider. At 10:02, the provider returns a code to `/api/third-party/550e8400-e29b-41d4-a716-446655440000/oauth2/callback`. The broker stores the new session and redirects Alice to `/sessions?success=true&service_id=550e8400-e29b-41d4-a716-446655440000`.

**Contract note**: `error_uri` remains a broker-selected action URI in End-User API `1.0.0`. This amendment changes the recovery target, not the response shape, route, or status. See [ADR 044](../../adrs/044-service-specific-session-recovery-url.md).

---

### User Story 6 - Admin Configures Protected Resources on Services (Priority: P1)

Administrators need to configure which resource URIs map to which third-party services. This is done by adding a `protected_resources` field to the service configuration via the admin API.

**Why this priority**: This is required for resource-based service discovery (P1). Without this, the system cannot map resource parameters to services.

**Independent Test**: Administrator updates service via PUT /api/services/{id} with protected_resources array, system stores the configuration, subsequent token exchange requests with matching resource parameter route to this service.

**Acceptance Scenarios**:

1. **Given** admin sends PUT request to update service, **When** request includes protected_resources array, **Then** system validates URIs, normalizes them (removes trailing slashes), and stores them with the service
2. **Given** admin provides invalid URI in protected_resources, **When** system validates request, **Then** system returns 400 Bad Request with validation error
3. **Given** admin provides duplicate URI that exists on another service, **When** system validates request, **Then** system returns 409 Conflict indicating resource URI already mapped to another service
4. **Given** admin sends GET request for service, **When** system returns service, **Then** response includes protected_resources array
5. **Given** admin creates new service via POST, **When** request includes protected_resources, **Then** system stores the resources with the new service

---

### User Story 7 - Token Exchange Supports Local and Hybrid Broker Modes (Priority: P1)

The broker can issue local subject tokens while still requiring privileged-client authentication through an external identity provider. Hybrid deployments must also use an explicitly configured client-assertion JWKS when it differs from the upstream JWKS.

**Why this priority**: Local and hybrid modes must preserve the security boundary between broker-issued subject tokens and externally issued client assertions.

**Independent Test**: A privileged client exchanges a locally issued subject token with an externally issued assertion, while a broker-issued assertion is rejected and an explicit client-assertion JWKS is selected when configured.

**Acceptance Scenarios**:

1. **Given** local mode has an external client-assertion trust anchor and a valid locally issued subject_token, **When** a privileged client sends a token-exchange request with a valid externally issued client_assertion, **Then** the system processes the exchange.
2. **Given** local mode has an external client-assertion trust anchor, **When** a privileged client sends a token-exchange request with a broker-issued client_assertion, **Then** the system returns 401 Unauthorized with error=invalid_client.
3. **Given** hybrid mode configures a client-assertion JWKS URI distinct from the upstream JWKS, **When** a client_assertion is issued by the configured issuer and signed by the configured JWKS, **Then** the system validates the assertion using the configured JWKS and processes the exchange.
4. **Given** a CIMD agent has an active grant and provider session, and local token policy signs its registered UUID in `azp`,
   **When** the user completes CIMD authorization and a privileged client exchanges the broker-issued JWT with a valid external assertion,
   **Then** token exchange uses `azp` only for the broker issuer, finds the grant by UUID, and returns the provider token. The JWT's `agent_id` remains the CIMD metadata URL.

**Concrete example journey (Scenario 4)**: Alice approves a grant for the Agent registered with `client_id=https://claude.ai/oauth/claude-code-client-metadata`. Its broker UUID is `550e8400-e29b-41d4-a716-446655440000`. The broker uses this local token policy:

```yaml
oauth2_authorization_server:
  local:
    token_claims_expression: '{"aud": "token-exchange-broker", "azp": agent.id}'
token_exchange:
  claim_extraction:
    agent_id_expression: 'has(subject_token.azp) && subject_token.iss == "https://broker.example.com" ? subject_token.azp : (has(subject_token.agent_id) ? subject_token.agent_id : resolveAgentIdByClientId(subject_token.azp))'
```

At 10:00, Alice completes authorize → consent → grant → re-authorize with S256 PKCE. The Agent exchanges the code. The resulting broker-signed JWT contains these decoded claims:

```json
{"iss":"https://broker.example.com","sub":"alice@example.com","agent_id":"https://claude.ai/oauth/claude-code-client-metadata","azp":"550e8400-e29b-41d4-a716-446655440000","aud":"token-exchange-broker"}
```

At 10:01, a gateway presents this token as `subject_token`, its externally signed `client_assertion`, and the registered resource to `POST /oauth2/token`. The broker validates both signatures, uses the signed `azp` UUID to find Alice's grant, and returns the stored provider access token. For an upstream-issued subject token, the CEL expression instead resolves the upstream `azp` through the client ID registry.

---

### Edge Cases

- **Token refresh during exchange fails**: When access_token is expired and refresh attempt fails (invalid_grant from third-party), system returns error=invalid_grant with description indicating refresh failed and re-authentication required
- **Subject token missing required claim**: When subject_token JWT is missing the claim targeted by principal_expression or agent_id_expression, system returns error=invalid_request with description indicating which claim extraction failed
- **Resource parameter missing**: When token exchange request omits resource parameter, system returns error=invalid_request with description "resource parameter is required"
- **Multiple resources in request**: RFC 8693 allows multiple resource parameters; system validates that all resources map to the same service, otherwise returns error=invalid_target
- **Client assertion signature verification fails**: When client_assertion JWT signature cannot be verified against Upstream OAuth2 Server's JWKS, system returns error=invalid_client
- **Resource URI with trailing slash**: When resource parameter contains trailing slash, system normalizes it before lookup (e.g., `https://api.github.com/` becomes `https://api.github.com`)
- **Concurrent refresh attempts**: When multiple exchange requests trigger refresh for same user/service, system uses database locking to ensure only one refresh occurs
- **CEL expression timeout**: CEL evaluation has 100ms timeout; if exceeded, system returns error=server_error with description "Authorization evaluation timeout"
- **Grant exists but session missing**: When user has granted agent access but has no session with the service, system returns error=invalid_grant (not access_denied) to indicate missing session rather than missing permission
- **Non-token-exchange grant_type**: When `/oauth2/token` receives a grant_type other than token-exchange, system passes through to existing proxy behavior

## Concrete Example Journeys *(mandatory)*

### Journey 1 — The provider rejects Alice's refresh token until she reconnects (User Story 5, Scenario 4)

**Cast**: Alice (`alice@example.com`); agent *Data Analysis Assistant*
(`550e8400-e29b-41d4-a716-446655440000`), whose requests reach the broker through a privileged
client; service *GitHub* (`880e8400-e29b-41d4-a716-446655440010`) with protected resource
`https://api.github.com` and token endpoint `https://github.com/login/oauth/access_token`. Alice
has an active grant covering GitHub for the agent. All times are 2026-10-21 UTC. All IDs, codes,
assertions, and tokens are synthetic.

**Step 1 — Initial state: Alice's GitHub session needs a refresh**

Her access token expired at 09:00:00. The session still holds the refresh token `ghr_old`, and no
provider rejection is recorded, so the broker treats it as usable. GitHub has revoked `ghr_old`.

**Step 2 — 09:30:00: the privileged client exchanges a token; GitHub rejects the refresh token**

```http
POST /oauth2/token HTTP/1.1
Host: broker.example.com
Content-Type: application/x-www-form-urlencoded

grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange
&subject_token=eyJ...&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token
&client_assertion_type=urn%3Aietf%3Aparams%3Aoauth%3Aclient-assertion-type%3Ajwt-bearer
&client_assertion=eyJ...&resource=https%3A%2F%2Fapi.github.com
```

Line breaks in the body are for display only. `subject_token` names Alice and the agent; its
validation is unchanged and not shown. The broker refreshes the expired access token; its client
authentication is configured per service and omitted here:

```http
POST /login/oauth/access_token HTTP/1.1
Host: github.com
Content-Type: application/x-www-form-urlencoded

grant_type=refresh_token&refresh_token=ghr_old

HTTP/1.1 400 Bad Request
Content-Type: application/json

{"error": "invalid_grant", "error_description": "The refresh token has been revoked."}
```

The broker answers the privileged client without GitHub's description:

```http
HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "invalid_grant",
  "error_description": "provider session is missing or unusable; re-authentication required",
  "error_uri": "https://broker.example.com/api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions"
}
```

The stored access token, refresh token, and access-token expiry are unchanged. The session now
records the provider rejection at `2026-10-21T09:30:00Z` and requires reauthentication.

**Step 3 — 09:35:00: a later exchange fails the same way without reaching GitHub**

The privileged client repeats the request from Step 2. The broker sends no request to GitHub.
It returns the same `400 invalid_grant` response with the service-specific `error_uri` from Step 2.

**Step 4 — 09:40:00: Alice reconnects GitHub through the recovery URL**

Alice opens `error_uri` in her authenticated browser. The broker starts GitHub authorization with PKCE:

```http
GET /api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/authorize?redirect_uri=https%3A%2F%2Fbroker.example.com%2Fsessions HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 302 Found
Location: https://github.com/login/oauth/authorize?client_id=...&state=eyJ...&code_challenge=...
```

Alice approves at GitHub, and the callback stores the new tokens
(`specs/008-thirdparty-oauth2-sessions/spec.md`, User Story 2, Scenarios 3–6):

```http
GET /api/third-party/880e8400-e29b-41d4-a716-446655440010/oauth2/callback?code=gh_code_7f3a&state=eyJ... HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 302 Found
Location: https://broker.example.com/sessions?service_id=880e8400-e29b-41d4-a716-446655440010&success=true
```

The session now holds the new tokens, and the recorded rejection is cleared.

**Step 5 — 09:45:00: the next exchange succeeds**

The privileged client repeats the request from Step 2:

```http
HTTP/1.1 200 OK
Content-Type: application/json
Cache-Control: no-store

{
  "access_token": "ghu_new",
  "token_type": "Bearer",
  "issued_token_type": "urn:ietf:params:oauth:token-type:access_token",
  "expires_in": 3000
}
```

GitHub issued `ghu_new` at 09:40:00 for one hour. The broker reports its remaining 55 minutes minus
the 5-minute refresh lookahead ([spec 029](../029-proactive-token-refresh/spec.md) FR-016).

**Observable result**: After one rejected refresh, the agent receives `400 invalid_grant` with the
service-specific `error_uri` until Alice reconnects GitHub. GitHub receives no further refresh
requests with `ghr_old`. After she reconnects, the exchange returns a GitHub access token again.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: System MUST handle POST requests to `/oauth2/token` endpoint and detect token exchange via grant_type parameter
- **FR-002**: System MUST accept requests with Content-Type: application/x-www-form-urlencoded per RFC 8693
- **FR-003**: System MUST detect token exchange when grant_type equals `urn:ietf:params:oauth:grant-type:token-exchange`
- **FR-004**: System MUST validate subject_token parameter is a valid JWT issued by the Upstream OAuth2 Server
- **FR-005**: System MUST extract user principal from subject_token using a configurable CEL expression (default: `subject_token.sub`)
- **FR-005a**: System MUST extract agent_client_id from subject_token using a configurable CEL expression (default: `subject_token.azp`)
- **FR-006**: System MUST validate client_assertion parameter is a valid JWT issued by the Upstream OAuth2 Server; the client_assertion identifies the **privileged client** (not the agent)
- **FR-006a**: System MUST extract privileged client identifier from client_assertion 'sub' claim for authorization evaluation and audit logging
- **FR-007**: System MUST validate client_assertion_type equals `urn:ietf:params:oauth:client-assertion-type:jwt-bearer`
- **FR-008**: System MUST require resource parameter to identify target third-party service
- **FR-008a**: System MUST validate that multiple resource parameters (if provided) all map to same service; if resources map to different services, return error=invalid_target with error_description "Multiple resources must map to the same service"
- **FR-009**: System MUST normalize resource URIs by removing trailing slashes, then look up ThirdpartyOAuth2Service by matching normalized resource URI against normalized protected_resources field
- **FR-010**: System MUST verify user has an active UserGrant for the agent (agent_client_id extracted from subject_token) and target service before retrieving tokens
- **FR-011**: System MUST retrieve stored third-party OAuth2 tokens from token vault using principal and service ID
- **FR-012**: System MUST return RFC 8693 compliant response with access_token, token_type (pass-through from stored third-party token response), issued_token_type, and optional expires_in. `expires_in` follows [spec 029](../029-proactive-token-refresh/spec.md) FR-016.
- **FR-013**: System MUST set issued_token_type to the original token type from the third-party service (typically urn:ietf:params:oauth:token-type:access_token)
- **FR-014**: System MUST automatically refresh expired access_tokens if refresh_token is available and valid
- **FR-014a**: When token refresh fails with invalid_grant from third-party service, system MUST return error=invalid_grant with error_description indicating re-authentication required
- **FR-015**: System MUST return appropriate RFC 8693 error responses (invalid_request, invalid_client, invalid_grant, invalid_target, access_denied)
- **FR-016**: System MUST support CEL-based authorization for client_assertion (privileged client) validation
- **FR-017**: System MUST validate all CEL expressions at startup (authorization and claim extraction) and fail fast on syntax errors

### Admin API Requirements

- **API-001**: PUT /api/services/{service-id} MUST accept optional `protected_resources` array field
- **API-002**: POST /api/services MUST accept optional `protected_resources` array field
- **API-003**: GET /api/services and GET /api/services/{service-id} MUST return `protected_resources` field
- **API-004**: protected_resources values MUST be valid URI strings and normalized per FR-009 (trailing slashes removed) before storage
- **API-005**: protected_resources MUST be unique across all services (no duplicate URIs after normalization)
- **API-006**: protected_resources validation MUST return 400 for invalid URIs, 409 for duplicate URIs (checked after normalization)

### Configuration Requirements

**Configuration Parameters**:
- **token_exchange.claim_extraction.principal_expression**: (string) CEL expression to extract user principal from subject_token. Default: `subject_token.sub`
- **token_exchange.claim_extraction.agent_id_expression**: (string) CEL expression to extract agent identifier from subject_token. Default: `subject_token.azp`
- **token_exchange.authorization.type**: (string) Authorization method: "cel" or "opa" (OPA reserved for future). Default: "cel"
- **token_exchange.authorization.cel.expression**: (string) CEL expression for privileged client authorization. Default: "true" (allow all valid privileged clients)
- **token_exchange.refresh.enabled**: (boolean) Enable automatic token refresh. Default: true

**Upstream OAuth2 Configuration**: Token exchange reuses the existing root-level `upstream_oauth2` configuration (issuer, jwks_uri, audience). JWKS caching is configured via:
- **upstream_oauth2.jwks_cache.min_refresh_interval**: (duration) Minimum time between JWKS refreshes. Default: "15m"
- **upstream_oauth2.jwks_cache.refresh_interval**: (duration) Automatic JWKS refresh interval. Default: "1h"

**Note**: Token exchange is always enabled. There is no toggle to disable this feature.

**Example YAML Configuration**:
```yaml
# Root-level upstream OAuth2 config (shared, already exists)
upstream_oauth2:
  issuer: "https://upstream-oauth2.example.com"
  jwks_uri: "https://upstream-oauth2.example.com/.well-known/jwks.json"
  audience: "agentic-identity-broker"
  jwks_cache:
    min_refresh_interval: "15m"
    refresh_interval: "1h"

# Token exchange specific configuration
token_exchange:
  claim_extraction:
    # CEL expression to extract user principal from subject_token
    principal_expression: "subject_token.sub"
    # CEL expression to extract agent identifier from subject_token
    agent_id_expression: "subject_token.azp"
  authorization:
    type: cel
    cel:
      # CEL expression for privileged client authorization (client_assertion identifies privileged client)
      expression: |
        client_assertion.iss == "https://upstream-oauth2.example.com" &&
        "token-exchange" in client_assertion.scope
  refresh:
    enabled: true
```

**Configuration Location**: Will be added to `examples/config/token-exchange.yaml` and referenced in `examples/config/README.md`

### API Requirements

Per Constitution Principle IV and X, API design precedes implementation:

- **API-007**: Token exchange endpoint MUST be documented in `/api/enduser/openapi.yaml`
- **API-008**: Admin API changes (protected_resources) MUST be documented in `/api/admin/openapi.yaml`
- **API-009**: APIs MUST follow Zalando RESTful API Guidelines
- **API-010**: Error responses MUST follow RFC 8693 Section 5.2 error response format

### Database Requirements

- **DB-001**: Migration MUST add `protected_resources` column (TEXT[]) to thirdparty_services table
- **DB-002**: Migration file MUST follow naming convention: `005_add_service_protected_resources.up.sql`
- **DB-003**: Migration MUST include corresponding down migration
- **DB-004**: Index MUST be created on protected_resources for efficient lookup
- **DB-005**: Unique constraint SHOULD be enforced at application level (checking across all services)

### Security Requirements

- **SR-001**: JWT signature verification MUST use Upstream OAuth2 Server's published JWKS
- **SR-002**: JWKS MUST be cached with configurable TTL and automatic refresh
- **SR-003**: All token exchange requests MUST be logged for audit including full principal (plaintext), agent_id, service_id, resource, outcome, and timestamp (excluding token values). Note: Full principal logging enables complete audit trails and incident investigation; PII concerns should be addressed via log retention policies and access controls, not by redacting audit data
- **SR-004**: CEL expressions MUST be validated at startup (per FR-017) and sandboxed during execution to prevent access to system resources
- **SR-005**: Token values MUST never appear in logs (redact access_token, refresh_token)
- **SR-006**: System MUST fail closed: if JWT validation fails, deny the request
- **SR-007**: System MUST verify UserGrant exists before returning tokens (consent enforcement)

### Domain Model

**Actors**:

- **Privileged Client**: An API gateway or reverse proxy that intercepts agent requests and triggers token exchange on behalf of agents. The privileged client authenticates using client_assertion JWT.

- **Agent**: An AI agent that needs access to third-party services. The agent does not directly call the token exchange endpoint; instead, the privileged client acts on its behalf.

- **User**: The end-user (principal) whose third-party tokens are being exchanged. Identified by subject_token 'sub' claim.

**Entities**:

- **TokenExchangeRequest**: Represents an incoming RFC 8693 token exchange request. Contains grant_type, subject_token, subject_token_type, client_assertion, client_assertion_type, resource, and optional scope.

- **TokenExchangeResponse**: RFC 8693 compliant response containing access_token, issued_token_type, token_type, and optional expires_in, scope, refresh_token.

**Value Objects**:

- **ClientAssertion**: Validated client_assertion JWT with extracted claims (iss, sub, aud, exp, custom claims). Identifies the **privileged client** making the token exchange request. The privileged client's identity is used for authorization and audit logging. Immutable after validation.

- **SubjectToken**: Validated subject_token JWT containing both the user principal and agent identifier. The principal (extracted via configurable CEL, default: `sub` claim) identifies the user. The agent_client_id (extracted via configurable CEL, default: `azp` claim) identifies which agent is requesting access. Both values are extracted using configurable CEL expressions. Immutable after validation.

- **ResourceURI**: URI identifying the target resource/service for token exchange. Must be valid URI format. Normalized (trailing slashes removed) before storage and comparison. Matched against service protected_resources.

**Domain Events**:

- **TokenExchangeSucceeded**: Fired when token exchange completes successfully. Contains principal, service_id, agent_client_id (extracted from subject_token), privileged_client_id (from client_assertion sub), timestamp.

- **TokenExchangeFailed**: Fired when token exchange fails. Contains principal (if available), error_code, error_description, agent_client_id (if available), privileged_client_id (if available), timestamp.

- **TokenRefreshed**: Fired when automatic token refresh occurs during exchange. Contains principal, service_id, timestamp.

### Key Entities

- **ThirdpartyOAuth2Service** (extended): Existing entity extended with `protected_resources []string` field for resource-based lookup
- **UserSession**: Existing entity providing stored OAuth2 tokens for principals per service
- **UserGrant**: Existing entity representing user's consent for an agent to access a service. Must be checked during token exchange.
- **TokenExchangeRequest**: New value object representing the incoming exchange request parameters
- **TokenExchangeResponse**: New value object representing the outgoing RFC 8693 response

*Domain concepts should be added to ARCHITECTURE.md Glossary (per Constitution Principle V)*

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Privileged clients can successfully exchange Upstream OAuth2 tokens for third-party tokens in under 500ms (excluding token refresh scenarios)
- **SC-002**: Token exchange requests with automatic refresh complete in under 2 seconds
- **SC-003**: System correctly rejects 100% of invalid token exchange requests with appropriate RFC 8693 error codes
- **SC-004**: Administrators can configure protected_resources on services via admin API without system restart
- **SC-005**: CEL authorization expressions are evaluated in under 100ms
- **SC-006**: System handles 100 concurrent token exchange requests without degradation (degradation defined as: p95 latency increase >20% OR error rate >1%)
- **SC-007**: All token exchange operations are logged for audit with sufficient detail for security review (excluding sensitive token values)
- **SC-008**: System correctly enforces UserGrant verification - 100% of requests without valid grants are rejected with access_denied

## Assumptions

- The Upstream OAuth2 Server is a trusted identity provider already integrated with the system
- Both subject_token and client_assertion JWTs use RS256 or ES256 algorithms with keys available via JWKS endpoint
- The Upstream OAuth2 Server's JWKS endpoint is reliably available
- Third-party services store refresh_tokens alongside access_tokens (established in 008-thirdparty-oauth2-sessions)
- Privileged clients are pre-registered and can obtain valid client_assertion JWTs from the Upstream OAuth2 Server
- Resource URIs are globally unique and consistently used by privileged clients (no ambiguity in resource-to-service mapping)
- The subject_token contains both the user principal (typically `sub` claim) and agent identifier (typically `azp` claim), both extractable via configurable CEL expressions
- The client_assertion `sub` claim contains the privileged client identifier for authorization and audit purposes
- An existing `/oauth2/token` endpoint exists or will be created to handle multiple grant types

## Out of Scope

- OPA (Open Policy Agent) integration for authorization (reserved for future feature)
- Actor token support (RFC 8693 actor_token parameter) - may be added in future iteration
- Token introspection endpoint (RFC 7662)
- Token revocation propagation to third-party services
- Multi-tenant configurations with different upstream OAuth2 servers
- Non-token-exchange grant types on `/oauth2/token` (proxy passthrough behavior)
- Rate limiting per privileged client (deferred to future iteration)
