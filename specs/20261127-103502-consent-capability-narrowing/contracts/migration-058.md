# Contract: Migration `058_user_grant_intent`

**Files**: `migrations/058_user_grant_intent.{up,down}.sql` | **Spec**: DB-001, FR-004, FR-011 | **Research**: R1, R3, R4

Both directions run in one transaction (Principle IX). Neither carries `-- migrate:no-transaction`. Every query lists explicit columns.

## Up

1. **No data rewrite.** Existing `user_grants.granted_permission_sets` elements stay explicit. The new `intent` member (`full` or `read_only`) appears only when a user approves a set at Full or Read-only after the upgrade.
2. **Drop the view** `user_grant_included_services(grant_id, permission_set_id, service_id)`:

```sql
DROP VIEW user_grant_included_services;
```

Resolving intent entries in SQL would make the view a second implementation of `servicescope.ResolveGrant` (research R3). Its three readers move instead: `CountAgentsByPrincipalAndServiceID` and `ListByPrincipalAndServiceID` are replaced by `UserGrantRepository.ListIncludingExpiredByPrincipal` and resolution in the OAuth2 session service, and the service-deletion guard in `postgres/thirdparty_provider.go` checks `capability_service_scopes` for the service.

## Down

1. **Guard**: if any `user_grants.granted_permission_sets` element has an `intent`, `RAISE EXCEPTION 'migration 058 down refused: % grant entr(y/ies) hold an intent; revoke those grants or have users approve again before downgrading'` with the count only, never principals.
2. **Restore** the `057` view exactly.

## Integration tests (`tests/integration/migrations/grant_intent_migration_test.go`)

| Test | Steps and assertions |
|---|---|
| `TestMigration058DropsTheViewAndKeepsGrants` | Up to `057`, seed explicit and intent grants, up to `058`. Grants are byte-identical, and the view no longer exists |
| `TestMigration058DownRefusesIntents` | With intent entries, down from `058` fails, the version stays `058`, and schema and data are unchanged |
| `TestMigration058DownUpRoundTrip` | Without intent entries, up to `058` drops the view, down to `057` restores its `057` definition and rows, and up again drops it |

The PostgreSQL repository tests cover `ListIncludingExpiredByPrincipal`, and the provider repository tests cover the capability-reference guard. `internal/domain/oauth2session/dependent_agents_test.go` covers dependent agents of explicit, Full intent and expired grants.
