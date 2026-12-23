package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

func clientIDRef(value string) *id.ClientID {
	clientID := id.ClientID(value)
	return &clientID
}

// ClientIdentityCase is one row of the shared table for the Go rule and its SQL projection.
type clientIdentityCase struct {
	name        string
	established *id.ClientID
	epoch       int64
	service     ServiceClientIdentity
	history     []model.ClientIdentityChange // every history row of the service
	want        bool
}

// clientIdentityCases holds rules (a)–(b) and worked cases S1–S5 of data-model.md §3. The
// service transitions to stored B at epoch 1 and changes B → A at epoch 2.
func clientIdentityCases() []clientIdentityCase {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	storedA := ServiceClientIdentity{CredentialSource: model.CredentialSourceStored, ClientID: "A"}
	storedB := ServiceClientIdentity{CredentialSource: model.CredentialSourceStored, ClientID: "B"}
	filesystem := ServiceClientIdentity{CredentialSource: model.CredentialSourceFilesystem}
	toB := []model.ClientIdentityChange{{Epoch: 1, ClientID: "B", ChangedAt: at}}
	toBThenA := append(append([]model.ClientIdentityChange{}, toB...), model.ClientIdentityChange{Epoch: 2, ClientID: "A", ChangedAt: at.Add(time.Hour)})
	return []clientIdentityCase{
		{name: "unchanged stored service keeps a matching session", established: clientIDRef("A"), service: storedA},
		{name: "rule (a): stored client ID differs without history", established: clientIDRef("A"), service: storedB, want: true},
		{name: "legacy session on an unmarked stored service", service: storedA},
		{name: "legacy session on a previously transitioned stored service without history", service: storedB},
		{name: "S1 after epoch 1: A session superseded by rule (a)", established: clientIDRef("A"), service: storedB, history: toB, want: true},
		{name: "S1 after epoch 2: A session stays superseded after the revert", established: clientIDRef("A"), service: storedA, history: toBThenA, want: true},
		{name: "S2 after epoch 1: B session from filesystem stays usable", established: clientIDRef("B"), service: storedB, history: toB},
		{name: "S2 after epoch 2: B session superseded by rule (a)", established: clientIDRef("B"), service: storedA, history: toBThenA, want: true},
		{name: "S3 after epoch 2: reconnected B session at epoch 1", established: clientIDRef("B"), epoch: 1, service: storedA, history: toBThenA, want: true},
		{name: "S4 after epoch 1: session without a client ID", service: storedB, history: toB, want: true},
		{name: "S4 after epoch 2: session without a client ID", service: storedA, history: toBThenA, want: true},
		{name: "S5: A session reconnected after the revert", established: clientIDRef("A"), epoch: 2, service: storedA, history: toBThenA},
		{name: "rule (b) ignores history at or before the session epoch", established: clientIDRef("B"), epoch: 1, service: storedB, history: toB},
		{name: "filesystem service without history", established: clientIDRef("A"), service: filesystem},
		{name: "filesystem service: rule (a) never applies", established: clientIDRef("X"), service: filesystem},
		{name: "filesystem service: legacy session without history", service: filesystem},
		{name: "filesystem service after a stored interval: rule (b) still applies", established: clientIDRef("A"), service: filesystem, history: toB, want: true},
	}
}

// changesAfter returns the history rows with Epoch > epoch, which the repositories pass.
func changesAfter(history []model.ClientIdentityChange, epoch int64) []model.ClientIdentityChange {
	var after []model.ClientIdentityChange
	for _, change := range history {
		if change.Epoch > epoch {
			after = append(after, change)
		}
	}
	return after
}

func TestClientIdentitySuperseded(t *testing.T) {
	for _, tc := range clientIdentityCases() {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ClientIdentitySuperseded(tc.established, tc.epoch, tc.service, changesAfter(tc.history, tc.epoch)))
		})
	}
}
