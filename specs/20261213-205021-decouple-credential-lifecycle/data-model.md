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
| Token Destination | `IssuerURI`, `Endpoints.TokenEndpoint` | configuration write when no stored operator secret is held; otherwise credential write |
| Flavor boundary | `Flavor` to or from `google` | credential write |
| Bookkeeping | `ID`, `Version`, `CreatedAt`, `UpdatedAt` | every accepted write |

New field:

| Field | Type | Rule |
|---|---|---|
| `CredentialChangedAt` | `*time.Time` (UTC) | `nil` for a credential that was set before this feature. Set to the request time by create, by each accepted credential write and by a discovery write that stores a new client. Never changed by a configuration write of a manual service. |

Removed from the entity: the transport flags `ClientSecretProvided` and `ClientSecretRetained` and
the method `RedactedCopy`. The other presence flags (`CredentialSourceProvided`,
`ClientRegistrationProvided`, `ClientIDProvided`) stay for create and for the credential write.

Invariants:

1. A service always has a valid credential state: one of the modes below.
2. A configuration write never changes a Service Credential field of a manual service.
3. A stored operator secret is paired only with the Token Destination for which the operator
   supplied it.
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
| holds a stored operator secret | `credential_source` is `stored`, `secret_stored` is true and `managed_by` is `operator` | destination rule, conversion rule |
| discovery-managed | `managed_by` is `discovery` | choice of the configuration write path, credential write conversion |
| credential block differs | a stated `credential_source`, `client_registration`, `token_endpoint_auth_method` or `client_id` is not equal to the stored value | echo rule |

### Token Destination

The pair of `issuer_uri` and the resolved token endpoint. Two destinations are equal when both
members are equal after the normalisation that the model already applies.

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
| Discovery-managed (DCR or CIMD) | `stored` | set by discovery | set by discovery | set by discovery | never from an operator | true for a DCR confidential client |

The present model functions decide which members each mode accepts; the table summarises them and
adds no rule.

A discovery-managed state is not reachable by a credential write. A credential write on a
discovery-managed service selects one of the other modes and ends discovery management.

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
| 2 | `protected_resources` present without `If-Match` (unchanged) | `428` |
| 3 | service not found | `404` |
| 4 | echoed `credential` block differs | `409` |
| 5 | `oauth2_flavor` changes to or from `google` | `409` |
| 6 | `discovery.resource_url` added while a stored operator secret is held | `409`, no outbound request |
| 7 | `discovery.resource_url` removed from a discovery-managed service (FR-010 (c)) | `409` |
| 8 | `issuer_uri` differs while a stored operator secret is held | `409`, no outbound request |
| 9 | configuration validation (present rules) | `400` |
| 10 | resolved token endpoint differs while a stored operator secret is held | `409` |
| 11 | version differs at the write | `412` with `If-Match`, else `409` |

An accepted write changes configuration columns, `updated_at` and `version`, also when the body
equals the stored configuration: the write is not compared with the stored state (FR-025). A
discovery-managed service follows the present rules of
`040-protected-resource-discovery-and-dcr` after check 7. On that path the broker never decrypts
a stored secret, and it encrypts only the secret of a client that a new dynamic registration
returned.

### Service credential write (`PUT /api/services/{service-id}/credential`)

| # | Check | Answer | Rejection record |
|---|---|---|---|
| 1 | no operator principal | `401` | no |
| 2 | `If-Match` absent | `428` | no |
| 3 | `If-Match` weak or malformed | `400` | no |
| 4 | body not valid JSON, too large, or with an unknown member | `400` | no (no service is read) |
| 5 | service not found (reached only with a well-formed `If-Match`) | `404` | no |
| 6 | credential rules ([R8](./research.md#r8--the-service-credential-write)) | `400` | yes |
| 7 | precondition on stored state: sessions exist for an issuer, audience or discovery change; no usable CIMD key | `409` | yes |
| 8 | version differs | `412` | no |
| 9 | encryption or storage failure | `500` | no (present `Error` record) |

Accepted write, by what the request states:

| Request states | Changes besides the seven credential columns |
|---|---|
| credential only | none |
| `issuer_uri` and/or `endpoints` (source `stored`, with a secret) | Token Destination; endpoints resolved as a configuration write resolves them |
| `oauth2_flavor: google` with a JSON key | `Flavor`, and the client ID, token endpoint and issuer that the key defines |
| another flavor on a Google-flavor service | `Flavor`, and the stated destination |
| any operator credential on a discovery-managed service | discovery source, DCR credential and discovery timestamps are cleared |

Always: `CredentialChangedAt` is the request time, `Version` increases by one, `UpdatedAt` is the
request time, and `CredentialSourceTransitioned` is `stored OR source changed`.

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
| 3 | `If-Match` weak or malformed | `400` |
| 4 | service or account not found (reached only with a well-formed `If-Match`) | `404` |
| 5 | credential breaks a rule of `20261125-154231-service-accounts-stored-jwt` | `400`, record `service.service_account.credential_rejected` |
| 6 | version differs | `412` |
| 7 | same fingerprint, format and use as stored | `200`, same ETag, nothing written, no record |
| 8 | otherwise | `200`, new summary, new ETag, record `service.service_account.credential_rotated` |

## Ports

### `ports.ThirdpartyOAuth2ProviderScopedWriter` (new, `internal/ports/thirdparty_provider.go`)

| Method | Contract |
|---|---|
| `UpdateConfiguration(ctx, entity, expectedVersion)` | Writes configuration columns, `updated_at` and `version + 1` when the stored version equals `expectedVersion`. Replaces protected resources under the present rule. Keeps the present session-count conflicts. Never writes a credential column. |
| `ReplaceCredential(ctx, entity, expectedVersion)` | Writes the credential columns, `credential_changed_at`, `updated_at`, `version + 1`, and the destination, flavor and discovery columns that the entity changed, when the stored version equals `expectedVersion`. Keeps the present session-count conflicts. Never writes another configuration column. |

Errors are `storage.StorageError` values: `not_found`, and `conflict` that wraps the present
version and session sentinels. The interface is marked `//repolint:drivenport`.

`ThirdpartyOAuth2ProviderRepository` is unchanged in shape. Its `Create` and its read methods also
carry `credential_changed_at`. Its `Update` stays for the discovery-managed configuration write.

`ServiceAccountRepository` is unchanged.

### Domain service operations (`internal/domain/thirdparty`)

| Operation | Replaces | Decrypts |
|---|---|---|
| `ThirdpartyOAuth2ProviderService.UpdateConfiguration` | `Update` | no (operator-managed: no encryption either; discovery-managed: encrypts only a newly registered client's secret) |
| `ThirdpartyOAuth2ProviderService.ReplaceCredential` | the credential branches of `Update` | no (encrypts) |
| `ThirdpartyOAuth2ProviderService.Describe`, `DescribeAll` | `Get` and `List` for the Admin API reads | no |
| `ServiceAccountService.ReplaceCredential` | the credential branch of `Update` | no (encrypts) |
| `ServiceAccountService.Update` | itself, without `Credential` | no |

Removed: `requestsStoredSecretRetention`, `retainStoredClientSecret`,
`prepareRetainedSecretUpdate`, `changedClientValidationError`.

The names are working names for the tasks; the contracts above are what the plan fixes.

## PostgreSQL schema — migration `059_add_service_credential_changed_at`

Up, in one transaction, with the lock convention of `058_capability_metadata`:

```sql
SET LOCAL statement_timeout = '1s';

DO $migration$
BEGIN
    LOCK TABLE thirdparty_oauth2_services IN ACCESS EXCLUSIVE MODE NOWAIT;

    ALTER TABLE thirdparty_oauth2_services
        ADD COLUMN credential_changed_at TIMESTAMPTZ;
END
$migration$;
```

Down drops the column under the same lock. There is no default, no backfill and no index: the
column is read with its row and never filtered on. The migration reads no row, so it cannot touch
`client_secret_encrypted`, `credential_source_transitioned` or session rows (DB-003).

`service_accounts` and every other table are unchanged.

## State transitions of the Service Credential

```mermaid
stateDiagram-v2
    [*] --> OperatorManaged: create with credential
    [*] --> DiscoveryManaged: discovery create
    OperatorManaged --> OperatorManaged: credential write (any operator mode)
    DiscoveryManaged --> DiscoveryManaged: configuration write (refresh, issuer change)
    DiscoveryManaged --> OperatorManaged: credential write with an operator credential
    OperatorManaged --> OperatorManaged: configuration write (credential unchanged)
```

No transition leads to a state without a credential, and none leads from operator-managed to
discovery-managed (see [R7](./research.md#r7--conversions-on-the-configuration-write-and-a-difference-between-the-spec-and-the-code)).

## Glossary entries (`ARCHITECTURE.md` and the root `AGENTS.md`)

| Term | Definition |
|---|---|
| **Configuration Write** | The update of a service or service account that owns every member except secret material. It cannot create, replace or erase an operator-supplied secret. |
| **Credential Write** | The replacement of an entity's credential through its `credential` resource. It states the complete credential, requires `If-Match`, and leaves configuration unchanged except for a Token Destination or flavor that it names. |
| **Service Credential** | How one ThirdpartyOAuth2Service identifies and authenticates itself at its provider: source, registration, authentication method, client ID and secret material. One per service; replaced whole. |
| **Credential Metadata** | The non-secret view of a Service Credential in every read: its mode, client ID, whether a secret is stored, who manages it (`operator` or `discovery`) and when it last changed. Contains no digest of a secret. Admin API schema `ServiceCredentialMetadata`. Not the service-account Credential Summary. |
| **Token Destination** | The issuer and resolved token endpoint to which a stored operator secret is sent. A change needs a Credential Write that supplies the secret again. |
