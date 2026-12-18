//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"
)

func newLinkTestAccount(t *testing.T, adapter *Adapter) *model.ServiceAccount {
	t.Helper()
	service := &model.ThirdpartyOAuth2ProviderEntity{
		ID: id.NewServiceID(), DisplayName: "Link test service", ClientID: "link-test-client",
		Secret: model.NewEncryptedSecret([]byte("ciphertext")), IssuerURI: "https://idp.example.test",
		Endpoints: model.OAuth2Endpoints{TokenEndpoint: "https://idp.example.test/token", AuthorizeEndpoint: "https://idp.example.test/authorize"},
	}
	require.NoError(t, NewPostgresThirdpartyOAuth2ProviderRepository(adapter).Create(context.Background(), service))
	account := serviceAccountIntegrationFixture(service.ID, "link-test-account")
	require.NoError(t, NewServiceAccountRepository(adapter).Create(context.Background(), account))
	return account
}

func newLinkTestAgent(t *testing.T, adapter *Adapter, name string) *storage.Agent {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: name, Description: name, ConsentGranularity: storage.ConsentGranularityServices, CreatedAt: now, UpdatedAt: now}
	attachTestPermissionSet(t, adapter, agent)
	return agent
}

// Seed child rows independently so read and deletion tests do not depend on link-write support.
func seedAgentAccountLinks(t *testing.T, adapter *Adapter, agentID id.AgentID, links map[id.ServiceID]id.ServiceAccountID) {
	t.Helper()
	for serviceID, accountID := range links {
		_, err := adapter.db.ExecContext(context.Background(), `INSERT INTO agent_service_account_links
			(agent_id, service_id, service_account_id) VALUES ($1, $2, $3)`, agentID, serviceID, accountID)
		require.NoError(t, err)
	}
}

func storedAgentAccountLinks(t *testing.T, adapter *Adapter, agentID id.AgentID) map[id.ServiceID]id.ServiceAccountID {
	t.Helper()
	rows, err := adapter.db.QueryContext(context.Background(), `SELECT service_id, service_account_id
		FROM agent_service_account_links WHERE agent_id = $1`, agentID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	links := map[id.ServiceID]id.ServiceAccountID{}
	for rows.Next() {
		var serviceID id.ServiceID
		var accountID id.ServiceAccountID
		require.NoError(t, rows.Scan(&serviceID, &accountID))
		links[serviceID] = accountID
	}
	require.NoError(t, rows.Err())
	return links
}

func TestServiceAccountLinkRepository_IsLinked(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	account, unlinked := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	agents := NewAgentRepository(adapter)
	first, second := newLinkTestAgent(t, adapter, "first"), newLinkTestAgent(t, adapter, "second")
	for _, agent := range []*storage.Agent{first, second} {
		require.NoError(t, agents.Create(ctx, agent))
		seedAgentAccountLinks(t, adapter, agent.ID, map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID})
	}
	repo := NewServiceAccountLinkRepository(adapter)
	for _, tc := range []struct {
		name string
		id   id.ServiceAccountID
		want bool
	}{
		{"linked without any grant", account.ID, true},
		{"existing unlinked account", unlinked.ID, false},
		{"missing account", id.NewServiceAccountID(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			linked, err := repo.IsLinked(ctx, tc.id)
			require.NoError(t, err)
			assert.Equal(t, tc.want, linked)
			span := requireOneStorageSpan(t, recorder, "storage.is_linked.service_account_link")
			assertStorageSpanResult(t, span, codes.Unset, "", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "IsLinked"}, spanAttributes(span))
		})
	}
	t.Run("clearing one of two agents keeps the account linked", func(t *testing.T) {
		first.ServiceAccountLinks = nil
		require.NoError(t, agents.Update(ctx, first))
		linked, err := repo.IsLinked(ctx, account.ID)
		require.NoError(t, err)
		assert.True(t, linked)
	})
	t.Run("clearing the final agent permits account deletion", func(t *testing.T) {
		first.ServiceAccountLinks = nil
		require.NoError(t, agents.Update(ctx, first))
		second.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
		require.NoError(t, agents.Update(ctx, second))
		linked, err := repo.IsLinked(ctx, account.ID)
		require.NoError(t, err)
		assert.False(t, linked)
		require.NoError(t, NewServiceAccountRepository(adapter).Delete(ctx, account.ServiceID, account.ID, nil))
	})
}

func waitAccountLinkBlock(t *testing.T, adapter *Adapter, ctx context.Context, blockerPID int, completed <-chan error) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		var pid int
		err := adapter.db.GetContext(ctx, &pid, `SELECT pid FROM pg_stat_activity
			WHERE datname = current_database() AND $1 = ANY(pg_blocking_pids(pid)) LIMIT 1`, blockerPID)
		if err == nil {
			return
		}
		require.True(t, errors.Is(err, sql.ErrNoRows), "expected database lock wait, got %v", err)
		select {
		case err := <-completed:
			t.Fatalf("operation completed before waiting for the competing transaction: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}

func TestServiceAccountLinkRepository_ConcurrentInsertDelete(t *testing.T) {
	for _, linkFirst := range []bool{true, false} {
		name := "account delete commits first"
		if linkFirst {
			name = "link insert commits first"
		}
		t.Run(name, func(t *testing.T) {
			adapter, cleanup := setupMigratedAdapter(t)
			defer cleanup()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			account := newLinkTestAccount(t, adapter)
			agent := newLinkTestAgent(t, adapter, "racing link")
			agents := NewAgentRepository(adapter)
			accounts := NewServiceAccountRepository(adapter)
			blocker, err := adapter.db.BeginTxx(ctx, nil)
			require.NoError(t, err)
			defer func() { _ = blocker.Rollback() }()
			var blockerPID int
			require.NoError(t, blocker.GetContext(ctx, &blockerPID, `SELECT pg_backend_pid()`))
			completed := make(chan error, 1)
			if linkFirst {
				require.NoError(t, agents.Create(ctx, agent))
				_, err = blocker.ExecContext(ctx, `INSERT INTO agent_service_account_links
					(agent_id, service_id, service_account_id) VALUES ($1, $2, $3)`, agent.ID, account.ServiceID, account.ID)
				require.NoError(t, err)
				go func() { completed <- accounts.Delete(ctx, account.ServiceID, account.ID, nil) }()
			} else {
				_, err = blocker.ExecContext(ctx, `DELETE FROM service_accounts WHERE id = $1`, account.ID)
				require.NoError(t, err)
				agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID}
				go func() { completed <- agents.Create(ctx, agent) }()
			}
			waitAccountLinkBlock(t, adapter, ctx, blockerPID, completed)
			require.NoError(t, blocker.Commit())
			select {
			case err = <-completed:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			if linkFirst {
				assert.ErrorIs(t, err, ports.ErrServiceAccountLinked)
				assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
				_, err = accounts.Get(ctx, account.ServiceID, account.ID)
				require.NoError(t, err)
				assert.Equal(t, map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID}, storedAgentAccountLinks(t, adapter, agent.ID))
			} else {
				assert.ErrorIs(t, err, ports.ErrServiceAccountLinkInvalid)
				assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
				_, err = accounts.Get(ctx, account.ServiceID, account.ID)
				assert.True(t, ports.IsNotFoundErr(err))
				_, err = agents.Get(ctx, agent.ID)
				assert.True(t, ports.IsNotFoundErr(err), "failed link creation must roll back the agent")
				assert.Empty(t, storedAgentAccountLinks(t, adapter, agent.ID))
			}
			var dangling int
			require.NoError(t, adapter.db.GetContext(ctx, &dangling, `SELECT COUNT(*) FROM agent_service_account_links l
				LEFT JOIN service_accounts a ON a.id = l.service_account_id AND a.service_id = l.service_id
				WHERE a.id IS NULL`))
			assert.Zero(t, dangling)
		})
	}
}
