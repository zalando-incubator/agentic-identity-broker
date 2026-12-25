# Observability Contract: Broker-signed assertions and client credentials

**Scope**: Service-account administration, token requests to providers, service-account sessions and the agent-subject exchange in the broker (issue #475). The gateway (ExtProc) emits nothing new.

**Binding sources**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`, `docs/reference/token-exchange.md`, ADR `20261218-132438-agent-subject-token-exchange` decision 13, Constitution Principles I and XV, spec FR-029, FR-031, FR-032, SR-002, SR-003, SR-008, SR-011.

**Status**: Part of the design. It needs one amendment to LOGGING.md (§ 6 below, approval item D5 of [plan.md](../plan.md)).

## 1. Administration records (`service.service_account.*`)

No new event identifier. The existing records (`created`, `credential_rotated`, `ceiling_changed`, `renamed`, `metadata_changed`, `deleted`, `credential_rejected`, `write_failed`) keep their keys. `kind` can hold `client_credentials`. The `credential` group, and `previous_observed_credential` on a change, render the summary of the account's format:

| Summary member | Rendering | Formats |
|---|---|---|
| `format` | plain | all |
| `use`, `iss`, `kid`, `exp`, `sub` | unchanged | `signed_jwt` |
| `algorithm`, `key_id`, `client_id`, `token_endpoint_auth_method` | plain, at most 256 bytes; a URL-shaped `client_id` as `issuer` | as the summary carries them |
| `issuer`, `audience` | plain, at most 256 bytes; a URL without user information, query and fragment | `private_key` |
| `token_endpoint` | scheme, host and path only | `private_key`, `google_service_account_json` |
| `subject`, `client_email` | `id.Principal` through the principal policy | `private_key`; `google_service_account_json` |
| `fingerprint` | plain | every format with a key or a stored JWT |

- A `client_secret` credential contributes no derived value of the secret. A secret rotation shows as `credential_rotated` with equal previous and new summaries.
- `credential_rejected` keeps its keys; `reason` gains one enumerated value per new rule of [admin-api.md](admin-api.md) § 5. The record holds no submitted value.

## 2. Exchange record (`token_exchange.token.exchanged`, `…exchange_failed`)

No new key. For a failed token request the existing keys carry:

| Key | Value |
|---|---|
| `token_exchange.subject_category` | `agent` |
| `token_exchange.agent.id`, `token_exchange.grant.id`, `token_exchange.grant.version` | as in Step 3 |
| `token_exchange.service_account.id` | the linked account; present on every failure after the account was read |
| `token_exchange.failure_stage` | `refresh` for every failure of operation `service_account_token`; `session_lookup` otherwise |
| `token_exchange.failure_detail` | `provider_unavailable`, `provider_client_rejected`, `provider_rejected`, `provider_response_invalid`, `session_configuration`, `account_decryption_failed`, `refreshed_token_expired` for a provider token that expired before release, or an existing `session_*` detail |
| `token_exchange.recovery_target` | `service_account` for `provider_client_rejected`, `provider_rejected` and `session_configuration` of an agent subject *(changed for agent subjects only, from `broker_configuration`, or from `none` for `provider_rejected`)* |
| `token_exchange.recovery_action` | `fix_configuration` for the same three details; `provider_rejected` changes from `retry` for agent subjects only |
| `token_exchange.session.operation` | `service_account_token` *(new value)* |
| `token_exchange.session.detail`, `.kind` | from the source's error |
| `token_exchange.session.dependency` | `provider`, `signing`, `encryption`, `provider_repository` or `none` |
| `token_exchange.session.status_code` | the provider's HTTP status, when one was received |
| `token_exchange.session.oauth_code` | the provider's error code from the allowlist, or `unknown` |

Level: `Error`, as for every infrastructure failure of the exchange. A successful exchange keeps `excess_scopes` when the provider's `scope` holds more than was requested. LOGGING.md § 6.2 permits only scopes that configuration bounds, so every scope outside the ceiling appears as the one constant `(outside ceiling)`.

## 3. Service-account session records

| `event` | Change |
|---|---|
| `session.service_account.obtained` | No new key. `service_account_kind` can hold `client_credentials`. Written for every obtained token, also a renewal (`replaced: true`). `session_id` is absent when the token states no lifetime and is not stored |
| `session.service_account.removed` | Unchanged |

One new record:

| `event` | Message | Level | Written when | Keys |
|---|---|---|---|---|
| `session.service_account.last_token_request_not_recorded` | `service-account last token request not recorded` | `Warn` | Writing the last-token-request fact failed | `service_id`, `service_account_id`, `error_kind` |

The record has no `principal`, no agent ID and no cause text.

## 4. Diagnostic vocabulary (`docs/reference/token-exchange.md`)

| Change | Detail |
|---|---|
| Stage `refresh` | Description widened: requesting a token from the provider, which is a refresh for a user session and a token request for a service account |
| `token_exchange.session.operation` | Gains `service_account_token` |
| Recovery target of `provider_client_rejected`, `provider_rejected` and `session_configuration` | `service_account`, with the action `fix_configuration`, for an agent subject; unchanged for a human subject |
| Detail `refreshed_token_expired` | Description widened: also a service-account token that expired before release |

**Failure classes and exchange details**: the status resource (`failure_class`) and the exchange record describe the same failure with these values. One function maps the error to the class.

| `failure_class` | `token_exchange.failure_detail` | Dependency |
|---|---|---|
| `provider_unavailable` | `provider_unavailable` | `provider` |
| `provider_client_rejected` | `provider_client_rejected` | `provider` |
| `provider_rejected` | `provider_rejected` | `provider` |
| `provider_response_invalid` | `provider_response_invalid` | `provider` |
| `signing_failed` | `provider_unavailable` | `signing` |
| `credential_unreadable` | `account_decryption_failed` | `encryption` |
| `configuration` | `session_configuration` | `none` |

The table is part of `docs/reference/token-exchange.md`.

No new failure detail, stage, outcome or recovery action. The gateway's vocabulary does not change: it receives `server_error` as before.

## 5. Spans, attributes and metrics

**New spans**:

| Span | Kind | Started by | `error.type` |
|---|---|---|---|
| `oauth2session.service_account_token_request` | internal | One token request of a source, inside `oauth2session.service_account_acquire` | The detail of the failure: `provider_unavailable`, `provider_client_rejected`, `provider_rejected`, `provider_response_invalid`, `configuration` |
| `storage.record_last_token_request.service_account` | client | `ServiceAccountLastTokenRequestRepository`, both methods | storage error kind |

The outbound HTTP span comes from the instrumented transport (`telemetryhttp.NewTransport`); no hand-written client span is added.

- The storage span carries `db.system` and `db.operation`, as every repository span does. Apart from these and `error.type`, no span attribute is added, and no namespace is registered. The spans carry no client ID, e-mail address, issuer, audience, key ID, scope value or token endpoint beyond what the transport's HTTP span records for every outbound call.
- Each new span gets a description in `docs/reference/telemetry-descriptions.yaml`; `just telemetry-doc` regenerates `docs/reference/telemetry.md`. The descriptions of `oauth2session.service_account_token` and `oauth2session.service_account_acquire` are updated: a source may call a provider.

**Metrics**: no new instrument and no new attribute on an existing one. No metric carries a principal, an agent ID, an account ID, a client ID or a scope.

## 6. LOGGING.md amendment

§ 6.2, row "Credential fingerprint", currently permits the digest "of a stored service-account credential". It becomes:

> `SHA256:` and the base64 SHA-256 digest of a stored service-account JWT, or of the public key of a stored service-account private key, only in `service.service_account.*` audit records. Never the credential, a fragment of it, its ciphertext, or a digest of a client secret or a private key.

Rationale: the new fingerprint identifies a public key and reveals nothing about the private key; without the amendment FR-031 forbids logging it. The PR description states this amendment and its rationale (Principle XV).

## 7. Data rules and required tests

- New secret-bearing types (credential inputs and documents of the four formats) implement `slog.LogValuer`, `fmt.Stringer` and `fmt.GoStringer` with redacted output and are listed under `credential-types` in `.golangci.yml`.
- Tests inject a buffer logger through the production constructors and assert, for each new format: the exact key set of `created` and `credential_rotated`; the absence of the private key, the client secret, the Google JSON and any fragment of them; `subject` and `client_email` rendered by the principal policy.
- A test asserts, for a refused write of each rule, that neither the response nor the `credential_rejected` record holds a submitted value or a library error.
- Tests assert, for each failure class of a token request, the key set of the exchange record, the absence of the assertion, the client assertion, the provider's `error_description` and body, and that `oauth_code` holds only an allowlisted code or `unknown`.
- Tests assert that each new span has its constant name and kind and no attribute other than `error.type` (and, for the storage span, the attributes of every repository span), and that no span attribute, event or status on the token-request path holds a key, a secret, an assertion or a provider token.
- The E2E suite scans every captured log record, span and metric attribute of the feature's specs for the test keys, secrets, assertions and provider tokens (SC-007).
