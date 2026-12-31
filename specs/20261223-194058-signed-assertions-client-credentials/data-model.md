# Data Model: Broker-signed assertions for `jwt_bearer` and the `client_credentials` kind

**Feature**: `specs/20261223-194058-signed-assertions-client-credentials` | **Research**: [research.md](research.md)

No new aggregate and no new UUID-keyed entity. `ServiceAccount` gains a kind, four credential formats and three status facts. The service-account session keeps its fields and gains a renewal rule.

## Entities

### Service Account (`model.ServiceAccount`)

| Field | Type | Change |
|---|---|---|
| `Kind` | `ServiceAccountKind` | Gains `client_credentials`. Fixed after creation |
| `Scopes` | `[]string` | Unchanged: the ceiling, compared literally as a set for both kinds |
| `Credential` | `Secret` | Unchanged column; the encrypted document has one of five shapes |
| `Summary` | `CredentialSummary` | One shape per format (below) |
| `CredentialExpiresAt` | `*time.Time` | `nil` for every new format |
| `LastTokenRequest` *(new)* | `ServiceAccountLastTokenRequest` | Read-only on the entity: `SucceededAt`, `FailedAt` (`*time.Time`), `FailureClass` (`*TokenRequestFailureClass`). Written only through `ServiceAccountLastTokenRequestRepository` |
| `Version` | `int64` | Unchanged rule. Recording a last-token-request fact does not change it |

Derived, never stored:

| Value | Rule |
|---|---|
| `Narrowing()` | `none` for format `signed_jwt`; `scope` for every other format: `private_key`, `google_service_account_json`, `client_secret`, `private_key_jwt`, and an empty or unknown one, which no write produces |
| `StatusAt(now)` | Unchanged. Every new format states no expiry, so the status is `ready` |
| `CeilingContains(required)` | Literal set comparison for `jwt_bearer` and `client_credentials`; any other kind is unsupported |

### Kind and format matrix

| `kind` | `format` | Token request | Token endpoint | Narrowing |
|---|---|---|---|---|
| `jwt_bearer` | `signed_jwt` | none: the stored JWT is handed out | — | `none` |
| `jwt_bearer` | `private_key` | JWT-bearer grant, broker-signed assertion | `token_endpoint` of the credential | `scope` |
| `jwt_bearer` | `google_service_account_json` | JWT-bearer grant, broker-signed assertion | `token_uri` of the JSON | `scope` |
| `client_credentials` | `client_secret` | client-credentials grant, secret | token endpoint of the service | `scope` |
| `client_credentials` | `private_key_jwt` | client-credentials grant, client assertion | token endpoint of the service | `scope` |

The format decides signing, narrowing and renewal; the kind selects the accepted formats. A source fails with `ErrServiceAccountDecryption` when the format inside the decrypted document differs from the summary's or does not belong to the account's kind. A format of the other kind is refused. An update may change the format within the kind.

### Credential input and validation

All checks run on create and on every update that carries a credential. A refused write stores nothing. Each failure has one constant message ([contracts/admin-api.md](contracts/admin-api.md) § 5).

| Format | Member | Rule |
|---|---|---|
| `private_key` | `issuer`, `subject`, `audience`, `key_id` | Non-empty, at most 1024 bytes, no control character |
| | `token_endpoint` | Token endpoint URL rule (research R6), at most 2048 bytes |
| | `algorithm` | `RS256` or `ES256`, and equal to the algorithm of the key |
| | `private_key_pem` | Private key rule (below) |
| `google_service_account_json` | `service_account_json` | At most 32768 bytes before parsing; spec 018 checks; non-empty `private_key_id`; `private_key` passes the private key rule as RSA; `token_uri` passes the URL rule |
| `client_secret` | `client_id` | Non-empty, at most 512 bytes, no control character |
| | `client_secret` | Non-empty, at most 4096 bytes, no control character |
| | `token_endpoint_auth_method` | Optional; `client_secret_basic` (default) or `client_secret_post` |
| `private_key_jwt` | `client_id` | As above |
| | `key_id` | Non-empty, at most 1024 bytes, no control character |
| | `private_key_pem` | Private key rule |
| every format | members of another format | Refused |
| `signed_jwt` | `use`, `jwt` | Unchanged; `use: assertion` refused |

**Private key rule** (`model.ParseServiceAccountPrivateKey`): at most 16384 bytes; exactly one unencrypted PEM block and nothing after it; PKCS#8, PKCS#1 or SEC1; RSA with at least 2048 bits (signs RS256) or EC P-256 (signs ES256).

### Credential document (plaintext before encryption)

Encrypted under the owning service's `service_id` context, as today. `format` discriminates.

| Format | Members |
|---|---|
| `signed_jwt` | `format`, `use`, `jwt` (unchanged) |
| `private_key` | `format`, `issuer`, `subject`, `audience`, `token_endpoint`, `algorithm`, `key_id`, `private_key_pem` |
| `google_service_account_json` | `format`, `service_account_json` (the submitted text, unchanged) |
| `client_secret` | `format`, `client_id`, `client_secret`, `token_endpoint_auth_method` (always written) |
| `private_key_jwt` | `format`, `client_id`, `key_id`, `private_key_pem` |

### Credential Summary (`model.CredentialSummary`, column `credential_summary`)

| Format | Members |
|---|---|
| `signed_jwt` | `format`, `use`, `iss`, `sub`, `kid`, `exp`, `fingerprint` (unchanged) |
| `private_key` | `format`, `issuer`, `subject`, `audience`, `token_endpoint`, `algorithm`, `key_id`, `fingerprint` |
| `google_service_account_json` | `format`, `client_email`, `key_id`, `token_endpoint`, `fingerprint` |
| `client_secret` | `format`, `client_id`, `token_endpoint_auth_method` |
| `private_key_jwt` | `format`, `client_id`, `key_id`, `fingerprint` |

- **Key Fingerprint**: `SHA256:` and the unpadded base64 SHA-256 digest of the public key's DER `SubjectPublicKeyInfo`. For `signed_jwt` the fingerprint stays the digest of the stored token.
- A client secret has no fingerprint and no other derived value.
- **Rotation**: a submitted credential replaces the stored one when its summary differs, or, for `client_secret`, when the secret differs from the stored one (research R8). A rotation raises the version and clears `LastTokenRequest`.

### Last Token Request (`ServiceAccountLastTokenRequest`)

| State | `SucceededAt` | `FailedAt` | `FailureClass` |
|---|---|---|---|
| No token request yet, or credential replaced | nil | nil | nil |
| Last request succeeded | set | nil | nil |
| Last request failed | kept | set | set |

The last request is the one whose outcome the broker determined last. An earlier outcome that is written late changes nothing.

`TokenRequestFailureClass`: `provider_unavailable`, `provider_client_rejected`, `provider_rejected`, `provider_response_invalid`, `signing_failed`, `credential_unreadable`, `configuration`. The class and the names in the exchange record correspond as [contracts/observability.md](contracts/observability.md) § 4 lists.

The facts appear only on the status resource. They take part in no decision, no reuse rule, no ETag and no audit record of an administrative change.

### Service Account Session (`storage.UserSession`, `principal_kind = agent`)

No field changes. For a token from a provider:

| Field | Value |
|---|---|
| `RequestedScopes` | The effective scopes of the request, sorted and unique |
| `Scope` | The scopes the response stated, or the requested scopes when it stated none. All scopes outside the ceiling are stored as one `(outside ceiling)` |
| `AccessTokenExpiresAt` | Request time plus `expires_in`. A token without a stated lifetime is not stored |
| `TokenType` | `Bearer` |
| `EncryptedRefreshToken` | Always empty; a refresh token in the response is dropped |

**Reuse rule** (`Reusable`, by the account's narrowing):

| Narrowing | Same account, version and requested scopes, and |
|---|---|
| `none` | no stated expiry, or expiry after now (unchanged) |
| `scope` | a stated expiry later than now + 60 s |

**Lifecycle** adds one transition to Step 3:

```text
present ──exchange: token expired or within 60 s of expiry (narrowing scope)──▶ replaced (same row)
```

A failed token request, and a token without a stated lifetime, leave the row as it is. The row is not bound to the service's token endpoint: a token from an earlier endpoint is served until the margin (ADR decision 17). No transition grants access.

## Value objects

| Name | Where | Definition |
|---|---|---|
| Credential Format | `model.CredentialFormat` | Gains four values |
| Narrowing | `model.Narrowing` | Gains `scope` |
| Key Fingerprint | `model.KeyFingerprint` | Digest of an account's public key |
| Signed Assertion | `oauth2session/assertion.go` | JWT signed with an account's key for one token request; never stored, logged or returned |
| Assertion Grant | `oauth2session/token_request.go` | The RFC 7523 §2.1 request that presents an assertion |
| Last Token Request | `model.ServiceAccountLastTokenRequest`; `last_token_request` on the status resource | When the last token request with the current credential succeeded or failed, and why it failed. Diagnosis only; not the derived `status` |
| Token Request Failure Class | `model.TokenRequestFailureClass` | Why the last token request failed |

## Ports

| Port | Change |
|---|---|
| `ports.ServiceAccountRepository` | Signatures unchanged. Reads return `LastTokenRequest`; `Update` clears the three columns when the ciphertext changes |
| `ports.ServiceAccountLastTokenRequestRepository` *(new, `//repolint:drivenport`)* | `RecordTokenSuccess`, `RecordTokenFailure`; conditional on the account version and on no later recorded fact; never touch `version` or `updated_at` |
| `ports.ServiceAccountCeilingReader` | Unchanged; still selects no credential column and none of the new columns |
| `oauth2session.TokenSource` | Unchanged interface. `JWTBearerSource` and `ClientCredentialsSource` implement it |

## Exchange flow after the request-time checks (unchanged order of Step 3)

1. Read the full account, re-read the link, repeat the ceiling check, refuse an account that is not `ready`.
2. Reuse the session under the reuse rule of the account's narrowing.
3. Otherwise, under the session lock: re-read the link, call the source of the account's kind.
4. The source decrypts the document, builds the request (and signs when the format needs it), sends it once and classifies the answer.
5. Store the session when the token states a lifetime; after commit, record the last-token-request fact.
6. `tokenexchange` re-checks grant, declaration and link (`recheckAgentAuthority`) and returns the token.

A failure in step 4 or 5 is a `server_error`; the fact of step 5 is then a failure, when the failure was a token request.

## Glossary changes (`ARCHITECTURE.md` and root `AGENTS.md`)

- **New**: Signed Assertion (signed by the broker with an account's key: the assertion of an Assertion Grant and the client assertion of `private_key_jwt`; never the externally signed `signed_jwt`), Assertion Grant, Key Fingerprint, Token Request Failure Class, Last Token Request.
- **Revised**: Kind (second kind; a `client_credentials` account holds a client that a provider issued, while a BrokerClientCredential is a client that the broker issues to an agent), Client assertion (two key sources: a CIMD client-authentication key with ES256, or an account's own key with RS256 or ES256), GoogleServiceAccountKey (also the content of a `google_service_account_json` credential, whose RSA key is checked on the write and which is parsed for each token request; the key on a service of flavor `google` keeps its rule and is not used for accounts), Credential Format (five formats), Narrowing (`scope`), Credential Summary (one shape per format), Token Source (may sign, call a token endpoint and narrow, as the Credential Format decides), Excess Access (also from a provider's `scope`), Service Account Session (renewed on demand, 60 s margin), Service Account (a private key, a Google key file or a client registration; last token request on the status).
