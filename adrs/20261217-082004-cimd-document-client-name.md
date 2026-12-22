# Publish the Broker Client Name in Hosted CIMD Documents

**Status**: Accepted
**Date**: 2026-12-17
**Feature**: 046-cimd-upstream-client, Increment 3 (issue #753)
**Supersedes (in part)**: [044-client-registration-independent-of-authentication](044-client-registration-independent-of-authentication.md), decision 3 (D-C), only its exact member list

## Context

[044-client-registration-independent-of-authentication](044-client-registration-independent-of-authentication.md) D-C fixes the members of the CIMD public document: `client_id`, `redirect_uris`, `grant_types`, `response_types`, and `token_endpoint_auth_method`. Feature 046 FR-023 fixes the CIMD confidential document the same way. Neither document has `client_name`.

The [MCP authorization specification, client registration (2026-07-28)](https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/client-registration) requires a Client ID Metadata Document to include at least `client_id`, `client_name`, and `redirect_uris`. The same revision deprecates Dynamic Client Registration in favour of CIMD. Authorization servers that enforce this rule reject the broker's documents. An operator can create a CIMD service, but no user can connect.

The deployment-wide `third_party_oauth2.client_name` already names the broker or its platform in DCR requests under [040-protected-resource-discovery-and-dcr](040-protected-resource-discovery-and-dcr.md).

## Decision

When `third_party_oauth2.client_name` is non-blank, both hosted documents, CIMD confidential and CIMD public, also contain `client_name` with that value, unchanged. When the name is absent or whitespace-only, both documents keep their previous members exactly.

The name never comes from the service `display_name` or any other per-service value. The Admin API has no field for it.

The rest of D-C stands: the client identifier URL, status, headers, keyless availability, and the JWK Set `404`. Hosted CIMD still does not require the name, so it never blocks startup or service creation.

## Consequences

- Authorization servers that require `client_name` accept the documents once the name is set. Providers see the same name for DCR and CIMD.
- The End-User API moves to 2.5.0. The change is additive: both closed variants gain `client_name`. The schema marks it optional because the broker omits it when the name is blank.
- Client identifiers, callbacks, and authentication methods stay the same, so existing sessions remain valid. The broker keeps `Cache-Control: public, max-age=300`, but each provider applies its own caching rules.
- A deployment without the name keeps documents that such servers reject. The configuration guide tells operators to set the name for CIMD services.
- No migration, chart template, or CIMD key change is required.

## References

- [Feature 046 specification, Increment 3](../specs/046-cimd-upstream-client/spec.md)
- [End-user OpenAPI contract](../api/enduser/openapi.yaml)
