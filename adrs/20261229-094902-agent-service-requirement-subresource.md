# Targeted Changes to One Service Requirement of an Agent

**Status**: Accepted
**Date**: 2026-12-29
**Feature**: `20261222-090335-agent-service-requirements` (issue #771)

## Context

An administrator can change the service requirements of an agent only with a replacement of the whole agent definition. A field that the request omits is cleared, and a change that another administrator made in between is lost.

Admin API 4.5.0 adds five operations under `/api/agents/{agent-id}/service-requirements`. They list, add, read, set and remove one requirement at a time. The agent definition then has two write paths. They must reach the same decisions, except where this ADR states a difference, and they must not lose an accepted change.

`20261127-190555-capability-model` decision 3 already serializes agent, permission-set and capability writes with the capability-model write lock. That lock does not cover agent deletion. It can also end early when PostgreSQL ends its session (issue #688).

## Decision

1. **Part of the Agent aggregate.** The sub-resource changes one element of the Agent aggregate. The service identifies the element inside one agent. The requirements stay in the JSONB column `agents.service_requirements`. There is no child table and no migration. A targeted change writes only this column and `updated_at`.
2. **Scope of the rules.** The checks of the service, its scopes, the requirement type and the scope combination apply only to the requirement that the request writes. An outdated scope in another requirement does not block the change. Coverage and grantability always apply to the complete resulting set, through the same function as a full replacement. This is the only difference between the rules of the two write paths. The sub-resource has no operation that replaces the whole set. `PUT /api/agents/{agent-id}` stays the way to change requirements that depend on each other.
3. **Lock order and strength.** Each targeted change takes two locks in this order:
   1. the capability-model write lock;
   2. the row of the agent, with `SELECT ... FOR NO KEY UPDATE`.

   The definition is read after the row lock, in the same transaction, and a domain callback applies the rules between this read and the write. A write path that needs both locks uses the same order. The adapter locks the written service with `FOR SHARE` directly before the update.

   `FOR NO KEY UPDATE` excludes each other writer and each deletion of the agent, as `FOR UPDATE` does. It does not block `FOR KEY SHARE`, which refresh-token rotation and each insert with a foreign key to `agents` take. These requests do not wait for an administrator's change.
4. **Audit.** A stored change writes the existing `agents.agent.updated` record, with the same keys as a full replacement. The sets before and after come from the transaction that made the change. There is no new event.

## Consequences

- Concurrent targeted changes are applied one after the other, also when the write lock ends early.
- The two write paths differ on purpose for outdated scopes. A later change must not remove this difference as if it were a defect.
- A full replacement with an old copy of the agent still overwrites targeted changes. The Admin API has no conditional requests for agents.
- A targeted change uses at most three connections of a replica: the write lock, the row lock, and one for the reads of the callback.
- `coding-standards/LOGGING.md` section 8 has an exception for the key set of `agents.agent.updated`.

## Alternatives Considered

- **A child table**, as `030-normalize-protected-resources` introduced for protected resources. Rejected. Protected resources need uniqueness across all services. A service requirement needs it only inside one agent, and the aggregate enforces it.
- **Only the write lock.** Rejected. It does not cover agent deletion, and it can end early.
- **`FOR UPDATE`.** Rejected. It is correct, but unrelated requests of the agent would wait.
- **Compare-and-set on `updated_at` with retries.** Rejected. It needs a retry limit and an error that the contract does not have.
- **A check of every requirement on each targeted change.** Rejected. An administrator could then not repair several outdated requirements one at a time.
- **New event names for each operation.** Rejected. A consumer would have to combine two event families to follow one agent.

## Compliance

- Principle I: a rule that cannot be checked rejects the change, and nothing is stored.
- Principle II: no accepted ADR is superseded. `20261127-190555-capability-model` decision 3 permits writes on their own transactions under the write lock and requires reads from storage.
- Principle VI: the rules are in `agents.Service`. The adapter locks, reads and writes.
- Principle IX: one focused port, `ports.AgentServiceRequirementRepository`, with tests on PostgreSQL and the production migrations.
