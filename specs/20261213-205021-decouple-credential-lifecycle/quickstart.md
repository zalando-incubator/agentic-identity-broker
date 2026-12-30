# Quickstart: Validate the Separated Credential Writes

**Feature**: [spec.md](./spec.md) | **Plan**: [plan.md](./plan.md)

This guide lists the runs that prove the feature end to end. Contracts are in
[contracts/admin-credential-openapi.yaml](./contracts/admin-credential-openapi.yaml) and
[contracts/observability.md](./contracts/observability.md). Rules, write outcomes and the schema
are in [data-model.md](./data-model.md).

## Prerequisites

- Go, `just` and Ginkgo as pinned by the repository (`just install-tools`).
- Embedded PostgreSQL for the tests: `just postgres-prefetch`. The PostgreSQL-backed recipes run
  it first. Docker is needed only for `just test-integration-infra`.
- No configuration change: the feature adds no configuration parameter, Helm value or dependency.

## 1. Static checks

```bash
just check
```

Expected: formatting, vet and lint pass. This includes `repolint` (`portbypass`, `routingwiring`,
`testcanfail`, `errortext`), `telemetrylint`, `TestLoggedPrincipalsAreTyped` and the domain-event
logging guard.

## 2. Unit tests

```bash
just test
```

Expected to pass, among others:

| Package | Proves |
|---|---|
| `internal/domain/model` | The split validation gives the same result as before for every credential mode; `ServiceCredentialMetadata` derivation and its log group; the three derived predicates |
| `internal/domain/thirdparty` | Each row of the write-outcome tables in [data-model.md](./data-model.md#write-operations-and-outcomes), including the filesystem binding key, an omitted flavor, leaving Google flavor and the DCR re-registration; no decryption on a configuration write or an Admin API read; audit records and their absence; no secret in the log buffer |
| `internal/adapters/http/handlers/admin` | Refused members with fixed messages; `428` before the body is read; `400` for a credential write addressed by canonical ID; `400` for an invalid and stale request; `401` on credential writes; response shapes without `client_secret` and without the text `REDACTED` |
| `internal/adapters/telemetry` | Both new events reach the ledger handler as typed definitions |

## 3. Acceptance tests

```bash
ginkgo -v --label-filter="!performance && !docker" \
  --focus "Service configuration write|Service credential|Service account credential|Credential write concurrency" \
  ./tests/e2e/
```

Expected: one passing `It()` for each of the 60 acceptance scenarios. The mapping is in
[plan.md](./plan.md#scenario-mapping).

Then the whole backend suite, to show that every reworked suite follows the new contract:

```bash
just test-e2e-backend
```

## 4. PostgreSQL integration

```bash
just test-integration-postgres
```

Expected:

- Migration `066` applies, rolls back and applies again. After the up migration every existing
  row has `credential_changed_at IS NULL`, and `client_secret_encrypted`,
  `credential_source_transitioned` and session `upstream_client_id` are byte-identical to their
  values before it (DB-003).
- `UpdateConfiguration` leaves `client_secret_encrypted` and the six other credential columns of
  a service byte-identical (DB-004).
- A refused service credential write and a refused service-account credential write leave the
  stored ciphertext byte-identical (DB-004).
- A service-account configuration write leaves `service_accounts.credential_encrypted`
  byte-identical (DB-004; `tests/integration/storage/infra/service_account_test.go`).
- A configuration write of a discovery-backed service that keeps its client leaves the client ID,
  the ciphertext and `credential_changed_at` byte-identical. A re-registration commits all three
  with the configuration at one new version; a refused or failed one keeps the active
  configuration, client ID, ciphertext, `credential_changed_at` and version unchanged while
  preserving the `040-protected-resource-discovery-and-dcr` status-only discovery failure columns (DB-004, FR-036).
- Two writes that race on one row end with one accepted and one refused, or with both applied to
  their own columns; no run restores an earlier credential or earlier configuration (SC-007).
- The process-level tests `internal/config/credential_files_runtime_test.go` and
  `cmd/agentic-identity-broker/credential_files_integration_test.go` pass with the `5.0.0` create
  body and the `credential` block: `credential.credential_source`, `credential.client_id` and
  `credential.secret_stored`, and none of the removed top-level members.

With Docker available, also run:

```bash
just test-integration-infra
```

Expected: `service_credential_source_api_test.go` and `credential_source_metadata_test.go` pass
against Admin API `5.0.0`, with real encryption.

## 5. Manual journey (optional)

Start the broker with the development configuration (`scripts/start-broker.sh`), which runs
`scripts/setup-dev-data.sh` to seed mock services through the `5.0.0` contract (it does not
create the synthetic *GitHub Production* service from the spec's example cast). First list
services with `GET /api/services` and pick a seeded stored confidential service (for example the
mock OAuth2 service whose `credential.client_id` is `weather-api-client`), then read it with
`GET /api/services/{service}` to obtain its actual `id` (UUID), `canonical_id` (if set) and
`ETag` response header. Replay Journeys 1 to 3 of the
[spec](./spec.md#concrete-example-journeys-mandatory) against that seeded service:

| Step | Request | Expected |
|---|---|---|
| Read | `GET /api/services/{service}` | `200`, `ETag`, a `credential` block; no `client_secret`, no `REDACTED` |
| Read-modify-write | `PUT /api/services/{service}` with the body of the read, a changed `icon_svg` and a free `canonical_id` such as `"weather-api"` for the seeded Weather API service (the seeded services have no `canonical_id`, and the `Canonical path` step below needs one; include `If-Match` with the read `ETag` when `protected_resources` is present; omit `endpoints`, `discovery.client_method` and an unchanged `authorization_params` for a discovery-backed service) | `200`, new `ETag`, same `credential.changed_at` |
| Old client | `PUT /api/services/{service}` with `"client_secret": "REDACTED"` | `400`, the message names `PUT /api/services/{service-id}/credential`; `ETag` unchanged |
| No precondition | `PUT /api/services/{service-uuid}/credential` without `If-Match` | `428` |
| Rotate | the same with `If-Match` and a new secret | `200`, new `ETag`, new `changed_at`, no secret in the body |
| Stale rotation | the same request again with the old `If-Match` | `412` |
| Canonical path | the rotation sent to `PUT /api/services/{canonical-id}/credential` using the `canonical_id` set above (for example `weather-api`) with the current `If-Match` | `400`, `a credential write addresses the service by its UUID`; `ETag` unchanged |
| Move the token endpoint | `PUT /api/services/{service}` with a new `token_endpoint` | `409`, `issuer_uri or token_endpoint change requires a credential write` |
| Supply the secret again | `PUT /api/services/{service-uuid}/credential` with `issuer_uri`, `endpoints` and the secret | `200`; the service read shows the new endpoint |

In the broker log, expect one `service.thirdparty.credential_changed` record for each accepted
credential write, one `service.thirdparty.credential_rejected` record for a credential write with
`"client_secret": "REDACTED"`, and none for the configuration writes. A search of the log for any
submitted secret finds nothing.

## 6. Contract and reference pages

```bash
just telemetry-doc
```

Expected: `docs/reference/telemetry.md` lists `storage.update_configuration.thirdparty_provider`
and `storage.replace_credential.thirdparty_provider`, and is committed.

Check by search that `api/admin/openapi.yaml` states `version: 5.0.0` and contains the text
`REDACTED` only in the sentences that say it is refused, and in no example or enum.

## 7. Full gate

```bash
just verify
```

Expected: the full gate of `CONTRIBUTING.md` passes.
