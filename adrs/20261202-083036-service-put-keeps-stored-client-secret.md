# Keep the Stored Client Secret on Service PUT

**Status**: Superseded by [20261223-153900-separate-credential-writes](20261223-153900-separate-credential-writes.md)
**Date**: 2026-12-02

## Context

Operators must resend a client secret to replace a stored static confidential service, even when they only change its icon. GET returns `"REDACTED"` instead of the secret, so it cannot supply the credential for that update.

The operator confirmed retention on 2026-12-01. On 2026-12-02, the operator confirmed Admin API 3.2.0 and chose to preserve the existing meaning of a literal `"REDACTED"` input. An operator who builds a PUT from a GET response must remove `client_secret` first to keep the credential.

## Decision

A manual replacement (no `discovery.resource_url`) keeps the persisted secret only if all of these conditions are true:
- The request's secret is absent after normalization.
- The request's `token_endpoint_auth_method` is absent or null.
- The request's `client_registration` is not `cimd`.
- The request's flavor is not `google`.
- The request's effective `credential_source` is `stored`. Omission resolves to the persisted source.
- The request's `client_id` is non-empty.
- The persisted service has source `stored` (or a legacy empty source).
- The persisted service has an empty `TokenEndpointAuthMethod`.
- The persisted service is not CIMD.
- The persisted service's flavor is not `google`.
- The persisted service has `Discovery.ResourceURL == nil` and `Discovery.ClientMethod == ""`.
- The persisted service has an encrypted `Secret`.

When the request and persisted service meet these conditions, the request must keep `client_id`, `issuer_uri`, and the resolved `Endpoints.TokenEndpoint` equal to the persisted values. Otherwise the request fails with `client_secret is required when client_id, issuer_uri, or token_endpoint changes`. If the request or persisted service does not meet the conditions, existing validation and messages apply unchanged.

A Google-flavor service stores a JSON key, not a shared secret.

Omission, `null`, and an empty string count as absent. `"REDACTED"` remains a literal non-empty credential on POST and PUT. Send a new non-empty secret to rotate it. Google-flavor updates still require the plaintext JSON key because the broker derives the client ID and endpoints from it.

The domain keeps retained ciphertext unchanged under the existing `service_id` encryption context. An icon-only update does not encrypt the secret with the current backend. A rotation still does. The write uses the persisted version read with the ciphertext, so a concurrent rotation cannot be overwritten by retention.

This decision partly supersedes [036-public-client-token-endpoint-auth](036-public-client-token-endpoint-auth.md) in § “Relation to ADR 017”: “The update fails unless it also supplies a client secret.” It also partly supersedes the rule in [041-oauth2-client-secret-file-overrides](041-oauth2-client-secret-file-overrides.md) that omission preserves only `credential_source`.

## Consequences

- An eligible full replacement no longer needs the secret for icon, scope, or other unrelated changes.
- A change to the client ID, issuer, or resolved token endpoint still requires an explicit secret.
- The Admin API moves to 3.2.0. Some previously rejected requests now succeed. Existing valid credential writes keep their meaning.
- No endpoint, schema migration, or new audit event is required.

## Acceptance cases

Each case starts with an eligible stored service and maps to one test in [`service_client_secret_retention_test.go`](../tests/e2e/service_client_secret_retention_test.go).

- **US1-S1**: Change the icon in a GET-derived PUT and remove `client_secret`. The PUT succeeds, and the next token request uses the original client ID and secret.
- **US1-S2**: Add a scope without sending `client_secret`. The PUT succeeds, and the next token request uses the original secret.
- **US1-S3**: Send a new non-empty secret. The next token request uses the new secret.
- **US2-S1**: Change the token endpoint without sending `client_secret`. The PUT returns `400` with the error in the decision. The service and ETag stay unchanged.
- **US2-S2**: Change the client ID without sending `client_secret`. The same error and unchanged state apply.
- **US2-S3**: Change the issuer without sending `client_secret`. The same error and unchanged state apply.

## References

- [008-encryption-context-optimization](008-encryption-context-optimization.md)
- [Admin OpenAPI contract](../api/admin/openapi.yaml)
