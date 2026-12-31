# ExtProc Token Exchange Service — `internal/extproc/`

All repository paths in this file are relative to the repository root.
Read source files before changes. Tree entries use the repository-root path at the start of each tree.

This standalone process starts in `cmd/extproc-token-exchange/`.
Its only broker-domain dependency is the shared matcher permitted by `adrs/035-shared-tool-pattern-matching.md`.

---

## Package Map

```
internal/extproc/
  config/
    config.go       gRPC, OAuth2, cache, circuit-breaker, OPA, approval, session, and telemetry schema
    loader.go       Viper load, environment expansion, defaults, and Cobra flags
    validate.go     Base, authorization, approval, session, and telemetry validation

  authorization/
    authorizer.go   `Authorizer` and `OPAAuthorizer`
    input.go        OPAInput map alias and ContextInput type
    input_builder.go InputBuilder: converts headers once, builds body-bearing OPA inputs
    parser.go        ParseMCPMessage: validates decoded JSON-RPC 2.0 messages
    decision.go      `OPADecision` and result extraction
    doc.go           Package documentation

  assessment/
    assessor.go      One assessment attempt: lookup, context, model request, telemetry
    listing.go, store.go  `tools/list` parsing and the in-memory definitions for each partition and server
    context.go       The document that the decision model receives
    client.go        One decision request: deadline, credential file, `traceparent` only, response limit
    answers.go       Validation of each answer and of the status
    policy_function.go  The OPA function `aib.assessment()`
    conditions.go, rules.go  Conditions for automatic approval and the outcome of an assessed call
    telemetry.go     Bounded statuses, outcomes, and instruments; no names, contents, or credentials

  approval/
    cache.go         Approval cache, matching, reservations, and eviction
    client.go        Broker approval API client
    gate.go          Approval-gate request decision
    syncer.go        ETag long-poll synchronization
    precedence.go    ExtProc candidate ranking and selection

  grantcontext/
    discovery.go     AuthZEN PDP metadata discovery and exact identifier verification
    client.go        Access Evaluation client: typed permit decoding, max-age, deadline
    context.go       Typed permit context validation (unknown members dropped)
    resolver.go      Permit-only cache with singleflight, no stale fallback
    telemetry.go     Bounded resolution outcomes; no credentials, context, URLs or causes
    setup.go         NewPermitResolverFromConfig: production composition shared by root.go and E2E

  httpclient/
    httpclient.go    Traced outbound HTTP client construction

  server/
    server.go       ExtProc gRPC request processing, OPA, and approval-gate integration
    assessment.go   Assessed-call path and observation of `tools/list` responses
    exchanger.go    RFC 8693 exchange, cache, singleflight, stale fallback, and refresh
    circuit_breaker.go  Broker-failure circuit breaker
    *_test.go       Unit, cancellation, cache, security, circuit-breaker, and TLS coverage
```

The files outside this tree contain the entry point and wiring:

```
cmd/extproc-token-exchange/
  main.go       Cobra `Execute` call
  root.go       Configuration, telemetry bridge, logging, service wiring, and gRPC lifecycle
```

ExtProc E2E tests use a separate Ginkgo suite:

```
tests/e2e/extproc/
  extproc_suite_test.go  Separate suite entry point
  bootstrap/             ExtProc startup wrappers
  fixtures/, helpers/    Deterministic data and gRPC support
  *_test.go              Token exchange, OPA, agentgateway, and telemetry scenarios
```

Some agentgateway scenarios use Docker and `Ordered` to share the expensive container.

---

## Key Types and Interfaces

### `internal/extproc/config`

| Type | Purpose |
|---|---|
| `Config` | gRPC, OAuth2, cache, log, circuit breaker, OPA, approval, session, and telemetry configuration |
| `AuthorizationConfig` | OPA enabled flag, policy, default decision, timeout, and body limit |
| `AssessmentConfig` | Assessment mode, decision endpoint, model, credential file, limits, organization values, and questions |
| `PolicyConfig` | Local Rego or OPA configuration file, package, and decision |
| `ToolApprovalsConfig` | Approval gate enable flag, broker URL, long-poll timeout, idle TTL, request timeout, and maximum staleness |
| `SessionsConfig` | Agent-session extraction configuration |
| `GRPCConfig` | `Bind`, `Port`, `MaxConcurrentStreams` |
| `OAuth2Config` | Token endpoint, issuer, client credentials, scopes, assertion type, timeout, and TLS |
| `TLSConfig` | `InsecureSkipVerify`, `CaBundlePath`, `AllowHTTP` |
| `CacheConfig` | `DefaultTTL`, `MaxTTL` |
| `CircuitBreakerConfig` | `Enabled`, `MaxFailures`, `ResetTimeout` |
| `LogConfig` | `Level`, `Format` |
| `TelemetryConfig` | OpenTelemetry service, signals, and exporter configuration |

**Loading pipeline** (`internal/extproc/config/loader.go`):

1. Viper uses `internal/configutil` for `::` structural paths and the `EXTPROC_` prefix. Environment lookup replaces `::` and literal dots with underscores.
2. The service can load an optional YAML file through `EXTPROC_CONFIG_PATH`.
3. Explicit Cobra flags use `RegisterFlags()` and `bindFlags()`. They have the highest precedence.
4. `expandEnvVars()` expands `${VAR}` in supported string fields and exporter header values.
5. `Validate()` fails early. It collects all errors.

### `internal/extproc/authorization`

| Type/Symbol | Purpose |
|---|---|
| `Authorizer` interface | Port: `Evaluate(ctx, input OPAInput) (*OPADecision, error)` + `Stop(ctx)` |
| `OPAAuthorizer` struct | Production `Authorizer`. It has two backends: PreparedEvalQuery (path) or sdk.OPA (config_file) |
| `NewOPAAuthorizer(cfg, logger)` | Path mode compiles Rego at startup. Config-file mode denies access until the bundle is ready. |
| `OPAInput` map alias | OPA document from the opa-envoy-plugin-compatible base, with top-level `type`, `mcp`, and `context` keys |
| `mcp` input object | Map of decoded MCP fields and agentgateway target-server metadata. Omit fields irrelevant to the request type |
| `ContextInput` struct | Authorization context fields, including `granted_permission_sets_available` and `granted_permission_sets` (token-bound in disabled mode, permit-derived in enabled mode) |
| `OPADecision` struct | Policy output: `Action string` (`"allow"`, `"deny"`, or `"approval_required"`), `Reasons []string`, optional `ApprovalContext` |
| `ParseDecision(map[string]any)` | Fail-closed extraction. `ciba_required` remains deny |
| `NewInputBuilder(protocol, headers, targetServerName, contextInput)` | Converts Envoy-compatible headers once. `Build(body, parsed)` derives independent policy inputs for standalone and batch elements |
| `ParseMCPMessage(value)` | Validates one decoded JSON-RPC 2.0 message → `*MCPMessage` |
| `BuildOPAInputHeadersOnly(protocol, headers, targetServerName)` | Constructs the separate header-only policy input |
| `BuildOPAInputHeadersOnlyWithContext(..., ContextInput)` | Header-only input with a supplied (enabled delegation) context |
| `AgentContext`, `ResourceContext`, `GrantContext`, `PermissionSetContext`, `ServiceContext`, `CapabilityContext` | Enabled-mode `input.context` members `agent`, `resource`, `grant`, `permission_sets`, `granted_capabilities`; `principal` is a string. All `omitempty`; nested `canonical_id`/`valid_until` omitted when unset, except `CapabilityContext.canonical_id`, which is always set; scope and service arrays always arrays |

### `internal/extproc/server`

| Type/Symbol | Purpose |
|---|---|
| `Exchanger` interface | Port: `Exchange(ctx, subjectToken, resourceURI string) (ExchangeResult, error)`, `ExchangeBound(ctx, subjectToken, resourceURI, observed *ExchangeResult, ExchangeResultBinding)` + `Shutdown()` |
| `ExchangeResultBinding` | Human permit: principal, agent UUID, sorted, de-duplicated resource scopes and parsed grant-update instant. Agent permit: subject category, agent UUID, scopes and Grant Revision `(GrantID, Version)`, no principal. Exchange identities must match; an absent category from an older broker compares as `human` |
| `ApprovalGate` interface | Port: `Evaluate(context.Context, approval.Invocation) approval.Outcome` |
| `AssessmentGate` interface | Port for assessed calls: `Find` (before the model request), `Denial` (before an automatic forward), `Apply` (approval path). `approval.Gate` implements it and `ApprovalGate` |
| `PermitResolver` interface | Port: `Resolve(ctx, subjectToken, resourceURI) (grantcontext.Result, hit bool, error)` + `Shutdown()` (ADR 048) |
| `Server` struct | Implements `ExternalProcessorServer`. Fields: `cfg`, `exchanger`, `authorizer`, `approvalGate`, optional `grantContextResolver`, `logger` |
| `NewServer(cfg, exchanger, logger)` | Constructor with OPA and approval handling disabled |
| `NewServerWithAuthorizer(cfg, exchanger, authorizer, logger)` | Constructor with OPA enabled |
| `NewServerWithApprovalGate(cfg, exchanger, authorizer, gate, logger)` | Constructor with OPA and approval handling enabled |
| `TokenExchanger` struct | Concrete `Exchanger` implementation |
| `NewTokenExchanger(cfg, logger)` | At startup, it gets a client assertion. It fails early and creates a background goroutine. |
| `ErrAssertionExpired` | Sentinel error. The caller returns 503. |
| `tokenCacheKey` struct | Map key for the token cache: `{subjectToken, resourceURI}`. The struct prevents separator injection. |
| `cachedToken` | Token, permission-set snapshot, broker identity, error state, expiry, and fixed stale deadline |
| `assertionState` | `value`, `issuedAt`, `expiresAt`. The service atomically swaps it through `atomic.Pointer[assertionState]`. |

---

## Architecture and Security

Read `ARCHITECTURE.md` and `.specify/memory/constitution.md` before boundary changes.

### Standalone boundary

- Do not import broker ports or adapters from `internal/extproc/`.
- Import only `internal/domain/approval/toolpattern` from the broker domain, as permitted by `adrs/035-shared-tool-pattern-matching.md`.
- Keep approval precedence selection in `internal/extproc/approval/`.
- Keep telemetry composition in `cmd/extproc-token-exchange/root.go`, including `mapTelemetryConfig`.

`adrs/027-extproc-telemetry-shared-dependency.md` permits the command layer to import `internal/ports` and `internal/adapters/telemetry`.

### Service boundaries

`Exchanger` and `ApprovalGate` live in `internal/extproc/server/server.go`.
`Authorizer` lives in `internal/extproc/authorization/authorizer.go`.
`PermitResolver` lives in `internal/extproc/server/grant_context.go`.

- Inject `TokenExchanger`, `OPAAuthorizer`, and `approval.Gate` through these interfaces.
- Set `PermitResolver` (ADR 048) with `Server.WithPermitResolver` only when `grant_context.enabled`.
  Its production implementation is `grantcontext.PermitResolver` from `grantcontext.NewPermitResolverFromConfig`.
  With it disabled, the request paths and OPA input are unchanged byte for byte.
- Keep the typed interface fields on `Server`. Do not add an adapter layer or map-based indirection.
- Use mock or stub implementations for these interfaces in tests.
- Use `tests/e2e/extproc/bootstrap/` for startup and readiness coverage.

### Metadata-only exchange input

`adrs/036-extproc-metadata-token-exchange-input.md` governs this boundary.
Feature 043 supersedes older raw-header descriptions, including those in Feature 015.

- Read exchange inputs only from the flat `aib.tokenexchange` dynamic-metadata namespace.
- Use `extractTokenExchangeInput()` in both header paths.
- Validate `subject_token` before `resource_uri`, before protocol checks, transport checks, or OPA evaluation.
- Require string values for both fields.
- Reject blank subject tokens and case-insensitive `Bearer ` prefixes.
- Require a nonblank, absolute HTTP or HTTPS resource URI with a host.
- Pass accepted values to `Exchanger.Exchange` without modification.
- Return fixed 503 `invalid_subject_token` or `invalid_resource` responses for invalid metadata.
- Do not restore raw-header fallback, resource construction, dual-source precedence, or a configuration toggle.
- Do not expose subject credentials or rejected resource URIs in diagnostics.
- Treat the optional `resource_metadata_url` field in the same namespace as advisory challenge input only (Feature 055). Validate it only when building a 403 `insufficient_scope` challenge, and append it after the broker's service `scope` as `resource_metadata`. Omit invalid values and log `challenge_metadata_invalid` without the value. It never affects exchange, caching, or OPA input. In grant-context mode, a body-path denial adds the challenge only when the concurrent exchange returns a matching `access_denied` with the same consent URL and a valid `scope` (`adrs/20261122-103452-virtual-service-scopes-revision-2.md`).

Agentgateway must apply strict `jwtAuth` before ExtProc, with `preserveToken: false`.
The metadata producer can project the validated token through `jwt.rawToken.unredacted()`.
Headers remain inputs for OPA and transport checks, not token exchange.

### OPA processing

Read `adrs/028-opa-extproc-authorization.md` for the two policy backends and the default-off rationale.
Broker token exchange and CEL authorization remain active when OPA is disabled.

- If OPA is disabled, exchange during `RequestHeaders` without body buffering.
- If OPA is enabled, exchange body-bearing requests during `RequestHeaders`.
- Evaluate those bodies during `RequestBody`.
- For header-only requests, evaluate OPA before exchange.
- Keep GET as the only header-only MCP transport. Reject unsupported MCP methods with 405.
- Deny evaluation errors, timeouts, undefined results, and unsupported actions.

```text
Body-bearing requests:
RequestHeaders → validate subject metadata → validate resource metadata
               → protocol and transport checks → exchange
               → Authorization mutation + BUFFERED body
RequestBody    → decode once → InputBuilder.Build → OPA
               → allow: echo body
               → deny: 403 access_denied
               → approval_required: standalone tool-call gate

Header-only requests:
RequestHeaders → validate subject metadata → validate resource metadata
               → protocol and transport checks → header-only OPA input
               → allow: exchange + Authorization mutation
               → deny: 403 access_denied
```

`InputBuilder.Build` uses `ParseMCPMessage` for protocol `mcp`.
It produces `mcp_tool_call` for `tools/call`, or `mcp_method` for other methods.
Other protocols produce `type="unknown"` with the raw body in `input.attributes.request.http.body`.
Local policy paths use `rego.PreparedEvalQuery`. OPA configuration files use the bundle-aware SDK.

Deny a request if an evaluation has an error, a timeout, or an undefined result.
The stop of an evaluation at `aib.assessment()` is not an error, and this rule does not change for it.

### Decision model assessment

`adrs/20261124-212043-decision-model-assessment.md` governs this path. Read
`specs/20261123-194542-decision-model-tool-approvals/contracts/` before a change.

```text
tools/list     → OPA allow → forward → observe response headers, body, and trailers
               → store definitions (when the SSE response event ends, or at stream end for JSON)
tools/call     → OPA, and the policy calls aib.assessment() → stop, no decision
               → approval gate finds an existing decision? use it, and evaluate with not_required
               → one model request → permit deadline → OPA with the assessment
               → rules: forward | approval gate | 403
```

- A policy calls `aib.assessment()` in one rule and reads that rule everywhere else. It needs no rule that starts an assessment.
- Bind the assessment to one evaluation through its context. Do not add it to `OPAInput`.
- Keep a call for a person, or deny it, for each failure. Only the conditions of `automaticApproval` can give an automatic approval, and a policy cannot disable one.
- Return each response chunk unchanged. An observed listing must not delay or change the response of the client.
- Do not put a tool name, an argument, definition text, question text, or a principal into a signal of this package.
- Do not keep the context or the model response after the call.
- Connect the parts only in `cmd/extproc-token-exchange/root.go` with `Server.WithAssessment`. The gRPC receive limit there must hold a listing of `max_listing_bytes`.

### Grant context

With `grant_context.enabled`, `adrs/048-authzen-delegation-pip.md` supersedes ADR 028's ordering and input.

```text
Body-bearing:  RequestHeaders → metadata/protocol/transport checks
               → Exchanger.Exchange ∥ PermitResolver.Resolve (wait for both)
               → denial 403 (error_uri; + insufficient_scope challenge when the exchange names the service) > resolution error 503 > exchange error > buffer body
RequestBody    → now < Deadline? else 503 → OPA with permit-derived context (each batch element re-checks)
Header-only:   → PermitResolver.Resolve → denial 403 / error 503
               → now < Deadline? else 503 → OPA → allow: Exchange
```

- Map the permit through the pure `contextInputFromGrantContext` into `principal`, `agent`, `resource`, `grant`, `permission_sets`, `granted_capabilities`, permit-derived `granted_permission_sets`, and `granted_permission_sets_available: true`. Only this function sets `granted_capabilities`; disabled-mode input never carries it and stays byte-identical (`adrs/20261127-190555-capability-model.md`).
- Treat the permit member `granted_capabilities` as required. `parsePermitContext` rejects a permit whose list is absent, null or empty, or whose entries are null, lack a non-empty `id` or `canonical_id`, repeat either, or are not sorted bytewise by `canonical_id`. Rejection uses the malformed-permit path: terminal 503, no cache entry. Unknown members inside an entry are dropped. The member changes neither the permit cache key nor `ExchangeResultBinding`. Upgrade the broker before ExtProc.
- Use `input.context.permission_sets` as canonical for new enabled policies, and `input.context.resource.scopes` for the effective ceiling. Both compatibility field names remain supported, with permit-derived values in enabled mode; no OPA removal or deprecation is authorized. Issue #441 tracks future separately approved, versioned removal, availability replacement and migration (ADR 048 §5).
- Leave `agent_session_id` unchanged. The approval gate uses exchange response identity under ADR 036 in both modes. Enabled mode requires exchange principal/agent UUID to match the permit; mismatch or absence returns terminal API-7 503 before approval or forwarding, without an identity-repair retry.
- After body-path precedence and before buffering/mutation, call `ExchangeBound` with the observed exchange result. Header-only passes no observed result and uses the evaluated permit after allow.
- Enabled mode only: every successful result has an opaque handle and shared binding cell. The claim, compare, mismatch retry and conflict sequence is canonical in `adrs/048-authzen-delegation-pip.md` §10 and `specs/054-authzen-delegation-pip/contracts/extproc-grant-context.md` §3.1. Never rebind or compare credential bytes.
- Disabled mode, cache key/TTL and five-second cooldown remain unchanged.
- Keep the permit cache independent of the token cache. Never cache denials or errors, and never fall back to a stale permit.
- Retain the original permit in header-only request state. The deadline re-check points and the approval-gate exception are canonical in the same contract §3.1 and ADR 048 §10.
- Permit scope arrays may be empty, but each element must be a JSON string.
  Preserve null detection in the wire decoder: Go's `encoding/json` otherwise turns a null `[]string` element into an empty string.
  Reject malformed permits as `invalid_response` before policy or caching.

### Approval gate and cache

Read `adrs/036-extproc-approval-cache-and-gate.md` and the Feature 026 contracts before approval changes.

- Gate only standalone MCP tool calls after `approval_required`. Deny approval-required batches and `ciba_required`.
- Scope approval records only with broker exchange `principal` and `agent_id`. Enabled grant context checks their equality with permit identities; it never overrides them. Do not parse tokens for identity.
- Keep approvals outside OPA. In disabled mode, OPA permission sets come from the exchange snapshot; enabled mode derives them from the permit.
- Keep configured `context.agent_session_id` separate from fixed MCP `mcp.session_id`.
- Replace full snapshots on `200`. Refresh confirmation time on `304`.
- Keep one long-poll loop per instance, with active session IDs.
- Enforce `tool_approvals.max_staleness` and reject older targeted ETags.
- Require a successful authoritative read before approval creation after a cache miss. A held match that no longer applies is not a confirmed miss, thus `Gate.Apply` reads again.
- Let a stored approval cover only calls whose argument names the user reviewed (`adrs/20261227-072128-approval-covers-reviewed-arguments.md`).
- Before an automatic forward, `Gate.Denial` finds a permanent denial of the tool and a denial of the identical call. Stale state is unknown, never the absence of a denial (`adrs/20261124-212043-decision-model-assessment.md`).
- Deny a batch if the policy asked for the assessment of a tool call in it and returned `allow`, apart from the modes `disabled` and `shadow`.
- Deny failed or malformed reads. Do not treat them as confirmed misses.
- Reserve `once` approvals locally. Forward only after the consume endpoint returns `200`.
- Release reservations on consume failure.
- Preserve broker-supplied URLs, decision telemetry, and synchronization-age telemetry.

`specs/026-extproc-approval-sync/contracts/broker-approval-client.md` defines credentials, statuses, timestamps, and snapshot handling.
It excludes browser-only `GET /api/approvals/{id}` and cross-replica at-most-once guarantees.
`adrs/018-approval-endpoint-auth-boundaries.md` defines the endpoint-specific authentication.
The shared client in `internal/extproc/httpclient/httpclient.go` rejects redirects.

### Configuration and startup

`adrs/011-extproc-standalone-binary.md` authorizes the separate Viper/Cobra schema and `EXTPROC_` prefix.
Constitution Principle VII scopes configuration to its deployable application.

- Load configuration once with `LoadWithCommand()` in `cmd/extproc-token-exchange/root.go`.
- Pass the loaded `*Config` to consumers. Do not read configuration elsewhere.
- Preserve precedence: explicit CLI flags, environment variables, YAML, then defaults.
- Keep schema and startup validation in `internal/extproc/config/`.
- Deliver ExtProc configuration through its own deployment artifact, not the broker Helm ConfigMap or Deployment.

`NewTokenExchanger()` gets the initial client assertion synchronously and fails startup on error.
`httpclient.New()` reads and parses the CA bundle at construction.
Approval bootstrap differs: an unavailable approval endpoint leaves an empty cache and logs a warning.
Request-time approval checks still fail closed.
Read `internal/extproc/config/validate.go` for current validation rules rather than a fixed rule count.

### Token cache and assertion refresh

- Keep the struct cache key `{subjectToken, resourceURI}`, `sync.RWMutex`, and `singleflight`.
- Bound the TTL from `expires_in` or `cache.default_ttl` by `cache.max_ttl`.
- Keep token-bound permission sets and broker identity in the same cache window.
- Keep bounded stale-token fallback separate from approval freshness rules.
- Do not extend the fixed `staleUntil` deadline after transient failures.
- Remove the cached token on an `access_denied` broker answer without a recovery URL, so a later transient failure cannot fall back to refused access. Keep it on other rejections, such as a refused gateway assertion.

- Only absent or null `expires_in` uses `cache.default_ttl`. Explicit nonpositive lifetime is not cached or available for outage fallback.
- Positive lifetime uses a fresh-cache margin of `max(10s, 10% of lifetime)`, limited to half the lifetime. There is no one-second minimum. `cache.max_ttl` caps all cache use.
- Transient broker errors can serve a previously cached token until reported lifetime plus 5 seconds, within `cache.max_ttl`. This can exceed reported token expiry. The fresh-cache margin does not guarantee validity in transit.

`adrs/012-extproc-in-memory-token-cache.md` governs token caching.
The exchanger stores assertion state through `atomic.Pointer[assertionState]` for lock-free reads.
Assertion refresh runs every `min(max(DefaultTTL/2, 1s), 30s)`.
Cache eviction runs every `max(DefaultTTL/2, 1s)`.
Refresh starts when remaining lifetime is less than `max(20% of total lifetime, 30s)`.
Empty or blank scopes request `openid`.
A refresh error is logged. The prior assertion remains until expiry.
An absent or expired assertion returns `ErrAssertionExpired`, which signals 503 to Envoy.

### Body and trailer responses

Return the correct Envoy response type for each phase.
Keep `StreamedBodyResponse` for request and response body pass-through.

## Logging

Read `coding-standards/LOGGING.md` before changes.
Get the logger with `loggerFromContext`, and log exchange outcomes with `logDiagnostic`.
Log a principal only under a reserved key (`principal`, `operator_principal`, `actor`).
The shared telemetry handler applies the principal policy.

For spans and metrics, read `coding-standards/OPENTELEMETRY.md`.
Use the `extproc` scope.
Record exchange diagnostics on spans and metrics only through the bounded `token_exchange.*` attributes.
Set a principal on a span only under a key that ends in `.principal`.
The span pipeline from `telemetry.NewProvider` applies the principal policy.

## Testing Conventions (this subtree)

- **Framework**: Use stdlib `testing` with `testify`.
  Use `require` for preconditions and `assert` for checks.
- **Package**: Use the existing package convention. External-package tests cover public behavior.
  Same-package tests also cover approval internals and unexported helpers.
- **Mocking**: Use hand-written mocks for `Exchanger`, `Authorizer`, and `ApprovalGate`.
  Use `httptest.NewServer` for broker endpoints.
- **Configuration helpers**: Call `extprocconfig.LoadFromViper(v)` with a configured `*viper.Viper`.
  Create the instance with `configutil.NewViper()` before you populate it. Use `configutil.Key()` for structural addresses.
  This prevents environment pollution.
- **No Ginkgo here**: Use standard `t.Run` or table-driven subtests.
  Use Ginkgo/Gomega only in `tests/e2e/extproc/`.
- **Race detector**: Do `go test -race` for ExtProc changes.
- **Commands**: Run `just extproc-test` for unit tests with the race detector.
  Run `just test-e2e-extproc` for the ExtProc Ginkgo suite.

---

## Configuration Reference (selected defaults)

Read `internal/extproc/config/config.go` and `internal/extproc/config/loader.go` for the complete schema and defaults.

| Key | Default | Notes |
|---|---|---|
| `grpc.bind` | `0.0.0.0` | |
| `grpc.port` | `50051` | |
| `grpc.max_concurrent_streams` | `100` | |
| `oauth2.token_endpoint` | _(required)_ | RFC 8693 exchange endpoint |
| `oauth2.issuer` | _(required)_ | Derives the client-credentials endpoint if no override exists |
| `oauth2.client_id` | _(required)_ | |
| `oauth2.client_secret` | _(required)_ | The service never logs it |
| `oauth2.client_credentials_scopes` | `[]` | Requests `openid` when empty or blank |
| `oauth2.client_assertion_type` | `id_token` | `id_token` or `access_token` |
| `oauth2.exchange_timeout` | `5s` | |
| `oauth2.tls.insecure_skip_verify` | `false` | Development only |
| `oauth2.tls.allow_http` | `false` | Development only |
| `cache.default_ttl` | `5m` | |
| `cache.max_ttl` | `1h` | |
| `circuit_breaker.enabled` | `true` | |
| `circuit_breaker.max_failures` | `5` | |
| `circuit_breaker.reset_timeout` | `30s` | |
| `authorization.enabled` | `false` | Requires one policy source when enabled |
| `authorization.default_decision` | `deny` | Must remain fail-closed |
| `authorization.evaluation_timeout` | `100ms` | |
| `authorization.max_body_size` | `1048576` | Bytes |
| `authorization.assessment.mode` | `disabled` | `shadow`, `guidance`, and `auto_approve` require `authorization.enabled` and `tool_approvals.enabled` |
| `authorization.assessment.endpoint`, `.model` | `""` | Required in an enabled mode |
| `authorization.assessment.credential_file` | `""` | Read for each model request |
| `authorization.assessment.request_timeout` | `500ms` | At most `2s` |
| `authorization.assessment.max_context_bytes` | `16384` | 1 KiB to 256 KiB |
| `authorization.assessment.max_listing_bytes` | `1048576` | 1 KiB to 8 MiB |
| `authorization.assessment.organization.*` | _(empty)_ | `name`, `description`, and `internal_domains` are required in an enabled mode |
| `authorization.assessment.questions` | Default question set | YAML only. A list replaces the full set |
| `tool_approvals.enabled` | `false` | Requires `authorization.enabled` when true |
| `tool_approvals.url` | `""` | Required when approval handling is enabled |
| `tool_approvals.long_poll_timeout_seconds` | `30` | Must be 1–120 when approval handling is enabled |
| `tool_approvals.approval_cache_idle_ttl` | `5m` | Must be positive when approval handling is enabled |
| `tool_approvals.request_timeout` | `5s` | Must be positive when approval handling is enabled |
| `tool_approvals.max_staleness` | `60s` | Freshness bound for approval-cache matches |
| `sessions.extraction.http_header` | `Mcp-Session-Id` | Must be a valid, non-empty HTTP field name |
| `grant_context.enabled` | `false` | Requires `authorization.enabled` when true |
| `grant_context.policy_decision_point` | `""` | Defaults to the origin of `oauth2.token_endpoint`; set explicitly for a path-prefixed broker |
| `grant_context.request_timeout` | `5s` | Discovery and evaluation timeout; must be positive |
| `grant_context.max_staleness` | `60s` | Upper bound on permit reuse; must be positive |
| `telemetry.enabled` | `false` | |
| `telemetry.service_name` | `extproc-token-exchange` | |
| `telemetry.exporter.protocol` | `grpc` | |
| `telemetry.exporter.endpoint` | _(required when enabled)_ | |

Use `examples/config/extproc-token-exchange.yaml` for base token-exchange configuration.
Use `examples/config/extproc-opa-authorization.yaml` for OPA.
Use `examples/config/extproc-telemetry.yaml` for OpenTelemetry.
Use `examples/config/extproc-tool-approvals.yaml` for approval gating.
Use `examples/config/extproc-grant-context.yaml` for broker grant context.
Use `examples/config/extproc-tool-assessment.yaml` and `examples/config/assessment-policy.rego` for the decision model assessment.

## Docker Compose

`docker-compose.yml` mounts `configs/config.extproc.docker.yaml` at the container path `/app/config.yaml`.
It sets `EXTPROC_CONFIG_PATH=/app/config.yaml`.
`agentgateway` connects to `extproc-token-exchange:50051` on the internal Compose network.

---

## Spec and Design Documents

| Document | Path |
|---|---|
| Feature spec | `specs/015-extproc-token-exchange/spec.md` |
| Implementation plan | `specs/015-extproc-token-exchange/plan.md` |
| Data model | `specs/015-extproc-token-exchange/data-model.md` |
| gRPC contract | `specs/015-extproc-token-exchange/contracts/extproc-grpc.md` |
| Configuration schema | `specs/015-extproc-token-exchange/contracts/configuration.md` |
| Docker Compose integration | `specs/015-extproc-token-exchange/contracts/docker-compose.md` |
| Quickstart | `specs/015-extproc-token-exchange/quickstart.md` |
| Baseline tasks | `specs/015-extproc-token-exchange/tasks.md` |
| Approval specification, design, and tasks | `specs/026-extproc-approval-sync/spec.md`, `specs/026-extproc-approval-sync/plan.md`, `specs/026-extproc-approval-sync/tasks.md` |
| Approval HTTP and OPA contracts | `specs/026-extproc-approval-sync/contracts/broker-approval-client.md`, `specs/026-extproc-approval-sync/contracts/opa-input-approval.md` |
| Approval configuration and API additions | `specs/026-extproc-approval-sync/contracts/extproc-approval-config.yaml`, `specs/026-extproc-approval-sync/contracts/broker-api-changes.yaml` |
| Metadata specification, design, and tasks | `specs/043-extproc-metadata-input/spec.md`, `specs/043-extproc-metadata-input/plan.md`, `specs/043-extproc-metadata-input/tasks.md` |
| Metadata wire contract | `specs/043-extproc-metadata-input/contracts/extproc-metadata-input.md` |
| Broker OpenAPI | `api/enduser/openapi.yaml` |
| Operator guides | `docs/guides/token-exchange-gateway.md`, `docs/configuration.md` |

Use the current approval contracts for snapshot semantics.
Older Feature 026 narrative still describes deltas and the former `internal/toolpattern` location.
The accepted ADRs `adrs/035-shared-tool-pattern-matching.md` and `adrs/036-extproc-approval-cache-and-gate.md`, together with the contracts and current source, define the current behavior.
