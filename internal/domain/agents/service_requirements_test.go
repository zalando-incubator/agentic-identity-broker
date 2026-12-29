package agents

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

// requirementServices holds the third-party services behind the real requirement validator.
type requirementServices struct {
	ports.ThirdpartyOAuth2ProviderRepository
	entities map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	// err fails the lookups by reference.
	err     error
	lookups int
}

func (r *requirementServices) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	r.lookups++
	if serviceID.IsZero() {
		return nil, storage.NewStorageError("Get", storage.ErrorKindValidation, nil, "provider ID cannot be empty")
	}
	if entity, ok := r.entities[serviceID]; ok {
		return entity, nil
	}
	return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
}

func (r *requirementServices) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if r.err != nil {
		return nil, r.err
	}
	for _, entity := range r.entities {
		if entity.CanonicalID != nil && *entity.CanonicalID == canonicalID {
			return entity, nil
		}
	}
	return nil, storage.NewStorageError("GetByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
}

func (r *requirementServices) GetCanonicalIDs(context.Context, []id.ServiceID) (map[id.ServiceID]string, error) {
	return nil, errors.New("not used")
}

func (r *requirementServices) GetByIDs(ctx context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	entities := []*model.ThirdpartyOAuth2ProviderEntity{}
	for _, serviceID := range ids {
		if entity, err := r.Get(ctx, serviceID); err == nil {
			entities = append(entities, entity)
		}
	}
	return entities, nil
}

// The requirement checks must not touch a client secret: a call panics.
type (
	unusedEncryption struct{ ports.EncryptionPort }
	unusedBranchKeys struct{ ports.BranchKeyManager }
)

// failingSets fails the permission-set lookup when err is set.
type failingSets struct {
	capabilitySets
	err error
}

func (s *failingSets) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.capabilitySets.GetByIDs(ctx, ids)
}

// requirementFixture has one agent with a requirement for github. Its optional set covers github,
// slack and jira. Nothing covers uncovered.
type requirementFixture struct {
	svc                            *Service
	repo                           *mockAgentRepo
	services                       *requirementServices
	sets                           *failingSets
	catalog                        *capabilitytest.Catalog
	agent                          *storage.Agent
	github, slack, jira, uncovered id.ServiceID
	set                            id.PermissionSetID
	audit                          *agentAuditCapture
	// steps lists the lock, the commit and the audit record in their order.
	steps     []string
	commitErr error
}

type requirementWriteLock struct{ f *requirementFixture }

func (l requirementWriteLock) WithLock(ctx context.Context, fn func(context.Context) error) error {
	l.f.steps = append(l.f.steps, "lock")
	defer func() { l.f.steps = append(l.f.steps, "unlock") }()
	return fn(ctx)
}

type requirementAudit struct {
	*agentAuditCapture
	f *requirementFixture
}

func (h requirementAudit) Handle(ctx context.Context, record slog.Record) error {
	h.f.steps = append(h.f.steps, record.Message)
	return h.agentAuditCapture.Handle(ctx, record)
}

func (f *requirementFixture) GetWithStoredRequirements(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	agent, err := f.repo.Get(ctx, agentID)
	if err != nil {
		return nil, err
	}
	// Storage keeps the difference between an empty and an absent scope list, a copy does not.
	agent.ServiceRequirements = slices.Clone(f.repo.agents[agentID].ServiceRequirements)
	return agent, nil
}

// WithLockedServiceRequirements stores the write in the agent repository of the fixture.
func (f *requirementFixture) WithLockedServiceRequirements(ctx context.Context, agentID id.AgentID,
	change func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error)) error {
	current, err := f.GetWithStoredRequirements(ctx, agentID)
	if err != nil {
		return err
	}
	write, err := change(ctx, current)
	if err != nil || write == nil {
		return err
	}
	if f.commitErr != nil {
		return f.commitErr
	}
	f.steps = append(f.steps, "commit")
	stored := f.repo.agents[agentID]
	stored.ServiceRequirements, stored.UpdatedAt = write.Requirements, write.UpdatedAt
	return nil
}

func newRequirementFixture(t *testing.T) *requirementFixture {
	t.Helper()
	f := &requirementFixture{
		repo: newMockAgentRepo(), catalog: capabilitytest.New(), audit: &agentAuditCapture{},
		github: id.NewServiceID(), slack: id.NewServiceID(), jira: id.NewServiceID(), uncovered: id.NewServiceID(), set: id.NewPermissionSetID(),
	}
	service := func(serviceID id.ServiceID, name string, scopes ...string) *model.ThirdpartyOAuth2ProviderEntity {
		entity := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, DisplayName: name}
		for _, scope := range scopes {
			entity.Scopes = append(entity.Scopes, model.OAuthScope{ScopeValue: scope})
		}
		return entity
	}
	f.services = &requirementServices{entities: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{
		f.github: service(f.github, "GitHub", "repo", "user"), f.slack: service(f.slack, "Slack", "chat"),
		f.jira: service(f.jira, "Jira", "read"), f.uncovered: service(f.uncovered, "Uncovered", "any"),
	}}
	f.services.entities[f.github].CanonicalID = ptr.To("github")
	f.sets = &failingSets{capabilitySets: capabilitySets{f.set: f.catalog.Set(f.set, "Work",
		capabilitytest.ServiceScope{ServiceID: f.github}, capabilitytest.ServiceScope{ServiceID: f.slack}, capabilitytest.ServiceScope{ServiceID: f.jira})}}
	logger := slog.New(requirementAudit{f.audit, f})
	validator := thirdparty.NewThirdpartyOAuth2ProviderService(f.services, unusedEncryption{}, unusedBranchKeys{}, nil, false, slog.New(slog.DiscardHandler))
	f.svc = NewService(f.repo, validator, logger, true, f.sets).WithCapabilities(f.catalog).
		WithServiceRequirements(f).WithWriteLock(requirementWriteLock{f})

	created := time.Now().UTC().Add(-time.Hour)
	f.agent = &storage.Agent{
		ID: id.NewAgentID(), CanonicalID: ptr.To("release-bot"), DisplayName: "Release bot", Description: "PRIVATE_AGENT_METADATA", ClientID: ptr.To(id.ClientID("release-bot")),
		ServiceRequirements: []storage.ServiceRequirement{f.requirement(f.github, "repo")},
		PermissionSets:      []storage.AgentPermissionSetEntry{{PermissionSetID: f.set, RequirementType: storage.RequirementTypeOptional}},
		ServiceAccountLinks: map[id.ServiceID]id.ServiceAccountID{f.github: id.NewServiceAccountID()},
		CreatedAt:           created, UpdatedAt: created,
	}
	f.repo.agents[f.agent.ID] = f.agent.Copy()
	return f
}

func (f *requirementFixture) requirement(serviceID id.ServiceID, scopes ...string) storage.ServiceRequirement {
	return storage.ServiceRequirement{ServiceID: serviceID, RequirementType: storage.RequirementTypeOptional, RequiredScopes: append([]string{}, scopes...)}
}

func (f *requirementFixture) add(ctx context.Context, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	reference := requirement.ServiceID.String()
	requirement.ServiceID = id.ServiceID{}
	return f.svc.AddServiceRequirement(ctx, f.agent.ID.String(), reference, requirement)
}

func (f *requirementFixture) replace(ctx context.Context, requirement storage.ServiceRequirement) (*ServiceRequirementChange, error) {
	reference := requirement.ServiceID.String()
	requirement.ServiceID = id.ServiceID{}
	return f.svc.SetServiceRequirement(ctx, f.agent.ID.String(), reference, nil, requirement)
}

func (f *requirementFixture) remove(ctx context.Context, serviceID id.ServiceID) (*ServiceRequirementChange, error) {
	return f.svc.RemoveServiceRequirement(ctx, f.agent.ID.String(), serviceID.String())
}

// store replaces the stored requirements without a check.
func (f *requirementFixture) store(requirements ...storage.ServiceRequirement) {
	f.agent.ServiceRequirements = requirements
	f.agent = f.agent.Copy()
	f.repo.agents[f.agent.ID] = f.agent.Copy()
}

// assertUntouched checks that the agent is as before and that nothing was logged.
func (f *requirementFixture) assertUntouched(t *testing.T) {
	t.Helper()
	assert.Equal(t, f.agent, f.repo.agents[f.agent.ID])
	assert.Empty(t, f.audit.records)
	assert.NotContains(t, f.steps, "commit")
}

var auditedSteps = []string{"lock", "commit", "agent updated", "unlock"}

func TestReadServiceRequirements(t *testing.T) {
	f, ctx := newRequirementFixture(t), context.Background()
	github, slack := f.requirement(f.github, "repo"), f.requirement(f.slack, "chat")
	f.store(slack, github)

	requirements, err := f.svc.ListServiceRequirements(ctx, f.agent.ID.String())
	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{slack, github}, requirements)

	requirement, err := f.svc.GetServiceRequirement(ctx, f.agent.ID.String(), f.github.String())
	require.NoError(t, err)
	assert.Equal(t, github, *requirement)

	_, err = f.svc.GetServiceRequirement(ctx, f.agent.ID.String(), f.jira.String())
	require.ErrorIs(t, err, ErrServiceRequirementNotFound)
	requireErrorKind(t, err, storage.ErrorKindNotFound)

	f.assertUntouched(t)
	assert.Empty(t, f.steps, "reads take no lock")
}

func TestReadServiceRequirements_KeepsStoredScopeLists(t *testing.T) {
	f, ctx := newRequirementFixture(t), context.Background()
	empty := f.requirement(f.github)
	absent := storage.ServiceRequirement{ServiceID: f.slack, RequirementType: storage.RequirementTypeOptional}
	f.repo.agents[f.agent.ID].ServiceRequirements = []storage.ServiceRequirement{empty, absent}

	requirements, err := f.svc.ListServiceRequirements(ctx, f.agent.ID.String())
	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{empty, absent}, requirements)
	requirement, err := f.svc.GetServiceRequirement(ctx, f.agent.ID.String(), f.github.String())
	require.NoError(t, err)
	assert.Equal(t, empty, *requirement)

	// GetWithServiceAccountLinks keeps the existing Agent.Copy behavior on GET /api/agents/{agent-id}.
	agent, err := f.svc.GetWithServiceAccountLinks(ctx, f.agent.ID)
	require.NoError(t, err)
	require.Len(t, agent.ServiceRequirements, 2)
	assert.Nil(t, agent.ServiceRequirements[0].RequiredScopes)
	assert.Nil(t, agent.ServiceRequirements[1].RequiredScopes)
}

func requireErrorKind(t *testing.T, err error, kind storage.ErrorKind) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
}

func TestServiceRequirementReferences(t *testing.T) {
	ctx := context.Background()
	operations := map[string]func(f *requirementFixture, agent, service string) (*ServiceRequirementChange, error){
		"get": func(f *requirementFixture, agent, service string) (*ServiceRequirementChange, error) {
			requirement, err := f.svc.GetServiceRequirement(ctx, agent, service)
			if err != nil {
				return nil, err
			}
			return &ServiceRequirementChange{AgentID: f.agent.ID, Requirement: *requirement}, nil
		},
		"add": func(f *requirementFixture, agent, service string) (*ServiceRequirementChange, error) {
			f.repo.agents[f.agent.ID].ServiceRequirements = nil
			return f.svc.AddServiceRequirement(ctx, agent, service, storage.ServiceRequirement{RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"repo"}})
		},
		"set": func(f *requirementFixture, agent, service string) (*ServiceRequirementChange, error) {
			return f.svc.SetServiceRequirement(ctx, agent, service, nil, storage.ServiceRequirement{RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"repo"}})
		},
		"remove": func(f *requirementFixture, agent, service string) (*ServiceRequirementChange, error) {
			return f.svc.RemoveServiceRequirement(ctx, agent, service)
		},
	}
	outage := storage.NewStorageError("Get", storage.ErrorKindConnection, nil, "query failed")
	for name, run := range operations {
		t.Run(name, func(t *testing.T) {
			for _, canonical := range []bool{false, true} {
				f := newRequirementFixture(t)
				agent, service := f.agent.ID.String(), f.github.String()
				if canonical {
					agent, service = "release-bot", "github"
				}
				change, err := run(f, agent, service)
				require.NoError(t, err)
				assert.Equal(t, f.agent.ID, change.AgentID)
				assert.Equal(t, f.requirement(f.github, "repo"), change.Requirement)
			}

			f := newRequirementFixture(t)
			f.repo.getFn = func(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
				if agentID.IsZero() {
					return nil, storage.NewStorageError("Get", storage.ErrorKindValidation, nil, "agent ID cannot be empty")
				}
				if a, ok := f.repo.agents[agentID]; ok {
					return a.Copy(), nil
				}
				return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
			}
			for _, agent := range []string{id.NewAgentID().String(), (id.AgentID{}).String(), "nobody", ""} {
				_, err := run(f, agent, "nowhere")
				require.ErrorIs(t, err, ports.ErrNotFound)
				require.NotErrorIs(t, err, ports.ErrRequiredServiceNotFound)
				var rejected *ServiceRequirementError
				require.NotErrorAs(t, err, &rejected, "the agent is not resolved")
			}
			assert.Zero(t, f.services.lookups, "the agent is resolved before a service lookup")

			for _, service := range []string{id.NewServiceID().String(), (id.ServiceID{}).String(), "nowhere", ""} {
				_, err := run(f, "release-bot", service)
				require.ErrorIs(t, err, ports.ErrRequiredServiceNotFound)
				requireResolvedAgent(t, f, name, err)
			}
			f.services.err = outage
			_, err := run(f, "release-bot", "github")
			require.ErrorIs(t, err, outage)
			requireResolvedAgent(t, f, name, err)
			assert.Empty(t, f.steps, "references are resolved before the lock")
		})
	}

	f := newRequirementFixture(t)
	requirements, err := f.svc.ListServiceRequirements(ctx, "release-bot")
	require.NoError(t, err)
	assert.Equal(t, f.agent.ServiceRequirements, requirements)
	for _, agent := range []string{id.NewAgentID().String(), (id.AgentID{}).String(), "nobody"} {
		_, err := f.svc.ListServiceRequirements(ctx, agent)
		require.ErrorIs(t, err, ports.ErrNotFound)
	}
}

// requireResolvedAgent checks that a refused change names the agent. Reads have no such error.
func requireResolvedAgent(t *testing.T, f *requirementFixture, operation string, err error) {
	t.Helper()
	var rejected *ServiceRequirementError
	if operation == "get" {
		require.NotErrorAs(t, err, &rejected)
		return
	}
	require.ErrorAs(t, err, &rejected)
	assert.Equal(t, f.agent.ID, rejected.AgentID)
}

func TestSetServiceRequirement_BodyReference(t *testing.T) {
	ctx := context.Background()
	outage := storage.NewStorageError("Get", storage.ErrorKindConnection, nil, "query failed")
	f := newRequirementFixture(t)
	requirement := storage.ServiceRequirement{RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"repo"}}
	for _, body := range []string{"github", f.github.String()} {
		for _, path := range []string{"github", f.github.String()} {
			change, err := f.svc.SetServiceRequirement(ctx, "release-bot", path, &body, requirement)
			require.NoError(t, err)
			assert.Equal(t, ServiceRequirementUnchanged, change.Outcome)
		}
	}
	f.steps = nil

	for _, body := range []string{f.slack.String(), id.NewServiceID().String(), (id.ServiceID{}).String(), "nowhere", ""} {
		_, err := f.svc.SetServiceRequirement(ctx, "release-bot", "github", &body, requirement)
		require.ErrorIs(t, err, ErrServiceReferenceMismatch, body)
		require.NotErrorIs(t, err, ports.ErrRequiredServiceNotFound)
		requireErrorKind(t, err, storage.ErrorKindValidation)
		requireResolvedAgent(t, f, "set", err)
	}
	other := "github"
	_, err := f.svc.SetServiceRequirement(ctx, "release-bot", "nowhere", &other, requirement)
	require.ErrorIs(t, err, ports.ErrRequiredServiceNotFound, "the service in the path is resolved first")
	f.services.err = outage
	_, err = f.svc.SetServiceRequirement(ctx, "release-bot", f.github.String(), &other, requirement)
	require.ErrorIs(t, err, outage)
	require.NotErrorIs(t, err, ErrServiceReferenceMismatch)
	f.assertUntouched(t)
	assert.Empty(t, f.steps)
}

func TestAddServiceRequirement(t *testing.T) {
	f := newRequirementFixture(t)
	added := f.requirement(f.slack, "chat")
	stored := []storage.ServiceRequirement{f.requirement(f.github, "repo"), added}

	change, err := f.add(context.Background(), added)

	require.NoError(t, err)
	assert.Equal(t, &ServiceRequirementChange{AgentID: f.agent.ID, Requirement: added, Requirements: stored, Outcome: ServiceRequirementAdded}, change)
	got := f.repo.agents[f.agent.ID]
	assert.Equal(t, stored, got.ServiceRequirements)
	assert.True(t, got.UpdatedAt.After(f.agent.UpdatedAt))
	assert.Equal(t, time.UTC, got.UpdatedAt.Location())
	assert.Equal(t, auditedSteps, f.steps)
}

func TestAddServiceRequirement_FirstRequirementStoresAbsentScopesAsEmptyList(t *testing.T) {
	f := newRequirementFixture(t)
	f.store()

	change, err := f.add(context.Background(),
		storage.ServiceRequirement{ServiceID: f.slack, RequirementType: storage.RequirementTypeMandatory, RequireAllScopes: true})

	require.NoError(t, err)
	want := storage.ServiceRequirement{ServiceID: f.slack, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{}, RequireAllScopes: true}
	assert.Equal(t, want, change.Requirement)
	assert.Equal(t, []storage.ServiceRequirement{want}, f.repo.agents[f.agent.ID].ServiceRequirements)
}

func TestAddServiceRequirement_Rejections(t *testing.T) {
	lookupErr := storage.NewStorageError("GetByIDs", storage.ErrorKindTimeout, context.DeadlineExceeded, "timed out")
	tests := []struct {
		name        string
		requirement func(*requirementFixture) storage.ServiceRequirement
		prepare     func(*requirementFixture)
		wantKind    storage.ErrorKind
		wantErr     error
		wantMessage string
	}{
		{
			name:     "present, although the new one is invalid",
			wantKind: storage.ErrorKindConflict, wantErr: ErrServiceRequirementExists,
			requirement: func(f *requirementFixture) storage.ServiceRequirement {
				return storage.ServiceRequirement{ServiceID: f.github, RequirementType: "sometimes"}
			},
		},
		{
			name: "invalid type", wantKind: storage.ErrorKindValidation, wantMessage: "requirement_type",
			requirement: func(f *requirementFixture) storage.ServiceRequirement {
				return storage.ServiceRequirement{ServiceID: f.slack, RequirementType: "sometimes"}
			},
		},
		{
			name: "scopes with require_all_scopes", wantKind: storage.ErrorKindValidation, wantMessage: "require_all_scopes",
			requirement: func(f *requirementFixture) storage.ServiceRequirement {
				requirement := f.requirement(f.slack, "chat")
				requirement.RequireAllScopes = true
				return requirement
			},
		},
		{
			name: "undefined scope", wantKind: storage.ErrorKindValidation, wantMessage: "scope admin not found in service Slack",
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat", "admin") },
		},
		{
			name: "uncovered", wantKind: storage.ErrorKindValidation, wantMessage: "service_requirements reference services not covered by any permission set",
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.uncovered, "any") },
		},
		{
			name: "mandatory set stays ungrantable", wantKind: storage.ErrorKindValidation, wantMessage: "so consent could never grant it",
			prepare: func(f *requirementFixture) {
				jiraOnly := id.NewPermissionSetID()
				f.sets.capabilitySets[jiraOnly] = f.catalog.Set(jiraOnly, "Jira", capabilitytest.ServiceScope{ServiceID: f.jira})
				f.agent.PermissionSets = append(f.agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: jiraOnly, RequirementType: storage.RequirementTypeMandatory})
				f.store()
			},
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat") },
		},
		{
			name: "failed permission-set lookup", wantKind: storage.ErrorKindTimeout, wantErr: lookupErr,
			prepare:     func(f *requirementFixture) { f.sets.err = lookupErr },
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat") },
		},
		{
			name: "failed capability lookup", wantKind: storage.ErrorKindTimeout, wantErr: lookupErr,
			prepare:     func(f *requirementFixture) { f.svc.capabilities = failingCapabilities{lookupErr} },
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat") },
		},
		{
			name: "failed commit", wantKind: storage.ErrorKindTimeout, wantErr: lookupErr,
			prepare:     func(f *requirementFixture) { f.commitErr = lookupErr },
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementFixture(t)
			if tt.prepare != nil {
				tt.prepare(f)
			}

			change, err := f.add(context.Background(), tt.requirement(f))

			assert.Nil(t, change)
			requireErrorKind(t, err, tt.wantKind)
			require.ErrorContains(t, err, tt.wantMessage)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			}
			f.assertUntouched(t)
			assert.Equal(t, []string{"lock", "unlock"}, f.steps)
		})
	}

	t.Run("service deleted after its reference was resolved", func(t *testing.T) {
		f := newRequirementFixture(t)
		f.svc.WithWriteLock(deletingWriteLock{func() { delete(f.services.entities, f.slack) }})
		_, err := f.add(context.Background(), f.requirement(f.slack, "chat"))
		require.ErrorIs(t, err, ports.ErrRequiredServiceNotFound)
		f.assertUntouched(t)
	})
}

type failingCapabilities struct{ err error }

func (c failingCapabilities) GetByIDs(context.Context, []id.CapabilityID) ([]storage.Capability, error) {
	return nil, c.err
}

// A requirement whose scopes became outdated does not block a change to another service.
func TestAddServiceRequirement_IgnoresOutdatedOtherRequirement(t *testing.T) {
	f := newRequirementFixture(t)
	outdated := f.requirement(f.github, "removed-scope")
	f.store(outdated)

	change, err := f.add(context.Background(), f.requirement(f.slack, "chat"))

	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{outdated, f.requirement(f.slack, "chat")}, change.Requirements)
}

func TestChangeServiceRequirement_WriteLockFailure(t *testing.T) {
	f := newRequirementFixture(t)
	refused := errors.New("lock refused")
	f.svc.WithWriteLock(failingWriteLock{refused})
	_, err := f.add(context.Background(), f.requirement(f.slack, "chat"))
	require.ErrorIs(t, err, refused)
	f.assertUntouched(t)
}

// deletingWriteLock runs a deletion that commits before the lock is granted.
type deletingWriteLock struct{ remove func() }

func (l deletingWriteLock) WithLock(ctx context.Context, fn func(context.Context) error) error {
	l.remove()
	return fn(ctx)
}

type failingWriteLock struct{ err error }

func (l failingWriteLock) WithLock(context.Context, func(context.Context) error) error { return l.err }

func TestSetServiceRequirement(t *testing.T) {
	outdated := func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.jira, "removed-scope") }
	tests := []struct {
		name        string
		requirement func(*requirementFixture) storage.ServiceRequirement
		want        func(*requirementFixture) []storage.ServiceRequirement
		wantOutcome ServiceRequirementOutcome
	}{
		{
			name: "absent", wantOutcome: ServiceRequirementAdded,
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat") },
			want: func(f *requirementFixture) []storage.ServiceRequirement {
				return []storage.ServiceRequirement{f.requirement(f.github, "repo", "user"), outdated(f), f.requirement(f.slack, "chat")}
			},
		},
		{
			name: "different, replaced completely in its position", wantOutcome: ServiceRequirementReplaced,
			requirement: func(f *requirementFixture) storage.ServiceRequirement {
				return storage.ServiceRequirement{ServiceID: f.github, RequirementType: storage.RequirementTypeMandatory}
			},
			want: func(f *requirementFixture) []storage.ServiceRequirement {
				return []storage.ServiceRequirement{
					{ServiceID: f.github, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{}}, outdated(f),
				}
			},
		},
		{
			name: "changed scope order", wantOutcome: ServiceRequirementReplaced,
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.github, "user", "repo") },
			want: func(f *requirementFixture) []storage.ServiceRequirement {
				return []storage.ServiceRequirement{f.requirement(f.github, "user", "repo"), outdated(f)}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementFixture(t)
			f.store(f.requirement(f.github, "repo", "user"), outdated(f))

			change, err := f.replace(context.Background(), tt.requirement(f))

			require.NoError(t, err)
			assert.Equal(t, tt.wantOutcome, change.Outcome)
			assert.Equal(t, tt.want(f), change.Requirements)
			assert.True(t, tt.requirement(f).Equal(change.Requirement))
			assert.Equal(t, tt.want(f), f.repo.agents[f.agent.ID].ServiceRequirements)
			assert.True(t, f.repo.agents[f.agent.ID].UpdatedAt.After(f.agent.UpdatedAt))
			assert.Equal(t, auditedSteps, f.steps)
		})
	}
}

func TestSetServiceRequirement_EqualStoresNothing(t *testing.T) {
	for name, scopes := range map[string][2][]string{
		"same scopes":          {{"repo"}, {"repo"}},
		"stored nil, sent nil": {nil, nil}, "stored nil, sent empty": {nil, {}}, "stored empty, sent nil": {{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRequirementFixture(t)
			stored, sent := f.requirement(f.github), f.requirement(f.github)
			stored.RequiredScopes, sent.RequiredScopes = scopes[0], scopes[1]
			f.store(stored)
			stored = f.agent.ServiceRequirements[0]

			change, err := f.replace(context.Background(), sent)

			require.NoError(t, err)
			assert.Equal(t, &ServiceRequirementChange{AgentID: f.agent.ID, Requirement: stored, Requirements: []storage.ServiceRequirement{stored}, Outcome: ServiceRequirementUnchanged}, change)
			f.assertUntouched(t)
		})
	}
}

func TestSetServiceRequirement_Rejections(t *testing.T) {
	f := newRequirementFixture(t)
	outdated := f.requirement(f.github, "removed-scope")
	f.store(outdated)

	_, err := f.replace(context.Background(), outdated)
	requireValidationError(t, err, "scope removed-scope not found in service GitHub")
	_, err = f.replace(context.Background(), f.requirement(f.uncovered, "any"))
	requireValidationError(t, err, "not covered by any permission set")
	f.assertUntouched(t)
}

func TestRemoveServiceRequirement(t *testing.T) {
	f := newRequirementFixture(t)
	// The scopes of the removed requirement are outdated.
	slack, github, jira := f.requirement(f.slack, "chat"), f.requirement(f.github, "removed-scope"), f.requirement(f.jira, "read")
	f.store(slack, github, jira)

	change, err := f.remove(context.Background(), f.github)

	require.NoError(t, err)
	assert.Equal(t, &ServiceRequirementChange{AgentID: f.agent.ID, Requirement: github, Requirements: []storage.ServiceRequirement{slack, jira}, Outcome: ServiceRequirementRemoved}, change)
	got := f.repo.agents[f.agent.ID]
	assert.Equal(t, []storage.ServiceRequirement{slack, jira}, got.ServiceRequirements)
	assert.True(t, got.UpdatedAt.After(f.agent.UpdatedAt))
	assert.Equal(t, auditedSteps, f.steps)
}

func TestRemoveServiceRequirement_Last(t *testing.T) {
	f := newRequirementFixture(t)

	change, err := f.remove(context.Background(), f.github)

	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{}, change.Requirements)
	assert.Empty(t, f.repo.agents[f.agent.ID].ServiceRequirements)

	_, err = f.remove(context.Background(), f.github)
	require.ErrorIs(t, err, ErrServiceRequirementNotFound)
	requireErrorKind(t, err, storage.ErrorKindNotFound)
	assert.Len(t, f.audit.records, 1)
}

func TestRemoveServiceRequirement_Rejections(t *testing.T) {
	f := newRequirementFixture(t)
	f.agent.PermissionSets[0].RequirementType = storage.RequirementTypeMandatory
	slackOnly := id.NewPermissionSetID()
	f.sets.capabilitySets[slackOnly] = f.catalog.Set(slackOnly, "Slack", capabilitytest.ServiceScope{ServiceID: f.slack})
	f.agent.PermissionSets = append(f.agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: slackOnly, RequirementType: storage.RequirementTypeMandatory})
	f.store(f.requirement(f.github, "repo"), f.requirement(f.slack, "chat"))

	_, err := f.remove(context.Background(), f.slack)
	requireValidationError(t, err, "permission_sets[1]: mandatory permission set "+slackOnly.String()+" has no capability")
	_, err = f.remove(context.Background(), f.jira)
	require.ErrorIs(t, err, ErrServiceRequirementNotFound)
	f.assertUntouched(t)
}

// Both write paths must reach the same decision for one resulting set. The approved difference is
// an outdated scope in a requirement that the targeted change does not write
// (adrs/20261229-094902-agent-service-requirement-subresource.md).
func TestTargetedChangesDecideAsFullReplacement(t *testing.T) {
	type operation = func(*requirementFixture) error
	add := func(requirement func(*requirementFixture) storage.ServiceRequirement) operation {
		return func(f *requirementFixture) error {
			_, err := f.add(context.Background(), requirement(f))
			return err
		}
	}
	set := func(requirement func(*requirementFixture) storage.ServiceRequirement) operation {
		return func(f *requirementFixture) error {
			_, err := f.replace(context.Background(), requirement(f))
			return err
		}
	}
	remove := func(service func(*requirementFixture) id.ServiceID) operation {
		return func(f *requirementFixture) error {
			_, err := f.remove(context.Background(), service(f))
			return err
		}
	}
	github := func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.github, "repo") }
	slack := func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "chat") }
	// declare gives the agent one more mandatory set with a capability for each list of services.
	declare := func(f *requirementFixture, capabilities ...[]id.ServiceID) {
		set := &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: "Mandatory", Description: "Mandatory"}
		definitions := mapValues(f.catalog.Definitions())
		for _, services := range capabilities {
			definition := storage.Capability{ID: id.NewCapabilityID(), CanonicalID: id.NewCapabilityID().String(), Name: "Shared", Description: "Shared"}
			for _, serviceID := range services {
				definition.ServiceScopes = append(definition.ServiceScopes, storage.CapabilityServiceScope{ServiceID: serviceID})
			}
			definitions = append(definitions, definition)
			set.Capabilities = append(set.Capabilities, storage.CapabilityEntry{CapabilityID: definition.ID, RequirementType: storage.RequirementTypeOptional})
		}
		f.sets.capabilitySets[set.ID] = set
		f.svc.WithCapabilities(definitionsResolver(capability.NewDefinitions(definitions)))
		f.agent.PermissionSets = append(f.agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: set.ID, RequirementType: storage.RequirementTypeMandatory})
	}

	tests := []struct {
		name     string
		prepare  func(*requirementFixture)
		stored   []func(*requirementFixture) storage.ServiceRequirement
		targeted operation
		result   []func(*requirementFixture) storage.ServiceRequirement
		// wantMessage is part of both errors. Empty means that both accept the set.
		wantMessage string
	}{
		{name: "valid addition", stored: []func(*requirementFixture) storage.ServiceRequirement{github}, targeted: add(slack),
			result: []func(*requirementFixture) storage.ServiceRequirement{github, slack}},
		{name: "valid removal of the last requirement", stored: []func(*requirementFixture) storage.ServiceRequirement{github},
			targeted: remove(func(f *requirementFixture) id.ServiceID { return f.github })},
		{
			name: "invalid type", targeted: add(func(f *requirementFixture) storage.ServiceRequirement {
				return storage.ServiceRequirement{ServiceID: f.slack, RequirementType: "sometimes"}
			}),
			result: []func(*requirementFixture) storage.ServiceRequirement{func(f *requirementFixture) storage.ServiceRequirement {
				return storage.ServiceRequirement{ServiceID: f.slack, RequirementType: "sometimes"}
			}},
			wantMessage: "requirement_type",
		},
		{
			name: "empty scope name", targeted: set(func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "") }),
			result: []func(*requirementFixture) storage.ServiceRequirement{func(f *requirementFixture) storage.ServiceRequirement {
				return f.requirement(f.slack, "")
			}},
			wantMessage: "required_scopes",
		},
		{
			name: "undefined scope", targeted: set(func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.slack, "admin") }),
			result: []func(*requirementFixture) storage.ServiceRequirement{func(f *requirementFixture) storage.ServiceRequirement {
				return f.requirement(f.slack, "admin")
			}},
			wantMessage: "scope admin not found in service Slack",
		},
		{
			name: "uncovered service", targeted: add(func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(f.uncovered, "any") }),
			result: []func(*requirementFixture) storage.ServiceRequirement{func(f *requirementFixture) storage.ServiceRequirement {
				return f.requirement(f.uncovered, "any")
			}},
			wantMessage: "service_requirements reference services not covered by any permission set",
		},
		{
			name:    "removal that a mandatory set depends on",
			prepare: func(f *requirementFixture) { declare(f, []id.ServiceID{f.slack}) },
			stored:  []func(*requirementFixture) storage.ServiceRequirement{github, slack}, targeted: remove(func(f *requirementFixture) id.ServiceID { return f.slack }),
			result:      []func(*requirementFixture) storage.ServiceRequirement{github},
			wantMessage: "permission_sets[1]: mandatory permission set",
		},
		{
			name:     "one capability shared by two services, second service missing",
			prepare:  func(f *requirementFixture) { declare(f, []id.ServiceID{f.github, f.slack}) },
			targeted: add(github), result: []func(*requirementFixture) storage.ServiceRequirement{github},
			wantMessage: "permission_sets[1]: mandatory permission set",
		},
		{
			name:    "one capability shared by two services, both present",
			prepare: func(f *requirementFixture) { declare(f, []id.ServiceID{f.github, f.slack}) },
			stored:  []func(*requirementFixture) storage.ServiceRequirement{github}, targeted: add(slack),
			result: []func(*requirementFixture) storage.ServiceRequirement{github, slack},
		},
	}
	build := func(f *requirementFixture, requirements []func(*requirementFixture) storage.ServiceRequirement) []storage.ServiceRequirement {
		var built []storage.ServiceRequirement
		for _, requirement := range requirements {
			built = append(built, requirement(f))
		}
		return built
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newRequirementFixture(t)
			f.agent.ServiceAccountLinks = nil
			if tt.prepare != nil {
				tt.prepare(f)
			}
			f.store(build(f, tt.stored)...)
			targetedErr := tt.targeted(f)
			targetedSet := f.repo.agents[f.agent.ID].ServiceRequirements

			f.store(build(f, tt.stored)...)
			desired := f.agent.Copy()
			desired.ServiceRequirements = build(f, tt.result)
			replacementErr := f.svc.Update(context.Background(), f.agent.ID, desired, UpdateInput{})

			if tt.wantMessage == "" {
				require.NoError(t, targetedErr)
				require.NoError(t, replacementErr)
				assert.True(t, slices.EqualFunc(targetedSet, f.repo.agents[f.agent.ID].ServiceRequirements, storage.ServiceRequirement.Equal))
				return
			}
			requireValidationError(t, targetedErr, tt.wantMessage)
			requireValidationError(t, replacementErr, tt.wantMessage)
			assert.True(t, slices.EqualFunc(build(f, tt.stored), targetedSet, storage.ServiceRequirement.Equal))
		})
	}

	t.Run("unknown service", func(t *testing.T) {
		f := newRequirementFixture(t)
		f.agent.ServiceAccountLinks = nil
		f.store()
		unknown := f.requirement(id.NewServiceID())
		_, err := f.add(context.Background(), unknown)
		require.ErrorIs(t, err, ports.ErrRequiredServiceNotFound)
		desired := f.agent.Copy()
		desired.ServiceRequirements = []storage.ServiceRequirement{unknown}
		require.Error(t, f.svc.Update(context.Background(), f.agent.ID, desired, UpdateInput{}))
	})

	t.Run("approved difference: an outdated scope of another requirement", func(t *testing.T) {
		f := newRequirementFixture(t)
		f.agent.ServiceAccountLinks = nil
		outdated := f.requirement(f.github, "removed-scope")
		f.store(outdated)
		desired := f.agent.Copy()
		desired.ServiceRequirements = []storage.ServiceRequirement{outdated, slack(f)}
		requireValidationError(t, f.svc.Update(context.Background(), f.agent.ID, desired, UpdateInput{}), "scope removed-scope not found in service GitHub")
		require.NoError(t, add(slack)(f))
	})
}

func TestServiceRequirementChangeAudit(t *testing.T) {
	f, ctx := newRequirementFixture(t), context.WithValue(context.Background(), agentAuditContextKey{}, "request")
	all := storage.ServiceRequirement{ServiceID: f.slack, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{}, RequireAllScopes: true}
	github, slack := f.requirement(f.github, "repo"), f.requirement(f.slack, "chat")
	previous := []storage.ServiceRequirement{github}
	for i, step := range []struct {
		change func() (*ServiceRequirementChange, error)
		after  []storage.ServiceRequirement
	}{
		{func() (*ServiceRequirementChange, error) { return f.add(ctx, slack) }, []storage.ServiceRequirement{github, slack}},
		{func() (*ServiceRequirementChange, error) { return f.replace(ctx, all) }, []storage.ServiceRequirement{github, all}},
		{func() (*ServiceRequirementChange, error) {
			return f.remove(ctx, f.github)
		}, []storage.ServiceRequirement{all}},
	} {
		previousUpdatedAt := f.repo.agents[f.agent.ID].UpdatedAt
		_, err := step.change()
		require.NoError(t, err)

		require.Len(t, f.audit.records, i+1)
		record := f.audit.records[i]
		assert.Equal(t, "agent updated", record.Message)
		assert.Equal(t, slog.LevelInfo, record.Level)
		assert.Equal(t, "request", f.audit.contexts[i].Value(agentAuditContextKey{}))
		assert.Equal(t, map[string]any{
			"event": "agents.agent.updated", "agent_id": f.agent.ID,
			"permission_sets": f.agent.PermissionSets, "previous_observed_permission_sets": f.agent.PermissionSets,
			"service_account_links": f.agent.ServiceAccountLinks, "previous_observed_service_account_links": f.agent.ServiceAccountLinks,
			"service_requirements": step.after, "previous_observed_service_requirements": previous,
			"previous_observed_updated_at": previousUpdatedAt.UTC().Format(time.RFC3339Nano),
		}, agentAuditFields(t, record))
		previous = step.after
	}

	_, err := f.replace(ctx, all)
	require.NoError(t, err)
	_, err = f.add(ctx, all)
	require.ErrorIs(t, err, ErrServiceRequirementExists)
	_, err = f.svc.ListServiceRequirements(ctx, f.agent.ID.String())
	require.NoError(t, err)
	_, err = f.svc.GetServiceRequirement(ctx, f.agent.ID.String(), f.slack.String())
	require.NoError(t, err)
	f.commitErr = storage.NewStorageError("Commit", storage.ErrorKindConnection, nil, "commit failed")
	_, err = f.remove(ctx, f.slack)
	require.ErrorIs(t, err, f.commitErr)
	assert.Len(t, f.audit.records, 3, "unchanged, rejected, read and uncommitted requests write no record")
}
