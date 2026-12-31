# Contract: Admin API 4.5.0

**Target**: `api/admin/openapi.yaml` (`4.4.0` → `4.5.0`). Every change adds a member or an enum value (API-001 to API-009). It needs approval item A1 of [plan.md](../plan.md).

Operations, paths, status codes, `ETag` and `If-Match` rules of the service-account resources do not change. The request-body limit stays 512 KiB.

## 1. Kinds, formats, narrowing

| `kind` | `credential.format` | `narrowing` |
|---|---|---|
| `jwt_bearer` | `signed_jwt` | `none` |
| `jwt_bearer` | `private_key` *(new)* | `scope` *(new)* |
| `jwt_bearer` | `google_service_account_json` *(new)* | `scope` |
| `client_credentials` *(new)* | `client_secret` *(new)* | `scope` |
| `client_credentials` | `private_key_jwt` *(new)* | `scope` |

- `ServiceAccountRequest.kind` and `ServiceAccount.kind`: enum `[jwt_bearer, client_credentials]`.
- `ServiceAccount.narrowing`: enum `[none, scope]`, read-only. `scope` means the broker asks the provider for exactly the scopes of the request.
- `kind` cannot change on update. `format` may change within the kind.

## 2. Credential (write-only)

`ServiceAccountCredential` stays a `oneOf` discriminated by `format`. Each schema has `additionalProperties: false`. `SignedJwtCredential` is unchanged.

### `PrivateKeyCredential` (`format: private_key`, kind `jwt_bearer`)

| Member | Type | Required | Rule |
|---|---|---|---|
| `format` | string | yes | `private_key` |
| `issuer` | string | yes | 1–1024 bytes; `iss` of the assertion |
| `subject` | string | yes | 1–1024 bytes; `sub` of the assertion |
| `audience` | string | yes | 1–1024 bytes; `aud` of the assertion |
| `token_endpoint` | string (URI) | yes | at most 2048 bytes; HTTPS, no user information, no fragment. HTTP is accepted for a loopback host, and for any host only with `security.skip_thirdparty_https_validation` |
| `algorithm` | string | yes | `RS256` or `ES256`; must fit the key |
| `key_id` | string | yes | 1–1024 bytes; `kid` of the assertion header |
| `private_key_pem` | string, write-only | yes | at most 16384 bytes; one unencrypted PEM key (PKCS#8, PKCS#1 or SEC1): RSA of at least 2048 bits or EC P-256 |

### `GoogleServiceAccountJsonCredential` (`format: google_service_account_json`, kind `jwt_bearer`)

| Member | Type | Required | Rule |
|---|---|---|---|
| `format` | string | yes | `google_service_account_json` |
| `service_account_json` | string, write-only | yes | at most 32768 bytes; the key file as text. `type` is `service_account`; `client_email`, `private_key`, `private_key_id`, `token_uri` and `client_id` are non-empty; `private_key` is an RSA key of at least 2048 bits; `token_uri` passes the `token_endpoint` rule |

### `ClientSecretCredential` (`format: client_secret`, kind `client_credentials`)

| Member | Type | Required | Rule |
|---|---|---|---|
| `format` | string | yes | `client_secret` |
| `client_id` | string | yes | 1–512 bytes |
| `client_secret` | string, write-only | yes | 1–4096 bytes |
| `token_endpoint_auth_method` | string | no | `client_secret_basic` (default) or `client_secret_post` |

### `PrivateKeyJwtCredential` (`format: private_key_jwt`, kind `client_credentials`)

| Member | Type | Required | Rule |
|---|---|---|---|
| `format` | string | yes | `private_key_jwt` |
| `client_id` | string | yes | 1–512 bytes; `iss` and `sub` of the client assertion |
| `key_id` | string | yes | 1–1024 bytes |
| `private_key_pem` | string, write-only | yes | as for `private_key`; the algorithm follows from the key |

A `client_credentials` account requests its token at the token endpoint of the service it belongs to.

## 3. Credential summary (read-only)

`CredentialSummary` stays a `oneOf` discriminated by `format`. `SignedJwtCredentialSummary` is unchanged.

| Schema | Required members | Notes |
|---|---|---|
| `PrivateKeyCredentialSummary` | `format`, `issuer`, `subject`, `audience`, `token_endpoint`, `algorithm`, `key_id`, `fingerprint` | |
| `GoogleServiceAccountJsonCredentialSummary` | `format`, `client_email`, `key_id`, `token_endpoint`, `fingerprint` | `key_id` is the file's `private_key_id`, `token_endpoint` its `token_uri` |
| `ClientSecretCredentialSummary` | `format`, `client_id`, `token_endpoint_auth_method` | No fingerprint |
| `PrivateKeyJwtCredentialSummary` | `format`, `client_id`, `key_id`, `fingerprint` | |

`fingerprint` of the three key formats: pattern `^SHA256:[A-Za-z0-9+/]{43}$`; `SHA256:` and the unpadded base64 SHA-256 digest of the public key (DER `SubjectPublicKeyInfo`). Equal keys have equal fingerprints, whatever PEM form was submitted. The description of `SignedJwtCredentialSummary.fingerprint` is unchanged.

No response contains a private key, a client secret, the Google JSON or an assertion.

## 4. Status

`ServiceAccountStatus` gains one optional member. `status`, `failure_reason` and `credential_expires_at` keep their values and meaning.

| Member | Type | Rule |
|---|---|---|
| `last_token_request` | object, optional | Present once the broker has requested a token for this account with its current credential. Absent for a `signed_jwt` account |
| `last_token_request.succeeded_at` | date-time, nullable, required | Time of the last successful token request |
| `last_token_request.failed_at` | date-time, nullable, required | Time of the most recent token request, when it failed; `null` after a success |
| `last_token_request.failure_class` | string, nullable, required | With `failed_at`: `provider_unavailable`, `provider_client_rejected`, `provider_rejected`, `provider_response_invalid`, `signing_failed`, `credential_unreadable`, `configuration` |

- A failed token request never changes `status`: the account stays `ready` and the next exchange tries again.
- Replacing the credential removes `last_token_request`.
- The member is not part of the account representation and has no effect on the `ETag`.
- The description states that the value is recorded on a best-effort basis and is for diagnosis only. It shows the last recorded outcome: a request that the provider answered with a token which the broker could not store, or which had expired when the broker received it, is not recorded, so an earlier failure stays visible. A success states that the broker obtained a token, not that an exchange delivered it.

Example (spec Journey 4, step 3):

```json
{
  "status": "ready",
  "failure_reason": null,
  "credential_expires_at": null,
  "last_token_request": {
    "succeeded_at": "2026-12-23T10:59:30Z",
    "failed_at": "2026-12-23T12:05:00Z",
    "failure_class": "provider_rejected"
  }
}
```

## 5. Validation messages (`400`, `ServiceAccountValidationError`)

Each message is constant. None contains a submitted value. One example per rule is added to the OpenAPI document.

| Rule | `message` |
|---|---|
| Unknown or missing kind | `kind must be jwt_bearer or client_credentials` *(changed)* |
| Format not of kind `jwt_bearer`, or missing | `credential.format must be signed_jwt, private_key or google_service_account_json for kind jwt_bearer` *(changed)* |
| Format not of kind `client_credentials`, or missing | `credential.format must be client_secret or private_key_jwt for kind client_credentials` |
| Member of another format | `credential.<member> is not allowed for format <format>` (one constant per member and format) |
| Missing or empty member | `credential.<member> is required` |
| Member too long or with a control character | `credential.<member> must be at most <n> bytes without control characters` |
| `algorithm` value | `credential.algorithm must be RS256 or ES256` |
| `algorithm` does not fit the key | `credential.algorithm must match the key: RS256 for an RSA key, ES256 for an EC P-256 key` |
| `token_endpoint` | `credential.token_endpoint must be an HTTPS URL without user information or fragment` |
| PEM too large | `credential.private_key_pem must be at most 16384 bytes` |
| PEM not one unencrypted private key | `credential.private_key_pem must be one unencrypted PEM private key` |
| Key type or size | `credential.private_key_pem must be an RSA key of at least 2048 bits or an EC P-256 key` |
| Google JSON too large | `credential.service_account_json must be at most 32768 bytes` |
| Google JSON fails a spec 018 check | `credential.service_account_json must be a Google service-account key with type service_account and non-empty client_email, private_key, token_uri and client_id` |
| Google JSON without key ID | `credential.service_account_json must state a non-empty private_key_id` |
| Google key | `credential.service_account_json private_key must be an RSA key of at least 2048 bits` |
| Google `token_uri` | `credential.service_account_json token_uri must be an HTTPS URL without user information or fragment` |
| `token_endpoint_auth_method` | `credential.token_endpoint_auth_method must be client_secret_basic or client_secret_post` |

Unchanged: the `signed_jwt` messages, `credential is required`, `kind cannot be changed`, and the body error for an unknown member or a body over 512 KiB.

## 6. Descriptions

- The Service Accounts section of the document description replaces its one-row table with the table of § 1 and states: the broker signs assertions only for presentation at the provider's token endpoint; an agent receives the provider's access token; the ceiling is compared literally for both kinds.
- The self-grant description ("literal comparison for `jwt_bearer`") names both kinds.
- The `ServiceAccountRequest` description keeps "without changing the `jwt_bearer` shape" for the later kinds (#474, #476, #477).

## 7. Unchanged

Agents, `service_account_links`, self-grants, the session sweep result, labels and annotations on service accounts.
