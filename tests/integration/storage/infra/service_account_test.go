//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/storage/contract"
)

func TestServiceAccountLinkProtectionIndependentOfGrantKindAndExpiry(t *testing.T) {
	for _, state := range []string{"absent", "active", "expired", "revoked"} {
		t.Run(state, func(t *testing.T) {
			pg := bootstrap.RequireSharedPostgres(t)
			dbName, url, cleanup := pg.SetupMigratedDatabase(t)
			t.Cleanup(cleanup)
			st, err := storageadapter.NewAdapter(&ports.StorageConfig{Backend: "postgres",
				Postgres: ports.PostgresConfig{ConnectionURL: url}, Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second}}, slog.New(slog.DiscardHandler))
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, st.Close(context.Background())) })
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Microsecond)
			service := &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), DisplayName: "Link protection",
				ClientID: "link-protection", Secret: model.NewEncryptedSecret([]byte("opaque-service-ciphertext")),
				IssuerURI: "https://issuer.example.test", Endpoints: model.OAuth2Endpoints{
					TokenEndpoint: "https://issuer.example.test/token", AuthorizeEndpoint: "https://issuer.example.test/authorize"},
				CreatedAt: now, UpdatedAt: now}
			require.NoError(t, st.Services().Create(ctx, service))
			account := &model.ServiceAccount{ID: id.NewServiceAccountID(), ServiceID: service.ID, CanonicalID: "linked-account",
				Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read"}, Credential: model.NewEncryptedSecret([]byte("opaque-account-ciphertext")),
				Summary: model.CredentialSummary{Format: model.CredentialFormatSignedJWT, Use: model.CredentialUseAccessToken}, CreatedAt: now, UpdatedAt: now}
			require.NoError(t, st.ServiceAccounts().Create(ctx, account))
			set := &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: "Link protection", CreatedAt: now, UpdatedAt: now}
			require.NoError(t, st.PermissionSets().Create(ctx, set))
			agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Link owner", Description: "Link owner", ConsentGranularity: storage.ConsentGranularityServices,
				PermissionSets:      []storage.AgentPermissionSetEntry{{PermissionSetID: set.ID, RequirementType: storage.RequirementTypeOptional}},
				ServiceAccountLinks: map[id.ServiceID]id.ServiceAccountID{service.ID: account.ID}, CreatedAt: now, UpdatedAt: now}
			require.NoError(t, st.Agents().Create(ctx, agent))
			human := &storage.UserGrant{PrincipalKind: id.PrincipalKindHuman, Principal: id.NewPrincipal(agent.ID.String()), AgentID: agent.ID}
			require.NoError(t, st.UserGrants().Create(ctx, human))
			before := human.Copy()
			grant := &storage.UserGrant{PrincipalKind: id.PrincipalKindAgent, Principal: human.Principal, AgentID: agent.ID}
			if state != "absent" {
				created, err := st.AgentGrants().Save(ctx, grant, nil)
				require.NoError(t, err)
				require.True(t, created)
			}
			switch state {
			case "expired":
				pg.ExecuteSQL(t, dbName, fmt.Sprintf(`UPDATE user_grants SET valid_until = NOW() - INTERVAL '1 hour' WHERE id = '%s'`, grant.ID))
			case "revoked":
				_, err := st.AgentGrants().Delete(ctx, agent.ID, nil)
				require.NoError(t, err)
			}
			linked, err := st.ServiceAccountLinks().IsLinked(ctx, account.ID)
			require.NoError(t, err)
			assert.True(t, linked)
			for _, expected := range []*int64{nil, &account.Version} {
				err := st.ServiceAccounts().Delete(ctx, service.ID, account.ID, expected)
				require.ErrorIs(t, err, ports.ErrServiceAccountLinked)
				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
			}
			stored, err := st.ServiceAccounts().Get(ctx, service.ID, account.ID)
			require.NoError(t, err)
			assert.Equal(t, account, stored, "refused deletion preserves the encrypted account")
			storedHuman, err := st.UserGrants().Get(ctx, human.ID)
			require.NoError(t, err)
			assert.Equal(t, before, storedHuman)
			agent.ServiceAccountLinks = nil
			require.NoError(t, st.Agents().Update(ctx, agent))
			require.NoError(t, st.ServiceAccounts().Delete(ctx, service.ID, account.ID, nil))
			storedHuman, err = st.UserGrants().Get(ctx, human.ID)
			require.NoError(t, err)
			assert.Equal(t, before, storedHuman)
		})
	}
}

func TestServiceAccountRepositoryContract_Postgres(t *testing.T) {
	pg := bootstrap.RequireSharedPostgres(t)
	contract.RunServiceAccountRepository(t, func(t *testing.T) *storageadapter.Adapter {
		_, url, cleanup := pg.SetupMigratedDatabase(t)
		config := &ports.StorageConfig{Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: url}, Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second}}
		st, err := storageadapter.NewAdapter(config, slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = st.Close(context.Background())
			cleanup()
		})
		return st
	})
}
