# Data Model: Decouple the Credential Lifecycle of Services and Service Accounts from Entity Updates

**Feature**: `specs/20261213-205021-decouple-credential-lifecycle` | **Date**: 2026-12-14

No entity, aggregate or typed ID is added. Two aggregates get a second write operation, one value
object is added as a read view, and one column is added. Decisions refer to
[research.md](./research.md).

## Aggregates

### ThirdpartyOAuth2Service (`model.ThirdpartyOAuth2ProviderEntity`)

Identity, version and the consistency boundary are unchanged. The fields form two groups that
change through different writes.

| Group | Fields | Changed by |
|---|---|---|
| Configuration | `DisplayName`, `CanonicalID`, `IconSVG`, `Flavor` (`standard`, `github`), `IssuerURI`, `Endpoints`, `Discovery`, `Scopes`, `ProtectedResources`, `AuthorizationParams`, `Metadata` | configuration write |
| Service Credential | `CredentialSource`, `ClientRegistration`, `TokenEndpointAuthMethod`, `ClientID`, `Secret`, `CredentialSourceTransitioned`, `CredentialChangedAt` (new) | create, credential write, discovery selection |
| Token Destination | `IssuerURI`, `Endpoints.TokenEndpoint` | configuration write when no operator secret is held; otherwise credential write |
| Filesystem binding key | `CanonicalID` of a service with source `filesystem` | credential write with source `filesystem` (FR-035); the configuration write for every other service |
| Flavor boundary | `Flavor` to or from `google` | credential write |
| Bookkeeping | `ID`, `Version`, `CreatedAt`, `UpdatedAt` | every accepted write |
| Client identity history | `ClientIdentityEpoch` and its change rows (`20261212-221836-client-id-session-invalidation`) | credential write and discovery write that change the effective stored client ID |

New field:

| Field | Type | Rule |
|---|---|---|
| `CredentialChangedAt` | `*time.Time` (UTC) | `nil` for a credential that was set before this feature. Set to the request time by create, by each accepted credential write and by a discovery write that stores a new client, in the same statement as the client (FR-036). Never changed by a configuration write of an operator-managed service, or by a discovery refresh that keeps the client. |

Removed from the entity: the transport flags `ClientSecretProvided` and `ClientSecretRetained` and
the method `RedactedCopy`. The other presence flags (`CredentialSourceProvided`,
`ClientRegistrationProvided`, `ClientIDProvided`) stay for create and for the credential write.

Invariants:

1. A service always has a valid credential state: one of the modes below.
2. A configuration write never changes a Service Credential field of an operator-managed
   service. On a discovery-backed service it may replace the broker-issued client in a new
   registration, and then writes client, secret and `CredentialChangedAt` together (FR-036).
3. An operator secret, stored or mounted, is paired only with the Token Destination for which the
   operator supplied it, and a mounted one only with its binding key.
4. `CredentialSourceTransitioned` becomes true when a credential write changes the source and is
   never reset.
5. No write changes `upstream_client_id` of a session.

### ServiceAccount (`model.ServiceAccount`)

Unchanged fields and invariant (an account always holds one valid credential). The credential, its
summary, its expiry and the derived status now change only through the credential write.
`CanonicalID`, `Scopes` and `Metadata` change through the configuration write. `ID`, `ServiceID`
and `Kind` stay fixed.

## Value objects

### ServiceCredentialMetadata

The non-secret view of a Service Credential (spec: Credential Metadata). It is derived from the
entity on each read, is never stored, and implements `slog.LogValuer`. The Admin API schema has
the same name, `ServiceCredentialMetadata`. No schema is named `ServiceCredential`: that term
means the credential with its secret material, which no response contains.

| Member | Type | Derivation |
|---|---|---|
| `credential_source` | `stored`, `filesystem` | `CredentialSource` |
| `client_registration` | `static`, `cimd` | `ClientRegistration` |
| `token_endpoint_auth_method` | `null`, `none`, `private_key_jwt`, `client_secret_basic`, `client_secret_post` | `TokenEndpointAuthMethod`; `null` when none is stored |
| `client_id` | string, absent for `filesystem` | `ClientID`; for a Google-flavor service the client ID that the key defined |
| `secret_stored` | boolean | source is `stored` and the `Secret` is not absent |
| `managed_by` | `operator`, `discovery` | `discovery` when `Discovery.ResourceURL` is stored, else `operator` |
| `changed_at` | RFC 3339 time or `null` | `CredentialChangedAt` |

It contains no secret, no digest of a secret, no value from a Google key other than the client ID,
and no file path (SR-005).

In a log record the group has the same members. A `client_id` that is a CIMD client identifier URL
is logged through `security.RedactURL` (LOGGING.md section 6.2).

### Derived predicates

| Predicate | True when | Used by |
|---|---|---|
| holds a stored operator secret | `credential_source` is `stored`, `secret_stored` is true and `managed_by` is `operator` | conversion rule |
| holds an operator secret | holds a stored operator secret, or `credential_source` is `filesystem` | destination rule, binding-key rule |
| discovery-backed | `managed_by` is `discovery` | choice of the configuration write path, credential write conversion |
| credential block differs | a stated `credential_source`, `client_registration`, `token_endpoint_auth_method` or `client_id` is not equal to the stored value | echo rule |

### Token Destination

The pair of `issuer_uri` and the resolved token endpoint. Two destinations are equal when the
stored `issuer_uri` string equals the stated `issuer_uri` string and the stored token-endpoint
string equals the effective token-endpoint string after endpoint resolution (exact string equality;
no URL equivalence or trailing-slash rewriting is assumed).

### Filesystem binding key

The `canonical_id` of a service with source `filesystem`. The broker selects the mounted file pair
by it (`third_party_oauth2.credential_files`). Changing it changes the credential in effect, so
only the credential write changes it (FR-035).

## Credential modes

The valid states of a Service Credential. The rules are those of
`041-oauth2-client-secret-file-overrides`, `044-client-registration-independent-of-authentication`
and `040-protected-resource-discovery-and-dcr`; this feature changes where they are stated, not
what they allow.

| Mode | Source | Registration | Method | `client_id` | Secret in the write | `secret_stored` |
|---|---|---|---|---|---|---|
| Static confidential | `stored` | `static` | absent | from the operator | non-empty client secret | true |
| Static public | `stored` | `static` | `none` | from the operator | none | false |
| CIMD confidential | `stored` | `cimd` | `private_key_jwt` | assigned by the broker | none | false |
| CIMD public | `stored` | `cimd` | `none` | assigned by the broker | none | false |
| Google flavor | `stored` | `static` | absent | read from the key | the JSON key | true |
| Filesystem | `filesystem` | `static` | absent | from the mounted file, not stored | none | false |
| Discovery-backed (DCR or CIMD) | `stored` | set by discovery | set by discovery | set by discovery | never from an operator | true for a DCR confidential client |

The present model functions decide which members each mode accepts; the table summarises them and
adds no rule.

A discovery-backed state is not reachable by a credential write. A credential write on a
discovery-backed service selects one of the other modes and ends discovery management.

## Write operations and outcomes

### Service create (`POST /api/services`)

| Input | Outcome |
|---|---|
| valid configuration and a valid `credential` member | `201`; credential stored; `CredentialChangedAt` is the request time; version 1 |
| top-level `client_id`, `client_secret`, `credential_source`, `client_registration` or `token_endpoint_auth_method` | `400`; nothing created |
| `credential.client_secret` equal to `REDACTED` | `400`; nothing created |
| protected-resource discovery create with a `credential` member | `400`; nothing created (present rule: the broker selects the client) |
| protected-resource discovery create without it | present behaviour; `CredentialChangedAt` is set when discovery stores a client |

Defaults stay: an omitted `credential_source` is `stored`; an omitted `client_registration`
resolves from the method.

### Service configuration write (`PUT /api/services/{service-id}`)

Checks run in this order. The first that fails decides the answer, and nothing is written.

| # | Check | Answer |
|---|---|---|
| 1 | refused member present ([R4](./research.md#r4--members-that-the-service-configuration-write-refuses)) | `400` |
| 2 | `protected_resources` present without `If-Match` (v5 precedence: runs before lookup and configuration validation), or a supplied `If-Match` on any configuration write is weak or malformed | `428` (absent with `protected_resources`) / `400` (malformed supplied `If-Match`) |
| 3 | service not found | `404` |
| 4 | echoed `credential` block differs | `409` |
| 5 | `oauth2_flavor` changes to or from `google` | `409` |
| 6 | `discovery.resource_url` added while a stored operator secret is held | `409`, no outbound request |
| 7 | `discovery.resource_url` removed from a discovery-backed service (FR-010 (c)) | `409` |
| 8 | `issuer_uri` differs while an operator secret is held, or `canonical_id` differs on a filesystem service (FR-035) | `409`, no outbound request, no file read |
| 9 | configuration validation (present rules) | `400` |
| 10 | resolved token endpoint differs while an operator secret is held | `409` |
| 11 | version differs at the write | `412` with `If-Match`, else `409` |

An accepted write changes configuration columns, `updated_at` and `version`, also when the body
equals the stored configuration: the write is not compared with the stored state (FR-025). A
discovery-backed service follows the present rules of
`040-protected-resource-discovery-and-dcr` after check 7, through the full-row `Update`. It compares the version directly after the request
validation, so a stale write sends no outbound request and records no discovery status. On that
path the broker never decrypts a stored secret, and it encrypts only the secret of a client that a
new dynamic registration returned. A new registration writes the new client ID, its ciphertext and
`credential_changed_at` in the same conditional statement as the configuration, and increments
the version once. A refresh that keeps the client leaves those three columns byte-identical. A
refused or failed registration leaves the active configuration, client ID, ciphertext,
`credential_changed_at` and version unchanged while preserving the `040-protected-resource-discovery-and-dcr` status-only discovery
failure write (`RecordDiscoveryFailure`) (FR-036).

An omitted `oauth2_flavor` keeps the stored flavor; it is not inferred from the token endpoint.

### Service credential write (`PUT /api/services/{service-id}/credential`)

| # | Check | Answer | Rejection record |
|---|---|---|---|
| 1 | no operator principal | `401` | no |
| 2 | `If-Match` absent | `428` | no |
| 3 | `If-Match` weak or malformed, or a path identifier that is not a UUID or is the all-zero UUID (FR-037) | `400` | no |
| 4 | body not valid JSON, too large, or with an unknown, repeated or differently spelled member, or with a null `issuer_uri`, `endpoints`, `oauth2_flavor` or `canonical_id` | `400` | no (no service is read) |
| 5 | service not found (reached only with a well-formed `If-Match`) | `404` | no |
| 6 | credential rules ([R8](./research.md#r8--the-service-credential-write)) | `400` | yes |
| 7 | precondition on stored state: sessions exist for an issuer, audience or discovery change; no usable CIMD key | `409` | yes |
| 8 | version differs | `412` | no |
| 9 | encryption or storage failure | `500` | no (present `Error` record) |

Accepted write, by what the request states:

| Request states | Changes besides the seven credential columns |
|---|---|
| credential only, not Google flavor, with a stored token endpoint | none |
| a JSON key on a Google-flavor service, without flavor or endpoints | the client ID and token endpoint that the key defines, in the same statement; an existing valid nonempty issuer is retained, and the issuer is derived from `token_uri` only when empty |
| credential only, on a non-Google service with `discovery.enable_discovery` and without a stored token endpoint | the discovered endpoints of the stored issuer; none when discovery fails |
| `issuer_uri` and/or `endpoints` (source `stored` with a secret, or source `filesystem`) | Token Destination; when only `endpoints` is supplied, stored `issuer_uri` is kept. Stated `endpoints` need both members and are stored as stated, without discovery. `issuer_uri` without `endpoints` uses the stored discovery settings when `enable_discovery` is true; it answers `400` `destination_invalid` when discovery is disabled or fails, when the write ends discovery management, and when a stored `discovery.metadata_url` would resolve an issuer other than the stored one |
| `canonical_id` with source `filesystem` | `CanonicalID`, the binding key (FR-035; no credential file is read during the write, and an unbound key is stored as a valid mode that fails closed at token acquisition) |
| `oauth2_flavor: google` with a JSON key | `Flavor`, and the key-defined client ID and token endpoint (retaining an existing valid nonempty issuer, deriving from `token_uri` only when empty) |
| another flavor on a Google-flavor service, with the complete target credential, `issuer_uri` and `endpoints` | `Flavor` and the stated destination; without a destination the write answers `400` |
| any operator credential on a discovery-backed service | discovery source, DCR credential and discovery timestamps are cleared |

Always: `CredentialChangedAt` is the request time, `Version` increases by one, `UpdatedAt` is the
request time, and `CredentialSourceTransitioned` is `stored OR source changed`. When
`model.EffectiveClientIDChange` reports a change, the write also records it in the client identity
history.

### Service-account configuration write (`PUT .../service-accounts/{service-account-id}`)

| Input | Outcome |
|---|---|
| `scopes`, and optionally `canonical_id`, `metadata`, `kind` equal to the stored kind | present behaviour; credential, summary and fingerprint unchanged |
| a `credential` member with any value | `400`; nothing changes |
| nothing differs from the stored account | `200`, same ETag (unchanged) |

### Service-account credential write (`PUT .../service-accounts/{service-account-id}/credential`)

| # | Check | Answer |
|---|---|---|
| 1 | no operator principal | `401` |
| 2 | `If-Match` absent | `428` |
| 3 | `If-Match` weak or malformed, or a service or account path identifier that is not a UUID (FR-037) | `400` |
| 4 | service or account not found (reached only with a well-formed `If-Match`) | `404` |
| 5 | credential breaks a rule of `20261125-154231-service-accounts-stored-jwt` (including an expired JWT, even when it repeats the stored JWT) | `400`, record `service.service_account.credential_rejected` |
| 6 | version differs | `412` |
| 7 | valid credential with the same fingerprint, format and use as stored | `200`, same ETag, nothing written, no record |
| 8 | otherwise | `200`, new summary, new ETag, record `service.service_account.credential_rotated` |

## Ports

### `ports.ThirdpartyOAuth2ProviderScopedWriter` (new, `internal/ports/thirdparty_provider.go`)

| Method | Contract |
|---|---|
| `UpdateConfiguration(ctx, entity, expectedVersion)` | Writes configuration columns, `updated_at` and `version + 1` when the stored version equals `expectedVersion`. Replaces protected resources under the present rule. Keeps the present session-count conflicts. Never writes a credential column. |
| `ReplaceCredential(ctx, entity, expectedVersion, identityChange)` | Writes the credential columns, `credential_changed_at`, `updated_at`, `version + 1`, and the destination, flavor, binding-key (`canonical_id`) and discovery columns that the write changes, when the stored version equals `expectedVersion`. For a Google-flavor entity it always writes the key-defined client ID and token endpoint and the validated issuer (retained when nonempty, derived when empty). Keeps the present session-count conflicts. When `identityChange` is set, increments `client_identity_epoch` and appends the change row in the same transaction ([R16a](./research.md#r16a--reconciliation-with-main-after-the-contract-was-confirmed)). Never writes another configuration column. |

Errors are `storage.StorageError` values: `not_found`, and `conflict` that wraps the present
version and session sentinels. The interface is marked `//repolint:drivenport`.

`ThirdpartyOAuth2ProviderRepository` is unchanged in shape. Its `Create`, its read methods and
its full-row `Update` and `UpdateWithClientIdentityChange` also carry `credential_changed_at`. The
full-row writes stay for the discovery-backed configuration write only, and write the client columns
and `credential_changed_at` in one conditional statement (FR-036).

`ServiceAccountRepository` is unchanged.

### Domain service operations (`internal/domain/thirdparty`)

| Operation | Replaces | Decrypts |
|---|---|---|
| `ThirdpartyOAuth2ProviderService.UpdateConfiguration` | `Update` | no (operator-managed: no encryption either; discovery-backed: encrypts only a newly registered client's secret) |
| `ThirdpartyOAuth2ProviderService.ReplaceCredential` | the credential branches of `Update` | no (encrypts) |
| `ThirdpartyOAuth2ProviderService.Describe`, `DescribeAll` | `Get` and `List` for the Admin API reads | no |
| `ServiceAccountService.ReplaceCredential` | the credential branch of `Update` | no (encrypts) |
| `ServiceAccountService.Update` | itself, without `Credential` | no |

Removed: `requestsStoredSecretRetention`, `retainStoredClientSecret`,
`prepareRetainedSecretUpdate`, `changedClientValidationError`.

The names are working names for the tasks; the contracts above are what the plan fixes.

## PostgreSQL schema — migration `066_add_service_credential_changed_at`

Up, in one transaction, with the bounded lock retry of `062_client_identity_epoch`:

```sql
LOCK TABLE thirdparty_oauth2_services IN ACCESS EXCLUSIVE MODE NOWAIT;  -- up to 40 attempts, 250 ms apart

ALTER TABLE thirdparty_oauth2_services
    ADD COLUMN credential_changed_at TIMESTAMPTZ;
```

A token refresh reads the service in a transaction that stays open across the provider call
(`20261212-221836-client-id-session-invalidation`, decision 6), so a single `NOWAIT` attempt, as in
`058_capability_metadata`, would often fail. The retry never queues an exclusive lock behind live
traffic.

Down drops the column under the same lock. There is no default, no backfill and no index: the
column is read with its row and never filtered on. The migration reads no row, so it cannot touch
`client_secret_encrypted`, `credential_source_transitioned` or session rows (DB-003).

`service_accounts` and every other table are unchanged.

## State transitions of the Service Credential

```mermaid
stateDiagram-v2
    [*] --> OperatorManaged: create with credential
    [*] --> DiscoveryBacked: discovery create
    OperatorManaged --> OperatorManaged: credential write (any operator mode, rebind, flavor change)
    DiscoveryBacked --> DiscoveryBacked: configuration write (refresh keeps the client; issuer change registers a new one)
    DiscoveryBacked --> OperatorManaged: credential write with an operator credential
    OperatorManaged --> OperatorManaged: configuration write (credential unchanged)
```

No transition leads to a state without a credential, and none leads from operator-managed to
discovery-backed (see [R7](./research.md#r7--conversions-on-the-configuration-write-and-a-difference-between-the-spec-and-the-code)).

## Glossary entries (`ARCHITECTURE.md` and the root `AGENTS.md`)

| Term | Definition |
|---|---|
| **Configuration Write** | The update of a service or service account that owns every member except secret material. It cannot create, replace or erase an operator-supplied secret. |
| **Credential Write** | The Admin API replacement of an entity's credential through its `credential` resource, addressed by UUID. It states the complete credential, requires `If-Match`, and leaves configuration unchanged except for a Token Destination, flavor or filesystem binding key that it names. Unrelated to the authorization-code credential write of Callback Generation. |
| **Service Credential** | How one ThirdpartyOAuth2Service identifies and authenticates itself at its provider: source, registration, authentication method, client ID and secret material. Its secret material is the ClientCredential. One per service; replaced whole. |
| **Credential Metadata** | The non-secret view of a Service Credential in every read: its mode, client ID, whether a secret is stored, who manages it (`operator` or `discovery`) and when it last changed. Contains no digest of a secret. Admin API schema `ServiceCredentialMetadata`. Unlike the service-account Credential Summary, it holds no fingerprint. |
| **Token Destination** | The issuer and resolved token endpoint to which an operator secret, stored or mounted, is sent. A change needs a Credential Write that states the credential again. |
