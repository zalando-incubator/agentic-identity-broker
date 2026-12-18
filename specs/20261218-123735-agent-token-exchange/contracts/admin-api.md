# Contract: Admin API 4.3.0

**Target**: `api/admin/openapi.yaml` (`4.2.0` → `4.3.0`). One additive member (API-007). It needs approval item A3 of [plan.md](../plan.md).

## Session sweep result

`SessionSweepResult` gains:

| Member | Type | Rule |
|---|---|---|
| `service_account_sessions_removed` | integer ≥ 0, required | Service-account sessions removed in this run because the agent has no agent grant, its grant has expired, or the agent no longer links the account the session came from. With `dry_run: true`: the number that a real run would remove |

- The member is outside the invariant `refreshed + skipped + failed = total_evaluated`, which keeps counting refresh candidates.
- A service-account session whose source cannot renew (every kind in this release) is neither a refresh candidate nor counted anywhere unless it is removed.
- The operation description gains one paragraph: the sweep also removes service-account sessions whose grant or link is gone, a stale grant removes nothing, and a stored-JWT session is otherwise left as it is.
- `lookahead_duration` and `page_size` keep their meaning. The service-account pass uses `page_size` for its own paging and ignores the lookahead for removal.

Example (spec scenario 4.4):

```json
{
  "refreshed": 1,
  "skipped": 0,
  "failed": 0,
  "total_evaluated": 1,
  "service_account_sessions_removed": 2,
  "dry_run": false
}
```

Existing members of the example that this contract does not list stay as the OpenAPI document defines them.

## Unchanged

The self-grant resource, `service_account_links` on agents and the service-account resources. In particular the self-grant representation gains no state member, and lowering a ceiling or changing a declaration is still accepted while a grant depends on it.
