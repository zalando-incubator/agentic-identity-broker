//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// TestClientIdentitySupersededParity runs one case table through the Go rule and through the
// PostgreSQL projection that every session read uses. The service transitions to stored B at
// epoch 1 and changes B → A at epoch 2 (data-model.md §3).
func TestClientIdentitySupersededParity(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	toB := []model.ClientIdentityChange{{Epoch: 1, ClientID: "B", ChangedAt: at}}
	toBThenA := append(append([]model.ClientIdentityChange{}, toB...), model.ClientIdentityChange{Epoch: 2, ClientID: "A", ChangedAt: at.Add(time.Hour)})
	cases := []struct {
		name        string
		established *id.ClientID
		epoch       *int64
		stored      id.ClientID // empty for a filesystem service
		history     []model.ClientIdentityChange
		want        bool
	}{
		{name: "unchanged stored service", established: clientIDPointer("A"), epoch: epochPointer(0), stored: "A"},
		{name: "rule (a) without history", established: clientIDPointer("A"), epoch: epochPointer(0), stored: "B", want: true},
		{name: "legacy session with NULL epoch on an unmarked stored service", stored: "A"},
		{name: "legacy session on a previously transitioned stored service without history", stored: "B"},
		{name: "legacy NULL epoch reads as 0 for rule (b)", established: clientIDPointer("A"), stored: "B", history: toB, want: true},
		{name: "S1 after epoch 1", established: clientIDPointer("A"), epoch: epochPointer(0), stored: "B", history: toB, want: true},
		{name: "S1 after epoch 2 (revert)", established: clientIDPointer("A"), epoch: epochPointer(0), stored: "A", history: toBThenA, want: true},
		{name: "S2 after epoch 1", established: clientIDPointer("B"), epoch: epochPointer(0), stored: "B", history: toB},
		{name: "S2 after epoch 2", established: clientIDPointer("B"), epoch: epochPointer(0), stored: "A", history: toBThenA, want: true},
		{name: "S3 after epoch 2", established: clientIDPointer("B"), epoch: epochPointer(1), stored: "A", history: toBThenA, want: true},
		{name: "S4 after epoch 1", epoch: epochPointer(0), stored: "B", history: toB, want: true},
		{name: "S4 after epoch 2", epoch: epochPointer(0), stored: "A", history: toBThenA, want: true},
		{name: "S5 reconnected after the revert", established: clientIDPointer("A"), epoch: epochPointer(2), stored: "A", history: toBThenA},
		{name: "rule (b) ignores history at the session epoch", established: clientIDPointer("B"), epoch: epochPointer(1), stored: "B", history: toB},
		{name: "filesystem service without history", established: clientIDPointer("A"), epoch: epochPointer(0)},
		{name: "filesystem legacy session without history"},
		{name: "filesystem service after a stored interval", established: clientIDPointer("A"), epoch: epochPointer(0), history: toB, want: true},
	}

	store := newClientIdentityStore(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			serviceID := store.seedService(t, tc.stored, tc.history...)
			principal := id.NewPrincipal("parity-" + serviceID.String())
			store.seedSession(t, principal, serviceID, seededSession{established: tc.established, epoch: tc.epoch})

			service := storage.ServiceClientIdentity{CredentialSource: model.CredentialSourceStored, ClientID: tc.stored}
			if tc.stored.IsZero() {
				service = storage.ServiceClientIdentity{CredentialSource: model.CredentialSourceFilesystem}
			}
			var sessionEpoch int64
			if tc.epoch != nil {
				sessionEpoch = *tc.epoch
			}
			var after []model.ClientIdentityChange
			for _, change := range tc.history {
				if change.Epoch > sessionEpoch {
					after = append(after, change)
				}
			}
			assert.Equal(t, tc.want, storage.ClientIdentitySuperseded(tc.established, sessionEpoch, service, after), "Go rule")

			session, err := store.sessions.FindByPrincipalAndService(store.ctx, principal, serviceID)
			require.NoError(t, err)
			require.NotNil(t, session)
			assert.Equal(t, tc.want, session.ClientIdentitySuperseded, "PostgreSQL projection")
			assert.Equal(t, sessionEpoch, session.ClientIdentityEpoch)
		})
	}
}
