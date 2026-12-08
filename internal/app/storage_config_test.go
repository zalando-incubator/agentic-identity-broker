package app

import (
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
)

const testPostgresURL = "postgresql://user:pass@localhost:5432/testdb"

func testStorageConfig() ports.StorageConfig {
	return ports.StorageConfig{
		Backend:  "postgres",
		Postgres: ports.PostgresConfig{ConnectionURL: testPostgresURL},
		Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second},
	}
}

var _ Storage = (*storagefake.Storage)(nil)
