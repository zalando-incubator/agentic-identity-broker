//go:build integration

package storage_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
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
			agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Link owner", Description: "Link owner",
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

// DB-004: only an accepted credential write replaces the stored ciphertext of an account.
func TestServiceAccountCiphertextChangesOnlyWithACredentialWrite(t *testing.T) {
	store := newClientIdentityStore(t)
	owner := store.createOperatorService(t)
	encryption := newTestEncryption(t)
	service := thirdparty.NewServiceAccountService(postgres.NewServiceAccountRepository(store.adapter), encryption, store.providers,
		thirdparty.NoServiceAccountLinks{}, time.Now, slog.New(slog.DiscardHandler))
	const operator = id.Principal("operator@example.test")
	firstJWT, secondJWT := accountJWT(t, "first"), accountJWT(t, "second")
	created, err := service.Create(store.ctx, operator, owner.ID, thirdparty.ServiceAccountCreate{
		CanonicalID: "triage-bot", Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read"},
		Credential: &model.ServiceAccountCredentialInput{Format: model.CredentialFormatSignedJWT, JWT: model.NewPlaintextSecret(firstJWT)},
	})
	require.NoError(t, err)
	stored := func() []byte {
		t.Helper()
		var ciphertext []byte
		require.NoError(t, store.db.QueryRowContext(store.ctx, `SELECT credential_encrypted FROM service_accounts WHERE id = $1`, created.Account.ID).Scan(&ciphertext))
		return ciphertext
	}
	initial := stored()

	renamed := "triage-bot-renamed"
	kind := model.ServiceAccountKindJWTBearer
	updated, outcome, err := service.Update(store.ctx, operator, owner.ID, created.Account.ID, thirdparty.ServiceAccountUpdate{
		CanonicalID: &renamed, Kind: &kind, Scopes: []string{"read", "write"}, ExpectedVersion: &created.Account.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, thirdparty.ServiceAccountUpdated, outcome)
	assert.Equal(t, initial, stored(), "a configuration write must not touch the ciphertext")

	next := model.ServiceAccountCredentialInput{Format: model.CredentialFormatSignedJWT, JWT: model.NewPlaintextSecret(secondJWT)}
	malformed := model.ServiceAccountCredentialInput{Format: model.CredentialFormatSignedJWT, JWT: model.NewPlaintextSecret("not-a-jwt")}
	_, err = service.ReplaceCredential(store.ctx, operator, owner.ID, created.Account.ID, malformed, updated.Account.Version)
	require.Error(t, err)
	_, err = service.ReplaceCredential(store.ctx, operator, owner.ID, created.Account.ID, next, created.Account.Version)
	require.Error(t, err, "a stale version is refused")
	assert.Equal(t, initial, stored(), "a refused credential write must not touch the ciphertext")

	replaced, err := service.ReplaceCredential(store.ctx, operator, owner.ID, created.Account.ID, next, updated.Account.Version)
	require.NoError(t, err)
	assert.Equal(t, updated.Account.Version+1, replaced.Account.Version)
	assert.Equal(t, renamed, replaced.Account.CanonicalID)
	ciphertext := stored()
	assert.NotEqual(t, initial, ciphertext)
	plaintext, err := encryption.Decrypt(store.ctx, ciphertext, map[string]string{"service_id": owner.ID.String()})
	require.NoError(t, err)
	assert.Contains(t, string(plaintext), secondJWT)
}

func accountJWT(t *testing.T, subject string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	signed, err := jws.Sign(fmt.Appendf(nil, `{"sub":%q,"exp":%d}`, subject, time.Now().Add(time.Hour).Unix()), jws.WithKey(jwa.ES256(), key))
	require.NoError(t, err)
	return string(signed)
}
