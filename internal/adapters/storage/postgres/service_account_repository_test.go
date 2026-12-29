//go:build integration

package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func serviceAccountIntegrationFixture(serviceID id.ServiceID, canonicalID string) *model.ServiceAccount {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return &model.ServiceAccount{
		ID: id.NewServiceAccountID(), ServiceID: serviceID, CanonicalID: canonicalID, Kind: model.ServiceAccountKindJWTBearer,
		Scopes: []string{"read"}, Credential: model.NewEncryptedSecret([]byte("ciphertext")),
		Summary:   model.CredentialSummary{Format: model.CredentialFormatSignedJWT, Use: model.CredentialUseAccessToken, Fingerprint: "SHA256:x"},
		CreatedAt: now, UpdatedAt: now,
	}
}

func TestServiceAccountRepository_GetCeilings(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	first, second := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	extra := serviceAccountIntegrationFixture(first.ServiceID, "unlinked-account")
	repo := NewServiceAccountRepository(adapter)
	require.NoError(t, repo.Create(ctx, extra))
	// The schema deliberately permits future kinds. The reader must not validate complete accounts.
	_, err := adapter.db.ExecContext(ctx, `UPDATE service_accounts SET kind = 'future-machine-kind' WHERE id = $1`, second.ID)
	require.NoError(t, err)
	second.Kind = model.ServiceAccountKind("future-machine-kind")
	projection := func(account *model.ServiceAccount) model.ServiceAccount {
		return model.ServiceAccount{ID: account.ID, ServiceID: account.ServiceID, Kind: account.Kind, Scopes: account.Scopes}
	}
	for _, tc := range []struct {
		name  string
		links map[id.ServiceID]id.ServiceAccountID
		want  []model.ServiceAccount
	}{
		{"nil", nil, nil},
		{"empty", map[id.ServiceID]id.ServiceAccountID{}, nil},
		{"exact pairs including unsupported kind", map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: second.ID}, []model.ServiceAccount{projection(first), projection(second)}},
		{"missing account", map[id.ServiceID]id.ServiceAccountID{first.ServiceID: id.NewServiceAccountID()}, nil},
		{"missing service", map[id.ServiceID]id.ServiceAccountID{id.NewServiceID(): first.ID}, nil},
		{"crossed pairs", map[id.ServiceID]id.ServiceAccountID{first.ServiceID: second.ID, second.ServiceID: first.ID}, nil},
		{"partial coverage", map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: id.NewServiceAccountID()}, []model.ServiceAccount{projection(first)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			got, err := repo.GetCeilings(ctx, tc.links)
			require.NoError(t, err)
			assert.ElementsMatch(t, tc.want, got, "only ID, ServiceID, Kind and Scopes may be projected")
			span := requireOneStorageSpan(t, recorder, "storage.get_ceilings.service_account")
			assertStorageSpanResult(t, span, codes.Unset, "", "")
			assert.Equal(t, map[string]string{"db.system": "postgresql", "db.operation": "GetCeilings"}, spanAttributes(span))
			assert.NotContains(t, fmt.Sprint(span.Attributes(), span.Events(), span.Status()), "ciphertext")
		})
	}
}

func TestServiceAccountRepository_GetCeilingsDoesNotSelectCredentials(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	account := newLinkTestAccount(t, adapter)
	ctx := context.Background()
	// A view whose only exposed columns are the port's projection makes even selecting
	// and discarding a credential (or using the full account scanner) fail in PostgreSQL.
	_, err := adapter.db.ExecContext(ctx, `ALTER TABLE service_accounts RENAME TO ceiling_accounts;
 CREATE VIEW service_accounts AS SELECT id, service_id, kind, scopes FROM ceiling_accounts`)
	require.NoError(t, err)
	got, err := NewServiceAccountRepository(adapter).GetCeilings(ctx, map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID})
	require.NoError(t, err)
	require.Equal(t, []model.ServiceAccount{{ID: account.ID, ServiceID: account.ServiceID, Kind: account.Kind, Scopes: account.Scopes}}, got)
}

func TestServiceAccountRepository_GetCeilingsSingleSnapshot(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, second := newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)
	_, err := adapter.db.ExecContext(ctx, `UPDATE service_accounts SET scopes = '["denied"]'::jsonb WHERE id = $1`, second.ID)
	require.NoError(t, err)
	// Block the first row evaluation after the statement snapshot has been acquired.
	// Atomic replacement swaps which account allows read; both never allow it together.
	_, err = adapter.db.ExecContext(ctx, `ALTER TABLE service_accounts RENAME TO ceiling_accounts;
 CREATE FUNCTION gate_ceiling(value jsonb) RETURNS jsonb LANGUAGE plpgsql VOLATILE AS $$
 BEGIN
  PERFORM pg_advisory_lock(746046);
  PERFORM pg_advisory_unlock(746046);
  RETURN value;
 END; $$;
 CREATE VIEW service_accounts AS SELECT id, service_id, kind, gate_ceiling(scopes) AS scopes
 FROM ceiling_accounts ORDER BY id`)
	require.NoError(t, err)
	blocker, err := adapter.db.Connx(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, blocker.Close()) }()
	_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_lock(746046)`)
	require.NoError(t, err)
	defer func() {
		_, unlockErr := blocker.ExecContext(context.Background(), `SELECT pg_advisory_unlock(746046)`)
		require.NoError(t, unlockErr)
	}()
	type result struct {
		accounts []model.ServiceAccount
		err      error
	}
	done := make(chan result, 1)
	go func() {
		accounts, readErr := NewServiceAccountRepository(adapter).GetCeilings(ctx, map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: second.ID})
		done <- result{accounts, readErr}
	}()
	// Poll actual PostgreSQL lock state rather than relying on scheduler timing.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	waiting := false
	for !waiting {
		select {
		case early := <-done:
			require.NoError(t, early.err)
			t.Fatal("ceiling read returned before evaluating its snapshot gate")
		case <-ctx.Done():
			t.Fatal("ceiling read never reached the snapshot gate")
		case <-ticker.C:
			require.NoError(t, adapter.db.GetContext(ctx, &waiting, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'advisory')`))
		}
	}
	_, err = adapter.db.ExecContext(ctx, `UPDATE ceiling_accounts SET scopes = CASE WHEN id = $1 THEN '["denied"]'::jsonb ELSE '["read"]'::jsonb END WHERE id IN ($1,$2)`, first.ID, second.ID)
	require.NoError(t, err)
	_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_unlock(746046)`)
	require.NoError(t, err)
	var got result
	select {
	case got = <-done:
	case <-ctx.Done():
		t.Fatal("ceiling read did not complete after releasing gate")
	}
	require.NoError(t, got.err)
	require.ElementsMatch(t, []model.ServiceAccount{
		{ID: first.ID, ServiceID: first.ServiceID, Kind: first.Kind, Scopes: []string{"read"}},
		{ID: second.ID, ServiceID: second.ServiceID, Kind: second.Kind, Scopes: []string{"denied"}},
	}, got.accounts, "all linked ceilings must come from the original statement snapshot, not an impossible mixed snapshot")
	current, err := NewServiceAccountRepository(adapter).GetCeilings(ctx, map[id.ServiceID]id.ServiceAccountID{first.ServiceID: first.ID, second.ServiceID: second.ID})
	require.NoError(t, err)
	assert.ElementsMatch(t, []model.ServiceAccount{
		{ID: first.ID, ServiceID: first.ServiceID, Kind: first.Kind, Scopes: []string{"denied"}},
		{ID: second.ID, ServiceID: second.ServiceID, Kind: second.Kind, Scopes: []string{"read"}},
	}, current, "later tightening is allowed after a coherent validation point")
}

func TestServiceAccountRepository_DeleteLinkProtection(t *testing.T) {
	for _, expiredGrant := range []bool{false, true} {
		name := "absent self-grants"
		if expiredGrant {
			name = "expired self-grants"
		}
		t.Run(name, func(t *testing.T) {
			adapter, cleanup := setupMigratedAdapter(t)
			defer cleanup()
			ctx := context.Background()
			account := newLinkTestAccount(t, adapter)
			accounts := NewServiceAccountRepository(adapter)
			agents := NewAgentRepository(adapter)
			first, second := newLinkTestAgent(t, adapter, "first"), newLinkTestAgent(t, adapter, "second")
			for _, agent := range []*storage.Agent{first, second} {
				require.NoError(t, agents.Create(ctx, agent))
				seedAgentAccountLinks(t, adapter, agent.ID, map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID})
				if expiredGrant {
					past := time.Now().UTC().Add(-time.Hour)
					_, err := adapter.db.ExecContext(ctx, `INSERT INTO user_grants
						(id, principal_kind, principal, agent_id, valid_until, granted_permission_sets, created_at, updated_at)
						VALUES ($1, 'agent', $2, $3, $4, '[]'::jsonb, $4, $4)`,
						id.NewGrantID(), agent.ID.String(), agent.ID, past)
					require.NoError(t, err)
				}
			}

			for _, agent := range []*storage.Agent{first, second} {
				recorder := recordStorageSpans(t)
				err := accounts.Delete(ctx, account.ServiceID, account.ID, nil)
				require.ErrorIs(t, err, ports.ErrServiceAccountLinked)
				var storageErr *storage.StorageError
				require.ErrorAs(t, err, &storageErr)
				assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
				assert.Equal(t, "service account is linked by an agent", storageErr.Message)
				assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.delete.service_account"), codes.Unset, "", "conflict")
				stored, err := accounts.Get(ctx, account.ServiceID, account.ID)
				require.NoError(t, err)
				assert.Equal(t, account, stored)
				assert.Equal(t, map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID}, storedAgentAccountLinks(t, adapter, agent.ID))
				_, err = adapter.db.ExecContext(ctx, `DELETE FROM agent_service_account_links WHERE agent_id = $1`, agent.ID)
				require.NoError(t, err)
			}

			require.NoError(t, accounts.Delete(ctx, account.ServiceID, account.ID, nil))
			_, err := accounts.Get(ctx, account.ServiceID, account.ID)
			assert.True(t, ports.IsNotFoundErr(err))
			var grants int
			require.NoError(t, adapter.db.GetContext(ctx, &grants, `SELECT COUNT(*) FROM user_grants WHERE principal_kind = 'agent'`))
			if expiredGrant {
				assert.Equal(t, 2, grants, "removing links and deleting an account leaves saved grants untouched")
			} else {
				assert.Zero(t, grants)
			}
		})
	}
}

func TestServiceAccountRepository_PostgresErrorsAndSpans(t *testing.T) {
	adapter, cleanup := setupMigratedAdapter(t)
	defer cleanup()
	ctx := context.Background()
	providers := NewPostgresThirdpartyOAuth2ProviderRepository(adapter)
	service := &model.ThirdpartyOAuth2ProviderEntity{
		ID: id.NewServiceID(), DisplayName: "Company Platform", ClientID: "platform-client",
		Secret: model.NewEncryptedSecret([]byte("secret")), IssuerURI: "https://idp.example.test",
		Endpoints: model.OAuth2Endpoints{TokenEndpoint: "https://idp.example.test/token", AuthorizeEndpoint: "https://idp.example.test/authorize"},
	}
	require.NoError(t, providers.Create(ctx, service))
	repo := NewServiceAccountRepository(adapter)
	first := serviceAccountIntegrationFixture(service.ID, "platform-triage-bot")
	require.NoError(t, repo.Create(ctx, first))
	second := serviceAccountIntegrationFixture(service.ID, "platform-planner-bot")
	require.NoError(t, repo.Create(ctx, second))

	t.Run("a taken name maps 23505 to the canonical-ID sentinel", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		err := repo.Create(ctx, serviceAccountIntegrationFixture(service.ID, "platform-triage-bot"))
		require.ErrorIs(t, err, ports.ErrServiceAccountCanonicalIDConflict)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.create.service_account"), codes.Unset, "", "conflict")
	})

	t.Run("a rename to a taken name maps to the canonical-ID sentinel", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		renamed := *first
		renamed.CanonicalID = "platform-planner-bot"
		require.ErrorIs(t, repo.Update(ctx, &renamed, nil), ports.ErrServiceAccountCanonicalIDConflict)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.update.service_account"), codes.Unset, "", "conflict")
	})

	t.Run("a stale version maps to the version sentinel", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		require.ErrorIs(t, repo.Update(ctx, first, new(int64(7))), ports.ErrServiceAccountVersionMismatch)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.update.service_account"), codes.Unset, "", "conflict")

		recorder = recordStorageSpans(t)
		require.ErrorIs(t, repo.Delete(ctx, service.ID, first.ID, new(int64(7))), ports.ErrServiceAccountVersionMismatch)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.delete.service_account"), codes.Unset, "", "conflict")
	})

	t.Run("a missing account is a not-found outcome", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		_, err := repo.Get(ctx, service.ID, id.NewServiceAccountID())
		require.True(t, ports.IsNotFoundErr(err))
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.get.service_account"), codes.Unset, "", "not_found")

		recorder = recordStorageSpans(t)
		_, err = repo.GetByCanonicalID(ctx, service.ID, "unknown-bot")
		require.True(t, ports.IsNotFoundErr(err))
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.get_by_canonical_id.service_account"), codes.Unset, "", "not_found")

		recorder = recordStorageSpans(t)
		require.True(t, ports.IsNotFoundErr(repo.Delete(ctx, service.ID, id.NewServiceAccountID(), nil)))
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.delete.service_account"), codes.Unset, "", "not_found")
	})

	t.Run("successful reads end their spans without an outcome", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		_, err := repo.ListByService(ctx, service.ID)
		require.NoError(t, err)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.list.service_account"), codes.Unset, "", "")

		recorder = recordStorageSpans(t)
		count, err := repo.CountByService(ctx, service.ID)
		require.NoError(t, err)
		require.Equal(t, 2, count)
		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.count.service_account"), codes.Unset, "", "")
	})
}
