package storage

import (
	"log/slog"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewAdapter_MemoryRemoved(t *testing.T) {
	config := &ports.StorageConfig{
		Backend: "memory",
		Timeouts: ports.StorageTimeouts{
			Read:  5 * time.Second,
			Write: 10 * time.Second,
		},
	}

	adapter, err := NewAdapter(config, slog.New(slog.DiscardHandler))

	require.Error(t, err)
	assert.Nil(t, adapter)
	assert.Contains(t, err.Error(), "has been removed")
	assert.Contains(t, err.Error(), "postgres")
}

func TestNewAdapter_NilConfig(t *testing.T) {
	adapter, err := NewAdapter(nil, slog.New(slog.DiscardHandler))

	require.EqualError(t, err, "storage.NewAdapter: config must not be nil")
	assert.Nil(t, adapter)
}
func TestNewAdapter_Postgres(t *testing.T) {
	config := &ports.StorageConfig{
		Backend: "postgres",
		Postgres: ports.PostgresConfig{
			ConnectionURL: "postgresql://user:pass@localhost:5432/testdb",
		},
		Timeouts: ports.StorageTimeouts{
			Read:  5 * time.Second,
			Write: 10 * time.Second,
		},
	}

	// NewAdapter now initializes the adapter at creation time.
	// Without a running database, initialization must fail.
	adapter, err := NewAdapter(config, slog.New(slog.DiscardHandler))

	require.Error(t, err)
	assert.Nil(t, adapter)
	assert.Contains(t, err.Error(), "failed to initialize storage adapter")
}

func TestNewAdapter_InvalidBackend(t *testing.T) {
	config := &ports.StorageConfig{
		Backend: "invalid",
		Timeouts: ports.StorageTimeouts{
			Read:  5 * time.Second,
			Write: 10 * time.Second,
		},
	}

	adapter, err := NewAdapter(config, slog.New(slog.DiscardHandler))

	require.Error(t, err)
	assert.Nil(t, adapter)
	assert.Contains(t, err.Error(), "unsupported storage backend")
}

func TestNewAdapter_PostgresNoURL(t *testing.T) {
	config := &ports.StorageConfig{
		Backend: "postgres",
		Postgres: ports.PostgresConfig{
			ConnectionURL: "",
		},
		Timeouts: ports.StorageTimeouts{
			Read:  5 * time.Second,
			Write: 10 * time.Second,
		},
	}

	adapter, err := NewAdapter(config, slog.New(slog.DiscardHandler))

	require.Error(t, err)
	assert.Nil(t, adapter)
	assert.Contains(t, err.Error(), "connection URL cannot be empty")
}

// TestBackendSelectionValidation verifies backend selection validation during factory creation
func TestBackendSelectionValidation(t *testing.T) {
	tests := []struct {
		name          string
		backend       string
		expectedError string
	}{
		{
			name:          "removed memory backend",
			backend:       "memory",
			expectedError: "has been removed",
		},
		{
			name:          "valid postgres backend fails init without database",
			backend:       "postgres",
			expectedError: "failed to initialize storage adapter",
		},
		{
			name:          "invalid backend sqlite",
			backend:       "sqlite",
			expectedError: "unsupported storage backend",
		},
		{
			name:          "invalid backend mongodb",
			backend:       "mongodb",
			expectedError: "unsupported storage backend",
		},
		{
			name:          "empty backend",
			backend:       "",
			expectedError: "unsupported storage backend",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := &ports.StorageConfig{
				Backend: tt.backend,
				Postgres: ports.PostgresConfig{
					ConnectionURL: "postgresql://user:pass@localhost:5432/testdb",
				},
				Timeouts: ports.StorageTimeouts{
					Read:  5 * time.Second,
					Write: 10 * time.Second,
				},
			}

			adapter, err := NewAdapter(config, slog.New(slog.DiscardHandler))

			require.Error(t, err)
			assert.Nil(t, adapter)
			assert.Contains(t, err.Error(), tt.expectedError)
		})
	}
}
