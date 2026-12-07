# ADR: Agent labels in locally minted token claims

**Status**: Accepted
**Date**: 2026-12-04
**Supersedes (in part)**: `20261127-130441-object-labels-annotations`, “No runtime effect and no telemetry”, for Agent labels in local token-claims CEL only.
**Issue**: #606

## Context

Operators need selected Agent labels in broker-minted JWTs. Both local OAuth2 grants and local-mode impersonation already use the same token-claims evaluator and a resolved Agent. Exposing metadata in credential extraction or authorization is unnecessary for that use case.

## Decision

1. Expose `agent.labels` as a copied `map<string, string>` in `oauth2_authorization_server.local.token_claims_expression`. It is always present, empty when the Agent has no labels or no broker Agent is available. Preserve literal keys and values, including empty values and any stored broker-reserved prefix. Reserved keys are still forbidden on Admin writes; their projection assigns them no built-in claim semantics. No labels are automatically minted: configuration must select each desired claim (or explicitly select the map).
2. Apply this to all locally minted access tokens: client credentials, authorization code, refresh, hybrid's local grants, and local-mode impersonation. For impersonation, use only the audience-resolved target Agent, never client/actor/subject credential claims. Signed and explicitly unverified subjects, human and agent categories, share the same projection. Keep impersonation authorization and per-role extraction environments unchanged. Labels cannot replace signature verification, subject binding, category checks, consent, or scope policy.
3. Annotations and labels of Services, Permission Sets, and Service Accounts remain excluded. There is no change to proxy-issued tokens, third-party exchange, consent, approvals, AuthZEN, ExtProc, or OPA. Base-claim protection remains unchanged.
4. Use the Agent snapshot loaded by the current issuance request through the existing repository/client-resolution path; do not cache labels separately or persist them in codes or refresh sessions. There is no additional cross-request staleness window. A write completed before that lookup is visible; a write racing after it may not affect that request. No wall-clock maximum is promised for an in-flight request. Existing JWTs retain their claims until expiry (configured local `token_ttl`); label changes do not revoke them.
5. Retain the existing Admin API authentication/authorization boundary and metadata validation. No new role, label-specific permission, or stronger authentication is introduced. Admin Agent writers are trusted to influence configured token claims, just as administrators already control Agent identity and scope configuration. Deployments must treat access to those writes as claim-issuance authority when enabling label-derived claims. Existing mutation audit records identify the resource, writer and operation; do not add label values or previous values to logs or the event ledger. These records are not a historical reconstruction of minted claims. That limitation is accepted rather than leaking arbitrary metadata into telemetry.
6. A missing label indexed without a guard remains a CEL evaluation error and fails token issuance closed. Use membership guards for optional labels. Labels carry no secrecy guarantee: any explicitly projected value becomes visible to token recipients.

## Consequences

The change needs no new dependency, configuration parameter, migration, API shape, builder wiring, or telemetry signal. The existing immutable Object Metadata accessor supplies a defensive copy. Operators opt in through existing claims configuration, must review downstream trust in those claims, and must not store secrets in labels. Existing expressions not using labels are unchanged.

## References

- `specs/20261204-153127-agent-label-token-claims/`
- `specs/025-oauth2-server/spec.md`
- `specs/037-oauth2-user-impersonation/spec.md`
- `specs/054-agent-subject-impersonation/spec.md`
- `031-unverified-subject-unsigned-jwt`
- `045-agent-subject-impersonation`
