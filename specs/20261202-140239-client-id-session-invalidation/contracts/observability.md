# Contract: Logs, Spans, and Metrics

**Feature**: [../spec.md](../spec.md) | **Standards**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`

The feature adds no event identifier, no span, no metric instrument, no attribute key, and no
audit record (FR-015). It adds four values to existing closed value sets.

## 1. New values of existing attributes

| Attribute | Where | New value | Documented by |
|---|---|---|---|
| `failure_detail` (log `oauth2_session` group, `oauth2session.proactive_refresh.failed` and sweep counters) | `oauth2session.ErrorDetail` | `client_id_invalidated` | Doc comment of `DetailClientIDInvalidated`, regenerated into `docs/reference/telemetry.md` |
| `operation` on `session.oauth2.credential_source_failed` | `credentialOperation*` constants | `token_release` | Constant doc comment |
| `failure_detail` (log `oauth2_session` group, `oauth2session.proactive_refresh.failed`) | `oauth2session.ErrorDetail` | `session_changed` (kind `session`, dependency `none`) | Doc comment of `DetailSessionChanged`, regenerated into `docs/reference/telemetry.md` |
| `token_exchange.failure_detail` | `tokenexchange.FailureDetail` | `session_changed` (`infrastructure_error`, `retry`; stage `refresh`, or `session_lookup` for a token release whose session was reconnected twice) | Doc comment of `tokenexchange.DetailSessionChanged`, regenerated into `docs/reference/telemetry.md` |
| `oauth2session.ErrorDetail` (operation error metadata) | `oauth2session.ErrorDetail` | `refreshed_token_expired` (kind `session`, dependency `none`) | Doc comment of `DetailRefreshedTokenExpired`, regenerated into `docs/reference/telemetry.md` |
| `token_exchange.failure_detail` | `tokenexchange.FailureDetail` | `refreshed_token_expired` (`infrastructure_error`, `retry`, stage `refresh`) | Doc comment of `tokenexchange.DetailRefreshedTokenExpired`, regenerated into `docs/reference/telemetry.md` |

An invalidated session keeps `credential_identity_changed` in `token_exchange.failure_detail` and the broker exchange `detail`.
`session_changed` reports a request whose session the user reconnected while the request refreshed it.
`refreshed_token_expired` reports a request whose unchanged session's access token expired before release on both evaluations, which points to short provider token lifetimes or slow refreshes; the broker releases no token and a retry renews it.
The lock and the read succeeded, so it is not `repository_unavailable` or `session_repository_unavailable`.

## 2. Existing records that report the feature

| Situation | Record | Key attributes |
|---|---|---|
| Admin update changes the effective client ID (epoch and history row) | `service.thirdparty.provider_updated`, `service.thirdparty.cimd_public_service_updated`, `service.thirdparty.cimd_confidential_service_updated`, or the discovery update record, unchanged | `service_id` and the existing attributes. No session count (FR-015). |
| File client ID differs at release or refresh | `session.oauth2.credential_source_failed` | `service_id`, `operation` (`token_release` or `refresh`), `outcome=failed`, `reason` (`identity_mismatch` or `identity_missing`), and `session_id` and `principal` of the session that the broker invalidated |
| Client-ID file unreadable at release | `session.oauth2.credential_source_failed` | `operation=token_release`, `reason` from the existing closed set |
| Token exchange for an invalidated session | Existing token-exchange failure record and span status | `detail=credential_identity_changed`, `outcome=reauth_required` |

Audit records are written after the commit, outside storage transactions (`LOGGING.md` §8).
This includes a difference that a locked refresh detects on the pair read: credential selection under the session lock records nothing, and the refresh records the event once after its transaction ends.
A locked refresh decrypts a stored client secret under the session lock and records `service.thirdparty.secret_decrypted` once after the transaction ends, also when the transaction rolls back.
`identity_mismatch` and `identity_missing` are fail-closed denials and log at `WARN`; the other `credential_source_failed` reasons log at `ERROR` (`LOGGING.md` levels).
`session.oauth2.refresh_failed` logs `client_id_invalidated` and `session_changed` at `WARN`; other details keep their existing level.
A refresh or sweep that commits a file-detected Client-ID Invalidation logs it once, as `session.oauth2.credential_source_failed` with the session and its principal (`LOGGING.md` §3 and §8), and logs no `session.oauth2.refresh_failed` record for it. The sweep still counts it as `failed`.
A refresh that finds an invalidation already persisted or derived from an Admin change logs `session.oauth2.refresh_failed` with `client_id_invalidated` at `WARN`.

## 3. Spans

The release check runs inside the existing `tokenexchange.get_valid_access_token` span. The file read
runs inside it without a child span. `UpdateWithClientIdentityChange` reuses
`storage.update.thirdparty_provider`, and the history `INSERT` adds no child span. The derived rule
runs inside the existing session-read storage spans. No span gets a new attribute.

## 4. Required tests

- A buffered JSON logger, span recorder, and metric reader in the E2E scenarios US1.1, US2.1, and US2.3
  assert the records and values above.
- Absence assertions in the same scenarios: no access token, refresh token, client secret, credential
  file path, or file content in any signal, and no Established Client ID in token-request logs,
  span attributes, metric attributes, or any signal added by this feature (the existing Admin
  `oauth2 service updated` log continues to record the configured `client_id`) (SR-003).
- `just telemetry-doc` runs after the Go change. Commit `docs/reference/telemetry.md` if it changes.
