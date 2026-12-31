# Research: Broker-signed assertions for `jwt_bearer` and the `client_credentials` kind

**Feature**: `specs/20261223-194058-signed-assertions-client-credentials` (issue #475, step 5 of #478)
**Date**: 2026-12-23

The Technical Context of [plan.md](plan.md) has no open NEEDS CLARIFICATION. Each entry records one design choice with the code or decision it rests on. "Step 1" means ADR `20261125-154231-service-accounts-stored-jwt`, "Step 2" ADR `20261211-130600-agent-self-grants-and-service-account-links`, "Step 3" ADR `20261218-132438-agent-subject-token-exchange`.

## R1 — Where the new code sits

- **Decision**: No new package and no new port for the outbound call.
  - Kinds, formats, credential validation, key parsing, summaries and the credential documents join `internal/domain/model` (`service_account.go`, `service_account_credential.go`, new `service_account_key.go`).
  - Token requests, assertion signing and the two sources join `internal/domain/oauth2session`.
  - The admin workflow stays in `thirdparty.ServiceAccountService`.
- **Rationale**: Step 1 decision 1 puts the entity in the third-party service context and creates no `domain/X/`. Step 3 research R7 puts the session and the Token Source in `oauth2session`. `internal/domain/AGENTS.md` limits `net/http` in the domain to `oauth2session`, `storage` and `oauth2server`; the broker's existing calls to provider token endpoints (`exchangeCodeWithRetry`, `refreshOnce`) are in `oauth2session` and hold a `*http.Client`. The new call follows them (AGENTS.md "Match surrounding style", "Extend, do not duplicate").
- **Alternatives considered**: A driven port `ports.TokenEndpointClient` with an HTTP adapter (rejected: the classification of FR-027 is domain logic, the port would be a thin `PostForm`, and it would be a second pattern beside the existing calls; moving the existing calls behind a port is unrelated refactoring). A new `domain/serviceaccounttoken` package (rejected: not an independent bounded context, Principle VI).

## R2 — Kind and format matrix

- **Decision**: `model.ServiceAccountKind` gains `client_credentials`. `model.CredentialFormat` gains `private_key`, `google_service_account_json`, `client_secret` and `private_key_jwt`. One function, `ServiceAccountKind.AcceptsFormat(format)`, holds the matrix. `ValidateServiceAccountCredential` receives the kind and refuses a format of the other kind.
- **Rationale**: FR-002 and the maintainer answer of 2026-12-23: `format` discriminates, `kind` selects the accepted formats. Today the validator does not receive the kind (`service_account_credential.go:168`); with two kinds it must.
- **Messages**: `kind must be jwt_bearer or client_credentials`; `credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer`; `credential.format must be client_secret or private_key_jwt for kind client_credentials` (API-006). A credential without `format` gets the message of its kind.

## R3 — Private key parsing

- **Decision**: One function `model.ParseServiceAccountPrivateKey(pem) (crypto.Signer, alg, error)` in `service_account_key.go`.
  - Size limit of 16384 bytes before any parsing.
  - Exactly one PEM block, no trailing data, no `Proc-Type` or `DEK-Info` header, no block type `ENCRYPTED PRIVATE KEY`.
  - Block types: `PRIVATE KEY` (`x509.ParsePKCS8PrivateKey`), `RSA PRIVATE KEY` (`x509.ParsePKCS1PrivateKey`), `EC PRIVATE KEY` (`x509.ParseECPrivateKey`).
  - Accepted results: `*rsa.PrivateKey` with a modulus of at least 2048 bits and a passing `Validate()`, which gives `RS256`; `*ecdsa.PrivateKey` on `elliptic.P256()`, which gives `ES256`. Everything else is refused.
  - Library errors are discarded; each failure maps to one constant reason.
- **Rationale**: FR-005, SR-004, the spec assumption on PKCS#8, PKCS#1 and SEC1. The repository has no shared parser: `cimdES256PrivateKeyFromPEM` and `keylifecycle.PublicKeyFromPEM` are PKCS#8 and ES256 only and belong to broker-owned keys (ADR `037-cimd-client-authentication-key-domain`). Go `crypto/x509` is the vetted library (Principle III).
- **Algorithm rule**: the algorithm follows from the key type. A stated `algorithm` (format `private_key`) must equal it. `private_key_jwt` and the Google format state none; a Google key must be RSA.
- **Alternatives considered**: `jwk.ParseKey` with PEM support from jwx (rejected: it accepts more key types and gives less control over the single-block and encrypted-PEM rules).

## R4 — Key fingerprint

- **Decision**: `model.KeyFingerprint(pub crypto.PublicKey)` returns `SHA256:` and the unpadded standard base64 SHA-256 digest of the DER `SubjectPublicKeyInfo` (`x509.MarshalPKIXPublicKey`, `crypto/sha256`). It has the same text form as the stored-JWT fingerprint, so the wire pattern `^SHA256:[A-Za-z0-9+/]{43}$` does not change.
- **Rationale**: FR-012: from the public key only, equal for equal keys, changed by a key change. The SPKI form is independent of the PEM encoding the administrator submitted, so the same key in PKCS#1 and PKCS#8 gives the same fingerprint.
- **Alternatives considered**: RFC 7638 JWK thumbprint, as `signing_key_service.go` logs (rejected: another text form on the same member). A digest of the PEM text (rejected: differs per encoding and is a digest of secret material).
- **Client secret**: no fingerprint and no derived value (FR-012).

## R5 — Google key file

- **Decision**: `model.ParseGoogleServiceAccountKey` stays the check of spec 018 and its result gains `PrivateKeyID` (from the `PrivateKeyID` that `google.JWTConfigFromJSON` already returns). The service-account validator calls it, discards its error text, and reports one constant message for a failed spec 018 check. It then requires a non-empty `private_key_id`, parses `private_key` with R3 and requires RSA, and applies the URL rule of R6 to `token_uri`.
- **Rationale**: FR-006 and the clarification "the checks of spec 018 and in addition the key checks of this feature". The parser's errors wrap a library error (`google_service_account.go:65`); FR-008 forbids returning them, so the caller maps them. Reuse avoids a second parser for the same file.
- **Messages**: `credential.service_account_json must be at most 32768 bytes`; `credential.service_account_json must be a Google service-account key with type service_account and non-empty client_email, private_key, token_uri and client_id`; `credential.service_account_json must state a non-empty private_key_id`; `credential.service_account_json private_key must be an RSA key of at least 2048 bits`; `credential.service_account_json token_uri must be an HTTPS URL without user information or fragment`.
- **Stored form**: the JSON is stored unchanged inside the credential document and parsed again for each token request. Members this feature does not use are never interpreted.
- **Spec 018 credential**: the JSON on a service of flavor `google` is not read (clarification 1). No code path of this feature touches `client_secret_encrypted`.

## R6 — Token endpoint URL rule

- **Decision**: One function in `model`, used for `private_key.token_endpoint` and the Google `token_uri`: an absolute URL with a non-empty host, no user information and no fragment, whose scheme passes `isAllowedHTTPSScheme(url, skipHTTPSValidation)`. `ServiceAccountService` receives `security.skip_thirdparty_https_validation` from the builder, as `thirdparty.Service` does.
- **Rationale**: FR-004 asks for "the rules the broker applies to a service's token endpoint URL". That rule is `isAllowedHTTPSScheme` (`thirdparty_oauth2_provider.go:26`): HTTPS, or HTTP for loopback, or HTTP for any host under the existing flag. The host, user-information and fragment checks are the minimum that makes the value a URL a credential can be sent to (SR-007); the broker already applies them to secretless clients (`validateSecretlessClientOutboundConfiguration`).
- **No address filter**: the broker applies no SSRF filter to the token endpoint of a manually configured service, at the write or at the connection. Account token endpoints are administrator-supplied in the same way and get the same treatment. An address filter for them would be new hardening for all manual services, outside this feature.
- **`client_credentials`**: the endpoint is the service's `TokenEndpoint`. The service write validates its scheme for a manual service, but not for flavor `google`, whose `token_uri` is copied unchecked (R23). `ClientCredentialsSource` therefore applies the function of this entry to the endpoint before every request and fails with `configuration`. A discovery-backed service uses the guarded discovery client, as `tokenHTTPClient(entity)` chooses today.

## R7 — Credential documents and summaries

- **Decision**: The encrypted document stays one JSON object discriminated by `format` (Step 1 decision 4). `model.DecodeServiceAccountCredential(plaintext)` returns the document of the stated format; `DecodeSignedJWTCredential` keeps its behaviour. `model.CredentialSummary` stays one struct stored in `credential_summary`; every member except `format` becomes optional and each format fills its own set (data-model.md). `use` is written for `signed_jwt` only.
- **Rationale**: DB-001: no migration for kinds and formats. One struct keeps the repository, the list reads and the audit `LogValue` unchanged in shape; the OpenAPI `oneOf` states which members each format carries.
- **Narrowing**: `ServiceAccount.Narrowing()` is derived from `Summary.Format`: `none` for `signed_jwt`, `scope` for every other format (FR-013, API-004). An empty or unknown format, which no write produces, therefore gets the stricter reuse rule, and the source refuses it (R11). List and status reads still need no decryption.
- **Alternatives considered**: One Go type per summary behind an interface (rejected: a custom JSONB scanner and a second audit rendering for no behaviour gain).

## R8 — Rotation detection without a fingerprint

- **Decision**: `ServiceAccountService.applyUpdate` treats a submitted credential as a rotation when the summary differs. When the summaries are equal and the format has no fingerprint (`client_secret`), it decrypts the stored document and compares the secrets with `subtle.ConstantTimeCompare`. Equal secrets change nothing. A stored document that cannot be decrypted counts as different.
- **Rationale**: Step 1 decision 7: "An update that changes nothing writes nothing and keeps the ETag". Today's test is "fingerprint, format or use differs" (`service_account_service.go:266`); a client secret has no fingerprint by FR-012, so a secret rotation with the same client ID would be invisible. The service already encrypts under the service context, so the decryption adds no new dependency.
- **Alternatives considered**: Every submitted client secret is a rotation (rejected: a repeated `PUT` would raise the version and replace every agent's session each time). A keyed digest of the secret in the summary (rejected by FR-012).

## R9 — One token request for every source

- **Decision**: `oauth2session/token_request.go` holds one unexported type that sends a form `POST` to a token endpoint and returns a `ServiceAccountToken` or an `*OperationError`. Sources build the form and the client authentication; the type owns everything after that:
  - `Accept: application/json`, one attempt, no retry (spec assumption: no backoff of its own).
  - A client that returns the last response instead of following a redirect. A `3xx` is "provider response invalid".
  - The time bound of the HTTP client (`upstreamTimeout`), which also bounds the session lock (R12).
  - Success body read through a 1 MiB limit (`maxTokenResponseBytes`), error body through 64 KiB (`maxThirdpartyErrorBodyBytes`).
  - A success needs a JSON object with a non-empty `access_token` and a `token_type` equal to `Bearer` without regard to case. `expires_in` is read with the existing `lifetimeSeconds`. A stated lifetime of zero or less is "provider response invalid".
  - `refresh_token` and every other member are dropped (FR-021).
- **Rationale**: FR-021, FR-023, SR-007. `refreshOnce` has the same steps but is tied to `OperationRefresh`, to retries and to refresh rejection, where `invalid_grant` means "the user must reconnect". The new type reuses its helpers (`lifetimeSeconds`, `IsSafeOAuthErrorCode`, the two size constants) and not its control flow. The mapping of HTTP status and error code to a detail exists today in `safeTokenExchangeError` and `thirdpartyRefreshError`; Phase 0 extracts it into one function that all three callers use, and extracts the bounded read of an error body from the refresh for the new type; the code exchange leaves that read to `golang.org/x/oauth2`. Refresh keeps `invalid_grant` as `refresh_rejected` on top of the shared result.
- **HTTP clients**: `internal/app/builder.go` derives one client from `upstreamClient` with the same transport (environment proxy, system trust, tracing through `telemetryhttp.NewTransport`) and `CheckRedirect` returning `http.ErrUseLastResponse`. The existing guarded `discoveryTokenClient` already refuses redirects and is used for a `client_credentials` account on a discovery-backed service. No new configuration key (CFG-001).
- **Alternatives considered**: `golang.org/x/oauth2/jwt.Config` and `clientcredentials.Config` (rejected: RS256 only, a one-hour default assertion, no `jti`, follows redirects, and no control over response bounds, `token_type` or the error classes of FR-027).

## R10 — Signing an assertion

- **Decision**: `oauth2session/assertion.go` signs with `jwt.Sign` of `lestrrat-go/jwx/v4`, the library that `cimdclient` uses for the broker's existing client assertions. Header: `alg`, `typ: JWT`, `kid`. Claims: `iss`, optional `sub`, `aud`, `iat`, `exp = iat + 5 minutes`, `jti` (random UUID), optional `scope`. No `nbf`.
  - `private_key`: `iss`, `sub`, `aud` from the credential; no `scope` claim.
  - `google_service_account_json`: `iss` = `client_email`, no `sub`, `aud` = `token_uri`, `scope` = the effective scopes joined by one space, always RS256, `kid` = `private_key_id`.
  - `private_key_jwt`: `iss` = `sub` = `client_id`, `aud` = the service's token endpoint exactly as configured.
- **Audience form**: `aud` is serialized as one string for the two JWT-bearer formats, with the per-token option `jwt.FlattenAudience` (jwx v4 documentation, "Serialize the `aud` field as a single string"). Google documents a string. The client assertion keeps the one-element array of the existing CIMD assertions (FR-019: "the audience and lifetime rules of the broker's existing client assertions").
- **Lifetime**: five minutes, fixed (clarification 6, spec assumption).
- **Separable assertion (FR-023)**: the JWT-bearer request takes an assertion string. The source obtains it from a function value; today the only function signs with the account's key. #477 can supply a stored JWT through the same request without a change to `token_request.go`.
- **Key in memory**: the decrypted document and the PEM are held for one `Token` call; the document bytes are cleared afterwards, as `StoredJWTSource` does (SR-002).
- **Reuse of `ports.CIMDClientAssertionSigner`**: rejected. It signs with broker-owned keys from the CIMD key domain, ES256 only (ADR `037-cimd-client-authentication-key-domain`); account keys are provider-issued and stay in the account's credential.

## R11 — Sources and their dependencies

- **Decision**: The registry stays keyed by kind (FR-016).
  - `JWTBearerSource` replaces `StoredJWTSource` as the `jwt_bearer` entry. It decrypts and decodes the document once, fails with `ErrServiceAccountDecryption` when the document's format differs from the summary's or does not belong to the account's kind (the summary selects the reuse rule, the document the request), and dispatches on its format: `signed_jwt` goes to the unchanged `StoredJWTSource` logic; the two signing formats sign and send.
  - `ClientCredentialsSource` is the `client_credentials` entry. It reads the service through a one-method consumer interface `Get(ctx, id.ServiceID)`, satisfied by the provider repository that `ServiceAccountService` already uses as `ServiceLookup`.
- **Requested scopes**: sorted and without duplicates, joined by one space; no `scope` parameter and no `scope` claim when the effective scopes are empty (FR-020).
- **Client authentication of `client_secret`**: `client_secret_basic` sends `Authorization: Basic` with the form-encoded client ID and secret, as `refreshOnce` encodes them (RFC 6749 §2.3.1); `client_secret_post` sends `client_id` and `client_secret` in the body.
- **Missing token endpoint**: a `client_credentials` account whose service has no token endpoint fails with detail `configuration`; nothing is sent (FR-027).
- **Service parameters**: the request carries the service's `authorization_params` through the existing `addProviderAuthorizationParams`, as the code exchange and the refresh do, so an audience that a provider needs is present. The reserved names already keep a parameter from replacing `grant_type`, `scope`, `client_id` or `client_secret`. They do not cover `client_assertion` and `client_assertion_type`, so the source drops these two, and only the account authenticates the request. For a discovery-backed service the existing `discoveryResource` check runs first, and `ValidatePublicHTTPSURL` guards the endpoint, as in `tokenHTTPClient`. Phase 0 extracts these two checks and the choice between the two clients from `tokenHTTPClient` into one function that both callers use. The check of the service's own DCR client does not apply, because the account brings its own client. ADR `040-protected-resource-discovery-and-dcr` requires the effective `resource` exactly once on token calls and no retry without it.
- **Dependency allow-list**: the Step 3 allow-list test for the service-account session types gains the two HTTP clients and the service reader. It keeps refusing a human revoker, refresh-token, authorization-code, approval or ledger dependency.

## R12 — The token request runs under the session lock

- **Decision**: The source is still called inside `WithLockedServiceAccountSession`, after the link re-read, as Step 3 decision 6 fixes ("Under the session lock it re-reads the link before it obtains a token"). The request is bounded by the HTTP client's timeout (`oauth2_authorization_server.proxy.upstream_timeout`, 30 s in local mode), because the flight context has no deadline (`context.WithoutCancel`).
- **Rationale**: Changing the order would supersede Step 3 decision 6 and reopen the relink race it closes. The human refresh path already calls the provider inside its locked transaction (`refreshLockedSessionWith`), so this is the established pattern.
- **Consequence, recorded in the ADR**: one acquisition holds one of the 20 locked-session slots and one connection for at most the upstream timeout. Requests for the same agent, service, account version and scopes share one acquisition (singleflight), and there is no retry, so an unreachable provider holds one slot for each acquisition. Acquisitions for the same agent and service with other scopes or another account version wait for the session lock with their own slot, for at most the storage write timeout. The slots are shared with human refresh.
- **Alternatives considered**: Obtain the token before the lock and store under the lock (rejected: needs a superseding decision and a new race analysis; not required by the spec).

## R13 — Reuse and renewal

- **Decision**: `storage.UserSession.Reusable` gains a reuse rule value with two fields: a margin and whether a session without a stated expiry is reusable. The session service takes the rule from the account's narrowing:
  - `none` (`signed_jwt`): margin zero, reusable without expiry. Today's behaviour.
  - `scope` (all new formats): margin 60 s, not reusable without expiry.
- **Limit**: narrowing stands for "issued by a provider" here, which holds for all five formats. #477 (`use: assertion`) would add a provider-issued token to `signed_jwt` and then needs its own fact for the reuse rule.
- **Rationale**: FR-025 and the edge cases "no lifetime" and "lifetime shorter than the margin". Both reuse checks in `obtain` (before and under the lock) use the same rule, so concurrent requests still share one token request. A token without a stated lifetime is handed out and not stored: the previous broker version treats a missing expiry as reusable without limit and checks the session before it decodes the credential, so a stored one could be served indefinitely during a rolling upgrade or after a rollback. The locked callback then writes nothing and leaves an existing row, which the rule above already refuses; the result and the `obtained` record carry no session ID.
- **Expired on arrival**: R9 refuses a non-positive lifetime as "provider response invalid". The existing mapping of an expired token to `account_not_ready` stays for the stored JWT only. It sits in three places: the two expiry checks of `service_account_session.go` and the lifetime check of `exchangeAgentSubject` in `tokenexchange/service.go`. For an account that narrows by scope each reports `refreshed_token_expired` with operation `service_account_token`, a server error. `ServiceAccountTokenResult` carries the account's narrowing so that the last check can tell the two apart. The provider answered, so this is not recorded as a failed token request (R16).
- **Background refresh and sweep**: unchanged. Both select `principal_kind = 'human'` in SQL; the sweep's removal rules are those of Step 3 (FR-025).

## R14 — Scopes carried, excess and missing scopes

- **Decision**: In `token_request.go`, after a success:
  - no `scope` in the response: the token carries the requested scopes (RFC 6749 §5.1);
  - a `scope` that lacks a requested scope: "provider response invalid", nothing stored (FR-022);
  - otherwise the stated scopes, sorted and unique, are `ServiceAccountToken.Scopes`.
  The existing `excessScopes` in the session service then yields `excess_scopes` for the audit record. The session's `RequestedScopes` stay the effective scopes, so reuse compares what was requested (FR-024).
- **Rationale**: FR-022 and the maintainer answer of 2026-12-23. No change to the excess computation of Step 3.

## R15 — Failure classes and diagnostics

- **Decision**: Sources return `*oauth2session.OperationError` with a new operation value `service_account_token` and the existing details. `serviceAccountTokenError` in `tokenexchange` already turns such an error into `server_error` with `sessionDiagnostic(err)`.

  | Condition | Detail | Dependency |
  |---|---|---|
  | Unreachable, timeout, `429`, `5xx`, connection lost while the error body is read | `provider_unavailable` | `provider` |
  | `4xx` with `invalid_client` or `unauthorized_client` | `provider_client_rejected` | `provider` |
  | Any other `4xx` | `provider_rejected` | `provider` |
  | `3xx`; success that fails R9 or R14 | `provider_response_invalid` | `provider` |
  | Signing fails | `provider_unavailable` | `signing` |
  | Document cannot be decrypted or decoded | `ErrServiceAccountDecryption` (existing) | `encryption` |
  | No usable token endpoint on the service or in the credential | `configuration` | `none` |
  | Service read fails | `repository_unavailable` | `provider_repository` |

- **Rationale**: FR-027: "the classes MUST be the existing ones". `DetailProviderUnavailable` with dependency `signing` is what the code exchange and the refresh report for a failed client-assertion signature today.
- **Stage**: `sessionDiagnostic` maps the new operation to stage `refresh`, the stage `NewDiagnostic` already forces for the provider details. `docs/reference/token-exchange.md` widens the stage's description to "requesting a token from the provider: a refresh for a user session, a token request for a service account". The operation value tells the two apart in `token_exchange.session.operation`.
- **Recovery target**: for an agent subject, `provider_client_rejected` and `session_configuration` get the target `service_account` instead of `broker_configuration`, and `provider_rejected` gets the action `fix_configuration` with that target instead of `retry` with `none`, in `NewDiagnosticFor`, where Step 3 already retargets agent-subject details. The repair is the account's credential, its ceiling or its service, not broker configuration. A provider that no longer knows a key answers `invalid_grant` (Journey 4), which is `provider_rejected`; a retry cannot repair it.
- **Provider error code**: `WithProviderResponse(status, code)` keeps only codes on the existing allowlist (`IsSafeOAuthErrorCode`) and writes `unknown` otherwise (SR-008). The description and the body are read for the code and dropped.
- **Client-visible text**: a `server_error` of the token endpoint carries the merged constant `internal server error during token exchange` (`oauth2_token.go`). Journey 4 of the spec is corrected to this text (approval item S1 of plan.md).
- **Alternatives considered**: A new failure stage `service_account_token` (rejected: a new stage value in the broker, the gateway vocabulary and the reference for a distinction the operation key already makes).

## R16 — Last token request on the status resource

- **Decision**: Three nullable columns on `service_accounts` (migration `066`) and one two-method port `ports.ServiceAccountLastTokenRequestRepository`:

  ```go
  RecordTokenSuccess(ctx, serviceID, accountID, version int64, at time.Time) error
  RecordTokenFailure(ctx, serviceID, accountID, version int64, at time.Time, class model.TokenRequestFailureClass) error
  ```

  - Each statement updates only the three columns, `WHERE id, service_id, version` and only when no later fact is recorded. `at` is taken when `obtain` returns. Two agents can request tokens for one account at the same time, and a slow failure must not hide a newer success. It never changes `version` or `updated_at`.
  - A success sets `last_token_success_at` and clears the failure pair. A failure sets the pair and keeps the success time.
  - `ServiceAccountRepository.Update` clears all three in its own statement when the stored ciphertext changes (`CASE WHEN credential_encrypted IS DISTINCT FROM $n THEN NULL ELSE … END`). The service never writes them through the entity, so an update cannot restore a stale fact.
  - `ServiceAccountSessionService.acquire` records once per acquisition, after `obtain` returns and outside the session transaction: a success when a token was obtained and the session stored, or not stored because the lifetime is unknown (R13); a failure when the error is an `OperationError` of operation `service_account_token` other than `refreshed_token_expired`, or a credential that cannot be decrypted or decoded.
  - Recording is best effort: a failed write produces one `Warn` record and does not change the exchange result.
- **Rationale**: FR-015, DB-002. The facts take part in no decision, so they must not be able to fail an exchange that obtained a token, and a failed exchange must stay the failure it was. The version condition keeps a request that used the previous credential from writing onto the new one. Recording outside the session transaction means a rolled-back acquisition still records its failure.
- **Stored JWT**: a `signed_jwt` account makes no token request and records nothing; its `last_token_request` is absent.
- **Failure class values**: `provider_unavailable`, `provider_client_rejected`, `provider_rejected`, `provider_response_invalid`, `signing_failed`, `credential_unreadable`, `configuration`. The first four are the detail names of R15. A failure to store the session or to read the service is a broker storage failure and is not recorded as a token request, so an earlier outcome stays visible.
- **Alternatives considered**: Writing through `ServiceAccountRepository.Update` (rejected: it raises the version, which changes the ETag and replaces every session). A separate table (rejected: DB-002 asks for nullable facts on the account; one row per account in both designs). Deriving `status: failed` (rejected by the maintainer answer: a failed account is denied without a new attempt).

## R17 — Grant writes

- **Decision**: `ServiceAccount.CeilingContains` applies the literal comparison to `client_credentials`. `ValidateServiceAccountKind`, which `consent/agent_grant.go` calls for a linked account, accepts both kinds. Any other kind keeps both refusals.
- **Rationale**: FR-030, Step 2 decision 6. Both the advisory check and the request-time check go through these two functions, so no caller changes.

## R18 — Logging of the new summary values

- **Decision**: `CredentialSummary.LogValue` renders the new members only in `service.service_account.*` audit records, as today:
  - `format`, `algorithm`, `key_id`, `client_id`, `token_endpoint_auth_method`, `issuer`, `audience`: plain, limited to 256 bytes (LOGGING.md § 6.2 "JWT" and § 6.3).
  - `token_endpoint`: scheme, host and path only (§ 6.2 "URL").
  - `subject` and `client_email`: as `id.Principal` through the principal policy, as `sub` is rendered today.
  - `fingerprint`: needs an amendment of § 6.2, because the row names "a stored service-account credential" and the new value is a digest of a public key.
- **Rationale**: FR-031 and the spec assumption on identifiers that may name a person. § 6.1 forbids e-mail addresses as end-user profile data; a service-account address has that form, so the principal policy is the safe rendering.
- **New secret-bearing types**: every new input and document type implements `slog.LogValuer`, `fmt.Stringer` and `fmt.GoStringer` with redacted output and is added to `credential-types` in `.golangci.yml` (§ 6.4).

## R19 — Telemetry

- **Decision**: One new internal span, `oauth2session.service_account_token_request`, around one token request, with `error.type` set to the detail of R15. The outbound HTTP span comes from the instrumented transport. No new metric instrument and no new attribute namespace. See [contracts/observability.md](contracts/observability.md).
- **Rationale**: FR-032 states rules for spans and metrics and requires no instrument. SC-004 is verified at the mock token endpoint. A counter per failure class would be useful to operators but is not required by a requirement or a scenario (Feature Scope & Deferred Findings).

## R20 — API versions

- **Decision**: Admin API `4.4.0` → `4.5.0` (additive members and enum values). End-User API `3.3.1` → `3.3.2`: descriptions only, no member.
- **Rationale**: API-008. The End-User API text says that an agent receives the stored JWT; it now also describes a provider-issued token with `expires_in` and the `server_error` of a failed token request.

## R21 — Migration

- **Decision**: `066_service_account_last_token_request`, one atomic pair: three nullable columns and one check constraint that ties the failure pair together. No index, no backfill, no row rewrite. See [contracts/migration-066.md](contracts/migration-066.md).
- **Rationale**: DB-002. Nullable columns keep a rolling upgrade safe: a broker of the previous version lists its columns explicitly and never reads the new ones.

## R22 — E2E provider

- **Decision**: A new helper `tests/e2e/helpers/mock_token_endpoint.go`: an `httptest` server on `http://127.0.0.1` that records each request (form and `Authorization` header), verifies an assertion or a client assertion against registered public keys with jwx, and answers from a script: success with chosen `scope`, `expires_in` and `token_type`; an OAuth error with status and code; `429` and `5xx`; a malformed or oversized body; a redirect; a closed listener.
- **Rationale**: The spec's test setup. `MockUpstreamOAuth2Server` verifies no assertion and cannot produce redirects or malformed bodies; `MockCIMDUpstream` verifies ES256 assertions of broker-hosted keys only and accepts two grant types. Loopback HTTP passes the URL rule without the insecure flag.
- **Time**: renewal scenarios use short lifetimes from the mock (`expires_in: 30` is inside the 60 s margin, so the next exchange renews). No test clock enters production code.

## R23 — Findings outside the feature

- **Redirects on the human path**: the code exchange and the refresh of a manually configured service use the shared upstream client, which follows redirects. A `307` or `308` answer can replay a client secret, a code or a refresh token to another host. This feature uses its own client without redirects (R9) and does not change the human path. Filed as [#778](https://github.com/zalando-incubator/agentic-identity-broker/issues/778).
- **Google flavor `token_uri` scheme**: on a service of flavor `google` (spec 018), the validation branch never calls `isAllowedHTTPSScheme`, so an `http://` `token_uri` on a non-loopback host is accepted. This feature does not read that credential and does not change the service write. It does use the resulting endpoint for a `client_credentials` account on such a service, and refuses to send to it (R6). Filed as [#779](https://github.com/zalando-incubator/agentic-identity-broker/issues/779) (Feature Scope & Deferred Findings).
