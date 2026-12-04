package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

// Only the read barrier is artificial; both writes run the production atomic upsert.
type absentGrantLookupBarrier struct {
	ports.UserGrantRepository
	arrived    chan struct{}
	release    chan struct{}
	mu         sync.Mutex
	candidates []id.GrantID
	committed  map[id.GrantID]*storage.UserGrant
}

func (r *absentGrantLookupBarrier) FindByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	grant, err := r.UserGrantRepository.FindByPrincipalAndAgent(ctx, principal, agentID)
	if grant != nil || !errors.Is(err, ports.ErrNotFound) {
		return grant, err
	}
	r.arrived <- struct{}{}
	select {
	case <-r.release:
		return grant, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *absentGrantLookupBarrier) Create(ctx context.Context, grant *storage.UserGrant) error {
	candidate := grant.ID
	r.mu.Lock()
	r.candidates = append(r.candidates, candidate)
	r.mu.Unlock()
	if err := r.UserGrantRepository.Create(ctx, grant); err != nil {
		return err
	}
	r.mu.Lock()
	if r.committed == nil {
		r.committed = make(map[id.GrantID]*storage.UserGrant)
	}
	r.committed[candidate] = grant.Copy()
	r.mu.Unlock()
	return nil
}

func TestGrantLifecycleAudit_ConcurrentInitialConsent(t *testing.T) {
	for _, identical := range []bool{false, true} {
		name := "distinct submissions"
		if identical {
			name = "identical submissions still perform two writes"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			logger, logs := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
			agents := memory.NewAgentRepository()
			permissionSets := memory.NewPermissionSetRepository()
			sessions := memory.NewInMemoryUserSessionRepository()
			grants := memory.NewUserGrantRepository()
			barrier := &absentGrantLookupBarrier{
				UserGrantRepository: grants,
				arrived:             make(chan struct{}, 2),
				release:             make(chan struct{}),
			}
			principal := id.Principal("grant-race-owner")
			agentID, psID, serviceID := id.NewAgentID(), id.NewPermissionSetID(), id.NewServiceID()
			require.NoError(t, agents.Create(ctx, &storage.Agent{
				ID: agentID, DisplayName: "PRIVATE_AGENT_PROFILE_SENTINEL", Description: "PRIVATE_AGENT_PROFILE_SENTINEL",
				PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: psID, RequirementType: storage.RequirementTypeMandatory}},
			}))
			capabilities := capabilitytest.New()
			require.NoError(t, permissionSets.Create(ctx, &storage.PermissionSet{
				ID: psID, Name: "race permission set", Description: "PRIVATE_PS_DESCRIPTION_SENTINEL",
				Capabilities: capabilities.Entries(psID, capabilitytest.ServiceScope{ServiceID: serviceID, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}),
			}))
			capabilityID := capabilities.ID(psID, serviceID)
			require.NoError(t, sessions.Create(ctx, fixtures.SessionForServiceWithScopes(principal.String(), serviceID.String(), []string{"read"})))
			psService := permissionset.NewPermissionSetService(permissionSets, grants, logger)
			t.Cleanup(psService.Close)
			svc := consent.NewService(agents, nil, barrier, sessions, memory.NewRefreshTokenSessionStore(), psService, logger).WithCapabilities(capabilities)
			type mutationResult struct {
				grant *storage.UserGrant
				err   error
			}
			results := make(chan mutationResult, 2)
			validUntil := time.Now().Add(time.Hour)
			for i := range 2 {
				validity := validUntil
				if !identical {
					validity = validity.Add(time.Duration(i) * time.Hour)
				}
				request := &consent.GrantRequest{
					Principal: principal, AgentID: agentID, ValidUntil: &validity,
					GrantedPermissionSets: []consent.ServiceInclusion{{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{serviceID}}},
				}
				go func() {
					grant, err := svc.GrantConsent(ctx, request)
					results <- mutationResult{grant: grant, err: err}
				}()
			}
			for range 2 {
				select {
				case <-barrier.arrived:
				case <-ctx.Done():
					t.Fatal("both initial consent reads must observe absence before either write")
				}
			}
			close(barrier.release)
			var committed []*storage.UserGrant
			for range 2 {
				select {
				case result := <-results:
					require.NoError(t, result.err)
					require.NotNil(t, result.grant)
					committed = append(committed, result.grant)
				case <-ctx.Done():
					t.Fatal("production atomic grant writes did not complete")
				}
			}
			assert.Equal(t, committed[0].ID, committed[1].ID)
			assert.Equal(t, committed[0].CreatedAt, committed[1].CreatedAt)
			require.Len(t, barrier.candidates, 2)
			assert.NotEqual(t, barrier.candidates[0], barrier.candidates[1])
			winningCandidates := 0
			for _, candidate := range barrier.candidates {
				if candidate == committed[0].ID {
					winningCandidates++
				}
			}
			assert.Equal(t, 1, winningCandidates)
			stored, err := grants.FindByPrincipalAndAgent(ctx, principal, agentID)
			require.NoError(t, err)
			assert.Equal(t, committed[0].ID, stored.ID)
			assert.Equal(t, committed[0].CreatedAt, stored.CreatedAt)
			all, err := grants.ListByPrincipalAndAgent(ctx, principal, agentID)
			require.NoError(t, err)
			require.Len(t, all, 1)
			records, err := logs.Records()
			require.NoError(t, err)
			require.Len(t, records, 2)
			require.Len(t, barrier.committed, 2)
			expectedByEvent := make(map[string]*storage.UserGrant, 2)
			for candidate, snapshot := range barrier.committed {
				event := "consent.grant.updated"
				if candidate == snapshot.ID {
					event = "consent.grant.created"
				}
				expectedByEvent[event] = snapshot
			}
			require.Len(t, expectedByEvent, 2)
			events := map[string]int{}
			for _, record := range records {
				event, ok := record["event"].(string)
				require.True(t, ok)
				events[event]++
				assert.Equal(t, principal.String(), record["principal"])
				assert.Equal(t, agentID.String(), record["agent_id"])
				assert.Equal(t, stored.ID.String(), record["grant_id"])
				assert.Equal(t, stored.CreatedAt.UTC().Format(time.RFC3339Nano), record["created_at"])
				snapshot, exists := expectedByEvent[event]
				require.True(t, exists, "each event must identify its own actual committed write")
				assert.Equal(t, snapshot.UpdatedAt.UTC().Format(time.RFC3339Nano), record["updated_at"])
				assert.Equal(t, snapshot.ValidUntil.UTC().Format(time.RFC3339Nano), record["valid_until"])
				delete(expectedByEvent, event)
				assert.Equal(t, []any{map[string]any{"permission_set_id": psID.String(), "granted_capability_ids": []any{capabilityID.String()}}}, record["granted_permission_sets"])
				for key := range record {
					assert.False(t, strings.HasPrefix(key, "previous_observed_"), "neither raced initial write observed a before-snapshot")
				}
				assert.NotContains(t, record, "actor")
				assert.NotContains(t, record, "trace_id")
			}
			assert.Empty(t, expectedByEvent, "each successful write must be observed exactly once")
			assert.Equal(t, map[string]int{"consent.grant.created": 1, "consent.grant.updated": 1}, events)
			assert.NotContains(t, logs.Raw(), "PRIVATE_AGENT_PROFILE_SENTINEL")
			assert.NotContains(t, logs.Raw(), "PRIVATE_PS_DESCRIPTION_SENTINEL")

			// Once racing writes finish, the same persisted submission is a genuine no-op.
			_, err = svc.GrantConsent(ctx, &consent.GrantRequest{
				Principal: principal, AgentID: agentID, ValidUntil: stored.ValidUntil,
				GrantedPermissionSets: []consent.ServiceInclusion{{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{serviceID}}},
			})
			require.NoError(t, err)
			records, err = logs.Records()
			require.NoError(t, err)
			assert.Len(t, records, 2)
		})
	}
}

type grantAuditEventAppender func(context.Context, *model.DomainEvent) error

func (f grantAuditEventAppender) Append(ctx context.Context, event *model.DomainEvent) error {
	return f(ctx, event)
}

type grantAuditFailingRefreshRepo struct {
	ports.RefreshTokenSessionRepository
	err error
}

func (r grantAuditFailingRefreshRepo) RevokeByPrincipalAndAgent(context.Context, id.Principal, id.AgentID) (int, error) {
	return 0, r.err
}

func TestGrantLifecycleAudit_RevocationDomainEventPipeline(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cleanupErr error
	}{
		{name: "success"},
		{name: "cleanup failure", cleanupErr: errors.New("refresh cleanup unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			grants := memory.NewUserGrantRepository()
			validUntil := time.Now().Add(time.Hour).UTC()
			grant := &storage.UserGrant{
				ID: id.NewGrantID(), Principal: id.NewPrincipal("resource-owner"), AgentID: id.NewAgentID(),
				ValidUntil: &validUntil, UpdatedAt: validUntil.Add(-time.Hour),
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
					PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{id.NewCapabilityID()},
				}},
			}
			require.NoError(t, grants.Create(ctx, grant))
			var refreshRepo ports.RefreshTokenSessionRepository = memory.NewRefreshTokenSessionStore()
			if tc.cleanupErr != nil {
				refreshRepo = grantAuditFailingRefreshRepo{refreshRepo, tc.cleanupErr}
			}
			var events []*model.DomainEvent
			appender := grantAuditEventAppender(func(ctx context.Context, event *model.DomainEvent) error {
				_, err := grants.FindByPrincipalAndAgent(ctx, grant.Principal, grant.AgentID)
				require.ErrorIs(t, err, ports.ErrNotFound, "audit emission must follow committed deletion")
				events = append(events, event)
				return nil
			})
			var operational bytes.Buffer
			base := slog.NewJSONHandler(&operational, nil)
			fallback := telemetry.NewContextHandler(telemetry.NewPrincipalPolicyHandler(base))
			ledger := telemetry.NewLedgerHandler(appender, fallback, time.Second)
			logger := slog.New(telemetry.NewContextHandler(telemetry.NewPrincipalPolicyHandler(telemetry.NewMultiHandler(base, ledger))))
			service := consent.NewService(nil, nil, grants, nil, refreshRepo, nil, logger)
			err := service.RevokeConsentForPrincipal(ctx, grant.Principal, grant.AgentID)
			require.ErrorIs(t, err, tc.cleanupErr)
			require.Len(t, events, 1)
			event := events[0]
			assert.Equal(t, "consent.grant.revoked", event.Event)
			require.NotNil(t, event.Principal)
			assert.Equal(t, grant.Principal.String(), *event.Principal)
			stored, err := json.Marshal(event.Attributes)
			require.NoError(t, err)
			var attributes map[string]any
			require.NoError(t, json.Unmarshal(stored, &attributes))
			assert.Equal(t, grant.ID.String(), attributes["grant_id"])
			assert.Equal(t, grant.AgentID.String(), attributes["agent_id"])
			if tc.cleanupErr != nil {
				assert.Equal(t, "failed", event.Attributes["refresh_cleanup"])
			} else {
				assert.NotContains(t, event.Attributes, "refresh_cleanup")
			}
			decoder := json.NewDecoder(&operational)
			var revocations []map[string]any
			for decoder.More() {
				var record map[string]any
				require.NoError(t, decoder.Decode(&record))
				if record["event"] == event.Event {
					revocations = append(revocations, record)
				}
			}
			require.Len(t, revocations, 1)
			assert.Equal(t, *event.Principal, revocations[0]["principal"])
			for _, key := range []string{"time", "level", "msg", "event", "principal"} {
				delete(revocations[0], key)
			}
			logged, err := json.Marshal(revocations[0])
			require.NoError(t, err)
			assert.JSONEq(t, string(logged), string(stored), "ledger attributes must match the operational audit snapshot")
			require.ErrorIs(t, service.RevokeConsentForPrincipal(ctx, grant.Principal, grant.AgentID), consent.ErrGrantNotFound)
			assert.Len(t, events, 1, "an unchanged retry must persist no event")
		})
	}
}
