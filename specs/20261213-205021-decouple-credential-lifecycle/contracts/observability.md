# Observability Contract: Credential Writes

**Scope**: Admin operations of the broker on service and service-account credentials (issue
#694). No ExtProc signal and no end-user signal.

**Binding sources**: `coding-standards/LOGGING.md`, `coding-standards/OPENTELEMETRY.md`,
`20261118-125900-domain-events-as-typed-log-records`, `20261202-115313-domain-event-references`,
Constitution Principles I and XV, spec FR-028, FR-029, SR-004, SR-005.

**Standard amendments**: none. Every key and data class below is already permitted.

## 1. Audit records of the service credential

Both records are typed domain events. Their definitions are package-level
`domainevent.MustDefine` values in `internal/domain/thirdparty/events.go`, used only under
`event`. Neither is `OwnerVisible`. With `domain_events.enabled`, each record is one ledger row.

| Definition | `event` | Level | Written when |
|---|---|---|---|
| `ServiceCredentialChanged` | `service.thirdparty.credential_changed` | `Info` | After the commit of an accepted `PUT /api/services/{service-id}/credential` |
| `ServiceCredentialRejected` | `service.thirdparty.credential_rejected` | `Warn` | A service credential write that a credential rule (`400`) or a rule on stored state (`409`) refuses |

One record per request. A write that answers `401`, `404`, `412` or `428`, or `400` for a
malformed body or `If-Match`, writes neither record: no credential was examined, or the request
lost a race. A `400` for a canonical ID in the path of a credential write (FR-037) writes neither
record. A configuration write writes neither record (FR-029), also when a discovery-backed
service registers a new client (FR-036): that write keeps
`service.thirdparty.discovered_service_updated`, and the new client is visible in `changed_at`.

### 1.1 `service.thirdparty.credential_changed`

| Key | Value |
|---|---|
| `operator_principal` | `id.Principal` of the acting operator |
| `service_id` | `id.ServiceID` |
| `operation` | `credential_write` |
| `changes` | List from the closed set `secret`, `client_id`, `credential_source`, `client_registration`, `token_endpoint_auth_method`, `token_destination`, `oauth2_flavor`, `binding_key`, `discovery_ended` |
| `credential` | Credential metadata group after the write, section 3 |
| `previous_observed_credential` | Credential metadata group that the write read before it changed anything |

`secret` is in `changes` whenever the request carried secret material. The broker does not compare
secrets, so the entry does not state that the value differs. `binding_key` is in `changes` when a
filesystem write changed `canonical_id` (FR-035); the record names neither key, because a file
binding is configuration that the operator owns, and `service_id` identifies the service.

The verb is `credential_changed`, not the service-account `credential_rotated`: a service credential
write also changes source, registration, method, destination, flavor and binding, which a rotation
would misname.

### 1.2 `service.thirdparty.credential_rejected`

| Key | Value |
|---|---|
| `operator_principal` | `id.Principal` of the acting operator |
| `service_id` | `id.ServiceID` |
| `operation` | `credential_write` |
| `reason` | One value of the closed set below |

| `reason` | Rule |
|---|---|
| `credential_source_required` | `credential_source` is absent |
| `mode_invalid` | Source, registration and method do not form an allowed mode |
| `client_id_required` | The mode needs an operator client ID |
| `secret_required` | The mode needs a non-empty secret |
| `member_not_accepted` | A member that the stated mode does not take, for example an inline member with `filesystem` |
| `secret_placeholder` | The secret is the exact text `REDACTED` |
| `canonical_id_required` | Source `filesystem` on a service without a valid canonical ID |
| `google_key_invalid` | The JSON key fails Google key validation or its issuer consistency check |
| `destination_not_accepted` | `issuer_uri` or `endpoints` without a stored secret, without source `filesystem` and without a change away from `google` in the same request |
| `destination_required` | A change of `oauth2_flavor` away from `google` without `issuer_uri` and `endpoints` |
| `canonical_id_not_accepted` | `canonical_id` without source `filesystem` |
| `canonical_id_invalid` | The stated `canonical_id` fails the present canonical-ID rules, including uniqueness |
| `destination_invalid` | The named issuer or endpoints fail configuration validation or resolution |
| `flavor_not_accepted` | `oauth2_flavor` that states no change to or from `google` |
| `cimd_key_unavailable` | No usable CIMD client key for `private_key_jwt` |
| `sessions_exist` | A session or audience precondition of `040-protected-resource-discovery-and-dcr` or of an issuer change |

The record has no `credential` group: the submitted state was refused, and the stored state did
not change.

### 1.3 Records that stay as they are

| `event` | Change |
|---|---|
| `service.thirdparty.provider_created`, `provider_updated`, `provider_deleted` | none |
| `service.thirdparty.discovered_service_created`, `discovered_service_create_rejected`, `discovered_service_updated`, `discovered_service_update_rejected` | none; a discovery-backed configuration write (including FR-036 DCR re-registration) keeps `discovered_service_updated` |
| `service.thirdparty.cimd_confidential_service_updated`, `cimd_confidential_service_update_rejected`, `cimd_public_service_updated`, `cimd_public_service_update_rejected` | preserved as required by `044-client-registration-independent-of-authentication` when `ReplaceCredential` transitions to or updates a CIMD service or rejects a CIMD credential write (alongside `service.thirdparty.credential_changed` / `credential_rejected`) |
| `service.thirdparty.secret_encrypted`, `secret_encrypt_failed`, `secret_decrypted`, `secret_decrypt_failed` | none; a configuration write and an Admin API read no longer cause `secret_decrypted` |
| `service.service_account.credential_rotated` | written by the service-account credential write; `operation` is `credential_write` |
| `service.service_account.credential_rejected` | written by the service-account credential write; `operation` is `credential_write` |
| `service.service_account.ceiling_changed`, `renamed`, `metadata_changed` | written by the service-account configuration write; `changes` no longer contains `credential` |

String identifiers of existing records do not change, so there is no breaking change to record
for dashboards.

## 2. Failure records

No new identifier. Encryption failure on a credential write keeps
`service.thirdparty.secret_encrypt_failed` (`Error`) and, for service accounts,
`service.service_account.write_failed`. Each failure is logged one time, by the domain service.
The handler logs no second record.

A refused configuration write (`400` for a credential member, `409` for a destination, binding-key
or conversion rule) writes no audit record: it changed nothing and examined no credential.

## 3. Credential metadata group

`model.ServiceCredentialMetadata` implements `slog.LogValuer` and renders this group. It is the
only way a service credential enters a record.

| Key | Value |
|---|---|
| `credential_source` | `stored` or `filesystem` |
| `client_registration` | `static` or `cimd` |
| `token_endpoint_auth_method` | the stored method; omitted when none is stored |
| `client_id` | the client ID (LOGGING.md section 6.3); a CIMD client identifier URL passes through `security.RedactURL` (section 6.2); omitted for `filesystem` |
| `secret_stored` | boolean |
| `managed_by` | `operator` or `discovery` |
| `changed_at` | RFC 3339 time; omitted when none is stored |

## 4. Spans

| Span | Kind | Started by |
|---|---|---|
| `storage.update_configuration.thirdparty_provider` | internal | `UpdateConfiguration` of the PostgreSQL adapter |
| `storage.replace_credential.thirdparty_provider` | internal | `ReplaceCredential` of the PostgreSQL adapter |

Both use `startStorageSpan` and set no attribute beyond what it sets. A version conflict and a
missing service set the span status as `storage.update.thirdparty_provider` does. Each span gets a
description in `docs/reference/telemetry-descriptions.yaml`, and `just telemetry-doc` regenerates
`docs/reference/telemetry.md`.

The inbound spans of the four new routes come from the `otelchi` middleware and use the route
pattern. The service-account credential write uses the existing `storage.get.service_account` and
`storage.update.service_account` spans.

## 5. Metrics

None. The audit records count credential changes. No metric attribute carries a principal, a
service identifier or a client ID.

## 6. Never recorded

In no log record, ledger row, span, span event, status description or metric:

- a client secret, a Google JSON key, a service-account JWT, or a part of one;
- a digest, fingerprint, length or prefix of a client secret or Google key (SR-005);
- a value read from a Google key other than the client ID;
- a credential file path or file content;
- the value of a refused member, or the request body;
- a label or annotation key or value.

The service-account fingerprint of `20261125-154231-service-accounts-stored-jwt` stays in the
service-account records.

## 7. Required tests

| Test | Asserts |
|---|---|
| Domain service, accepted credential write (one per credential mode) | exactly one `credential_changed` record with the keys of 1.1; the JSON log buffer contains neither the submitted secret nor the previous one |
| Domain service, each `reason` of 1.2 | exactly one `credential_rejected` record with that `reason`; the buffer does not contain the submitted secret or the refused value |
| Domain service, configuration write | no `credential_changed` and no `credential_rejected` record; no `secret_decrypted` record |
| Domain service, Admin API read operations | no `secret_decrypted` record |
| Handler, refused configuration write | the response body and the log buffer do not contain the submitted `client_secret` |
| `ServiceCredentialMetadata.LogValue` | the group of section 3; a CIMD client ID is redacted; nothing else is rendered |
| Ledger handler, with `domain_events.enabled` | one row per record, with `event`, `operator_principal` rendered by the principal policy, and the attributes of section 1 |
| PostgreSQL adapter | both spans exist with constant names and the status rules of section 4 |
| Existing guards | `TestLoggedPrincipalsAreTyped` and the domain-event logging guard pass without an exemption |

Tests inject a `slog.NewJSONHandler` logger through the production constructors (LOGGING.md
section 9) and assert `event` and keys, not message text.
