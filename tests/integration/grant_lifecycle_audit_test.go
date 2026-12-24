package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

// Force both consent requests to observe absence before the repository upsert.
type absentGrantLookupBarrier struct {
	ports.UserGrantRepository
	arrived    chan struct{}
	release    chan struct{}
	mu         sync.Mutex
	candidates []id.GrantID
	committed  map[id.GrantID]*storage.UserGrant
}

type absentGrantLookupQueries struct {
	ports.UserGrantQueryRepository
	barrier *absentGrantLookupBarrier
}

func (r absentGrantLookupQueries) FindByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	grant, err := r.UserGrantQueryRepository.FindByPrincipalAndAgent(ctx, principal, agentID)
	if grant != nil || !errors.Is(err, ports.ErrNotFound) {
		return grant, err
	}
	r.barrier.arrived <- struct{}{}
	select {
	case <-r.barrier.release:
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
	evidence.ForTest(t, "observability-and-audit.audit.grant-records")
	for _, identical := range []bool{false, true} {
		name := "distinct submissions"
		if identical {
			name = "identical submissions still perform two writes"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			logger, logs := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
			agents := newInMemoryAgentRepo()
			sessions := newInMemorySessionRepo()
			grants := newInMemoryGrantRepo()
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
			permissionSets := auditPermissionSetRepo{ps: &storage.PermissionSet{
				ID: psID, Name: "race permission set", Description: "PRIVATE_PS_DESCRIPTION_SENTINEL",
				Capabilities: capabilities.Entries(psID, capabilitytest.ServiceScope{ServiceID: serviceID, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}),
			}}
			capabilityID := capabilities.ID(psID, serviceID)
			require.NoError(t, sessions.Create(ctx, fixtures.SessionForServiceWithScopes(principal.String(), serviceID, []string{"read"})))
			psService := permissionset.NewPermissionSetService(permissionSets, grants, logger)
			t.Cleanup(psService.Close)
			svc := consent.NewService(agents, nil, barrier, absentGrantLookupQueries{UserGrantQueryRepository: grants, barrier: barrier}, sessions, sessions, nil, psService, logger).WithCapabilities(capabilities)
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
					grant, _, err := svc.GrantConsent(ctx, request)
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
					t.Fatal("both grant writes must complete")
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
			if identical {
				require.Len(t, all, 1)
			} else {
				require.Len(t, evidence.Fact(t, "stored_grants", all), 1)
			}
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
			assert.Equal(t, map[string]int{"consent.grant.created": 1, "consent.grant.updated": 1}, evidence.Fact(t, "events", events))
			assert.NotContains(t, logs.Raw(), "PRIVATE_AGENT_PROFILE_SENTINEL")
			assert.NotContains(t, logs.Raw(), "PRIVATE_PS_DESCRIPTION_SENTINEL")

			// Once racing writes finish, the same persisted submission is a genuine no-op.
			_, _, err = svc.GrantConsent(ctx, &consent.GrantRequest{
				Principal: principal, AgentID: agentID, ValidUntil: stored.ValidUntil,
				GrantedPermissionSets: []consent.ServiceInclusion{{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{serviceID}}},
			})
			require.NoError(t, err)
			records, err = logs.Records()
			require.NoError(t, err)
			if identical {
				assert.Len(t, records, 2)
			} else {
				assert.Len(t, evidence.Fact(t, "records_after_later_submission", records), 2)
			}
		})
	}
}

type auditPermissionSetRepo struct {
	ports.PermissionSetRepository
	ps *storage.PermissionSet
}

func (r auditPermissionSetRepo) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	if slices.Contains(ids, r.ps.ID) {
		return []*storage.PermissionSet{r.ps}, nil
	}
	return nil, nil
}

type grantAuditEventAppender func(context.Context, *model.DomainEvent) error

func (f grantAuditEventAppender) Append(ctx context.Context, event *model.DomainEvent) error {
	return f(ctx, event)
}

type grantAuditRefreshRepo struct {
	ports.RefreshTokenSessionRepository
	err error
}

func (r grantAuditRefreshRepo) RevokeByPrincipalAndAgent(context.Context, id.Principal, id.AgentID) (int, error) {
	return 0, r.err
}

func TestGrantLifecycleAudit_RevocationDomainEventPipeline(t *testing.T) {
	evidence.ForTest(t, "observability-and-audit.ledger.same-as-audit-record")
	for _, tc := range []struct {
		name       string
		cleanupErr error
	}{
		{name: "success"},
		{name: "cleanup failure", cleanupErr: errors.New("refresh cleanup unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			grants := newInMemoryGrantRepo()
			validUntil := time.Now().Add(time.Hour).UTC()
			capabilities := capabilitytest.New()
			serviceID := id.NewServiceID()
			grant := &storage.UserGrant{
				PrincipalKind: id.PrincipalKindHuman,
				ID:            id.NewGrantID(), Principal: id.NewPrincipal("resource-owner"), AgentID: id.NewAgentID(),
				ValidUntil: &validUntil, UpdatedAt: validUntil.Add(-time.Hour),
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{capabilities.Grant(id.NewPermissionSetID(), serviceID)},
			}
			require.NoError(t, grants.Create(ctx, grant))
			refreshRepo := grantAuditRefreshRepo{err: tc.cleanupErr}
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
			service, wantReferences := consentWithReferenceFixtures(t, grant, capabilities, serviceID, grants, grants, refreshRepo, logger)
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
			assert.Equal(t, wantReferences, attributes["references"])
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

type unusedGrantAuditEncryption struct{ ports.EncryptionPort }

func consentWithReferenceFixtures(t *testing.T, grant *storage.UserGrant, capabilities *capabilitytest.Catalog, serviceID id.ServiceID, grants ports.UserGrantRepository, queries ports.UserGrantQueryRepository, refresh ports.RefreshTokenSessionRepository, logger *slog.Logger) (*consent.Service, []any) {
	t.Helper()
	ctx := t.Context()
	entry := grant.GrantedPermissionSets[0]
	ungranted := fixtures.ServiceWithID(id.NewServiceID())
	ungranted.ProtectedResources = nil
	agents := newInMemoryAgentRepo()
	operatorAgent := &storage.Agent{
		ID: grant.AgentID, DisplayName: "Travel Assistant", Description: "Internal Agent description",
		PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: entry.PermissionSetID, RequirementType: storage.RequirementTypeMandatory}},
	}
	require.NoError(t, agents.Create(ctx, operatorAgent))
	psRepo := newAuditMutablePermissionSetRepo()
	ps := &storage.PermissionSet{
		ID: entry.PermissionSetID, Name: "Old name", Description: "Internal permission-set description",
		Capabilities: capabilities.Entries(entry.PermissionSetID,
			capabilitytest.ServiceScope{ServiceID: serviceID, RequirementType: storage.RequirementTypeMandatory},
			capabilitytest.ServiceScope{ServiceID: ungranted.ID, RequirementType: storage.RequirementTypeOptional},
		),
	}
	require.NoError(t, psRepo.Create(ctx, ps))
	psService := permissionset.NewPermissionSetService(psRepo, nil, logger)
	t.Cleanup(psService.Close)
	_, err := psService.Get(ctx, ps.ID)
	require.NoError(t, err)
	ps.Name = "Calendar read"
	require.NoError(t, psRepo.Update(ctx, ps, nil))

	providers := newInMemoryProviderRepo()
	provider := fixtures.ServiceWithID(serviceID)
	require.NoError(t, providers.Create(ctx, provider))
	require.NoError(t, providers.Create(ctx, ungranted))
	providerService := thirdparty.NewThirdpartyOAuth2ProviderService(providers, unusedGrantAuditEncryption{}, &noop.BranchKeyManager{}, nil, false, logger)
	want := []any{
		map[string]any{"type": "agent", "id": operatorAgent.ID.String(), "display_name": operatorAgent.DisplayName},
		map[string]any{"type": "permission_set", "id": ps.ID.String(), "display_name": "Calendar read"},
		map[string]any{"type": "service", "id": provider.ID.String(), "display_name": provider.DisplayName},
	}
	refReader := auditReferenceReader{agents: agents, permissionSets: psRepo, providers: providers}
	return consent.NewService(agents, providerService, grants, queries, nil, nil, refresh, psService, logger).WithEventReferenceReader(refReader).WithCapabilities(capabilities), want
}

type auditMutablePermissionSetRepo struct {
	ports.PermissionSetRepository
	sets map[id.PermissionSetID]*storage.PermissionSet
}

func newAuditMutablePermissionSetRepo() *auditMutablePermissionSetRepo {
	return &auditMutablePermissionSetRepo{sets: make(map[id.PermissionSetID]*storage.PermissionSet)}
}

func (r *auditMutablePermissionSetRepo) Create(_ context.Context, ps *storage.PermissionSet) error {
	r.sets[ps.ID] = ps.Copy()
	return nil
}

func (r *auditMutablePermissionSetRepo) Get(_ context.Context, psID id.PermissionSetID) (*storage.PermissionSet, error) {
	ps, ok := r.sets[psID]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return ps.Copy(), nil
}

func (r *auditMutablePermissionSetRepo) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	out := make([]*storage.PermissionSet, 0, len(ids))
	for _, psID := range ids {
		if ps, ok := r.sets[psID]; ok {
			out = append(out, ps.Copy())
		}
	}
	return out, nil
}

func (r *auditMutablePermissionSetRepo) Update(_ context.Context, ps *storage.PermissionSet, _ []storage.AgentReference) error {
	if _, ok := r.sets[ps.ID]; !ok {
		return ports.ErrNotFound
	}
	r.sets[ps.ID] = ps.Copy()
	return nil
}

type auditReferenceReader struct {
	agents         ports.AgentRepository
	permissionSets ports.PermissionSetRepository
	providers      ports.ThirdpartyOAuth2ProviderRepository
}

func (r auditReferenceReader) GetReferences(ctx context.Context, lookup ports.DomainEventReferenceLookup) ([]domainevent.Reference, error) {
	refs := make([]domainevent.Reference, 0, len(lookup.AgentIDs)+len(lookup.PermissionSetIDs)+len(lookup.ServiceIDs))
	if len(lookup.AgentIDs) > 0 && r.agents != nil {
		agents, err := r.agents.GetByIDs(ctx, lookup.AgentIDs)
		if err != nil {
			return nil, err
		}
		for _, agent := range agents {
			refs = append(refs, domainevent.AgentReference(agent.ID, agent.DisplayName))
		}
	}
	if len(lookup.PermissionSetIDs) > 0 && r.permissionSets != nil {
		sets, err := r.permissionSets.GetByIDs(ctx, lookup.PermissionSetIDs)
		if err != nil {
			return nil, err
		}
		for _, ps := range sets {
			refs = append(refs, domainevent.PermissionSetReference(ps.ID, ps.Name))
		}
	}
	if len(lookup.ServiceIDs) > 0 && r.providers != nil {
		providers, err := r.providers.GetByIDs(ctx, lookup.ServiceIDs)
		if err != nil {
			return nil, err
		}
		for _, provider := range providers {
			refs = append(refs, domainevent.ServiceReference(provider.ID, provider.DisplayName))
		}
	}
	return refs, nil
}
