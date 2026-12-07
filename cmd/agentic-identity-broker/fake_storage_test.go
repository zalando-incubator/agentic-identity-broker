package main

import (
	"log/slog"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
)

func useFakeCLIStorage(t *testing.T) {
	t.Helper()
	prev := newStorageAdapter
	newStorageAdapter = func(_ *ports.StorageConfig, _ *slog.Logger) (app.Storage, error) {
		return storagefake.New(), nil
	}
	t.Cleanup(func() { newStorageAdapter = prev })
}
