# Quickstart: Validate Agent Grants and Service-Account Links

**Feature**: `specs/20261211-122920-agent-grants-account-links` | **Spec**: [spec.md](spec.md) | **Contracts**: [contracts/admin-api.md](contracts/admin-api.md), [contracts/migrations-059-061.md](contracts/migrations-059-061.md), [contracts/observability.md](contracts/observability.md)

This guide describes how to validate the feature. Every suite below uses embedded PostgreSQL through `tests/postgrestest`, so it needs no Docker.

## Prerequisites

```bash
just install-tools
just postgres-prefetch
```

## 1. Static checks and unit tests

```bash
just check
just test
```

Expected:

- Table-driven `capability.AgentGrantSelection` and selected-entry `ServiceView` composition tests pass. They cover `EffectiveForAgent` service exclusions, mandatory/optional combinations (a mandatory Agent ServiceRequirement alone adds no required link), raw-union deduplication and the deliberate difference from runtime `servicescope.Cover`. No duplicate MandatoryServices/ScopesByService rule is introduced.
- The `model.ServiceAccount.CeilingContains` tests pass: literal containment for `jwt_bearer`, `drive` not containing `drive.readonly`, colon scopes literal, and an unknown or empty kind returning `ErrServiceAccountKindUnsupported` even for empty required scopes. A self-grant write with a linked unsupported-kind account answers `400` naming the service, including for a scope-less service.
- The `consent.AgentGrantService`, `agents.Service` link, and service-account link-protection tests pass. They include the audit key-set assertions of contracts/observability.md and service-owned duplicate-after-resolution, future-expiry and unknown-agent checks. No-op tests fully revalidate before comparing order-independent membership/expiry, retaining saved arrays/bytes, timestamps and revision after declaration/capability-entry reordering.
- The AgentGrantService dependency allow-list test rejects human-state/ledger dependencies, including service-owned helper dependencies and mutable AgentRepository injection; only read-only AgentGrantAgentReader.Get/GetByCanonicalID is permitted for UUID/canonical target resolution. Both human consent and AgentGrantSelection use the shared declared/mandatory-set checks while keeping their distinct omission semantics.
- Every capability-model writer's locked validation uses the storage-backed resolver; ordinary read/runtime paths retain the TTL cache. Stale-cache regressions cover agent, permission-set, capability-group and human/self-grant writers.

## 2. Migrations and repositories

```bash
just test-integration-postgres
```

Expected:

- The tests in contracts/migrations-059-061.md § Tests pass.
- The PostgreSQL repository tests show that every human-kind method ignores agent-kind rows with the same principal text. A reflection inventory of every human grant/session port method, including UserGrantQueryRepository and UserSessionQueryRepository, matches the executed isolation matrix exactly, so new or stale methods without behavioral coverage fail. New/narrowed interfaces have at most seven methods; the three one-method all-kind protection counters retain existing expiry semantics and are tested separately.
- `AgentGrantRepository` incarnation/version predicates hold: create/read/delete/recreate never reuses an ETag, and both old conditional PUT and DELETE fail. Unconditional Save retries use fresh validation and cannot silently update a recreated row.
- Two-instance cache-warm/scope-change/rewrite tests prove locked reads bypass stale caches. Batched ceiling reads validate one coherent snapshot, not an impossible combination of independently passing ceilings.
- Both rollback-guard insertion races serialize before either kind column is dropped. Generated session owner references reject invalid owners and cascade without altering same-text human state.
- A link foreign-key violation maps to `400` on agent writes and to `409` on account deletion.

## 3. Acceptance journeys

```bash
just test-e2e-backend
```

Expected: every `It` listed in plan.md § Testing Strategy passes. One `It` maps to each acceptance scenario 1.1–4.3.

## 4. Validate the upgrade and rollback boundary

A1, D1–D5 and ADR1 were approved by mjungsbluth on 2026-12-11 in
[comment 7635141751](https://github.com/zalando-incubator/agentic-identity-broker/pull/725#issuecomment-7635141751).
The governing decision is the relocated
[20261211-130600-agent-self-grants-and-service-account-links](../../adrs/20261211-130600-agent-self-grants-and-service-account-links.md).
The frozen spec/plan's proposal wording does not make these items pending.

The approved D3 transition deliberately interrupts broker availability. Mixed kind-unaware/kind-aware brokers on schema 059 or later are unsupported, including read-only legacy brokers. A failed old insert does not isolate old readers/deleters. Follow contracts/migrations-059-061.md § Upgrade and binary rollback boundary.

Validate with the transition tests in `just test-integration-postgres` and Scenario 4.3 in `just test-e2e-backend`:

1. Seed and read human grants/sessions at historical schema 058, including UUID-looking principals. Drain requests and close all legacy-shaped fixture servers/jobs before migration.
2. With no broker active, apply production migrations 059–061. Start only new kind-aware production Builder servers; create a colliding self-grant and verify human data/content/ciphertext remain unchanged and isolated.
3. Stop and restart a compatible kind-aware binary at schema 061; both kinds remain isolated. Never test old-binary startup on this schema as a supported rollback.
4. Verify rollback preflight and the guarded 059 down refuse agent rows. Before any real down sequence, stop every broker/job and preflight agent-row absence, so 061 does not discard account choices before discovering that 059 cannot roll back.
5. After explicit agent-row cleanup, keep all brokers stopped through 061/060/059 down. At verified schema 058, restart the historical fixture and read preserved human state. If any down step fails, leave brokers stopped pending a compatible recovery. Account links lost by 061 down must be re-established after re-upgrade.

#473 inherits canonical UUID session owners, owner FK and cascade, or must supersede that
shape with an ADR and migration. These transition/isolation fixtures do not authorize a
machine-session writer. Approved D5 is a future #473 design obligation: saved explicit
membership intersects current `EffectiveForAgent` eligibility, links and ceilings, subject to
expiry and current mandatory conditions. Its runtime validation must deny requested access
until repair on mismatch/missing link/unsupported kind/ceiling failure, never silently trim,
auto-fill or expand membership. Runtime scopes stay with `servicescope.Cover`, including
agent caps. Do not expect or claim that runtime behavior in this feature's validation.

## 5. Manual walkthrough (optional)

Start the broker as described in `CONTRIBUTING.md`. Then follow spec.md Journeys 1–3 against the admin server with the request bodies shown there:

1. Create the Platform service, the `platform-triage` account (ceiling `[read, write, drive]`), the Read and Write capabilities, the Reader and Operator sets, and the `triage-bot` agent.
2. Send a complete desired agent definition to `PUT /api/agents/{id}`, using the returned
   agent UUID and repeating every unrelated field and existing link to keep. Include
   `service_account_links` with service UUID keys and account UUID values. The response echoes
   the map. Validate that omission, `null` and `{}` each clear links on ID PUT and External ID
   reconciliation, with isolated fixtures rather than an agent whose choices must be retained.
3. Send `PUT /api/agents/{id}/self-grant` with the Operator/Write selection. The response is `201` with an opaque ETag such as `"aa0e8400-e29b-41d4-a716-446655440030:1"`, and the body includes Reader/Read. Copy that full ETag; do not parse or construct it.
4. Read with and without `Prefer: reference-id=canonical`; both return identical saved UUID body bytes/ETags and no `Preference-Applied` or preference-related `Vary`. Rename the Reader permission set's canonical ID to `platform-reader` without changing its UUID/capabilities and repeat both reads: bytes and ETag remain identical. Reorder unchanged agent permission-set declarations and the sets' capability entries; both reads must still return those saved bytes and ETag. Send the original UUID body back with `If-Match` set to the returned full ETag. The response is `200` with the same bytes and ETag, even when the preference is supplied. Canonical input references still resolve on later writes.
5. Send `DELETE` with a stale `If-Match`. The response is `412`. Delete with the current ETag, recreate with the same body, then verify both PUT and DELETE with the old incarnation's validator return `412` and preserve the recreated grant. Delete with its new ETag.
6. Delete the account. The response is `409` until you remove the link from the agent.

Run [Grant an agent capabilities for its own use](../../docs/guides/manage-agents-and-services.md#grant-an-agent-capabilities-for-its-own-use)
as written, substituting returned fixture UUIDs. Check the complete definition replacement,
explicit Operator/Write choice plus mandatory Reader/Read, saved-body conditional no-op,
revocation preserving links and human state, and final unlink before account deletion against
`api/admin/openapi.yaml`. Each step must produce the documented result. This quickstart defines
validation procedures and expected outcomes, not evidence that any particular run passed.
