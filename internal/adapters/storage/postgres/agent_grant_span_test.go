package postgres

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

func TestAgentGrantRepository_ConnectionSpans(t *testing.T) {
	for _, tc := range []struct {
		name    string
		adapter func(*testing.T) *Adapter
	}{
		{"nil adapter", func(*testing.T) *Adapter { return nil }},
		{"uninitialized", func(*testing.T) *Adapter { return &Adapter{} }},
		{"unreachable", newUnreachableAdapter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := NewAgentGrantRepository(tc.adapter(t))
			agentID := id.NewAgentID()
			grant := &storage.UserGrant{PrincipalKind: id.PrincipalKindAgent, Principal: id.Principal(agentID.String()), AgentID: agentID}
			for _, operation := range []string{"Get", "Save", "Delete"} {
				t.Run(operation, func(t *testing.T) {
					recorder := recordStorageSpans(t)
					var err error
					var span string
					switch operation {
					case "Get":
						var got *storage.UserGrant
						got, err = repo.Get(context.Background(), agentID)
						assert.Nil(t, got)
						span = "storage.get.agent_grant"
					case "Save":
						created, saveErr := repo.Save(context.Background(), grant, nil)
						err = saveErr
						assert.False(t, created)
						span = "storage.save.agent_grant"
					case "Delete":
						var got *storage.UserGrant
						got, err = repo.Delete(context.Background(), agentID, nil)
						assert.Nil(t, got)
						span = "storage.delete.agent_grant"
					}
					var storageErr *storage.StorageError
					require.ErrorAs(t, err, &storageErr)
					assert.Equal(t, storage.ErrorKindConnection, storageErr.Kind)
					recorded := requireOneStorageSpan(t, recorder, span)
					assertStorageSpanResult(t, recorded, codes.Error, "connection", "")
					assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": operation, "error.type": "connection"}, spanAttributes(recorded))
				})
			}
		})
	}
}

func TestServiceAccountRepository_GetCeilingsConnectionSpans(t *testing.T) {
	for _, tc := range []struct {
		name    string
		adapter func(*testing.T) *Adapter
	}{
		{"nil adapter", func(*testing.T) *Adapter { return nil }},
		{"uninitialized", func(*testing.T) *Adapter { return &Adapter{} }},
		{"unreachable", newUnreachableAdapter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			accounts, err := NewServiceAccountRepository(tc.adapter(t)).GetCeilings(context.Background(), map[id.ServiceID]id.ServiceAccountID{id.NewServiceID(): id.NewServiceAccountID()})
			assert.Empty(t, accounts)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindConnection, storageErr.Kind)
			span := requireOneStorageSpan(t, recorder, "storage.get_ceilings.service_account")
			assertStorageSpanResult(t, span, codes.Error, "connection", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "GetCeilings", "error.type": "connection"}, spanAttributes(span))
		})
	}
}
