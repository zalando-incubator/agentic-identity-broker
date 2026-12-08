# Quickstart: Activity Read Path

**Feature**: `20261202-084134-activity-read-path` | **Spec**: [spec.md](./spec.md)

This guide verifies the feature by hand after the user-story phases of `tasks.md`. Names follow
the [contracts](./contracts/). The memory storage adapter is enough for sections 1 to 5.
Section 6 needs PostgreSQL with test data only.

## 1. Enable the ledger

```yaml
# config.yaml, added to a working local configuration
domain_events:
  enabled: true
```

```sh
just run
```

On PostgreSQL, migrations through `053_create_domain_events` must be applied. This feature adds
no migration.

## 2. Produce an event

As Alice, create a grant for an agent in the consent UI and note that agent's UUID. Then revoke it:

```sh
export AGENT_ID='<uuid of the agent granted above>'
```

```sh
curl -i -X DELETE -H 'X-Remote-User: alice@example.com' \
  "http://localhost:8000/api/consent/agents/${AGENT_ID}/grants"
# HTTP/1.1 204 No Content
```

## 3. Read the activity

```sh
curl -sS -H 'X-Remote-User: alice@example.com' \
  'http://localhost:8000/api/me/activity'
```

Expected: `200` and one entry with `event` `consent.grant.revoked`, an `occurred_at`, and
`attributes` with `agent_id`, `grant_id`, `granted_permission_sets`, and `references`. The body
has no `principal`, `actor`, `trace_id`, `valid_until`, `updated_at`, or `revoked_at`
([activity-api.md](./contracts/activity-api.md)).

Read as another user:

```sh
curl -sS -H 'X-Remote-User: bob@example.com' \
  'http://localhost:8000/api/me/activity'
# {"data":[]}
```

## 4. Page

Create and revoke the grant two more times. Then:

```sh
curl -sS -H 'X-Remote-User: alice@example.com' \
  'http://localhost:8000/api/me/activity?limit=2'
```

Expected: two entries, newest first, and a `next_cursor`. Put that value into the next request:

```sh
export CURSOR='value of next_cursor'
```

```sh
curl -sS -H 'X-Remote-User: alice@example.com' \
  "http://localhost:8000/api/me/activity?limit=2&cursor=${CURSOR}"
```

Expected: the oldest entry and no `next_cursor`.

## 5. Rejected and unavailable requests

| Request | Expected |
|---|---|
| `?cursor=not-a-cursor` | `400`, `cursor is not valid` |
| `?limit=0`, `?limit=101`, `?limit=abc`, `?limit=050`, `?limit=+5`, `?limit=`, `?limit=2&limit=3` | `400`, `limit must be between 1 and 100` |
| `?cursor=` | `400`, `cursor is not valid` |
| `?principal=alice%40example.com` as Bob | `400`, `query parameter is not supported` |
| `?limit=5&x=%`, `?limit=5;x=1`, `?limit=%ZZ` | `400`, `query parameter is not supported` |
| No `X-Remote-User` header | `401` (`{"error":"missing or empty principal"}`, no `message`) |
| Any authenticated request (including `?foo=1` or `?limit=0`) with `domain_events.enabled: false`, after a restart | `404`, `activity is not available` |

## 6. Names outlive the object (PostgreSQL or memory)

Rename the agent of section 2 through the Admin API, then delete it. Read the activity again as
Alice. The `agent` reference of the first entry still has the name from the time of the
revocation.

On PostgreSQL, compare the entry with the stored row. The entry holds a subset of the row's
attributes and no other column:

```sql
SELECT id, event, occurred_at, attributes
FROM domain_events
WHERE principal = 'alice@example.com'
ORDER BY occurred_at DESC, id DESC;
```

## 7. Automated checks

```sh
just check
```

```sh
just test
```

```sh
just test-integration
```

```sh
just test-integration-infra
```

```sh
just test-e2e-backend
```

`just test-integration-infra` needs Docker. It runs the PostgreSQL side of the adapter
conformance cases and the query-plan check (research R7). The E2E scenarios of this feature run
on the memory storage and need no container.
