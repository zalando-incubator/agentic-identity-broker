# Migration 062 Recovery Force Version

**Status**: Accepted
**Date**: 2026-12-29
**Feature**: `20261202-140239-client-id-session-invalidation` (issue #388)
**Supersedes in part**: `20261212-221836-client-id-session-invalidation`, only the `golang-migrate` recovery command (`force 58`) in Consequences → Deployment. Every other decision and consequence of `20261212-221836-client-id-session-invalidation` stays in force.

## Context

Migration `062_client_identity_epoch` follows `061_agent_service_account_links`, not migration `058`. While `specs/20261202-140239-client-id-session-invalidation/data-model.md` §5 and `charts/agentic-identity-broker/README.md` already document `migrate force 61` for recovery after a `062` `lock_not_available` timeout, `20261212-221836-client-id-session-invalidation` retained a stale `force 58` command from before migrations `059`–`061` were added. Because `20261212-221836-client-id-session-invalidation` is already merged to `main`, Constitution Principle II requires a superseding ADR rather than amending it in place.

## Decision

When migration `062_client_identity_epoch` fails with `lock_not_available` after its bounded `NOWAIT` retries, the intact pre-migration schema version is `61` (`061_agent_service_account_links`). Operators recover the dirty `golang-migrate` state with `migrate force 61` before retrying the upgrade outside a session sweep, matching `charts/agentic-identity-broker/README.md` and `specs/20261202-140239-client-id-session-invalidation/data-model.md` §5.

## Consequences

- Operators recovering from a timed-out `062_client_identity_epoch` run force `golang-migrate` to version `61` rather than `58`, avoiding attempts to re-apply already-committed migrations `059`–`061`.
- No code, schema, or chart change is required; `charts/agentic-identity-broker/README.md` already documents `migrate force 61`.

## Alternatives considered

- **Edit `adrs/20261212-221836-client-id-session-invalidation.md` in place.** Rejected: that ADR is already merged to `main`, and Constitution Principle II forbids amending a merged ADR in place.
