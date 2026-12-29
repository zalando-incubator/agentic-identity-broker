package agents

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
}

func (r *requirementServices) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if entity, ok := r.entities[serviceID]; ok {
		return entity, nil
	}
	return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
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

// WithLockedServiceRequirements stores the write in the agent repository of the fixture.
func (f *requirementFixture) WithLockedServiceRequirements(ctx context.Context, agentID id.AgentID,
	change func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error)) error {
	current, err := f.repo.Get(ctx, agentID)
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
	f.sets = &failingSets{capabilitySets: capabilitySets{f.set: f.catalog.Set(f.set, "Work",
		capabilitytest.ServiceScope{ServiceID: f.github}, capabilitytest.ServiceScope{ServiceID: f.slack}, capabilitytest.ServiceScope{ServiceID: f.jira})}}
	logger := slog.New(requirementAudit{f.audit, f})
	validator := thirdparty.NewThirdpartyOAuth2ProviderService(f.services, unusedEncryption{}, unusedBranchKeys{}, nil, false, slog.New(slog.DiscardHandler))
	f.svc = NewService(f.repo, validator, logger, true, f.sets).WithCapabilities(f.catalog).
		WithServiceRequirements(f).WithWriteLock(requirementWriteLock{f})

	created := time.Now().UTC().Add(-time.Hour)
	f.agent = &storage.Agent{
		ID: id.NewAgentID(), DisplayName: "Release bot", Description: "PRIVATE_AGENT_METADATA", ClientID: ptr.To(id.ClientID("release-bot")),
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

	requirements, err := f.svc.ListServiceRequirements(ctx, f.agent.ID)
	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{slack, github}, requirements)

	requirement, err := f.svc.GetServiceRequirement(ctx, f.agent.ID, f.github)
	require.NoError(t, err)
	assert.Equal(t, github, *requirement)

	_, err = f.svc.GetServiceRequirement(ctx, f.agent.ID, f.jira)
	require.ErrorIs(t, err, ErrServiceRequirementNotFound)
	requireErrorKind(t, err, storage.ErrorKindNotFound)

	_, err = f.svc.ListServiceRequirements(ctx, id.NewAgentID())
	require.ErrorIs(t, err, ports.ErrNotFound)
	_, err = f.svc.GetServiceRequirement(ctx, id.NewAgentID(), f.github)
	require.ErrorIs(t, err, ports.ErrNotFound)
	f.assertUntouched(t)
	assert.Empty(t, f.steps, "reads take no lock")
}

func requireErrorKind(t *testing.T, err error, kind storage.ErrorKind) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
}

func TestAddServiceRequirement(t *testing.T) {
	f := newRequirementFixture(t)
	added := f.requirement(f.slack, "chat")
	stored := []storage.ServiceRequirement{f.requirement(f.github, "repo"), added}

	change, err := f.svc.AddServiceRequirement(context.Background(), f.agent.ID, added)

	require.NoError(t, err)
	assert.Equal(t, &ServiceRequirementChange{Requirement: added, Requirements: stored, Outcome: ServiceRequirementAdded}, change)
	got := f.repo.agents[f.agent.ID]
	assert.Equal(t, stored, got.ServiceRequirements)
	assert.True(t, got.UpdatedAt.After(f.agent.UpdatedAt))
	assert.Equal(t, time.UTC, got.UpdatedAt.Location())
	assert.Equal(t, auditedSteps, f.steps)
}

func TestAddServiceRequirement_FirstRequirementStoresAbsentScopesAsEmptyList(t *testing.T) {
	f := newRequirementFixture(t)
	f.store()

	change, err := f.svc.AddServiceRequirement(context.Background(), f.agent.ID,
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
			name: "unknown service", wantKind: storage.ErrorKindNotFound, wantErr: ports.ErrRequiredServiceNotFound,
			requirement: func(f *requirementFixture) storage.ServiceRequirement { return f.requirement(id.NewServiceID()) },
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

			change, err := f.svc.AddServiceRequirement(context.Background(), f.agent.ID, tt.requirement(f))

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

	t.Run("unknown agent", func(t *testing.T) {
		f := newRequirementFixture(t)
		_, err := f.svc.AddServiceRequirement(context.Background(), id.NewAgentID(), f.requirement(f.slack, "chat"))
		require.ErrorIs(t, err, ports.ErrNotFound)
		require.NotErrorIs(t, err, ports.ErrRequiredServiceNotFound)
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

	change, err := f.svc.AddServiceRequirement(context.Background(), f.agent.ID, f.requirement(f.slack, "chat"))

	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{outdated, f.requirement(f.slack, "chat")}, change.Requirements)
}

func TestChangeServiceRequirement_WriteLockFailure(t *testing.T) {
	f := newRequirementFixture(t)
	refused := errors.New("lock refused")
	f.svc.WithWriteLock(failingWriteLock{refused})
	_, err := f.svc.AddServiceRequirement(context.Background(), f.agent.ID, f.requirement(f.slack, "chat"))
	require.ErrorIs(t, err, refused)
	f.assertUntouched(t)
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

			change, err := f.svc.SetServiceRequirement(context.Background(), f.agent.ID, tt.requirement(f))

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

			change, err := f.svc.SetServiceRequirement(context.Background(), f.agent.ID, sent)

			require.NoError(t, err)
			assert.Equal(t, &ServiceRequirementChange{Requirement: stored, Requirements: []storage.ServiceRequirement{stored}, Outcome: ServiceRequirementUnchanged}, change)
			f.assertUntouched(t)
		})
	}
}

func TestSetServiceRequirement_Rejections(t *testing.T) {
	f := newRequirementFixture(t)
	outdated := f.requirement(f.github, "removed-scope")
	f.store(outdated)

	_, err := f.svc.SetServiceRequirement(context.Background(), f.agent.ID, outdated)
	requireValidationError(t, err, "scope removed-scope not found in service GitHub")
	_, err = f.svc.SetServiceRequirement(context.Background(), f.agent.ID, f.requirement(f.uncovered, "any"))
	requireValidationError(t, err, "not covered by any permission set")
	_, err = f.svc.SetServiceRequirement(context.Background(), f.agent.ID, f.requirement(id.NewServiceID()))
	require.ErrorIs(t, err, ports.ErrRequiredServiceNotFound)
	_, err = f.svc.SetServiceRequirement(context.Background(), id.NewAgentID(), f.requirement(f.github))
	require.ErrorIs(t, err, ports.ErrNotFound)
	f.assertUntouched(t)
}

func TestRemoveServiceRequirement(t *testing.T) {
	f := newRequirementFixture(t)
	// The scopes of the removed requirement are outdated.
	slack, github, jira := f.requirement(f.slack, "chat"), f.requirement(f.github, "removed-scope"), f.requirement(f.jira, "read")
	f.store(slack, github, jira)

	change, err := f.svc.RemoveServiceRequirement(context.Background(), f.agent.ID, f.github)

	require.NoError(t, err)
	assert.Equal(t, &ServiceRequirementChange{Requirement: github, Requirements: []storage.ServiceRequirement{slack, jira}, Outcome: ServiceRequirementRemoved}, change)
	got := f.repo.agents[f.agent.ID]
	assert.Equal(t, []storage.ServiceRequirement{slack, jira}, got.ServiceRequirements)
	assert.True(t, got.UpdatedAt.After(f.agent.UpdatedAt))
	assert.Equal(t, auditedSteps, f.steps)
}

func TestRemoveServiceRequirement_Last(t *testing.T) {
	f := newRequirementFixture(t)

	change, err := f.svc.RemoveServiceRequirement(context.Background(), f.agent.ID, f.github)

	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceRequirement{}, change.Requirements)
	assert.Empty(t, f.repo.agents[f.agent.ID].ServiceRequirements)

	_, err = f.svc.RemoveServiceRequirement(context.Background(), f.agent.ID, f.github)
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

	_, err := f.svc.RemoveServiceRequirement(context.Background(), f.agent.ID, f.slack)
	requireValidationError(t, err, "permission_sets[1]: mandatory permission set "+slackOnly.String()+" has no capability")
	_, err = f.svc.RemoveServiceRequirement(context.Background(), f.agent.ID, f.jira)
	require.ErrorIs(t, err, ErrServiceRequirementNotFound)
	_, err = f.svc.RemoveServiceRequirement(context.Background(), id.NewAgentID(), f.github)
	require.ErrorIs(t, err, ports.ErrNotFound)
	f.assertUntouched(t)
}
