# Contract: Migration 066

**Files**: `migrations/066_service_account_last_token_request.up.sql`, `migrations/066_service_account_last_token_request.down.sql`. It needs approval item D1 of [plan.md](../plan.md).

The pair is atomic: one transaction per direction, no `-- migrate:no-transaction` marker. Every query lists its columns. Tests are in `tests/integration/migrations/service_account_last_token_request_migration_test.go` on embedded PostgreSQL (`tests/postgrestest`).

No migration is needed for the new kind and the new formats: `service_accounts.kind` has only a non-empty check, and the credential and its summary are opaque to the schema (Step 1 decision 9).

## Up

```sql
SET LOCAL lock_timeout = '5s';

ALTER TABLE service_accounts
    ADD COLUMN last_token_success_at TIMESTAMPTZ,
    ADD COLUMN last_token_failure_at TIMESTAMPTZ,
    ADD COLUMN last_token_failure_class VARCHAR(64);

ALTER TABLE service_accounts
    ADD CONSTRAINT chk_service_accounts_last_token_failure CHECK (
        (last_token_failure_at IS NULL AND last_token_failure_class IS NULL)
        OR
        (last_token_failure_at IS NOT NULL AND last_token_failure_class IS NOT NULL
            AND last_token_failure_class <> ''));

COMMENT ON COLUMN service_accounts.last_token_success_at IS 'Time of the last successful token request with the current credential. Diagnosis only; never part of a decision.';
COMMENT ON COLUMN service_accounts.last_token_failure_at IS 'Time of the most recent token request when it failed; NULL after a success.';
COMMENT ON COLUMN service_accounts.last_token_failure_class IS 'Why that request failed. The set of classes is enforced in the domain.';
```

The comment on `credential_summary` is replaced by one that names the members of every format.

Rules:

- **Nullable, no default, no backfill**: existing rows keep `NULL` in all three columns. Adding nullable columns does not rewrite the table.
- **Failure pair**: the constraint keeps the failure time and class together. The set of classes is enforced in the domain, as the set of kinds is.
- **No index**: the columns are read only with the account row.
- **Rolling upgrade**: a broker of the previous version lists its columns explicitly and neither reads nor writes the new ones.

## Down

```sql
SET LOCAL lock_timeout = '5s';

ALTER TABLE service_accounts
    DROP CONSTRAINT chk_service_accounts_last_token_failure,
    DROP COLUMN last_token_failure_class,
    DROP COLUMN last_token_failure_at,
    DROP COLUMN last_token_success_at;
```

The previous comment on `credential_summary` is restored. The down direction changes no account, no credential and no session. Accounts of the new kind or formats stay stored; a broker of the previous version refuses to use them (`account_kind_unsupported`, or an undecodable credential document), which is fail closed. One exception: that version checks a cached session before it decodes the credential, so it serves a token of a new `jwt_bearer` format that is already cached until the token's stated expiry. A token without a stated expiry is never stored, so none is served without limit.

## Statements that write the columns

| Statement | Sets | Condition |
|---|---|---|
| `RecordTokenSuccess` | `last_token_success_at = $at`, failure pair `NULL` | `id`, `service_id`, `version = $version`, no later fact |
| `RecordTokenFailure` | failure pair | `id`, `service_id`, `version = $version`, no later fact |
| `ServiceAccountRepository.Update` | all three `NULL` when `credential_encrypted IS DISTINCT FROM` the new value; otherwise unchanged | the existing version condition |

`RecordTokenSuccess` and `RecordTokenFailure` never change `version` or `updated_at`. "No later fact" is `COALESCE(GREATEST(last_token_success_at, last_token_failure_at) < $at, TRUE)`: PostgreSQL ignores `NULL` in `GREATEST`, and an outcome determined earlier never overwrites a later one. At an equal time the recorded outcome stays, as for the discovery status of ADR `040-protected-resource-discovery-and-dcr`; `$at` has microsecond precision. A statement that matches no row is not an error: the account changed or was deleted, or a later outcome is already recorded.

## Tests

- Up on a database at `065` with existing accounts: the rows keep every value, the three columns are `NULL`.
- The constraint refuses a failure time without a class, a class without a time and an empty class.
- Down after rows hold facts: the columns and the constraint are gone, every other column is unchanged.
- Up, down, up leaves the schema equal to a single up.
- Both files hold no wildcard projection.
