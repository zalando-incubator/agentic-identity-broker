# Feature Specification: Labels and Annotations on Agents, Services, Permission Sets, and Service Accounts

**Feature Branch**: `speckit/issue-427`

**Created**: 2026-11-27

**Status**: Draft

**Input**: [Issue #427 — Kubernetes-style labels and annotations on Agents, Services, and Permission Sets](https://github.com/zalando-incubator/agentic-identity-broker/issues/427)

**Amended**: 2026-11-27, after PR #577 merged into `release/v0.2`, to add Service Accounts (User Story 4)

Operators can attach Kubernetes-style **labels** and **annotations** to Agents, third-party OAuth2
Services, Permission Sets, and Service Accounts through the Admin API. Labels categorize a resource, for example
`deployment=local` or `team.example.com/owner=platform`, and are designed to become policy input in
a later feature. Annotations hold non-identifying information for tools and people, such as the
GitOps source and revision of an Agent definition. Metadata is admin-only: no end-user response
or view carries labels or annotations.

This feature stores, validates, and returns metadata. Labels and annotations play no part in
authorization, token claims, approval matching, or telemetry until a separate, accepted ADR wires
labels into CEL and OPA.

## Clarifications

### Session 2026-11-27

- Q: Should end users see an Agent's labels as read-only chips in their delegation overview and agent detail, or should all labels stay admin-only for now? → A: All metadata stays admin-only. End-user API, SPA chips, and the end-user story are out of scope and become a follow-up.
- Q: When a Service update sends `"metadata": null`, should the broker reject it with `400`, or treat it as clearing all labels and annotations? → A: Reject with `400 validation failed` on all three resources; `{}` is the only way to clear.

### Amendment 2026-11-27 — Service Accounts

- Q: Should Service Accounts carry labels and annotations as well? → A: Yes, in a follow-up PR against `release/v0.2` that amends this specification (maintainer request).
- Q: What does a Service Account `PUT` that omits `metadata` do? → A: It keeps the stored metadata, as that `PUT` already keeps an omitted `canonical_id` and `credential`, and as Service `PUT` keeps omitted metadata. Making omission uniform across resources is tracked in issue #581.
- Q: How is a metadata-only change audited, given that Service Account updates are audited per changed aspect? → A: With a new `service.service_account.metadata_changed` event, last in precedence, whose `changes` list gains `metadata`. No record carries a metadata key or value.
- Q: The Service Account request body is capped at 64 KiB, which cannot hold the largest valid annotation map. → A: Raise the cap to 512 KiB, as for Agent `PUT`. No new cap is introduced.

### Amendment 2026-12-11 — One omitted-metadata rule (issue #581)

- Q: Should an Agent or Permission Set `PUT` that omits `metadata` keep the stored value, as Service and Service Account `PUT` do, or should all four clear it? → A: Keep it on every update; `{}` clears. A client that predates metadata would otherwise strip labels that already reach token claims and OPA input. ADR `20261211-151203-uniform-object-metadata-omission` partly supersedes the write matrix of `20261127-130441-object-labels-annotations`. US1.4, US3.2, Journey 2, FR-013, FR-015 and the write-policy flowchart below are amended.
- Q: How does a collection `PUT` treat an omitted `metadata`? → A: As a preserved field, like `client_id` and `canonical_id`. A reconcile that omits `metadata` and changes nothing else is a no-op.

## User Scenarios & Testing *(mandatory)*

Each numbered acceptance scenario requires one corresponding E2E scenario under `tests/e2e/`
(Constitution XIII). The feature has no browser scenarios.

### User Story 1 - Categorize and Annotate an Agent, Including by GitOps Reconciliation (Priority: P1)

An operator, or a GitOps controller acting through the Admin API, gives an Agent labels and
annotations when it creates, updates, or reconciles the Agent by External ID. The broker stores the
maps exactly as sent. A reconcile with the same maps in a different key order changes nothing. A
reconcile that changes only one label is a real, audited update.

**Why this priority**: Agents are the resource operators most need to categorize, and the GitOps
controller needs a place to record provenance. Reconcile replay must stay a no-op, or every
controller sync would rewrite and audit every Agent.

**Independent Test**: Create an Agent with labels and annotations, read it back, reconcile it by
External ID with reordered maps, then with one changed label, and compare `updated_at` and the
mutation audit records.

**Acceptance Scenarios**:

1. **US1.1 — Create with metadata**: **Given** an authorized Admin API caller, **When** the caller creates an Agent with `metadata.labels` and `metadata.annotations`, **Then** the `201` response and later reads and listings return both maps with exactly the submitted keys and values.
2. **US1.2 — Reordered replay is a no-op**: **Given** an Agent reconciled by External ID with labels and annotations, **When** the caller reconciles it again with an otherwise identical definition whose map keys appear in a different order, **Then** the response is `200` with the unchanged representation, `updated_at` is unchanged, nothing is written, and no mutation audit record is emitted.
3. **US1.3 — Label-only change is an update**: **Given** the same Agent, **When** the caller reconciles it with one label value changed and nothing else changed, **Then** the response is `200` with the new label, `updated_at` advances, and one mutation audit record is emitted. The audit record contains no label or annotation keys or values.
4. **US1.4 — Replacement and omission on Agent writes** *(amended 2026-12-11)*: **Given** an Agent with labels and annotations, **When** the caller sends an ID-addressed `PUT` or an External-ID reconcile that sends `metadata: {}` or omits only `annotations`, **Then** each empty or omitted map is stored as empty, and the response omits empty maps. **When** the caller omits `metadata`, **Then** the stored metadata is kept, and a reconcile that changes nothing else is a no-op with no write or audit record. An Agent created without `metadata` has none.
5. **US1.5 — Null metadata is rejected, null maps are empty**: **Given** an Agent with metadata, **When** the caller sends `metadata` as `null` on create, update, or reconcile, **Then** the broker returns `400 validation failed` and the stored Agent is unchanged. **When** the caller sends `labels` or `annotations` as `null`, as Go clients do for an empty map, **Then** the broker treats that map as empty.

---

### User Story 2 - Reject Ambiguous, Malformed, or Reserved Metadata (Priority: P1)

Because labels will become policy input, the broker validates every key and value strictly and
literally. It never trims, case-folds, or normalizes them, and it rejects keys reserved for the
broker. A rejection never echoes the offending key or value.

**Why this priority**: A future policy that matches `exposure=external` must not be dodged with
`exposure=external ` or a look-alike key, and broker-defined labels must not collide with operator
keys. Validation that is lax now cannot be tightened later without breaking stored data.

**Independent Test**: Submit each invalid input class from FR-005 to FR-011 on each resource and
check for `400 validation failed`, an unchanged stored resource, and an error message that contains
neither the key nor the value.

**Acceptance Scenarios**:

1. **US2.1 — Invalid label keys and values**: **Given** an authorized caller, **When** the caller writes an Agent, Service, or Permission Set with a label key or value that violates FR-005 or FR-006, such as a value with trailing whitespace, a 64-character name, an uppercase prefix, or two `/` separators, **Then** the broker returns `400 validation failed` and stores nothing.
2. **US2.2 — Reserved prefix**: **Given** an authorized caller, **When** the caller writes a label or annotation whose key prefix is `agenticidentitybroker.dev` or a subdomain of it, such as `policy.agenticidentitybroker.dev/tier`, **Then** the broker returns `400 validation failed` and stores nothing. The prefix `example.agenticidentitybroker.dev.evil.com/` is an ordinary, allowed prefix.
3. **US2.3 — Size limits**: **Given** an authorized caller, **When** the caller writes an Agent by ID-addressed `PUT` or External-ID reconcile with 65 labels, or with annotations whose keys and values total 65,537 UTF-8 bytes, **Then** the broker returns `400 validation failed`. On both paths, 64 labels and annotations of exactly 65,536 bytes are accepted, even when every annotation value byte is sent as a `\u00XX` JSON escape.
4. **US2.4 — No echo**: **Given** any rejected metadata write, **When** the caller reads the error response, **Then** the message names the failing map and rule category, for example `metadata.labels contains an invalid value`, and contains neither the submitted key nor the submitted value.
5. **US2.5 — Literal matching**: **Given** an Agent labeled `exposure=external`, **When** the caller writes another Agent labeled `Exposure=external`, **Then** both writes succeed, both Agents are returned with their keys exactly as sent, and the two keys are distinct.

---

### User Story 3 - Categorize Permission Sets and Services (Priority: P2)

An operator attaches labels and annotations to Permission Sets and Services. A sent `metadata`
replaces both maps, and an update that omits it keeps the stored metadata (amended 2026-12-11).

**Why this priority**: Permission-set labels such as `sensitivity=high` are the second planned
policy input. Services need the same categorization. Both reuse the shared validation from User
Story 2.

**Independent Test**: Create and replace a Permission Set with and without metadata, and update a
Service with and without metadata, then read both back.

**Acceptance Scenarios**:

1. **US3.1 — Permission Set create and read**: **Given** an authorized caller, **When** the caller creates a Permission Set with labels and annotations, **Then** the response, reads, and listings return both maps unchanged.
2. **US3.2 — Permission Set PUT without metadata keeps it** *(amended 2026-12-11)*: **Given** a Permission Set with metadata, **When** the caller replaces it with a `PUT` that omits `metadata`, **Then** the stored labels and annotations are unchanged, the response returns them, and `updated_at` advances. **When** the caller then sends `metadata: {}`, **Then** the stored metadata is empty and the response omits `metadata`.
3. **US3.3 — Service update preserves omitted metadata**: **Given** a Service with labels and annotations, **When** the caller updates the Service without a `metadata` field, **Then** the stored metadata is unchanged.
4. **US3.4 — Service update replaces whole metadata**: **Given** the same Service, **When** the caller updates it with `metadata: {"labels": {"tier": "gold"}}`, **Then** the stored labels are exactly `{"tier": "gold"}`, the stored annotations are empty, and no previously stored key survives. `metadata: {}` clears both maps, and `metadata: null` returns `400 validation failed` without changing the Service.
5. **US3.5 — Unselected metadata has no runtime effect**: **Given** Agents, Services, and Permission Sets with labels and annotations and a local claims policy that does not select Agent labels, **When** a user consents, an agent exchanges a token, and a tool call needs approval, **Then** the consent decisions, issued token claims, and approval matching are identical to those for the same resources without metadata, and no end-user response, including the delegation overview and agent detail, carries `metadata`.

### User Story 4 - Categorize Service Accounts (Priority: P2)

An operator labels the Service Accounts of a Service, for example `environment=production`, and
annotates them with the ticket that requested the credential. Service Accounts keep their
existing write policy: an update keeps every member it omits, so an update that omits `metadata`
keeps the stored metadata.

**Why this priority**: Service Accounts are machine credentials whose ownership and purpose are
not visible from the credential summary. They need the same categorization as the Service that
holds them, with the shared validation from User Story 2.

**Independent Test**: Create a Service Account with metadata, update it with and without
metadata, and read it back through the single read and the list.

**Acceptance Scenarios**:

1. **US4.1 — Service Account create and read**: **Given** an authorized caller and a Service, **When** the caller creates a Service Account with labels and annotations, **Then** the response, the single read, and the list return both maps unchanged, the status resource carries no `metadata`, and no response carries the credential.
2. **US4.2 — Service Account update preserves omitted metadata**: **Given** a Service Account with metadata, **When** the caller updates it without a `metadata` member, **Then** the stored metadata is unchanged; when nothing else changes either, the response keeps the same `ETag` and `updated_at`.
3. **US4.3 — Service Account update replaces whole metadata**: **Given** the same Service Account, **When** the caller sends only new metadata `{"labels": {"environment": "staging"}}` with an `If-Match` of the current `ETag`, **Then** the stored labels are exactly `{"environment": "staging"}`, the annotations are empty, the `ETag` and `updated_at` advance, the credential is not re-encrypted, and one `service.service_account.metadata_changed` audit record lists `metadata` in `changes` without any key or value. `metadata: {}` clears both maps, and `metadata: null` returns `400 validation failed` without changing the Service Account.
4. **US4.4 — Service Account metadata follows the shared rules**: **Given** an authorized caller, **When** the caller creates or updates a Service Account with a reserved-prefix label, an invalid label value, or 65,537 annotation bytes, **Then** the broker returns `400 validation failed` with the fixed message of User Story 2, stores nothing, encrypts no credential, and writes no audit or credential record. A request carrying the largest valid annotation map, sent entirely as `\u00XX` escapes beside a credential, is accepted.

### Edge Cases

- A JSON object in `labels` or `annotations` repeats a key. The broker rejects the write with `400 validation failed` rather than keeping either value.
- A label value is the empty string. It is valid and is displayed as the key alone.
- A label value or annotation key contains trailing whitespace, a tab, or a non-ASCII letter. Label keys and values reject all of these. Annotation values accept any UTF-8 text without NUL, including whitespace, which is stored exactly.
- A key has a prefix but an empty name (`team.example.com/`), or an empty prefix (`/owner`). Both are invalid.
- A key prefix uses uppercase (`Team.example.com/owner`). Prefixes are lowercase DNS subdomains, so it is an invalid label key. As in Kubernetes, an annotation key's grammar ignores ASCII case, so it is a valid annotation key, stored exactly as sent. The name part may use uppercase in both maps.
- An annotation value contains U+0000 or invalid UTF-8. It is invalid.
- Annotation size is measured in UTF-8 bytes of the decoded keys and values, not of the JSON text or its escapes.
- A request sends `metadata` with members other than `labels` and `annotations`. The broker rejects it with `400 validation failed`. This rule applies only inside `metadata`; the feature does not change how Agent, Service, and Permission Set requests treat unknown top-level fields.
- A request body repeats the `metadata` member, or spells it with different capitalization such as `Metadata` or `METADATA`. The broker rejects it with `400 validation failed` rather than keeping either value or ignoring the misspelled member. Ignoring a misspelling would otherwise drop the intended change silently, and on create store empty metadata.
- A Service update sends `metadata: null`. The broker rejects it; `{}` is the way to clear. A `null` `labels` or `annotations` member means that map is empty, so a Service update that sends one replaces the stored map with an empty one.
- A rejected metadata write carries other valid field changes. The entire write fails without partial changes.
- Two concurrent reconciles of one External ID carry different labels. The existing last-writer-wins rule applies; each successful request stores its complete metadata.
- Existing rows created before the migration have empty labels and annotations, and their responses omit `metadata`.
- Metadata on Protected Resources and on signing or CIMD keys is out of scope; those endpoints reject or ignore `metadata` exactly as they treat other unknown fields today.

## Concrete Example Journeys *(mandatory)*

**Shared cast**: Operator Olivia (`olivia@example.com`) administers the broker through
`https://admin.broker.example.com`. The GitOps controller `agents-sync` calls the same Admin API.
The trusted proxy authenticates both and sets `X-Remote-User`. Agent **Code Review Bot**
(`550e8400-e29b-41d4-a716-446655440020`, External ID `acme/review-bot`) uses Permission Set
**GitHub Read Access** (`770e8400-e29b-41d4-a716-446655440001`) for Service **GitHub Production**
(`880e8400-e29b-41d4-a716-446655440010`). End user Alice (`alice@example.com`) holds a delegation to
Code Review Bot at `https://broker.example.com`. All values are synthetic. Times are UTC on
2026-11-27.

The `metadata` fields below describe the contract this feature adds in Admin API 3.1.0. Response excerpts omit unrelated fields. No runtime configuration changes and no token
claims are involved.

### Journey 1 — A GitOps controller labels an Agent, and Alice sees no metadata (US1.1–US1.3, US3.5)

**Step 1 — 10:00:00: `agents-sync` reconciles Code Review Bot from its Git source for the first time**

```http
PUT /api/agents?external_id=acme%2Freview-bot HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: agents-sync
Content-Type: application/json

{
  "display_name": "Code Review Bot",
  "description": "Reviews pull requests",
  "permission_sets": [{"permission_set_id": "770e8400-e29b-41d4-a716-446655440001"}],
  "metadata": {
    "labels": {
      "deployment": "local",
      "team.example.com/owner": "platform"
    },
    "annotations": {
      "gitops.example.com/source": "https://github.com/acme/agents/blob/main/review-bot.yaml",
      "gitops.example.com/revision": "4f2c9e1"
    }
  }
}

HTTP/1.1 201 Created
Location: /api/agents/550e8400-e29b-41d4-a716-446655440020
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440020",
  "external_id": "acme/review-bot",
  "display_name": "Code Review Bot",
  "metadata": {
    "labels": {
      "deployment": "local",
      "team.example.com/owner": "platform"
    },
    "annotations": {
      "gitops.example.com/revision": "4f2c9e1",
      "gitops.example.com/source": "https://github.com/acme/agents/blob/main/review-bot.yaml"
    }
  },
  "created_at": "2026-11-27T10:00:00Z",
  "updated_at": "2026-11-27T10:00:00Z"
}
```

The response lists map keys in ascending byte order, whatever order the request used, so GitOps
diffs and snapshot tests stay stable.

**Step 2 — 10:05:00: the next sync sends the same maps with the keys in another order**

```http
PUT /api/agents?external_id=acme%2Freview-bot HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: agents-sync
Content-Type: application/json

{
  "display_name": "Code Review Bot",
  "description": "Reviews pull requests",
  "permission_sets": [{"permission_set_id": "770e8400-e29b-41d4-a716-446655440001"}],
  "metadata": {
    "annotations": {
      "gitops.example.com/revision": "4f2c9e1",
      "gitops.example.com/source": "https://github.com/acme/agents/blob/main/review-bot.yaml"
    },
    "labels": {
      "team.example.com/owner": "platform",
      "deployment": "local"
    }
  }
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440020",
  "metadata": {
    "labels": {"deployment": "local", "team.example.com/owner": "platform"},
    "annotations": {
      "gitops.example.com/revision": "4f2c9e1",
      "gitops.example.com/source": "https://github.com/acme/agents/blob/main/review-bot.yaml"
    }
  },
  "updated_at": "2026-11-27T10:00:00Z"
}
```

`updated_at` stays `10:00:00`. Nothing is written, and no mutation audit record is emitted.

**Step 3 — 10:10:00: the team moves the bot to an external deployment and the sync changes one label**

```http
PUT /api/agents?external_id=acme%2Freview-bot HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: agents-sync
Content-Type: application/json

{
  "display_name": "Code Review Bot",
  "description": "Reviews pull requests",
  "permission_sets": [{"permission_set_id": "770e8400-e29b-41d4-a716-446655440001"}],
  "metadata": {
    "labels": {"deployment": "external", "team.example.com/owner": "platform"},
    "annotations": {
      "gitops.example.com/source": "https://github.com/acme/agents/blob/main/review-bot.yaml",
      "gitops.example.com/revision": "9b31d07"
    }
  }
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "550e8400-e29b-41d4-a716-446655440020",
  "metadata": {
    "labels": {"deployment": "external", "team.example.com/owner": "platform"},
    "annotations": {
      "gitops.example.com/revision": "9b31d07",
      "gitops.example.com/source": "https://github.com/acme/agents/blob/main/review-bot.yaml"
    }
  },
  "updated_at": "2026-11-27T10:10:00Z"
}
```

`updated_at` advances and one mutation audit record names the Agent and the caller. The record
contains no label or annotation keys or values.

**Step 4 — 10:12:00: Alice opens her delegation overview**

```http
GET /api/consent/agents HTTP/1.1
Host: broker.example.com
X-Remote-User: alice@example.com

HTTP/1.1 200 OK
Content-Type: application/json

{
  "data": [
    {
      "agentId": "550e8400-e29b-41d4-a716-446655440020",
      "displayName": "Code Review Bot",
      "activeGrantCount": 1,
      "lastModifiedAt": "2026-11-27T09:00:00Z"
    }
  ]
}
```

`GET /api/consent/agents/550e8400-e29b-41d4-a716-446655440020` likewise returns its unchanged
`AgentDetail` body. The SPA views are unchanged.

**Observable result**: the Admin API returns the Agent's current labels and annotations, and Alice's
responses carry neither labels nor annotations.

### Journey 2 — Olivia labels a Permission Set, then replaces it without metadata (US3.1–US3.2, amended 2026-12-11)

**Step 1 — 11:00:00: Olivia creates a sensitive Permission Set**

```http
POST /api/permission-sets HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{
  "name": "GitHub Admin Access",
  "description": "Administer GitHub repositories",
  "service_scopes": [{"service_id": "880e8400-e29b-41d4-a716-446655440010", "scopes": ["admin:org"]}],
  "metadata": {
    "labels": {"sensitivity": "high"},
    "annotations": {"docs.example.com/runbook": "Ask #platform before granting."}
  }
}

HTTP/1.1 201 Created
Content-Type: application/json

{
  "id": "770e8400-e29b-41d4-a716-446655440002",
  "name": "GitHub Admin Access",
  "metadata": {
    "labels": {"sensitivity": "high"},
    "annotations": {"docs.example.com/runbook": "Ask #platform before granting."}
  },
  "created_at": "2026-11-27T11:00:00Z",
  "updated_at": "2026-11-27T11:00:00Z"
}
```

**Step 2 — 11:20:00: Olivia replaces the Permission Set with a body that has no `metadata`**

```http
PUT /api/permission-sets/770e8400-e29b-41d4-a716-446655440002 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{
  "name": "GitHub Admin Access",
  "description": "Administer GitHub repositories",
  "service_scopes": [{"service_id": "880e8400-e29b-41d4-a716-446655440010", "scopes": ["admin:org"]}]
}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "770e8400-e29b-41d4-a716-446655440002",
  "name": "GitHub Admin Access",
  "metadata": {
    "labels": {"sensitivity": "high"},
    "annotations": {"docs.example.com/runbook": "Ask #platform before granting."}
  },
  "updated_at": "2026-11-27T11:20:00Z"
}
```

**Observable result**: the stored labels and annotations are kept. To remove them, Olivia sends
the same body with `"metadata": {}`; that response and later reads omit `metadata`.

### Journey 3 — Olivia updates a Service with and without metadata (US3.3–US3.4)

Service `PUT` is a full replacement with documented omission exceptions. In the requests below,
`...` stands for the Service's other required fields, repeated unchanged from its stored
configuration.

**Step 1 — 12:00:00: GitHub Production has labels `tier=gold` and `region=eu`. Olivia changes only its display name**

```http
PUT /api/services/880e8400-e29b-41d4-a716-446655440010 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{"display_name": "GitHub (Production)", ...}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "880e8400-e29b-41d4-a716-446655440010",
  "display_name": "GitHub (Production)",
  "metadata": {"labels": {"region": "eu", "tier": "gold"}}
}
```

**Step 2 — 12:05:00: Olivia sends new metadata with only one label**

```http
PUT /api/services/880e8400-e29b-41d4-a716-446655440010 HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{"display_name": "GitHub (Production)", ..., "metadata": {"labels": {"tier": "platinum"}}}

HTTP/1.1 200 OK
Content-Type: application/json

{
  "id": "880e8400-e29b-41d4-a716-446655440010",
  "metadata": {"labels": {"tier": "platinum"}}
}
```

**Observable result**: `region=eu` is gone. Sent metadata replaces stored metadata whole; keys are
never merged.

### Journey 4 — The broker rejects a reserved key without echoing it (US2.2, US2.4)

**Step 1 — 13:00:00: a misconfigured sync sends a broker-reserved label**

```http
POST /api/agents HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: agents-sync
Content-Type: application/json

{
  "display_name": "Docs Bot",
  "description": "Answers documentation questions",
  "permission_sets": [{"permission_set_id": "770e8400-e29b-41d4-a716-446655440001"}],
  "metadata": {"labels": {"policy.agenticidentitybroker.dev/tier": "trusted"}}
}

HTTP/1.1 400 Bad Request
Content-Type: application/json

{
  "error": "validation failed",
  "message": "metadata.labels contains a reserved key"
}
```

**Observable result**: no Agent is created, and the message contains neither the key nor the value.

### Journey 5 — Olivia labels a Service Account, then changes only its metadata (US4.1–US4.3)

Service Account **platform-triage-bot** (`990e8400-e29b-41d4-a716-446655440031`) belongs to
GitHub Production. `eyJ...T1` stands for a signed JWT; the broker never returns it.

**Step 1 — 14:00:00: Olivia attaches the account with labels and an annotation**

```http
POST /api/services/880e8400-e29b-41d4-a716-446655440010/service-accounts HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
Content-Type: application/json

{
  "canonical_id": "platform-triage-bot",
  "kind": "jwt_bearer",
  "scopes": ["read"],
  "credential": {"format": "signed_jwt", "jwt": "eyJ...T1"},
  "metadata": {
    "labels": {"environment": "production", "team.example.com/owner": "platform"},
    "annotations": {"tickets.example.com/request": "SEC-1042"}
  }
}

HTTP/1.1 201 Created
Location: /api/services/880e8400-e29b-41d4-a716-446655440010/service-accounts/990e8400-e29b-41d4-a716-446655440031
ETag: "1"
Content-Type: application/json

{
  "id": "990e8400-e29b-41d4-a716-446655440031",
  "canonical_id": "platform-triage-bot",
  "scopes": ["read"],
  "credential_summary": {"format": "signed_jwt", "use": "access_token", "fingerprint": "SHA256:fhbwk8g0dDlEiuXzadc7Ytx+R1pSlxRBBNgzBxN+3UQ"},
  "created_at": "2026-11-27T14:00:00Z",
  "updated_at": "2026-11-27T14:00:00Z",
  "metadata": {
    "labels": {"environment": "production", "team.example.com/owner": "platform"},
    "annotations": {"tickets.example.com/request": "SEC-1042"}
  }
}
```

**Step 2 — 14:10:00: Olivia widens the ceiling without sending metadata**

```http
PUT /api/services/880e8400-e29b-41d4-a716-446655440010/service-accounts/platform-triage-bot HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
If-Match: "1"
Content-Type: application/json

{"scopes": ["read", "write"]}

HTTP/1.1 200 OK
ETag: "2"
Content-Type: application/json

{
  "id": "990e8400-e29b-41d4-a716-446655440031",
  "scopes": ["read", "write"],
  "updated_at": "2026-11-27T14:10:00Z",
  "metadata": {
    "labels": {"environment": "production", "team.example.com/owner": "platform"},
    "annotations": {"tickets.example.com/request": "SEC-1042"}
  }
}
```

**Step 3 — 14:20:00: Olivia moves the account to staging and drops the annotation**

```http
PUT /api/services/880e8400-e29b-41d4-a716-446655440010/service-accounts/platform-triage-bot HTTP/1.1
Host: admin.broker.example.com
X-Remote-User: olivia@example.com
If-Match: "2"
Content-Type: application/json

{"scopes": ["read", "write"], "metadata": {"labels": {"environment": "staging"}}}

HTTP/1.1 200 OK
ETag: "3"
Content-Type: application/json

{
  "id": "990e8400-e29b-41d4-a716-446655440031",
  "scopes": ["read", "write"],
  "updated_at": "2026-11-27T14:20:00Z",
  "metadata": {"labels": {"environment": "staging"}}
}
```

The broker writes one audit record. Its key attributes are:

```json
{
  "event": "service.service_account.metadata_changed",
  "operator_principal": "olivia@example.com",
  "service_id": "880e8400-e29b-41d4-a716-446655440010",
  "service_account_id": "990e8400-e29b-41d4-a716-446655440031",
  "changes": ["metadata"]
}
```

**Observable result**: Step 2 kept the metadata. Step 3 replaced both maps whole, advanced the
`ETag`, and left the stored credential untouched. Neither the audit record nor any other signal
contains `staging`, `platform`, or `SEC-1042`.

## Requirements *(mandatory)*

### Functional Requirements

**Shape**

- **FR-001**: The Admin API representations of Agent, Service, Permission Set, and Service Account MUST accept and return an optional `metadata` object whose only members are `labels` and `annotations`. Each is an object that maps string keys to string values.
- **FR-002**: `id`, `external_id`, `canonical_id`, `display_name`, `name`, and timestamps MUST stay at the top level. The change MUST be additive for existing clients that never send `metadata`.
- **FR-003**: Responses MUST omit an empty `labels` or `annotations` map, and MUST omit `metadata` when both are empty. Map members MUST be serialized in ascending byte order of their keys.

**Validation** (shared by all four resources)

- **FR-004**: The broker MUST match keys and values literally. It MUST NOT trim, case-fold, or apply Unicode normalization to them in storage, in comparison, or in responses. The one exception is validation of an annotation key, which ignores ASCII case as Kubernetes does.
- **FR-005**: Label and annotation keys MUST have the form `[prefix/]name`. The optional prefix has 1–253 characters and matches `[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*`, the Kubernetes DNS-1123 subdomain rule. It has no separate length limit per dot-separated label. The name has 1–63 characters, starts and ends with `[A-Za-z0-9]`, and contains only `[A-Za-z0-9]`, `-`, `_`, and `.` in between. A key contains at most one `/`.
- **FR-006**: Label values MUST be empty, or have 1–63 characters that start and end with `[A-Za-z0-9]` and contain only `[A-Za-z0-9]`, `-`, `_`, and `.` in between.
- **FR-007**: An object MUST hold at most 64 labels.
- **FR-008**: Annotation values MUST be valid UTF-8 without U+0000. The UTF-8 byte lengths of all annotation keys and values of one object MUST total at most 65,536 bytes, measured after JSON decoding.
- **FR-009**: Keys whose prefix is `agenticidentitybroker.dev` or ends with `.agenticidentitybroker.dev` are reserved for the broker. Admin API writes containing such a key in `labels` or `annotations` MUST be rejected.
- **FR-010**: A `labels` or `annotations` object that repeats a key, a `metadata` object with members other than `labels` and `annotations`, and a request body that repeats `metadata` or spells it other than exactly `metadata`, MUST be rejected.
- **FR-011**: `null` for `metadata` MUST be rejected on every write of every resource, including Service updates, unlike the Service `icon_svg` field. `{}` is the way to clear. A `null` `labels` or `annotations` member MUST mean an empty map. A `null` value inside a map MUST be rejected.
- **FR-012**: A failed metadata validation MUST return the existing `400 validation failed` envelope. Its message MUST name the map (`metadata.labels` or `metadata.annotations`) and the rule category, and MUST NOT contain the offending key or value. The whole write MUST fail without partial changes.

**Write semantics**

- **FR-013** *(amended 2026-12-11)*: Agent create, ID-addressed `PUT`, and External-ID collection `PUT` MUST replace both maps when `metadata` is sent; an omitted or empty `labels` or `annotations` means empty. An omitted `metadata` MUST mean empty on create and MUST keep the stored metadata on an update of an existing Agent. A reconcile that omits `metadata` and changes nothing else MUST be a no-op. ADR `20261211-151203-uniform-object-metadata-omission` amends the update-branch field policy of `adrs/047-unique-agent-external-id-reconcile.md` for this member.
- **FR-014**: The Agent reconcile no-op comparison MUST compare labels and annotations as maps, independent of key order. A difference in either map MUST be a real update that advances `updated_at` and emits the existing mutation audit record.
- **FR-015** *(amended 2026-12-11)*: Permission Set create MUST treat an omitted `metadata` as empty. Permission Set `PUT` MUST keep stored metadata when `metadata` is omitted and MUST replace both maps when it is sent, treating an omitted member as empty.
- **FR-016**: Service create MUST treat an omitted `metadata` as empty. Service update (`PUT`) MUST add `metadata` to its documented omission exceptions: it MUST keep stored metadata when `metadata` is omitted and MUST replace both maps whole when `metadata` is sent, treating an omitted member as empty. Keys are never merged.
- **FR-017**: Any accepted change to labels or annotations of a Service or Permission Set MUST advance its `updated_at` and be audited as the resource's existing updates are.
- **FR-023**: Service Account create MUST treat an omitted `metadata` as empty. Service Account update (`PUT`) MUST keep stored metadata when `metadata` is omitted, as it keeps an omitted `canonical_id` and `credential`, and MUST replace both maps whole when `metadata` is sent, treating an omitted member as empty. Keys are never merged. An update whose metadata equals the stored metadata, independent of key order, and that changes nothing else MUST write nothing and keep the `ETag`.
- **FR-024**: An accepted change to labels or annotations of a Service Account MUST advance its `updated_at` and version, and with them its `ETag`. It MUST NOT re-encrypt the credential. The update audit record MUST list `metadata` in `changes`; when metadata is the only change, its `event` MUST be `service.service_account.metadata_changed`. The Service Account status resource MUST NOT carry `metadata`.
- **FR-018**: Only Admin API callers MUST be able to write metadata. No end-user, agent, OAuth2, or token-exchange endpoint accepts or changes it.

**Admin-only exposure**

- **FR-019**: Object Metadata maps MUST NOT appear in End-User resource responses, including `AgentDelegation` and `AgentDetail`. Exception under Accepted ADR `20261204-153127-agent-label-token-claims`: explicitly configured local JWT claims may contain Agent label values, including in impersonation.
- **FR-020**: The End-User API contract and the SPA MUST remain unchanged by this feature.

**Isolation from runtime behavior and telemetry**

- **FR-021**: Except for Agent labels explicitly selected by local token-claims CEL under Accepted ADR `20261204-153127-agent-label-token-claims`, labels and annotations MUST NOT influence authorization, consent, token issuance or claims, CEL evaluation, ExtProc or OPA input, approval matching, or AuthZEN Grant Context. Impersonation authorization and credential extraction remain outside that exception.
- **FR-022**: Label and annotation keys and values MUST NOT appear in any log record, audit record, span attribute, span event, or metric attribute.

### Domain Model

```mermaid
erDiagram
    Agent {
        uuid id PK
        string external_id
        ObjectMetadata metadata
    }
    ThirdpartyOAuth2Service {
        uuid id PK
        ObjectMetadata metadata
    }
    PermissionSet {
        uuid id PK
        ObjectMetadata metadata
    }
    ServiceAccount {
        uuid id PK
        uuid service_id FK
        ObjectMetadata metadata
    }
    ObjectMetadata {
        map labels
        map annotations
    }
    Agent ||--|| ObjectMetadata : "embeds"
    ThirdpartyOAuth2Service ||--|| ObjectMetadata : "embeds"
    PermissionSet ||--|| ObjectMetadata : "embeds"
    ServiceAccount ||--|| ObjectMetadata : "embeds"
    ThirdpartyOAuth2Service ||--o{ ServiceAccount : "holds"
```

```mermaid
flowchart TD
    A["Admin write with metadata"] --> B{"Shape valid and metadata not null?"}
    B -- no --> X["400 validation failed, nothing stored"]
    B -- yes --> C{"Keys, values, limits, reserved prefix valid?"}
    C -- no --> X
    C -- yes --> D{"Resource write policy"}
    D -- "Create, metadata omitted" --> E0["Store empty maps"]
    D -- "Update, metadata omitted" --> F["Keep stored maps"]
    D -- "Metadata sent" --> E["Replace both maps; a missing map is empty"]
    E0 --> G
    F --> G
    E --> G{"Maps or other fields changed?"}
    G -- no --> H["Agent reconcile or Service Account update no-op: no write, no audit"]
    G -- yes --> I["Store, advance updated_at, audit without metadata values"]
```

**Value Objects**:
- **Object Metadata**: an immutable pair of a label map and an annotation map, validated as a
  whole on an Admin write under FR-004 to FR-009. The Admin API enforces the JSON shape rules
  of FR-010 and FR-011 before the value exists. Equality is map equality, independent of order.
  Agent, ThirdpartyOAuth2Service, PermissionSet, and ServiceAccount each embed exactly one.
- **Label**: an identifying, categorizing key/value pair under FR-005 and FR-006. Designed as
  local token-claims input only under Accepted ADR `20261204-153127-agent-label-token-claims`; other runtime uses remain excluded.
- **Annotation**: a non-identifying key/value pair for tools and people under FR-005 and FR-008.
  Never policy input.

**Domain Events**: none new for Agents, Services, and Permission Sets; metadata changes are
ordinary updates of the embedding resource. Service Account updates are audited per changed
aspect, so they gain the `service.service_account.metadata_changed` audit event (FR-024).

*Label, Annotation, and Object Metadata MUST be added to the `ARCHITECTURE.md` glossary.*

### API Requirements

- **API-001**: The Admin API MUST add `metadata` to `Agent`, `AgentCreateRequest`, `AgentUpdateRequest`, `Service`, `ServiceCreateRequest`, `ServiceUpdateRequest`, `CreatePermissionSetRequest`, and `PermissionSetResponse` in `api/admin/openapi.yaml`, with the rules of FR-003 to FR-017, and bump its version from 3.0.0 to 3.1.0. The collection `PUT` field-policy table MUST gain a `metadata` row.
- **API-002**: `api/enduser/openapi.yaml` MUST NOT change; its version stays 1.3.0.
- **API-003**: The Admin API document MUST show examples with labels and annotations, the omission of empty maps, and the `validation failed` messages of FR-012.
- **API-004**: All API changes MUST be confirmed by the maintainer before implementation (Constitution X).
- **API-005**: The Admin API MUST add `metadata` to `ServiceAccountRequest` and `ServiceAccount`, with the rules of FR-003 to FR-012, FR-023, and FR-024, without a further version bump: Admin API 3.1.0 is unreleased on `release/v0.2` and already adds Service Accounts. The Service Account request body limit MUST rise from 64 KiB to 512 KiB, and its `invalid request body` message MUST name the new limit.

### Database Requirements

- **DB-001**: One atomic migration MUST add `labels JSONB NOT NULL DEFAULT '{}'` and `annotations JSONB NOT NULL DEFAULT '{}'` to `agents`, `thirdparty_oauth2_services`, and `permission_sets`, with a down migration that removes them.
- **DB-002**: The in-memory and PostgreSQL adapters MUST both store and return metadata, with integration tests for both and for the migration in both directions.
- **DB-003**: No index on the new columns is added; label selectors and their index are a follow-up.
- **DB-004**: A second atomic migration MUST add the same two columns and object `CHECK` constraints to `service_accounts`, under the lock rules of DB-001, with a down migration that removes them. It is separate because migration `051` is already merged into `release/v0.2`.

### Security Requirements

- **SR-001**: Metadata validation MUST fail closed: any doubt about a key, value, shape, or size rejects the whole write.
- **SR-002**: Only the Admin API, behind its existing authentication, can write metadata (FR-018).
- **SR-003**: The reserved prefix of FR-009 MUST be enforced on every Admin write path, including collection `PUT`.
- **SR-004**: Error responses, logs, audit records, and telemetry MUST NOT contain metadata keys or values (FR-012, FR-022).
- **SR-005**: An ADR MUST record the metadata model, the validation rules, the reserved prefix, the write semantics, and the decision that metadata has no runtime effect until a superseding ADR wires labels into CEL and OPA.

### Key Entities

- **Agent**, **ThirdpartyOAuth2Service**, **PermissionSet**, **ServiceAccount**: existing
  entities, each gaining one Object Metadata value.
- **Object Metadata**, **Label**, **Annotation**: new value objects; see Domain Model.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: An operator can label and annotate an Agent, a Service, a Permission Set, and a Service Account in one Admin API request each, and reads return 100% of the submitted keys and values byte for byte.
- **SC-002**: 100 consecutive reconciles of an unchanged Agent definition, with map keys shuffled in each request, produce zero writes, zero `updated_at` changes, and zero mutation audit records.
- **SC-003**: Every input class of FR-005 to FR-011 is rejected on every write path of all four resources, and none of the error messages contains the offending key or value.
- **SC-004**: No End-User API response produced by the E2E suite contains a label or annotation.
- **SC-005**: Consent decisions, token claims, and approval matching are identical with and without metadata on the involved resources.
- **SC-006**: No log record, audit record, span, or metric produced by the E2E suite contains a label or annotation key or value used by the suite.

## Assumptions

- Inside a sent `metadata` object, an omitted `labels` or `annotations` member means empty for every resource, consistent with "keys are never merged".
- Label keys and values use the Kubernetes character rules; annotation keys use the same key rules, and annotation values are free UTF-8 text without NUL.
- A repeated key in one JSON object is rejected rather than resolved last-wins, because the stored result would otherwise depend on parser behavior.
- The existing mutation audit records for Agents, Services, and Permission Sets are reused unchanged; they name the resource and caller but not metadata values. Service Account update records gain `metadata` in `changes` and one event (FR-024), and carry no metadata values.

### Out of Scope

- Label selectors on `GET /api/agents` and `GET /api/services`, and their index.
- Admin UI display or filtering of metadata.
- Exposing labels to CEL, ExtProc, OPA, or the AuthZEN Grant Context. This needs its own ADR, which also decides which labels reach OPA, their freshness, and any tighter write control for particular keys.
- Showing any metadata to end users, including Agent labels as read-only chips in the delegation overview and agent detail, and Permission Set labels on the consent screen.
- Metadata on Protected Resources and on signing or CIMD keys.
- Metadata on the Service Account status resource.

### Dependencies

- `adrs/047-unique-agent-external-id-reconcile.md`: External-ID reconcile, full-replacement policy, and the no-op rule extended by FR-013 and FR-014.
- `adrs/048-authzen-delegation-pip.md`: the Grant Context that a later ADR may extend with labels.
- `adrs/20261125-154231-service-accounts-stored-jwt.md` and `specs/20261125-152113-service-accounts-stored-jwt/`: the Service Account resource, its update policy, its audit events, and its body limit, extended by FR-023, FR-024, and API-005.
- `coding-standards/LOGGING.md` and `coding-standards/OPENTELEMETRY.md`: the basis for FR-022.
