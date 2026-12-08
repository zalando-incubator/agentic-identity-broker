// Package storage defines domain types for the storage layer.
// All types are technology-agnostic and represent pure domain concepts.
// Implementation-specific details (SQL, database drivers) are isolated in adapters.
package storage

// StorageBackend represents the active storage backend at runtime.
// Enumeration of supported storage backends.
type StorageBackend string

const (
	// BackendPostgres: PostgreSQL database
	// Characteristics: Durable, connection pooling, schema versioning, TLS support
	BackendPostgres StorageBackend = "postgres"
)
