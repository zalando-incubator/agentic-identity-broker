# Research: Decouple the Credential Lifecycle of Services and Service Accounts from Entity Updates

**Feature**: `specs/20261213-205021-decouple-credential-lifecycle` (issue #694) | **Date**: 2026-12-14

Each section gives the decision, the reason and the alternatives. Findings come from the code on
this branch, the accepted ADRs and the feature specification. The Technical Context of
[plan.md](./plan.md) has no open clarification.

Sources read: `internal/domain/thirdparty/service.go`, `service_account_service.go`,
`internal/domain/model/thirdparty_oauth2_provider.go`, `internal/ports/thirdparty_provider.go`,
`internal/ports/storage.go`, `internal/adapters/storage/postgres/thirdparty_provider.go`,
`internal/adapters/http/handlers/admin/services_handler.go`, `service_accounts_handler.go`,
`internal/adapters/http/routing/admin.go`, `api/admin/openapi.yaml`, `coding-standards/LOGGING.md`,
`coding-standards/OPENTELEMETRY.md`, and the ADRs named in each section.

## R1 — Two writes in the existing domain service

**Decision**: `ThirdpartyOAuth2ProviderService` keeps the workflow. Its one `Update` operation is
replaced by two operations, a configuration write and a credential write. Both read the stored
service, apply their rules and write with a version condition. The entity keeps its flat fields.
`model.ServiceCredentialMetadata` is a new non-secret view that is derived from the entity
([data-model.md](./data-model.md#servicecredentialmetadata)).

**Rationale**: The service is one aggregate with one version (spec, Aggregates). A second domain
service or a `domain/credential/` package would split one consistency boundary and would not be an
independent bounded context (Principle VI, domain packaging). The rules that the credential write
needs (`validateCredentialSource`, `validateClientRegistration`, `validateClientAuthentication`,
`enrichForGoogleFlavor`, CIMD key precondition, encryption under `service_id`) are already in this
service and its model.

**Alternatives considered**:

- *A separate `ServiceCredential` entity and table.* Rejected: a service always holds exactly one
  credential state, the columns exist, and a second table would need a data migration that touches
  secret material (DB-003 forbids it).
- *Restructure the entity into nested `Configuration` and `Credential` structs.* Rejected for this
  feature: about 40 files read the flat fields. The split is made at the operations and at the
  storage statements (R3), where it gives the guarantee. A nested struct would add review cost and
  no guarantee.
- *Keep one `Update` with a mode flag.* Rejected: one code path that can write both column groups
  is the defect of #694.

## R2 — Split of the validation (pre-implementation refactoring)

**Decision**: Before any behaviour changes, `ValidateForCreate` and `ValidateForUpdate` are split
into two parts without a change of behaviour: configuration validation (display name, canonical
ID, icon, flavor, issuer, endpoints, discovery, scopes, protected resources, authorization
parameters, metadata) and credential-state validation (source, registration, authentication
method, client ID, secret, Google key). The existing functions call both parts in the existing
order. This is Phase 0 of the plan.

After the feature: create validates both parts. The configuration write validates configuration
against the stored credential state and needs no secret. The credential write validates the stated
credential against the stored configuration.

**Rationale**: Today the two are interleaved. The Google branch calls `enrichForGoogleFlavor`,
which needs the plaintext key, so a Google service cannot be updated without its key
(FR-006). A refactoring commit that keeps every existing test green lets reviewers check the
structural change apart from the new rules.

**Alternatives considered**: *Add the new operations beside the interleaved validation.* Rejected:
the configuration write would have to call a function that demands a secret, and would need
branches to skip parts of it.

## R3 — Storage: each write names only its own columns

**Decision**: The PostgreSQL adapter gets two statements, built from two shared column lists:

| Operation | Columns written | Never written |
|---|---|---|
| Configuration write | `display_name`, `canonical_id`, `icon_svg`, `oauth2_flavor`, `issuer_uri`, endpoint and discovery columns, `scopes`, authorization parameters, `labels`, `annotations`, `updated_at`, `version` | `client_id`, `client_secret_encrypted`, `token_endpoint_auth_method`, `credential_source`, `credential_source_transitioned`, `client_registration`, `credential_changed_at` |
| Credential write | the seven credential columns, `updated_at`, `version`; `issuer_uri`, endpoint columns and `oauth2_flavor` when the request states them or a Google key defines them (every write that carries a key, R10); `canonical_id` when a filesystem write states it (R6); and the discovery state that a conversion ends | every other configuration column |

Both statements lock the row, compare the version, and keep the session-count rules of the present
`Update` for an issuer or resource change (`ErrIssuerChangeHasSessions`,
`ErrResourceChangeHasSessions`). They are exposed through a focused port,
`ports.ThirdpartyOAuth2ProviderScopedWriter`, with `UpdateConfiguration` and `ReplaceCredential`.
The storage adapter returns it from a new accessor, as it does for
`ThirdpartyOAuth2ProviderDiscoveryStatusWriter`.

The present full-row `Update` stays for one caller: a configuration write of a discovery-backed
service, where the broker itself selects or registers the client (R9). No operator secret is
involved on that path. Its column list gains `credential_changed_at`, so that a new registration
commits the new client ID, its ciphertext and the time in the same conditional statement, and a
refresh that keeps the client writes the stored values back unchanged (FR-036). This is the path
selection rule: an operator-managed service always takes `UpdateConfiguration`; a
discovery-backed service takes the full-row `Update`; every credential write takes
`ReplaceCredential`.

**Rationale**: FR-001 and FR-026 hold by construction: the configuration statement cannot change a
credential column, whatever the domain service passes. DB-004 is then a direct test of the
statement. The version condition on both statements gives FR-026 under concurrency (R12).

**Alternatives considered**:

- *Keep one full-row `UPDATE` and copy the stored credential into the entity before writing.* This
  is what `20261202-083036-service-put-keeps-stored-client-secret` does for one case. Rejected: the
  guarantee would depend on every caller copying correctly, and a write that read the row before a
  rotation would write the earlier ciphertext back if its version check were ever relaxed.
- *Add both methods to `ThirdpartyOAuth2ProviderRepository`.* Rejected: that interface has eleven
  methods and many fakes; Principle IX asks for focused interfaces.

## R4 — Members that the service configuration write refuses

**Decision**: `PUT /api/services/{service-id}` answers `400` before any read of the service when
the body has:

- a top-level `client_secret`, with any JSON value;
- a top-level `client_id`, `credential_source`, `client_registration` or
  `token_endpoint_auth_method`;
- a `client_secret` member inside the `credential` object, with any JSON value.

The message is fixed text per member: `<member> is not accepted here; use PUT
/api/services/{service-id}/credential`. The path template is literal; the message never contains a
submitted value (FR-007, User Story 2 Scenario 5). The decoder records presence only and does not
keep the value.

FR-007 applies to the two places where a secret member can stand in a service body: the top level
and the `credential` object. A label or annotation key named `client_secret` under `metadata` is
data that the operator owns and is not refused.

`POST /api/services` applies the same list at the top level with the message `<member> is not
accepted here; use the credential member` (FR-034).

**Rationale**: The handler already detects member presence in its `UnmarshalJSON` for the retention
rule. Presence detection is input parsing, so it belongs to the handler (Principle VI). A scan of
the whole document for the key would refuse valid metadata.

**Alternatives considered**: *Strict decoding that refuses every unknown member.* Rejected: a body
built from a read response contains `id`, `created_at`, `updated_at` and the `credential` block,
and User Story 1 Scenario 1 requires that it succeeds.

## R5 — The echoed `credential` block

**Decision**: The configuration write accepts a `credential` object and never applies it. The
domain service compares each of `credential_source`, `client_registration`,
`token_endpoint_auth_method` and `client_id` that the object states with the stored state. A
difference answers `409` with `credential differs from the stored credential; use PUT
/api/services/{service-id}/credential`. A member that the object omits is not compared. An explicit
`null` for `token_endpoint_auth_method` equals a stored absent method. `secret_stored`,
`managed_by` and `changed_at` are ignored. Any other member of the object is ignored.

**Rationale**: FR-008 and the clarification of 2026-12-14. The comparison is a domain rule on
stored state, so it runs in the domain service, after the read and before any discovery traffic.
It gives User Story 6 Scenario 6: a body read before a change from confidential to public states
the old method and is refused.

**Alternatives considered**: *Ignore the block.* Rejected by the clarification: a stale read would
then pass without notice. *Refuse the block.* Rejected: a read-modify-write would fail.

## R6 — Destination rule on the configuration write

**Decision**: A service *holds a stored operator secret* when its source is `stored`, secret
material is stored, and no discovery resource manages the client. A service *holds an operator
secret* when it holds a stored operator secret or its source is `filesystem`: the mounted pair
is operator-supplied too ([data-model.md](./data-model.md#derived-predicates)). For a service
that holds an operator secret the configuration write answers `409` with `issuer_uri or
token_endpoint change requires a credential write` when:

1. the stated `issuer_uri` differs from the stored one (checked before any outbound request); or
2. the token endpoint that the write resolves differs from the stored one. This covers explicit
   `endpoints` and a re-run of issuer discovery (`discovery.enable_discovery: true`).

A Google-flavor service holds a stored operator secret (its JSON key), so case 1 applies to it. Its
token endpoint comes from the key and cannot change in a configuration write.

A filesystem service is also refused, with `canonical_id change of a filesystem service requires
a credential write; use PUT /api/services/{service-id}/credential`, when the write changes its
`canonical_id`: the broker selects its credential files by that key
(`internal/domain/oauth2session/credentials.go`), so a rename could select another file pair or
none (FR-035). The check reads no file. A credential write with source `filesystem` may state
`canonical_id` and the destination; it changes binding, destination, `changed_at` and the ETag
in one statement, and writes the audit record of R14.

Services without an operator secret (public, CIMD, discovery-backed) change issuer and endpoints
as before.

Token Destination equality compares the stored `issuer_uri` string with the stated `issuer_uri`
string and the stored token-endpoint string with the effective token-endpoint string after
resolution (exact string comparison; the model does not rewrite trailing slashes).

On a credential write that supplies `issuer_uri` and/or `endpoints`, omitting `issuer_uri` keeps
the stored `issuer_uri`. Stated `endpoints` need both members and take effect as stated, without
discovery. `issuer_uri` without `endpoints` uses the service's stored discovery settings when
`discovery.enable_discovery` is true. A stored `discovery.metadata_url` never resolves an issuer
other than the stored one: that request answers `400` (`destination_invalid`), as does `issuer_uri`
without `endpoints` when discovery is disabled or fails, or when the write leaves Google flavor or
discovery management.

A credential write that names no destination runs the same discovery for the stored issuer when no
token endpoint is stored. The service was then created while its issuer was unavailable, and a
configuration write cannot fill the endpoints because it would bind the stored secret to them. A
failed discovery leaves the endpoints empty and does not refuse the write.

**Rationale**: SR-003. The operator supplies the secret for the destination that the request states.
A stored metadata document describes the previous provider, so a lookup there would send a new
secret to it (review of pull request #737).

**Alternatives considered**: *Compare only the request body with the stored row.* Rejected: a
discovery re-run can move the token endpoint without a change in the body (spec, Edge Cases). *Let
discovered endpoints win over stated ones.* Rejected: a stored `metadata_url` then sends the new
secret to the previous provider. *Accept `metadata_url` in the credential write.* Rejected: it adds a
second owner of a configuration member, and stated endpoints already complete the move in one request.

## R7 — Conversions on the configuration write, and a difference between the spec and the code

**Decision**: The configuration write answers `409` and makes no outbound request when:

- the body adds `discovery.resource_url` to a service that holds a stored operator secret, with
  the message `conversion to a discovery-backed client requires a service without a stored
  secret`; or
- the body changes `oauth2_flavor` to or from `google`, with the message `oauth2_flavor change to
  or from google requires a credential write; use PUT /api/services/{service-id}/credential`.

For a service that holds no stored operator secret, a body that adds `discovery.resource_url`
reaches the existing discovery rules without change.

An omitted `oauth2_flavor` keeps the stored flavor. Today the update handler infers a flavor from
the token endpoint when the member is absent (`InferOAuth2Flavor`), which would answer `409` for
every Google-flavor service whose body omits it. The configuration write no longer infers it
(FR-005).

**Confirmed on 2026-12-14 (SPEC-DISCOVERY)**: `prepareDiscoveryUpdate`
(`internal/domain/thirdparty/service.go`) answers `client_method_changed` when the stored service
has no `discovery.resource_url`, for every credential mode, and the contract of feature 050
(`specs/050-oauth2-protected-resource-discovery/contracts/admin-api.md`) lists only the opposite
direction. This plan keeps that behaviour: it adds the `409` of FR-010 (a) in front of it and adds
no conversion.

**Rationale**: A new conversion from a manual client to a discovery-backed client changes which
client the broker presents to a provider. That is a security-relevant capability with its own
session and audience preconditions, and no requirement of #694 asks for it.

**Alternatives considered**: *Implement the conversion for services without a stored secret.*
Rejected as outside the scope of #694 (constitution, Feature Scope).

## R8 — The service credential write

**Decision**: `PUT /api/services/{service-id}/credential` works in this order:

1. Resolve the operator principal; `401` when there is none (R15).
2. Check `If-Match`: absent answers `428`, weak or malformed answers `400`. The body is not read
   before this step (spec, Edge Cases). A path identifier that is not a UUID answers `400` with
   `a credential write addresses the service by its UUID` (FR-037). The version-only ETag
   cannot tell an entity from a new one that took its canonical ID and started at the same
   version; a UUID path can. The read of the credential resource still accepts both.
3. Decode the body strictly (512 KiB limit; unknown, repeated and differently spelled members refused; a null destination, flavor or binding member refused).
4. Read the service; `404` when it does not exist.
5. Validate the stated credential against the stored configuration. A failure answers `400`, or
   `409` for a precondition on stored state, and writes one rejection record (R14).
6. Compare the version; a stale `If-Match` answers `412`. Validation comes first, so a request
   that is invalid and stale answers `400`, as service accounts do today.
7. Encrypt the secret under the service's `service_id` context, where the mode stores one.
8. Write with `ReplaceCredential` and the expected version; a lost race answers `412`.
9. After the commit, write one audit record and answer `200` with the credential metadata and the
   new ETag.

Body rules (FR-011 to FR-015):

- `credential_source` is required. Nothing is kept by omission.
- An omitted `client_registration` resolves by the creation rule of
  `044-client-registration-independent-of-authentication`: `cimd` for `private_key_jwt`, otherwise
  `static`.
- The four modes of that ADR, the source rules of `041-oauth2-client-secret-file-overrides`
  (filesystem needs a valid canonical ID and takes no inline member), the CIMD key precondition and
  Google key validation apply through the existing model functions.
- `client_secret` equal to the exact text `REDACTED` is refused. The comparison is case-sensitive.
- `issuer_uri` and `endpoints` are accepted with source `stored` and a non-empty secret, with
  source `filesystem`, and with a change of `oauth2_flavor` away from `google` for every target
  mode (FR-013). Otherwise they answer `400`, because a service without an operator secret
  changes its destination by a configuration write.
- `oauth2_flavor` is accepted only to state a change to or from `google` (FR-014). A change
  between `standard` and `github` belongs to the configuration write and answers `400` here. A
  change away from `google` requires `issuer_uri` and `endpoints`; without them it answers
  `400` and the Google configuration stays.
- `canonical_id` is accepted only with source `filesystem` (FR-035) and follows the present
  canonical-ID rules, including uniqueness. The write never reads credential files; an unbound
  `canonical_id` without mounted files is accepted as a valid stored mode and fails closed at
  token acquisition (`041-oauth2-client-secret-file-overrides`).
- The broker does not compare the submitted secret with the stored one. Each accepted write is a
  change (spec, Assumptions).

Effects of an accepted write: the seven credential columns are replaced; `credential_changed_at`
is the request time; `credential_source_transitioned` becomes true when the source changes and is
never reset; the version increases by one. A changed effective stored client ID is recorded as R16a
states. Session rows are not touched, so `upstream_client_id` keeps its value (SR-006).

**Rationale**: The order makes `428` independent of the body, keeps secrets of unauthenticated or
unconditional requests unprocessed, and matches the service-account precedent of
`20261125-154231-service-accounts-stored-jwt` for the invalid-and-stale case.

**Alternatives considered**: *`PATCH` with partial members.* Rejected by the clarification of
2026-12-14 (complete statement only). *`POST .../credential/rotations`.* Rejected: the resource
holds one state and a `PUT` of that state is idempotent in form and matches the read.

## R9 — Discovery-backed services

**Decision**:

- A configuration write of a discovery-backed service keeps the rules of
  `040-protected-resource-discovery-and-dcr`: refresh, issuer change with a new registration, and
  the full-row storage write, because the broker selects the client on that path. This is the one
  stated exception to FR-006 (FR-036): a new registration stores the new client ID, its encrypted
  secret and `credential_changed_at` in the same conditional statement as the configuration, and
  the version increases once. A refresh that keeps the client writes the stored client ID,
ciphertext and time back unchanged. A refused or failed registration leaves the active
configuration, client ID, ciphertext, `credential_changed_at` and version unchanged while
preserving the `040-protected-resource-discovery-and-dcr` status-only discovery failure write (`RecordDiscoveryFailure`). The path
never decrypts a stored secret; it encrypts only the secret of a newly registered client. It
keeps `service.thirdparty.discovered_service_updated` and writes no `credential_changed` record:
the configuration write has no operator principal (R15), and the client was issued to the broker,
not supplied by an operator (plan Review Item DEC-DCR-REREG).
- The conversion from a discovery-backed client to an operator client moves to the credential
  write (FR-014, User Story 3 Scenario 8). A configuration write that removes
  `discovery.resource_url` from a discovery-backed service answers `409` with `leaving discovery
  management requires a credential write; use PUT /api/services/{service-id}/credential`
  (FR-010 (c), User Story 2 Scenario 11). The
  credential write ends the discovery state (discovery source, DCR credential, discovery
  timestamps) in the same statement and applies the present session and audience preconditions.
- The read reports `managed_by: discovery` when a discovery resource is stored, and `operator`
  otherwise.

**Rationale**: Today the conversion to a manual client needs the operator's client ID and secret
in the same full replacement. That material may now arrive only at the credential resource
(FR-002), so the conversion must be there too.

**Alternatives considered**: *Leave the conversion on the configuration write and take the secret
there.* Rejected: it breaks FR-001 and FR-007.

## R10 — Google flavor

**Decision**: The JSON key stays in `client_secret`. The configuration write of a Google-flavor
service does not decrypt the key: the client ID, token endpoint and issuer that
`enrichForGoogleFlavor` derived at the last credential write are stored columns, and the
configuration validation of R2 reads them from the stored row. Every credential write that
carries a key runs `enrichForGoogleFlavor` and stores the key-defined client ID and token endpoint
in the same statement as the key, also when the request states no flavor and no endpoints: a new
key may name another token path on the same host. Matching `enrichForGoogleFlavor`, an existing
valid nonempty issuer (including a path-bearing override) is retained after host consistency
validation, and the issuer is derived from `token_uri` only when empty. An issuer mismatch
refuses the write and keeps the row and the version. A change to Google flavor states
`oauth2_flavor: google` with the key; a change from Google flavor states the target flavor, the
complete target credential, and `issuer_uri` and `endpoints`, for every target mode (FR-013,
FR-014). Flavor, destination and credential change in one statement.

**Rationale**: FR-006, FR-014 and User Story 1 Scenario 2. The derived values are already
persisted, so no key is needed to validate scopes or labels.

**Alternatives considered**: *Decrypt the key on each configuration write to repeat the
derivation.* Rejected: SR-001 forbids decryption on a configuration write.

## R11 — Reads without decryption and without a placeholder

**Decision**: The Admin API reads (`GET /api/services`, `GET /api/services/{service-id}`, the
responses of both writes and `GET .../credential`) use new non-decrypting domain operations. They
return the entity with its secret still encrypted, and the handler renders
`ServiceCredentialMetadata`. `RedactedCopy`, the `client_secret` response member and the five
top-level response members are removed. `Secret.Redacted()` stays: it is the log guard of the
value object, not an API value.

The decrypting `Get`, `GetByIDs` and `GetForTokenAcquisition` stay for the token paths
(`internal/domain/oauth2session`, consent).

**Rationale**: FR-003 and SR-001. A list of services today decrypts every secret to replace it
with a placeholder. `secret_stored` needs only the state of the `Secret` value.

**Alternatives considered**: *Keep `RedactedCopy` and drop the member in the handler.* Rejected:
it keeps a decryption that has no use.

## R12 — Concurrency

**Decision**: One `version` per entity is the strong ETag, as today.

| Write | `If-Match` | Version condition | Lost race |
|---|---|---|---|
| Service configuration | required to replace `protected_resources` (v5 precedence: `428` checked before lookup and validation); optional on other writes including `canonical_id` renames (`400` if malformed, `412` if stale when supplied) | the supplied version, or the version that the write read | `412` with `If-Match`, otherwise the present `409` stale answer |
| Service credential | required | the supplied version | `412` |
| Service-account configuration | optional (unchanged) | the supplied version, or the read version with up to three re-reads (unchanged) | `412` with `If-Match` |
| Service-account credential | required | the supplied version | `412` |

Why no interleaving restores earlier state (FR-026): each statement writes only its own columns
(R3) and only at the version on which its guards were evaluated. A configuration write that read
the service before a rotation of the same client and is sent afterwards reads the current row,
passes the echo comparison and writes configuration columns only, so the rotation stays (User
Story 6 Scenario 2). That scenario sends no `If-Match` and no `protected_resources`: with
the earlier ETag, the present rule for a `protected_resources` replacement answers `412`, and the
scenario checks that too. The service-account repository keeps its one `Update`: the domain service
writes at the read version and re-reads on a mismatch, so a configuration write always carries the
current ciphertext.

**Rationale**: FR-024 to FR-027. No second ETag is needed (spec, Assumptions).

**Alternatives considered**: *A separate credential ETag.* Rejected by the spec. *Make `If-Match`
mandatory on configuration writes.* Rejected: FR-027 keeps the present rules, and it would break
every script of User Story 1.

## R13 — Service accounts

**Decision**:

- `ServiceAccountUpdate` loses `Credential`. The handler keeps the `credential` key in its decoder
  only to answer `400` with `credential is not accepted here; use PUT
  /api/services/{service-id}/service-accounts/{service-account-id}/credential` (FR-019). Other
  unknown members keep the present `invalid request body` answer.
- A new domain operation, `ReplaceCredential`, takes the credential document, the operator and the
  required expected version. It reuses `validateCredential`, the encryption and the no-change
  detection of today's update: the same fingerprint, format and use answer `200` with the same
  ETag and write nothing (FR-021).
- `GET .../credential` returns the `CredentialSummary` and the account ETag (FR-022).
- No schema change and no new repository method: `ServiceAccountRepository.Update` already writes
  with a version condition (R12).
- The audit records `service.service_account.credential_rotated` and `credential_rejected` stay,
  with `operation` `credential_write` on the new path.

**Rationale**: FR-019 to FR-023. The update path already contains the whole credential workflow;
the change removes a branch from one operation and gives it its own entry point.

**Alternatives considered**: *A `changed_at` for service-account credentials.* Not required: the
fingerprint already makes a rotation visible (spec, Assumptions).

## R14 — Audit records

**Decision**: Two records, declared as typed domain event definitions in
`internal/domain/thirdparty/events.go` so that they enter the ledger when it is enabled:

| Definition | Identifier | Level | When |
|---|---|---|---|
| `ServiceCredentialChanged` | `service.thirdparty.credential_changed` | `Info` | after the commit of an accepted service credential write |
| `ServiceCredentialRejected` | `service.thirdparty.credential_rejected` | `Warn` | a service credential write that validation or a rule on stored state refuses (`400`, `409`) |

Neither is `OwnerVisible`: the subject is an operator action on a service, not a resource owner's
data. Attributes are in [contracts/observability.md](./contracts/observability.md). The accepted
record carries the new metadata under `credential` and the earlier metadata under
`previous_observed_credential`. The rejected record carries `operation` and a `reason` from a
closed set. Neither carries a secret, a part of one, a digest, or a file path.

No record is written for `401`, `404`, `412` and `428`: in those cases no credential was examined
or the request lost a race. Encryption and storage failures keep their present `Error` records.
A configuration write emits no credential record (FR-029); the present
`service.thirdparty.provider_updated` (manual) and `service.thirdparty.discovered_service_updated`
(discovery-backed, including FR-036 re-registration) records stay. `ReplaceCredential` also keeps
the `044-client-registration-independent-of-authentication` CIMD lifecycle records (`service.thirdparty.cimd_confidential_service_updated`,
`cimd_confidential_service_update_rejected`, `cimd_public_service_updated`,
`cimd_public_service_update_rejected`) when updating or rejecting a CIMD service.

The records carry no `references` list. The affected resource is the service and is named by
`service_id`; the record relates to no other object
(`20261202-115313-domain-event-references`, decision 3).

**Rationale**: User Story 7 names the ledger, and
`20261118-125900-domain-events-as-typed-log-records` makes a record eligible by one declaration.
A new event type needs no migration and no schema. The identifiers follow LOGGING.md section 2.2
and the service-account pair `credential_rotated` / `credential_rejected`.

**Alternatives considered**: *Plain string `event` values.* Rejected: the records would stay out
of the ledger, against User Story 7. *One record with an `outcome` attribute.* Rejected: LOGGING.md
identifies the fact by the event name, and the two have different levels.

## R15 — Operator identity on credential writes

**Decision**: The service credential write requires an operator principal and answers `401`
without one, as the service-account, signing-key, CIMD-client-key and session-sweep operations do.
The service credential read follows `GET /api/services/{service-id}` and has no `401`. The
service-account credential read and write follow the service-account operations (`401` on both).

**Rationale**: User Story 7 Scenario 1 requires the operator in the record, and LOGGING.md section
8 requires `principal` or `operator_principal` on every audit record. The present service
operations log no operator; this feature does not change them.

**Alternatives considered**: *Write the record without an operator when none is known.* Rejected:
a credential change with no accountable principal fails Principle I.

## R16 — Stored time of the last credential change

**Decision**: Migration `066_add_service_credential_changed_at` adds the nullable column
`credential_changed_at TIMESTAMPTZ` to `thirdparty_oauth2_services`, with no default and no
backfill. The down migration drops it. It is set by service create, by each accepted credential
write, and by a discovery write that stores a new client. No other schema change is needed: the
credential columns exist, and service accounts need nothing.

**Rationale**: DB-001 to DB-003. `updated_at` cannot serve, because configuration writes change
it. A metadata-only `ALTER TABLE ... ADD COLUMN` of a nullable column is atomic and does not
rewrite rows or read secrets. The migration takes its lock with the bounded retry of
`062_client_identity_epoch` (R16a).

**Alternatives considered**: *Backfill from `updated_at`.* Rejected by DB-001: it would present a
configuration change as a credential change.

## R16a — Reconciliation with `main` after the contract was confirmed

**Decision**: The following facts on `main` are newer than the design documents. Each has one answer that keeps the
confirmed contract:

| Fact on `main` | Effect on this feature |
|---|---|
| Migrations `059` to `065` exist | The new pair has the next free number, `066`. The Review Item keeps its ID, DB-059. |
| The Admin API is at `4.4.0` | The delta is stated against `4.4.0`. The target stays `5.0.0`. |
| `20261212-221836-client-id-session-invalidation` is accepted | A credential write that changes the effective stored client ID also increments `client_identity_epoch` and appends one row to `service_client_identity_changes`, in the same transaction. |
| The same decision: a refresh reads the service inside the transaction that stays open across the provider call | Migration `066` takes its exclusive lock with the bounded retry of `062`, not with the single `NOWAIT` attempt of `058`. |

`model.EffectiveClientIDChange` stays the one rule for such a change, and the domain service applies
it to the entity whose version it writes at. `ReplaceCredential` of the scoped writer takes the
change as an argument, and the adapter assigns the epoch. The discovery-backed configuration write
(R9) keeps `UpdateWithClientIdentityChange` for a new registration. A configuration write of an
operator-managed service changes no client ID, so it records nothing. The write touches no session
row: a session of an earlier client ID becomes invalid through the derived rule of that ADR, and its
`upstream_client_id` keeps its value (SR-006).

**Rationale**: Principle II. Without the epoch, a credential write would restore a session after an
A → B → A change of the client ID, against decision 3 of that ADR.

**Alternatives considered**: *Let the adapter detect the change from the locked row.* Rejected: the
rule belongs to the domain, and `UpdateWithClientIdentityChange` already divides the work this way.

## R17 — Errors

**Decision**: The `{"error", "message"}` envelope and the present error values stay. New fixed
messages:

| Status | `error` | Message | Where |
|---|---|---|---|
| `400` | `validation failed` | `<member> is not accepted here; use PUT /api/services/{service-id}/credential` | service configuration write |
| `400` | `validation failed` | `<member> is not accepted here; use the credential member` | service create |
| `400` | `validation failed` | `credential is not accepted here; use PUT /api/services/{service-id}/service-accounts/{service-account-id}/credential` | service-account configuration write |
| `400` | `validation failed` | `client_secret must not be a redaction placeholder` | service create, service credential write |
| `400` | `validation failed` | the present credential validation messages | service credential write |
| `400` | `validation failed` | `a credential write addresses the service by its UUID` (R8) | both credential writes |
| `409` | `conflict` | `issuer_uri or token_endpoint change requires a credential write` (R6) | service configuration write |
| `409` | `conflict` | `credential differs from the stored credential; use PUT /api/services/{service-id}/credential` (R5) | service configuration write |
| `409` | `conflict` | `conversion to a discovery-backed client requires a service without a stored secret` (R7) | service configuration write |
| `409` | `conflict` | `oauth2_flavor change to or from google requires a credential write; use PUT /api/services/{service-id}/credential` (R7) | service configuration write |
| `409` | `conflict` | `leaving discovery management requires a credential write; use PUT /api/services/{service-id}/credential` (R9) | service configuration write |
| `409` | `conflict` | `canonical_id change of a filesystem service requires a credential write; use PUT /api/services/{service-id}/credential` (R6) | service configuration write |
| `412` | `precondition failed` | present text | both credential writes |
| `428` | `precondition required` | `If-Match is required` | both credential writes |

The configuration write has six fixed `409` messages; the contract delta has one example for
each. Messages name a member or a rule and never repeat a value. They follow `repolint`'s
`errortext` rules.

**Rationale**: API-008 and SR-004. Fixed text is testable and cannot leak input.

**Alternatives considered**: *RFC 9457 problem documents.* Rejected: API-008 keeps the envelope.

## R18 — Telemetry

**Decision**: Two new storage spans with constant names, `storage.update_configuration.thirdparty_provider`
and `storage.replace_credential.thirdparty_provider`, each with a description in
`docs/reference/telemetry-descriptions.yaml`; `just telemetry-doc` regenerates
`docs/reference/telemetry.md`. Both use `startStorageSpan` and add no attribute. No new metric. The inbound HTTP
spans of the four new routes come from `otelchi`.

**Rationale**: OPENTELEMETRY.md requires a constant span per storage operation and forbids
credentials and principals in metrics. A counter of credential changes would repeat the audit
record.

**Alternatives considered**: *Reuse `storage.update.thirdparty_provider` for all three statements.*
Rejected: an operator could not tell a credential write from a configuration write in a trace.

## R19 — Decision record and architecture documents

**Decision**: One new ADR, written with status "Accepted" in this PR. Its file stem is its UTC
creation time and the slug `separate-credential-writes`; this plan calls it "the new ADR" until
the file exists. It records: the symmetric rule (FR-001 to FR-004), the two credential resources,
the destination rule, the conversion rule, Google-flavor handling, required `If-Match` on
credential writes, the read shape without a placeholder, and the stakeholder's confirmation of
the contract (API-005).

| ADR | Effect |
|---|---|
| `20261202-083036-service-put-keeps-stored-client-secret` | superseded |
| `041-oauth2-client-secret-file-overrides` | partly superseded: source transitions by full replacement |
| `044-client-registration-independent-of-authentication` | partly superseded: mode transitions by full replacement |
| `040-protected-resource-discovery-and-dcr` | partly superseded: conversion of a discovery-backed service to a manual client |
| `20261125-154231-service-accounts-stored-jwt` | partly superseded: decision 7, credential in the update |

Each of the five files gets a note that names the new ADR. `ARCHITECTURE.md` gets Admin API
`5.0.0` in section 5, the new ADR in section 10, the two new stored events in section 4.3, the
rewritten credential paragraphs of the sections "3.1.5. Encryption Vault for OAuth Tokens" (the
second of two headings with that number), 3.1.z and 3.1.z.1, and the glossary terms Configuration Write, Credential Write, Service Credential, Credential
Metadata and Token Destination. The root `AGENTS.md` gets the ADR index row and the glossary rows.

Vocabulary (Principle V, architecture review of pull request #737): the feature uses
"discovery-backed", the term `ARCHITECTURE.md` already uses, and no second term for that state;
the member `managed_by` keeps its name. The glossary entry of Service Credential states that its
secret material is the existing ClientCredential. Credential Metadata states that, unlike the
service-account Credential Summary, it holds no fingerprint. Credential Write states that it is
an Admin API write and unrelated to the authorization-code credential write of Callback
Generation. The service record keeps the verb `credential_changed`, because a service credential
write also changes mode, source and destination, which `credential_rotated` would misname.

**Rationale**: Principle II (a deviation from a merged ADR needs a superseding ADR) and Principle
V. One ADR is enough because the five changes follow from one rule.

**Alternatives considered**: *One ADR per superseded decision.* Rejected: the reader would have to
join five documents to see one rule.

## R20 — Admin API 5.0.0 and the consumers in the repository

**Decision**: `api/admin/openapi.yaml` moves to `5.0.0` as the first implementation step, from
[contracts/admin-credential-openapi.yaml](./contracts/admin-credential-openapi.yaml). The schemas
`StoredServiceCredentialsRequest`, `ManualStoredServiceCredentialsRequest`,
`ManualStoredServiceSecretRetentionRequest` and the description section "Stored Client Secret
Retention (Admin API 3.2.0)" are removed. No example or enum contains `REDACTED`.

Consumers that change in the same delivery:

| Area | Files |
|---|---|
| E2E builders | `tests/e2e/fixtures/services.go` (`ValidGoogleServiceRequest`, `ValidGitHubServiceRequest`, `CredentialServiceRequest`), `tests/e2e/fixtures/service_account.go` (`ServiceAccountUpdateBody`) |
| E2E suites that write or read service credentials | `oauth2_secret_file_*` (6), `thirdparty_cimd_service`, `thirdparty_cimd_public_service`, `thirdparty_client_registration`, `thirdparty_public_client`, `thirdparty_protected_resource_*` (5), `oauth2_provider_flavor`, `oauth2_provider_github_flavor`, `service_accounts_lifecycle`, `service_accounts_register`, `service_protected_resources`, `service_icons`, `object_metadata`, `canonical_resource_ids`, `provider_authorization_params`, `token_exchange`, `frontend/service_icons_test.go` |
| E2E suite migrated and retained | `service_client_secret_retention_test.go` (migrated to Admin API `5.0.0` requests so the end-to-end conflicting manual vs discovered endpoint precedence and token-refresh journey stays covered) |
| Integration, Docker-backed (`just test-integration-infra`) | `tests/integration/infra/service_credential_source_api_test.go`, `tests/integration/infra/credential_source_metadata_test.go` |
| Integration, process-level on embedded PostgreSQL (`just test-integration-postgres`) | `internal/config/credential_files_runtime_test.go` (asserts top-level `credential_source`, `client_id` and the placeholder `client_secret`), `cmd/agentic-identity-broker/credential_files_integration_test.go` (asserts the filesystem response at the top level only) |
| Go callers of the removed operations | `internal/domain/thirdparty/service_test.go` (CIMD transitions through `Update`), `internal/domain/thirdparty/service_account_service_test.go` (`ServiceAccountUpdate` literals with `Credential`), `tests/integration/storage/infra/thirdparty_service_test.go` (public-to-confidential and discovery-to-manual through `Update`), and the four `credential_source*_test.go` suites of `internal/domain/thirdparty/` |
| Scripts | `scripts/setup-dev-data.sh` (also reads `client_id` from the list), `scripts/seed-sample-data.sh`, `scripts/register-mock-thirdparty-service.sh` |
| User documentation | `docs/guides/manage-agents-and-services.md` (new contract and the 4.x migration table, FR-031), `docs/reference/api.md`, `docs/api/enduser-api.md`, `docs/api/protected-resource-subresources.md`, `docs/reference/token-exchange.md`, `docs/concepts/encryption.md`, `docs/resources/security.md`, `docs/configuration.md` (credential-files section text), `charts/agentic-identity-broker/README.md`, `examples/config/README.md`, `mocks/third-party-service/README.md` |

`web/` makes no Admin API call and does not change.

**Rationale**: FR-030 and the assumption that repository consumers change with the contract.
The inventory comes from a search of every `POST` and `PUT` on `/api/services` and of every read
of the five removed members in `tests/`, `scripts/`, `docs/`, `charts/`, `examples/`, `mocks/`
and the test files of `cmd/` and `internal/` outside `internal/adapters/http/`. The two
process-level tests run in the same recipe as the storage tests, so they fail between the
foundation phase and the consumer phase; the phase gates in between run the storage packages
by name.

**Alternatives considered**: *A compatibility alias for 4.x bodies.* Rejected by FR-030.

## R21 — What does not change

**Decision**: No configuration key, Helm value, CDK resource, ExtProc code, End-User API member or
React component changes. No dependency is added. Encryption uses `ports.EncryptionPort` with
`domainencryption.NewServiceBranchKeySubject`. Token acquisition, session handling and the
filesystem credential reader are untouched.

**Rationale**: Spec, Out of Scope, and SR-001, SR-006, SR-007. Checked against
`internal/ports/config.go` (no parameter reads the changed code paths) and the consumer inventory
of R20.

**Alternatives considered**: none.

## Findings outside the scope of this feature

These are described here and not planned. The maintainer decides whether to file an issue for
each.

1. **A body built from a read of a discovery-backed service is refused.** The read response
   contains the read-only `endpoints` and `discovery.client_method` members, and the handler
   answers `400` when a protected-resource discovery write repeats either member. The
   read-modify-write of User Story 1 therefore requires the operator to omit both `endpoints` and
   `discovery.client_method` for discovery-backed services. No requirement of #694 changes this.
2. **Service audit records carry no operator.** `service.thirdparty.provider_created`,
   `provider_updated` and `provider_deleted` have no `operator_principal`, although LOGGING.md
   section 8 asks for one on each audit record. This feature adds the operator only to the two new
   credential records (R15).
