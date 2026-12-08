# Storage Layer Extension Guide

PostgreSQL is the broker's only storage backend. The broker uses repository ports to keep domain logic separate from SQL.

## Extend storage for a new entity

1. Define a focused repository interface in [`internal/ports/storage.go`](../internal/ports/storage.go). Keep lifecycle operations separate.
2. Put schema changes in [`migrations/`](../migrations/). Add paired `NNN_description.up.sql` and `NNN_description.down.sql` files.
3. Implement the repository in the [PostgreSQL adapter](../internal/adapters/storage/postgres/). Follow an existing repository, such as the [service account repository](../internal/adapters/storage/postgres/service_account_repository.go).
4. Expose the repository through the [storage factory](../internal/adapters/storage/factory.go). Give the domain service only the repository interfaces it uses.

Use `sqlx` and list the result columns explicitly. Respect the configured read and write timeouts. Return domain `StorageError` values without exposing credentials. Store ciphertext as opaque data.

## Cover persistence behavior

- Use focused port fakes for domain and HTTP unit tests. Implement only the methods those tests call.
- Use a real PostgreSQL database for repository and migration tests. Cover constraints, transaction behavior, and relevant error paths.
- Use the [storage integration harness](../tests/integration/storage/README.md) to clone a database with the production migrations applied. For schema changes, cover both migration directions and data integrity.

## References

- [004-storage-layer-architecture](../adrs/004-storage-layer-architecture.md) defines repository ports, error types, and timeouts.
- [20261204-150000-postgres-only-storage](../adrs/20261204-150000-postgres-only-storage.md) defines the backend and test architecture.
- [Storage configuration](configuration.md#storage-configuration) lists the supported configuration.
