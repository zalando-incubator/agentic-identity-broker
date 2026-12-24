package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2/servermode"
	domainstorage "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var builderDomainEvent = domainevent.MustDefine("test.builder.recorded")

func domainEventsBuilderConfig(enabled bool) *ports.Config {
	return &ports.Config{
		Server:           ports.ServerConfig{EndUser: ports.ServerInstanceConfig{PublicURL: "http://localhost:8000"}},
		Storage:          testStorageConfig(),
		ThirdPartyOAuth2: ports.ThirdPartyOAuth2Config{JWESigningKey: base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))},
		Encryption:       ports.EncryptionConfig{Memory: &ports.MemoryConfig{RawKey: testutil.TestKEKBase64}},
		OAuth2AuthServer: ports.OAuth2AuthServerConfig{Mode: servermode.Local, Local: ports.LocalModeConfig{TokenTTL: time.Hour}},
		DomainEvents:     ports.DomainEventsConfig{Enabled: enabled, WriteTimeout: time.Second, Retention: ports.DomainEventsRetentionConfig{Period: 24 * time.Hour, Interval: time.Second, BatchSize: 1000}},
	}
}

func TestBuilderDomainEventPipeline(t *testing.T) {
	evidence.ForTest(t, "observability-and-audit.ledger.log-level")
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			cfg := domainEventsBuilderConfig(enabled)
			store := storagefake.New()
			t.Cleanup(func() { assert.NoError(t, store.Close(context.Background())) })
			var output bytes.Buffer
			application, err := NewBuilder().WithConfig(cfg).WithStorage(store).
				WithLogger(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelError}))).
				WithJWKSPublisher(&mockJWKSPublisher{}).Build()
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, application.Shutdown(context.Background())) })
			application.Logger.InfoContext(t.Context(), "builder event", "event", builderDomainEvent)
			deleted, err := store.DomainEventRetention().DeleteRecordedBefore(t.Context(), time.Now().Add(time.Hour), 100)
			require.NoError(t, err)
			want := int64(0)
			if enabled {
				want = 1
			}
			assert.Equal(t, want, deleted, "typed Info records must reach the enabled ledger independently of the operational level")
			assert.Empty(t, output.String())
		})
	}
}

type ledgerIsolationAgentGrant struct {
	ports.AgentGrantRepository
	row *domainstorage.UserGrant
}

func (r *ledgerIsolationAgentGrant) Delete(context.Context, id.AgentID, *domainstorage.GrantRevision) (*domainstorage.UserGrant, error) {
	row := r.row
	r.row = nil
	return row, nil
}

type ledgerIsolationAgentReader struct {
	ports.AgentGrantAgentReader
	agent *domainstorage.Agent
}

func (r ledgerIsolationAgentReader) Get(context.Context, id.AgentID) (*domainstorage.Agent, error) {
	return r.agent, nil
}

func TestBuilderAgentGrantDeleteDoesNotEnterHumanLedger(t *testing.T) {
	store := storagefake.New()
	t.Cleanup(func() { assert.NoError(t, store.Close(context.Background())) })
	var output bytes.Buffer
	application, err := NewBuilder().WithConfig(domainEventsBuilderConfig(true)).WithStorage(store).
		WithLogger(slog.New(slog.NewJSONHandler(&output, nil))).WithJWKSPublisher(&mockJWKSPublisher{}).Build()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, application.Shutdown(context.Background())) })
	agentID := id.NewAgentID()
	principal := id.NewPrincipal(agentID.String())
	repo := &ledgerIsolationAgentGrant{row: &domainstorage.UserGrant{ID: id.NewGrantID(), Version: 1,
		PrincipalKind: id.PrincipalKindAgent, Principal: principal, AgentID: agentID}}
	service := consent.NewAgentGrantService(repo, ledgerIsolationAgentReader{agent: &domainstorage.Agent{ID: agentID}}, application.Logger)
	require.NoError(t, service.Delete(t.Context(), agentID.String(), nil))
	assert.Nil(t, repo.row)
	assert.Contains(t, output.String(), `"event":"consent.agent_grant.revoked"`)
	assert.NotContains(t, output.String(), `"event":"consent.grant.revoked"`)
	count, err := store.DomainEventRetention().DeleteRecordedBefore(t.Context(), time.Now().Add(time.Hour), 100)
	require.NoError(t, err)
	assert.Zero(t, count, "operational self-grant audit must not create any owner-visible ledger row")
	application.Logger.InfoContext(t.Context(), "human event", "event", builderDomainEvent, "principal", principal)
	count, err = store.DomainEventRetention().DeleteRecordedBefore(t.Context(), time.Now().Add(time.Hour), 100)
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "the enabled ledger still accepts typed same-text human records")
}

func TestBuilderDomainEventsRequiresAppender(t *testing.T) {
	application, err := NewBuilder().WithConfig(domainEventsBuilderConfig(true)).
		WithStorage(&storage.Adapter{}).WithLogger(slog.New(slog.DiscardHandler)).Build()
	require.Error(t, err)
	assert.Nil(t, application)
}

func TestBuilderDomainEventRetentionLifecycle(t *testing.T) {
	evidence.ForTest(t, "observability-and-audit.ledger.retention-follows-switch")
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := domainEventsBuilderConfig(enabled)
				store := storagefake.New()
				defer func() { assert.NoError(t, store.Close(context.Background())) }()
				seed := func() {
					require.NoError(t, store.DomainEvents().Append(t.Context(), &model.DomainEvent{ID: id.NewDomainEventID(), Event: "test.builder.recorded", OccurredAt: time.Now()}))
				}
				seed()
				time.Sleep(25 * time.Hour)
				seed()
				application, err := NewBuilder().WithConfig(cfg).WithStorage(store).WithLogger(slog.New(slog.DiscardHandler)).WithJWKSPublisher(&mockJWKSPublisher{}).Build()
				require.NoError(t, err)
				defer func() { assert.NoError(t, application.Shutdown(context.Background())) }()
				synctest.Wait()
				count, err := store.DomainEventRetention().DeleteRecordedBefore(t.Context(), time.Now().Add(-24*time.Hour), 100)
				require.NoError(t, err)
				want := int64(1)
				if enabled {
					want = 0
				}
				assert.Equal(t, want, count, "only an enabled ledger runs startup cleanup")
				count, err = store.DomainEventRetention().DeleteRecordedBefore(t.Context(), time.Now().Add(time.Hour), 100)
				require.NoError(t, err)
				assert.Equal(t, int64(1), count, "startup cleanup preserves the fresh row")
				require.NoError(t, application.Shutdown(context.Background()))
				seed()
				time.Sleep(25 * time.Hour)
				synctest.Wait()
				count, err = store.DomainEventRetention().DeleteRecordedBefore(t.Context(), time.Now().Add(-24*time.Hour), 100)
				require.NoError(t, err)
				assert.Equal(t, int64(1), count, "shutdown must stop retention")
			})
		})
	}
}
