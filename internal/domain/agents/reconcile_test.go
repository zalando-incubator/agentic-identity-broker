package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func desiredAgent() *storage.Agent {
	return &storage.Agent{DisplayName: "Research", Description: "Definition", PermissionSets: testPermissionSets()}
}

func TestReconcileServiceAccountLinksLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := newMockAgentRepo()
	repo.listByExternalIDFn = func(_ context.Context, externalID id.ExternalID) ([]*storage.Agent, error) {
		for _, agent := range repo.agents {
			if agent.ExternalID != nil && *agent.ExternalID == externalID {
				return []*storage.Agent{agent.Copy()}, nil
			}
		}
		return nil, nil
	}
	var logs bytes.Buffer
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), true, nil)
	svc.serviceAccounts = &linkAccountRepository{get: func(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
		return &model.ServiceAccount{ID: accountID, ServiceID: serviceID}, nil
	}}
	serviceA, serviceB := id.NewServiceID(), id.NewServiceID()
	accountA, accountB := id.NewServiceAccountID(), id.NewServiceAccountID()
	desired := desiredAgent()
	desired.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceA: accountA}
	created, outcome, err := svc.ReconcileByExternalID(ctx, "registry", desired, ReconcileInput{})
	require.NoError(t, err)
	require.Equal(t, ReconcileCreated, outcome)
	assert.Equal(t, desired.ServiceAccountLinks, created.ServiceAccountLinks)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &fields))
	assert.Equal(t, "agents.agent.created", fields["event"])
	assert.Equal(t, map[string]any{serviceA.String(): accountA.String()}, fields["service_account_links"])
	assert.NotContains(t, fields, "previous_observed_service_account_links")
	logs.Reset()

	stored := created.Copy()
	stored.CreatedAt = time.Date(2026, 12, 1, 1, 2, 3, 123456789, time.UTC)
	stored.UpdatedAt = stored.CreatedAt.Add(time.Hour)
	repo.agents[stored.ID] = stored.Copy()
	writes := 0
	repo.updateFn = func(_ context.Context, agent *storage.Agent) error {
		writes++
		repo.agents[agent.ID] = agent.Copy()
		return nil
	}
	t.Run("rebuilt map replay keeps timestamps and emits no audit", func(t *testing.T) {
		replay := desired.Copy()
		replay.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceA: accountA}
		got, result, err := svc.ReconcileByExternalID(ctx, "registry", replay, ReconcileInput{})
		require.NoError(t, err)
		assert.Equal(t, ReconcileUnchanged, result)
		assert.Equal(t, stored, got)
		assert.Zero(t, writes)
		assert.Empty(t, logs.String())
	})
	for _, tc := range []struct {
		name  string
		links map[id.ServiceID]id.ServiceAccountID
	}{
		{"replace", map[id.ServiceID]id.ServiceAccountID{serviceB: accountB}},
		{"nil clears", nil},
		{"empty clears", map[id.ServiceID]id.ServiceAccountID{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo.agents[stored.ID] = stored.Copy()
			logs.Reset()
			before := writes
			candidate := desired.Copy()
			candidate.ServiceAccountLinks = tc.links
			got, result, err := svc.ReconcileByExternalID(ctx, "registry", candidate, ReconcileInput{})
			require.NoError(t, err)
			assert.Equal(t, ReconcileUpdated, result)
			assert.True(t, maps.Equal(tc.links, got.ServiceAccountLinks))
			assert.True(t, maps.Equal(tc.links, repo.agents[stored.ID].ServiceAccountLinks))
			assert.Equal(t, stored.CreatedAt, got.CreatedAt)
			assert.Equal(t, before+1, writes)
			var audit map[string]any
			require.NoError(t, json.Unmarshal(logs.Bytes(), &audit))
			assert.Equal(t, "agents.agent.updated", audit["event"])
			assert.Contains(t, audit, "service_account_links")
			assert.Equal(t, map[string]any{serviceA.String(): accountA.String()}, audit["previous_observed_service_account_links"])
			logs.Reset()
			// nil and an empty desired map are the same definition after clearing.
			replay := candidate.Copy()
			if len(tc.links) == 0 {
				replay.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
			}
			again, replayOutcome, err := svc.ReconcileByExternalID(ctx, "registry", replay, ReconcileInput{})
			require.NoError(t, err)
			assert.Equal(t, ReconcileUnchanged, replayOutcome)
			assert.Equal(t, got, again)
			assert.Equal(t, before+1, writes)
			assert.Empty(t, logs.String())
		})
	}
}

type incidentGrantRepository struct {
	row    *storage.UserGrant
	writes int
}

func (r *incidentGrantRepository) Get(context.Context, id.AgentID) (*storage.UserGrant, error) {
	return r.row.Copy(), nil
}

func (r *incidentGrantRepository) Save(context.Context, *storage.UserGrant, *storage.GrantRevision) (bool, error) {
	r.writes++
	return false, errors.New("incident changes must not save a grant")
}

func (r *incidentGrantRepository) Delete(context.Context, id.AgentID, *storage.GrantRevision) (*storage.UserGrant, error) {
	r.writes++
	return nil, errors.New("incident changes must not delete a grant")
}

var _ ports.AgentGrantRepository = (*incidentGrantRepository)(nil)

func TestReconcileIncidentChangesPreserveSavedGrant(t *testing.T) {
	for _, change := range []string{"remove link", "rebind smaller ceiling", "drop declaration", "new mandatory capability", "broaden declaration"} {
		t.Run(change, func(t *testing.T) {
			f := newCapabilityFixture()
			repo := newMockAgentRepo()
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory))}
			oldAccount, smaller := id.NewServiceAccountID(), id.NewServiceAccountID()
			existing.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{f.serviceA: oldAccount}
			repo.agents[existing.ID] = existing.Copy()
			saved := &storage.UserGrant{ID: id.NewGrantID(), Version: 3, PrincipalKind: id.PrincipalKindAgent,
				Principal: id.NewPrincipal(existing.ID.String()), AgentID: existing.ID,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.capA}}}}
			grants := &incidentGrantRepository{row: saved.Copy()}
			reader := consent.NewAgentGrantService(grants, repo, slog.New(slog.DiscardHandler))
			before, err := reader.Get(t.Context(), existing.ID.String())
			require.NoError(t, err)
			svc := f.service(repo)
			accountReads := 0
			svc.WithServiceAccounts(&linkAccountRepository{get: func(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
				accountReads++
				return &model.ServiceAccount{ID: accountID, ServiceID: serviceID, Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"smaller-than-a"}}, nil
			}})
			candidate := existing.Copy()
			switch change {
			case "remove link":
				candidate.ServiceAccountLinks = nil
			case "rebind smaller ceiling":
				candidate.ServiceAccountLinks[f.serviceA] = smaller
			case "drop declaration":
				candidate.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(listed(f.capB, storage.RequirementTypeOptional))}
			case "new mandatory capability":
				candidate.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory), listed(f.capB, storage.RequirementTypeMandatory))}
			case "broaden declaration":
				candidate.PermissionSets[0].Capabilities = nil
			}
			outcome, err := writeAgent(t, svc, repo, existing, candidate, "reconcile update")
			require.NoError(t, err, "current definition validation must not consult or veto a stale saved grant")
			assert.Equal(t, ReconcileUpdated, outcome)
			assert.Equal(t, candidate.PermissionSets, repo.agents[existing.ID].PermissionSets)
			assert.True(t, maps.Equal(candidate.ServiceAccountLinks, repo.agents[existing.ID].ServiceAccountLinks))
			assert.Equal(t, len(candidate.ServiceAccountLinks), accountReads, "only linked-account ownership is checked")
			after, err := reader.Get(t.Context(), existing.ID.String())
			require.NoError(t, err)
			assert.Equal(t, before, after, "GET returns saved IDs and revision, never repaired membership")
			assert.Zero(t, grants.writes)
			if change == "new mandatory capability" || change == "broaden declaration" {
				defs := capability.NewDefinitions(mapValues(f.catalog.Definitions()))
				selection, err := capability.AgentGrantSelection(candidate, map[id.PermissionSetID]*storage.PermissionSet{f.set.ID: f.set}, defs, saved.GrantedPermissionSets)
				require.NoError(t, err)
				if change == "new mandatory capability" {
					assert.Contains(t, selection[0].GrantedCapabilityIDs, f.capB, "only an explicit grant rewrite fills new mandatory entries")
				}
				assert.Equal(t, []id.CapabilityID{f.capA}, after.Grant.GrantedPermissionSets[0].GrantedCapabilityIDs)
			}
		})
	}
}

func TestReconcileLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := newMockAgentRepo()
	repo.listByExternalIDFn = func(_ context.Context, key id.ExternalID) ([]*storage.Agent, error) {
		result := []*storage.Agent{}
		for _, a := range repo.agents {
			if a.ExternalID != nil && *a.ExternalID == key {
				result = append(result, a.Copy())
			}
		}
		return result, nil
	}
	var logs bytes.Buffer
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
	desired := desiredAgent()
	desired.ClientURIs = []string{"https://agent.example/z.json", "https://agent.example/a.json"}
	original := desired.Copy()
	started := time.Now().UTC()
	created, outcome, err := svc.ReconcileByExternalID(ctx, "registry", desired, ReconcileInput{})
	finished := time.Now().UTC()
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, ReconcileCreated, outcome)
	assert.False(t, created.ID.IsZero())
	assert.Equal(t, id.ExternalID("registry"), *created.ExternalID)
	assert.Equal(t, created.CreatedAt, created.UpdatedAt)
	assert.Equal(t, time.UTC, created.CreatedAt.Location())
	assert.False(t, created.CreatedAt.Before(started))
	assert.False(t, created.CreatedAt.After(finished))
	assert.Equal(t, original, desired)
	require.Contains(t, logs.String(), `"event":"agents.agent.created"`)
	logs.Reset()
	writes := 0
	repo.updateFn = func(_ context.Context, a *storage.Agent) error { writes++; repo.agents[a.ID] = a.Copy(); return nil }
	desired.ClientURIs[0], desired.ClientURIs[1] = desired.ClientURIs[1], desired.ClientURIs[0]
	for range 10 {
		replay, result, err := svc.ReconcileByExternalID(ctx, "registry", desired, ReconcileInput{})
		require.NoError(t, err)
		assert.Equal(t, ReconcileUnchanged, result)
		assert.Equal(t, created, replay)
	}
	assert.Zero(t, writes)
	assert.Empty(t, logs.String())
	desired.DisplayName = "Changed"
	started = time.Now().UTC()
	changed, result, err := svc.ReconcileByExternalID(ctx, "registry", desired, ReconcileInput{})
	finished = time.Now().UTC()
	require.NoError(t, err)
	require.NotNil(t, changed)
	assert.Equal(t, ReconcileUpdated, result)
	assert.Equal(t, created.ID, changed.ID)
	assert.Equal(t, created.CreatedAt, changed.CreatedAt)
	assert.Equal(t, time.UTC, changed.UpdatedAt.Location())
	assert.False(t, changed.UpdatedAt.Before(started))
	assert.False(t, changed.UpdatedAt.After(finished))
	assert.Equal(t, 1, writes)
	assert.Contains(t, logs.String(), `"event":"agents.agent.updated"`)
}

func TestReconcileAgentIconCreation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		icon    *string
		present bool
	}{
		{name: "omitted"},
		{name: "null", present: true},
		{name: "value", icon: ptr.To(agentIconSource), present: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			creates, updates := 0, 0
			repo.listByExternalIDFn = func(_ context.Context, key id.ExternalID) ([]*storage.Agent, error) {
				for _, agent := range repo.agents {
					if agent.ExternalID != nil && *agent.ExternalID == key {
						return []*storage.Agent{agent.Copy()}, nil
					}
				}
				return nil, nil
			}
			repo.createFn = func(_ context.Context, agent *storage.Agent) error {
				creates++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			repo.updateFn = func(_ context.Context, agent *storage.Agent) error {
				updates++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
			desired := desiredAgent()
			desired.IconSVG = tc.icon
			original := desired.Copy()
			started := time.Now().UTC()
			created, outcome, err := svc.ReconcileByExternalID(context.Background(), "registry", desired, ReconcileInput{IconSVGPresent: tc.present})
			finished := time.Now().UTC()
			require.NoError(t, err)
			require.NotNil(t, created)
			assert.Equal(t, ReconcileCreated, outcome)
			assert.False(t, created.ID.IsZero())
			want := original.Copy()
			want.ID = created.ID
			want.ExternalID = ptr.To(id.ExternalID("registry"))
			want.CreatedAt = created.CreatedAt
			want.UpdatedAt = created.CreatedAt
			assert.Equal(t, want, created)
			assert.False(t, created.CreatedAt.Before(started))
			assert.False(t, created.CreatedAt.After(finished))
			assert.Equal(t, 1, creates)
			assert.Equal(t, 1, strings.Count(logs.String(), `"event":"agents.agent.created"`))
			logs.Reset()
			for range 2 {
				got, result, err := svc.ReconcileByExternalID(context.Background(), "registry", desired.Copy(), ReconcileInput{IconSVGPresent: tc.present})
				require.NoError(t, err)
				assert.Equal(t, ReconcileUnchanged, result)
				assert.Equal(t, created, got)
			}
			assert.Equal(t, 1, creates)
			assert.Zero(t, updates)
			assert.Empty(t, logs.String())
			stored, err := repo.Get(context.Background(), created.ID)
			require.NoError(t, err)
			assert.Equal(t, created, stored)
			assert.Equal(t, original, desired)
		})
	}
}

func TestReconcileAgentIconTransitions(t *testing.T) {
	for _, tc := range agentIconTransitions() {
		t.Run(tc.name, func(t *testing.T) {
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.ExternalID = ptr.To(id.ExternalID("registry"))
			existing.IconSVG = tc.stored
			existing.CreatedAt = time.Date(2026, 1, 1, 12, 0, 0, 123456789, time.FixedZone("offset", 3600))
			existing.UpdatedAt = existing.CreatedAt.Add(time.Hour)
			original := existing.Copy()
			repo := newMockAgentRepo()
			repo.agents[existing.ID] = existing.Copy()
			repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
				return []*storage.Agent{repo.agents[existing.ID].Copy()}, nil
			}
			creates, updates := 0, 0
			repo.createFn = func(context.Context, *storage.Agent) error { creates++; return nil }
			repo.updateFn = func(_ context.Context, agent *storage.Agent) error {
				updates++
				repo.agents[agent.ID] = agent.Copy()
				return nil
			}
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
			desired := original.Copy()
			desired.IconSVG = tc.desired
			input := ReconcileInput{IconSVGPresent: tc.present}
			started := time.Now().UTC()
			got, outcome, err := svc.ReconcileByExternalID(context.Background(), "registry", desired, input)
			finished := time.Now().UTC()
			require.NoError(t, err)
			require.NotNil(t, got)
			want := original.Copy()
			want.IconSVG = tc.want
			if tc.changed {
				assert.Equal(t, ReconcileUpdated, outcome)
				assert.Equal(t, 1, updates)
				assert.False(t, got.UpdatedAt.Before(started))
				assert.False(t, got.UpdatedAt.After(finished))
				assert.Equal(t, time.UTC, got.UpdatedAt.Location())
				want.UpdatedAt = got.UpdatedAt
				assert.Equal(t, 1, strings.Count(logs.String(), `"event":"agents.agent.updated"`))
			} else {
				assert.Equal(t, ReconcileUnchanged, outcome)
				assert.Zero(t, updates)
				assert.Empty(t, logs.String())
			}
			assert.Equal(t, want, got)
			writesBeforeReplay := updates
			logs.Reset()
			for range 2 {
				replay, result, err := svc.ReconcileByExternalID(context.Background(), "registry", desired.Copy(), input)
				require.NoError(t, err)
				assert.Equal(t, ReconcileUnchanged, result)
				assert.Equal(t, want, replay)
			}
			assert.Equal(t, writesBeforeReplay, updates)
			assert.Zero(t, creates)
			assert.Empty(t, logs.String())
			stored, err := repo.Get(context.Background(), existing.ID)
			require.NoError(t, err)
			assert.Equal(t, want, stored)
			assert.Equal(t, original, existing)
		})
	}
}

func TestSameDefinitionAgentIcon(t *testing.T) {
	for _, tc := range []struct {
		name  string
		left  *string
		right *string
		equal bool
	}{
		{name: "both absent", equal: true},
		{name: "added", right: ptr.To(agentIconSource)},
		{name: "removed", left: ptr.To(agentIconSource)},
		{name: "same value separate pointers", left: ptr.To(agentIconSource), right: ptr.To(agentIconSource), equal: true},
		{name: "source differs only in formatting", left: ptr.To(agentIconSource), right: ptr.To(agentIconReplacement)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := desiredAgent()
			left.IconSVG = tc.left
			right := left.Copy()
			right.IconSVG = tc.right
			assert.Equal(t, tc.equal, sameDefinition(left, right))
			assert.Equal(t, tc.equal, sameDefinition(right, left))
		})
	}
}

func TestReconcileFieldPolicy(t *testing.T) {
	for _, canonicalPresent := range []bool{false, true} {
		t.Run(map[bool]string{false: "omitted identities", true: "explicit null canonical"}[canonicalPresent], func(t *testing.T) {
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.ExternalID = ptr.To(id.ExternalID("registry"))
			existing.CanonicalID = ptr.To("research")
			existing.ClientID = ptr.To(id.ClientID("upstream"))
			existing.GovernanceURL = ptr.To("https://example.com/governance")
			existing.UserDocumentationURL = ptr.To("https://example.com/docs")
			existing.AgentInterfaceURL = ptr.To("https://example.com/api")
			existing.RedirectURIs = []string{"https://example.com/callback"}
			existing.AllowedScopes = []string{"openid"}
			existing.CreatedAt = time.Now().Add(-time.Hour)
			existing.UpdatedAt = time.Now().UTC().Add(time.Hour)
			repo := newMockAgentRepo()
			repo.agents[existing.ID] = existing.Copy()
			repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
				return []*storage.Agent{existing.Copy()}, nil
			}
			desired := desiredAgent()
			desired.PermissionSets = existing.PermissionSets
			started := time.Now().UTC()
			got, result, err := newTestService(repo, false).ReconcileByExternalID(context.Background(), "registry", desired, ReconcileInput{CanonicalIDPresent: canonicalPresent})
			finished := time.Now().UTC()
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, ReconcileUpdated, result)
			if canonicalPresent {
				assert.Nil(t, got.CanonicalID)
			} else {
				assert.Equal(t, existing.CanonicalID, got.CanonicalID)
			}
			assert.Equal(t, existing.ClientID, got.ClientID)
			assert.Nil(t, got.GovernanceURL)
			assert.Nil(t, got.UserDocumentationURL)
			assert.Nil(t, got.AgentInterfaceURL)
			assert.Empty(t, got.RedirectURIs)
			assert.Empty(t, got.AllowedScopes)
			assert.Equal(t, time.UTC, got.UpdatedAt.Location())
			assert.False(t, got.UpdatedAt.Before(started))
			assert.False(t, got.UpdatedAt.After(finished))
			assert.Equal(t, existing.CreatedAt, got.CreatedAt)
		})
	}
}

func TestReconcileInvalidInputs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		key   id.ExternalID
		body  *id.ExternalID
		input ReconcileInput
	}{
		{name: "empty", key: ""},
		{name: "long", key: id.ExternalID(strings.Repeat("界", 256))},
		{name: "invalid UTF8", key: "\xff"},
		{name: "NUL", key: "a\x00b"},
		{name: "mismatch", key: "registry", body: ptr.To(id.ExternalID("other")), input: ReconcileInput{ExternalIDPresent: true}},
		{name: "null", key: "registry", input: ReconcileInput{ExternalIDPresent: true, ExternalIDNull: true}},
		{name: "body empty", key: "registry", body: ptr.To(id.ExternalID("")), input: ReconcileInput{ExternalIDPresent: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
				t.Fatal("invalid input reached storage")
				return nil, nil
			}
			desired := desiredAgent()
			desired.ExternalID = tc.body
			_, _, err := newTestService(repo, false).ReconcileByExternalID(context.Background(), tc.key, desired, tc.input)
			require.ErrorIs(t, err, ErrInvalidExternalID)
			assert.Empty(t, repo.agents)
		})
	}
}

func TestReconcileReplayPreservesFractionalStoredTimes(t *testing.T) {
	for _, nano := range []int{0, 123456000, 123456789} {
		t.Run(time.Duration(nano).String(), func(t *testing.T) {
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.ExternalID = ptr.To(id.ExternalID("registry"))
			existing.CreatedAt = time.Date(2026, 1, 1, 12, 0, 0, nano, time.FixedZone("offset", 3600))
			existing.UpdatedAt = existing.CreatedAt.Add(time.Hour)
			original := existing.Copy()
			repo := newMockAgentRepo()
			repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
				return []*storage.Agent{existing.Copy()}, nil
			}
			repo.updateFn = func(context.Context, *storage.Agent) error {
				t.Fatal("replay must not write")
				return nil
			}
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
			for range 10 {
				got, result, err := svc.ReconcileByExternalID(context.Background(), "registry", existing.Copy(), ReconcileInput{})
				require.NoError(t, err)
				assert.Equal(t, ReconcileUnchanged, result)
				assert.Equal(t, original, got)
			}
			assert.Empty(t, logs.String())
			assert.Equal(t, original, existing)
		})
	}
}

func TestReconcileDefinitionEquality(t *testing.T) {
	base := desiredAgent()
	base.CanonicalID = ptr.To("research")
	base.ClientID = ptr.To(id.ClientID("upstream"))
	base.ExternalID = ptr.To(id.ExternalID("registry"))
	base.ServiceRequirements = []storage.ServiceRequirement{
		{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"read", "write"}},
		{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeMandatory},
	}
	base.RedirectURIs = []string{"https://example.com/a", "https://example.com/b"}
	base.AllowedScopes = []string{"read", "write"}
	base.PermissionSets = append(base.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeOptional})
	base.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"a": "1", "b": "2"}, map[string]string{"note": "x"})
	for _, tc := range []struct {
		name   string
		change func(*storage.Agent)
		equal  bool
	}{
		{"times and UUID", func(a *storage.Agent) {
			a.ID = id.NewAgentID()
			a.CreatedAt = time.Now()
			a.UpdatedAt = time.Now()
		}, true},
		{"nil empty", func(a *storage.Agent) {
			a.ClientURIs = []string{}
			a.ServiceRequirements[1].RequiredScopes = []string{}
		}, true},
		{"service order", func(a *storage.Agent) {
			a.ServiceRequirements[0], a.ServiceRequirements[1] = a.ServiceRequirements[1], a.ServiceRequirements[0]
		}, false},
		{"scope order", func(a *storage.Agent) {
			a.ServiceRequirements[0].RequiredScopes[0], a.ServiceRequirements[0].RequiredScopes[1] = a.ServiceRequirements[0].RequiredScopes[1], a.ServiceRequirements[0].RequiredScopes[0]
		}, false},
		{"redirect order", func(a *storage.Agent) { a.RedirectURIs[0], a.RedirectURIs[1] = a.RedirectURIs[1], a.RedirectURIs[0] }, false},
		{"allowed scope order", func(a *storage.Agent) {
			a.AllowedScopes[0], a.AllowedScopes[1] = a.AllowedScopes[1], a.AllowedScopes[0]
		}, false},
		{"service account links", func(a *storage.Agent) {
			a.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{id.NewServiceID(): id.NewServiceAccountID()}
		}, false},
		{"display name", func(a *storage.Agent) { a.DisplayName = "Changed" }, false},
		{"description", func(a *storage.Agent) { a.Description = "Changed" }, false},
		{"canonical", func(a *storage.Agent) { a.CanonicalID = nil }, false},
		{"client", func(a *storage.Agent) { a.ClientID = nil }, false},
		{"external", func(a *storage.Agent) { a.ExternalID = nil }, false},
		{"governance", func(a *storage.Agent) { a.GovernanceURL = ptr.To("https://example.com/gov") }, false},
		{"documentation", func(a *storage.Agent) { a.UserDocumentationURL = ptr.To("https://example.com/docs") }, false},
		{"interface", func(a *storage.Agent) { a.AgentInterfaceURL = ptr.To("https://example.com/api") }, false},
		{"permission order", func(a *storage.Agent) {
			a.PermissionSets[0], a.PermissionSets[1] = a.PermissionSets[1], a.PermissionSets[0]
		}, false},
		{"scopes", func(a *storage.Agent) { a.ServiceRequirements[0].RequiredScopes = []string{"read"} }, false},
		{"require all scopes", func(a *storage.Agent) { a.ServiceRequirements[0].RequireAllScopes = true }, false},
		{"redirects", func(a *storage.Agent) { a.RedirectURIs = []string{"https://example.com/cb"} }, false},
		{"allowed scopes", func(a *storage.Agent) { a.AllowedScopes = []string{"read"} }, false},
		{"metadata rebuilt in another key order", func(a *storage.Agent) {
			a.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"b": "2", "a": "1"}, map[string]string{"note": "x"})
		}, true},
		{"one label", func(a *storage.Agent) {
			a.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"a": "1", "b": "3"}, map[string]string{"note": "x"})
		}, false},
		{"one annotation", func(a *storage.Agent) {
			a.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"a": "1", "b": "2"}, map[string]string{"note": "y"})
		}, false},
		{"metadata cleared", func(a *storage.Agent) { a.ObjectMetadata = model.ObjectMetadata{} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := base.Copy()
			tc.change(changed)
			assert.Equal(t, tc.equal, sameDefinition(base, changed))
		})
	}
	base.ClientURIs = []string{"https://example.com/z", "https://example.com/a"}
	changed := base.Copy()
	changed.ClientURIs[0], changed.ClientURIs[1] = changed.ClientURIs[1], changed.ClientURIs[0]
	assert.True(t, sameDefinition(base, changed))
	changed.ClientURIs[0] = "https://example.com/other"
	assert.False(t, sameDefinition(base, changed))
}

func TestSameDefinitionCoversEveryAgentField(t *testing.T) {
	changes := map[string]func(*storage.Agent){
		"CanonicalID":          func(a *storage.Agent) { a.CanonicalID = ptr.To("research") },
		"ClientID":             func(a *storage.Agent) { a.ClientID = ptr.To(id.ClientID("upstream")) },
		"ExternalID":           func(a *storage.Agent) { a.ExternalID = ptr.To(id.ExternalID("registry")) },
		"DisplayName":          func(a *storage.Agent) { a.DisplayName = "Changed" },
		"Description":          func(a *storage.Agent) { a.Description = "Changed" },
		"IconSVG":              func(a *storage.Agent) { a.IconSVG = ptr.To(agentIconSource) },
		"GovernanceURL":        func(a *storage.Agent) { a.GovernanceURL = ptr.To("https://example.com/gov") },
		"UserDocumentationURL": func(a *storage.Agent) { a.UserDocumentationURL = ptr.To("https://example.com/docs") },
		"AgentInterfaceURL":    func(a *storage.Agent) { a.AgentInterfaceURL = ptr.To("https://example.com/api") },
		"ServiceRequirements": func(a *storage.Agent) {
			a.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeOptional}}
		},
		"ServiceAccountLinks": func(a *storage.Agent) {
			a.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{id.NewServiceID(): id.NewServiceAccountID()}
		},
		"PermissionSets": func(a *storage.Agent) {
			a.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeOptional}}
		},
		"RedirectURIs":  func(a *storage.Agent) { a.RedirectURIs = []string{"https://example.com/cb"} },
		"AllowedScopes": func(a *storage.Agent) { a.AllowedScopes = []string{"read"} },
		"ClientURIs":    func(a *storage.Agent) { a.ClientURIs = []string{"https://example.com/client.json"} },
		"ObjectMetadata": func(a *storage.Agent) {
			a.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"tier": "gold"}, nil)
		},
	}
	ignored := map[string]string{
		"ID":        "UUID identity is retained independently of the desired definition",
		"CreatedAt": "creation metadata is retained independently of the desired definition",
		"UpdatedAt": "update metadata is assigned only after the definition changes",
	}
	agentType := reflect.TypeFor[storage.Agent]()
	require.Equal(t, agentType.NumField(), len(changes)+len(ignored))
	for i := range agentType.NumField() {
		field := agentType.Field(i)
		t.Run(field.Name, func(t *testing.T) {
			if reason, ok := ignored[field.Name]; ok {
				require.NotEmpty(t, reason)
				return
			}
			change, ok := changes[field.Name]
			require.True(t, ok, "Agent field must be compared by sameDefinition or explicitly excluded with a reason")
			base := desiredAgent()
			changed := base.Copy()
			change(changed)
			before, after := reflect.ValueOf(base).Elem(), reflect.ValueOf(changed).Elem()
			for j := range agentType.NumField() {
				other := agentType.Field(j)
				if other.Name != field.Name {
					assert.Equal(t, before.FieldByIndex(other.Index).Interface(), after.FieldByIndex(other.Index).Interface(), "mutation must affect only %s", field.Name)
				}
			}
			assert.False(t, sameDefinition(base, changed))
			assert.False(t, sameDefinition(changed, base))
		})
	}
}

// A concurrent identical first call can win on any unique key, so every create conflict re-reads once (FR-009).
func TestReconcileBoundedConflictReread(t *testing.T) {
	for _, source := range []string{"external", "canonical", "client URI"} {
		cause := error(nil)
		if source == "external" {
			cause = ports.ErrExternalIDConflict
		}
		conflict := storage.NewStorageError("Create", storage.ErrorKindConflict, cause, source+" conflict")
		for _, mode := range []string{"holder", "absent", "ambiguous", "lookup error", "update conflict"} {
			t.Run(mode, func(t *testing.T) {
				repo := newMockAgentRepo()
				desired := desiredAgent()
				holder := desired.Copy()
				holder.ID = id.NewAgentID()
				holder.ExternalID = ptr.To(id.ExternalID("registry"))
				if mode == "update conflict" {
					holder.DisplayName = "Old"
				}
				repo.agents[holder.ID] = holder.Copy()
				reads, creates, updates := 0, 0, 0
				lookupErr := errors.New("lookup failed")
				repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
					reads++
					if reads == 1 {
						return nil, nil
					}
					switch mode {
					case "absent":
						return nil, nil
					case "ambiguous":
						return []*storage.Agent{holder, holder}, nil
					case "lookup error":
						return nil, lookupErr
					}
					return []*storage.Agent{holder}, nil
				}
				repo.createFn = func(context.Context, *storage.Agent) error { creates++; return conflict }
				repo.updateFn = func(context.Context, *storage.Agent) error { updates++; return conflict }
				got, result, err := newTestService(repo, false).ReconcileByExternalID(context.Background(), "registry", desired, ReconcileInput{})
				if mode == "holder" {
					require.NoError(t, err)
					require.NotNil(t, got)
					assert.Equal(t, holder.ID, got.ID)
					assert.Equal(t, ReconcileUnchanged, result)
				} else {
					require.Error(t, err)
				}
				if mode == "absent" || mode == "update conflict" {
					require.ErrorIs(t, err, conflict)
				}
				if mode == "lookup error" {
					require.ErrorIs(t, err, lookupErr)
				}
				assert.Equal(t, 2, reads)
				assert.Equal(t, 1, creates)
				assert.LessOrEqual(t, updates, 1)
			})
		}
	}
}

func TestReconcileObjectMetadata(t *testing.T) {
	const sentinel = "zz-metadata-sentinel"
	ctx := context.Background()
	repo := newMockAgentRepo()
	repo.listByExternalIDFn = func(_ context.Context, key id.ExternalID) ([]*storage.Agent, error) {
		result := []*storage.Agent{}
		for _, a := range repo.agents {
			if a.ExternalID != nil && *a.ExternalID == key {
				result = append(result, a.Copy())
			}
		}
		return result, nil
	}
	var logs bytes.Buffer
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
	metadata := func(team, note string) model.ObjectMetadata {
		value, err := model.NewObjectMetadata(
			map[string]string{"deployment": "local", "team.example.com/owner": team, sentinel: sentinel},
			map[string]string{"gitops.example.com/revision": note, "note": sentinel},
		)
		require.NoError(t, err)
		return value
	}
	desired := desiredAgent()
	desired.ObjectMetadata = metadata("platform", "4f2c9e1")
	created, outcome, err := svc.ReconcileByExternalID(ctx, "registry", desired, ReconcileInput{})
	require.NoError(t, err)
	require.Equal(t, ReconcileCreated, outcome)
	assert.True(t, created.ObjectMetadata.Equal(desired.ObjectMetadata))
	assert.NotContains(t, logs.String(), sentinel)
	logs.Reset()

	writes := 0
	repo.updateFn = func(_ context.Context, a *storage.Agent) error { writes++; repo.agents[a.ID] = a.Copy(); return nil }
	t.Run("rebuilt maps are a no-op", func(t *testing.T) {
		for range 10 {
			replay := desired.Copy()
			replay.ObjectMetadata = metadata("platform", "4f2c9e1")
			result, outcome, err := svc.ReconcileByExternalID(ctx, "registry", replay, ReconcileInput{})
			require.NoError(t, err)
			assert.Equal(t, ReconcileUnchanged, outcome)
			assert.Equal(t, created.UpdatedAt, result.UpdatedAt)
		}
		assert.Zero(t, writes)
		assert.Empty(t, logs.String())
	})
	for _, tc := range []struct {
		name  string
		value model.ObjectMetadata
	}{
		{"one label changed", metadata("security", "4f2c9e1")},
		{"one annotation changed", metadata("security", "5a3d0f2")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			before := writes
			changed := desired.Copy()
			changed.ObjectMetadata = tc.value
			result, outcome, err := svc.ReconcileByExternalID(ctx, "registry", changed, ReconcileInput{})
			require.NoError(t, err)
			assert.Equal(t, ReconcileUpdated, outcome)
			assert.True(t, result.ObjectMetadata.Equal(tc.value))
			assert.False(t, result.UpdatedAt.Before(created.UpdatedAt))
			assert.Equal(t, before+1, writes)
			assert.Equal(t, 1, strings.Count(logs.String(), `"event":"agents.agent.updated"`))
			assert.NotContains(t, logs.String(), sentinel)
		})
	}
}
