package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type linkAccountRepository struct {
	get func(context.Context, id.ServiceID, id.ServiceAccountID) (*model.ServiceAccount, error)
}

var _ ServiceAccountReader = (*linkAccountRepository)(nil)

func (r *linkAccountRepository) Get(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
	return r.get(ctx, serviceID, accountID)
}

func TestWritesRejectInvalidServiceAccountLinks(t *testing.T) {
	for _, operation := range agentWriteOperations {
		for _, failure := range []string{"missing repository", "missing account", "wrong service", "wrong account", "nil account", "read failure"} {
			t.Run(operation+"/"+failure, func(t *testing.T) {
				repo := newMockAgentRepo()
				existing := desiredAgent()
				existing.ID = id.NewAgentID()
				repo.agents[existing.ID] = existing.Copy()
				before := existing.Copy()
				candidate := existing.Copy()
				serviceID, accountID := id.NewServiceID(), id.NewServiceAccountID()
				candidate.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceID: accountID}
				var logs bytes.Buffer
				svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), true, nil)
				cause := errors.New("account repository unavailable")
				reads := 0
				if failure != "missing repository" {
					svc.serviceAccounts = &linkAccountRepository{get: func(_ context.Context, gotService id.ServiceID, gotAccount id.ServiceAccountID) (*model.ServiceAccount, error) {
						reads++
						assert.Equal(t, serviceID, gotService)
						assert.Equal(t, accountID, gotAccount)
						switch failure {
						case "missing account":
							return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "account not found")
						case "wrong service":
							return &model.ServiceAccount{ID: accountID, ServiceID: id.NewServiceID()}, nil
						case "wrong account":
							return &model.ServiceAccount{ID: id.NewServiceAccountID(), ServiceID: serviceID}, nil
						case "nil account":
							return nil, nil
						default:
							return nil, cause
						}
					}}
				}
				_, err := writeAgent(t, svc, repo, existing, candidate, operation)
				assert.Equal(t, before, repo.agents[existing.ID])
				assert.Len(t, repo.agents, 1)
				assert.Empty(t, logs.String())
				if failure != "missing repository" {
					assert.Equal(t, 1, reads)
				}
				require.Error(t, err, "invalid links must fail closed before persistence")
				switch failure {
				case "missing account", "wrong service", "wrong account", "nil account":
					requireValidationError(t, err, "service account "+accountID.String()+" is not an account of service "+serviceID.String())
				case "read failure":
					assert.ErrorIs(t, err, cause)
				}
			})
		}
	}
}

func TestWritesServiceAccountLinksDoNotValidateSavedGrantsOrCeilings(t *testing.T) {
	for _, operation := range agentWriteOperations {
		t.Run(operation, func(t *testing.T) {
			repo := newMockAgentRepo()
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			repo.agents[existing.ID] = existing.Copy()
			candidate := existing.Copy()
			serviceID, accountID := id.NewServiceID(), id.NewServiceAccountID()
			candidate.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceID: accountID}
			locked, reads := false, 0
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), true, nil)
			svc.WithWriteLock(beforeLock{commit: func() { locked = true }})
			svc.WithServiceAccounts(&linkAccountRepository{get: func(_ context.Context, gotService id.ServiceID, gotAccount id.ServiceAccountID) (*model.ServiceAccount, error) {
				assert.True(t, locked, "account ownership must be read under the agent write lock")
				assert.Equal(t, serviceID, gotService)
				assert.Equal(t, accountID, gotAccount)
				reads++
				// Link writes check ownership only, not kind or grant ceiling eligibility.
				return &model.ServiceAccount{ID: accountID, ServiceID: serviceID, Kind: "future-kind"}, nil
			}})
			_, err := writeAgent(t, svc, repo, existing, candidate, operation)
			require.NoError(t, err)
			assert.Equal(t, 1, reads)
			linked := 0
			for _, stored := range repo.agents {
				if maps.Equal(candidate.ServiceAccountLinks, stored.ServiceAccountLinks) {
					linked++
				}
			}
			assert.Equal(t, 1, linked)
		})
	}
}

func TestUpdateServiceAccountLinksReplacesDesiredState(t *testing.T) {
	serviceA, serviceB := id.NewServiceID(), id.NewServiceID()
	accountA, accountB := id.NewServiceAccountID(), id.NewServiceAccountID()
	for _, tc := range []struct {
		name  string
		links map[id.ServiceID]id.ServiceAccountID
	}{
		{"replace", map[id.ServiceID]id.ServiceAccountID{serviceB: accountB}},
		{"nil clears", nil},
		{"empty clears", map[id.ServiceID]id.ServiceAccountID{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceA: accountA}
			repo.agents[existing.ID] = existing.Copy()
			desired := existing.Copy()
			desired.ServiceAccountLinks = tc.links
			var logs bytes.Buffer
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.NewJSONHandler(&logs, nil)), true, nil)
			svc.serviceAccounts = &linkAccountRepository{get: func(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
				assert.Equal(t, serviceB, serviceID)
				assert.Equal(t, accountB, accountID)
				return &model.ServiceAccount{ID: accountID, ServiceID: serviceID}, nil
			}}
			if len(tc.links) == 0 {
				svc.WithServiceAccounts(nil)
			}
			require.NoError(t, svc.Update(context.Background(), existing.ID, desired, UpdateInput{}))
			assert.True(t, maps.Equal(tc.links, repo.agents[existing.ID].ServiceAccountLinks))
			var fields map[string]any
			require.NoError(t, json.Unmarshal(logs.Bytes(), &fields))
			assert.Equal(t, "agents.agent.updated", fields["event"])
			assert.Contains(t, fields, "service_account_links")
			if len(tc.links) == 0 {
				assert.Empty(t, fields["service_account_links"])
			} else {
				assert.Equal(t, map[string]any{serviceB.String(): accountB.String()}, fields["service_account_links"])
			}
			assert.Equal(t, map[string]any{serviceA.String(): accountA.String()}, fields["previous_observed_service_account_links"])
		})
	}
}

// --- hand-rolled mocks (domain convention) ---

type mockAgentRepo struct {
	ports.AgentRepository
	agents map[id.AgentID]*storage.Agent

	createFn           func(ctx context.Context, agent *storage.Agent) error
	getFn              func(ctx context.Context, id id.AgentID) (*storage.Agent, error)
	updateFn           func(ctx context.Context, agent *storage.Agent) error
	deleteFn           func(ctx context.Context, id id.AgentID) (bool, error)
	listFn             func(ctx context.Context) ([]*storage.Agent, error)
	listByExternalIDFn func(ctx context.Context, externalID id.ExternalID) ([]*storage.Agent, error)
	getByClientIDFn    func(ctx context.Context, clientID id.ClientID) (*storage.Agent, error)
	existsOtherFn      func(ctx context.Context, clientID id.ClientID, excludeAgentID *id.AgentID) (bool, error)
	getByClientURIFn   func(ctx context.Context, uri string) (*storage.Agent, error)
}

func newMockAgentRepo() *mockAgentRepo {
	return &mockAgentRepo{agents: make(map[id.AgentID]*storage.Agent)}
}

func (m *mockAgentRepo) Create(ctx context.Context, agent *storage.Agent) error {
	if m.createFn != nil {
		return m.createFn(ctx, agent)
	}
	m.agents[agent.ID] = agent
	return nil
}

func (m *mockAgentRepo) Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	if m.getFn != nil {
		return m.getFn(ctx, agentID)
	}
	a, ok := m.agents[agentID]
	if !ok {
		return nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
	}
	return a.Copy(), nil
}

func (m *mockAgentRepo) Update(ctx context.Context, agent *storage.Agent) error {
	if m.updateFn != nil {
		return m.updateFn(ctx, agent)
	}
	m.agents[agent.ID] = agent
	return nil
}

func (m *mockAgentRepo) Delete(ctx context.Context, agentID id.AgentID) (bool, error) {
	if m.deleteFn != nil {
		return m.deleteFn(ctx, agentID)
	}
	_, exists := m.agents[agentID]
	delete(m.agents, agentID)
	return exists, nil
}

func (m *mockAgentRepo) List(ctx context.Context) ([]*storage.Agent, error) {
	if m.listFn != nil {
		return m.listFn(ctx)
	}
	return nil, nil
}

func (m *mockAgentRepo) GetByExternalID(ctx context.Context, externalID id.ExternalID) (*storage.Agent, error) {
	if m.listByExternalIDFn != nil {
		matches, err := m.listByExternalIDFn(ctx, externalID)
		if err != nil {
			return nil, err
		}
		if len(matches) > 1 {
			return nil, storage.NewStorageError("GetByExternalID", storage.ErrorKindUnknown, nil, "invalid mock response")
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
	}
	return nil, storage.NewStorageError("GetByExternalID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
}

func (m *mockAgentRepo) GetByClientID(ctx context.Context, clientID id.ClientID) (*storage.Agent, error) {
	if m.getByClientIDFn != nil {
		return m.getByClientIDFn(ctx, clientID)
	}
	for _, a := range m.agents {
		if a.ClientID != nil && *a.ClientID == clientID {
			return a.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("GetByClientID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
}

func (m *mockAgentRepo) ExistsOtherWithClientID(ctx context.Context, clientID id.ClientID, excludeAgentID *id.AgentID) (bool, error) {
	if m.existsOtherFn != nil {
		return m.existsOtherFn(ctx, clientID, excludeAgentID)
	}
	for _, a := range m.agents {
		if a.ClientID != nil && *a.ClientID == clientID {
			if excludeAgentID == nil || a.ID != *excludeAgentID {
				return true, nil
			}
		}
	}
	return false, nil
}

func (m *mockAgentRepo) GetByClientURI(ctx context.Context, uri string) (*storage.Agent, error) {
	if m.getByClientURIFn != nil {
		return m.getByClientURIFn(ctx, uri)
	}
	return nil, storage.NewStorageError("GetByClientURI", storage.ErrorKindNotFound, ports.ErrNotFound, "not found")
}

func (m *mockAgentRepo) GetByCanonicalID(_ context.Context, canonicalID string) (*storage.Agent, error) {
	for _, agent := range m.agents {
		if agent.CanonicalID != nil && *agent.CanonicalID == canonicalID {
			return agent.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("GetByCanonicalID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
}

type mockServiceReqValidator struct {
	err error
}

func (m *mockServiceReqValidator) ValidateServiceRequirements(_ context.Context, _ []storage.ServiceRequirement) error {
	return m.err
}

func newTestService(repo ports.AgentRepository, multiAgent bool) *Service {
	return NewService(repo, &mockServiceReqValidator{}, slog.Default(), multiAgent, nil)
}

func testPermissionSets() []storage.AgentPermissionSetEntry {
	return []storage.AgentPermissionSetEntry{{
		PermissionSetID: id.NewPermissionSetID(),
		RequirementType: storage.RequirementTypeOptional,
	}}
}

// --- Create tests ---

func TestCreate_NilClientIDRemainsNil(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	agent := &storage.Agent{
		DisplayName: "Test Agent",
		Description: "A test agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: id.NewPermissionSetID(),
			RequirementType: storage.RequirementTypeOptional,
		}},
	}

	err := svc.Create(context.Background(), agent)
	require.NoError(t, err)

	assert.False(t, agent.ID.IsZero(), "ID should be generated")
	assert.Nil(t, agent.ClientID, "client_id should remain nil when not provided")
}

func TestCreate_UsesProvidedClientID(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	agent := &storage.Agent{
		ClientID:       ptr.To(id.ClientID("my-custom-client")),
		DisplayName:    "Test Agent",
		Description:    "A test agent",
		PermissionSets: testPermissionSets(),
	}

	err := svc.Create(context.Background(), agent)
	require.NoError(t, err)
	assert.Equal(t, ptr.To(id.ClientID("my-custom-client")), agent.ClientID)
}

func TestCreate_EnforcesUniquenessWhenMultiAgentDisabled(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	existing := &storage.Agent{
		ID:          id.NewAgentID(),
		ClientID:    ptr.To(id.ClientID("taken-client")),
		DisplayName: "Existing",
		Description: "Already here",
	}
	repo.agents[existing.ID] = existing

	agent := &storage.Agent{
		ClientID:       ptr.To(id.ClientID("taken-client")),
		DisplayName:    "New Agent",
		Description:    "Wants same client_id",
		PermissionSets: testPermissionSets(),
	}

	err := svc.Create(context.Background(), agent)
	require.Error(t, err)

	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
}

func TestCreate_SkipsUniquenessWhenClientIDIsOmitted(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	// No client_id provided → client_id remains nil → uniqueness check skipped
	agent := &storage.Agent{
		DisplayName:    "Agent Without Client ID",
		Description:    "Nil client_id",
		PermissionSets: testPermissionSets(),
	}

	err := svc.Create(context.Background(), agent)
	require.NoError(t, err)
}

func TestCreate_AllowsDuplicatesWhenMultiAgentEnabled(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, true)

	existing := &storage.Agent{
		ID:          id.NewAgentID(),
		ClientID:    ptr.To(id.ClientID("shared-client")),
		DisplayName: "Agent A",
		Description: "First agent",
	}
	repo.agents[existing.ID] = existing

	agent := &storage.Agent{
		ClientID:       ptr.To(id.ClientID("shared-client")),
		DisplayName:    "Agent B",
		Description:    "Second agent, same client_id",
		PermissionSets: testPermissionSets(),
	}

	err := svc.Create(context.Background(), agent)
	require.NoError(t, err)
}

// --- Update tests ---

func TestUpdate_PreservesExistingClientID(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, true)

	agentID := id.NewAgentID()
	existing := &storage.Agent{
		ID:          agentID,
		ClientID:    ptr.To(id.ClientID("original-client")),
		DisplayName: "Original",
		Description: "Original desc",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	repo.agents[agentID] = existing

	update := &storage.Agent{
		// ClientID intentionally empty → should preserve "original-client"
		DisplayName:    "Updated",
		Description:    "Updated desc",
		PermissionSets: testPermissionSets(),
		UpdatedAt:      time.Now().UTC(),
	}

	err := svc.Update(context.Background(), agentID, update, UpdateInput{})
	require.NoError(t, err)
	assert.Equal(t, ptr.To(id.ClientID("original-client")), update.ClientID)
	assert.Equal(t, existing.CreatedAt, update.CreatedAt, "CreatedAt should be preserved")
}

func TestUpdate_ClearsCanonicalID(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, true)
	agentID := id.NewAgentID()
	canonicalID := "research-agent"
	repo.agents[agentID] = &storage.Agent{
		ID:          agentID,
		CanonicalID: &canonicalID,
		DisplayName: "Original",
		Description: "Original description",
		CreatedAt:   time.Now().UTC(),
	}

	update := &storage.Agent{
		DisplayName:    "Updated",
		Description:    "Updated description",
		PermissionSets: testPermissionSets(),
		UpdatedAt:      time.Now().UTC(),
	}

	require.NoError(t, svc.Update(context.Background(), agentID, update, UpdateInput{CanonicalIDPresent: true}))
	assert.Nil(t, update.CanonicalID)
	assert.Nil(t, repo.agents[agentID].CanonicalID)
}

func TestUpdate_EnforcesUniquenessOnClientIDChange(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	agentA := &storage.Agent{
		ID:          id.NewAgentID(),
		ClientID:    ptr.To(id.ClientID("client-a")),
		DisplayName: "Agent A",
		Description: "desc",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	agentB := &storage.Agent{
		ID:          id.NewAgentID(),
		ClientID:    ptr.To(id.ClientID("client-b")),
		DisplayName: "Agent B",
		Description: "desc",
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	repo.agents[agentA.ID] = agentA
	repo.agents[agentB.ID] = agentB

	update := &storage.Agent{
		ClientID:       ptr.To(id.ClientID("client-a")), // conflicts with agentA
		DisplayName:    "Agent B Updated",
		Description:    "desc",
		PermissionSets: testPermissionSets(),
		UpdatedAt:      time.Now().UTC(),
	}

	err := svc.Update(context.Background(), agentB.ID, update, UpdateInput{})
	require.Error(t, err)

	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
}

// --- ResolveUniqueByClientID tests ---

func TestResolveUniqueByClientID_Success(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	agentID := id.NewAgentID()
	agent := &storage.Agent{
		ID:          agentID,
		ClientID:    ptr.To(id.ClientID("unique-client")),
		DisplayName: "Agent",
		Description: "desc",
	}
	repo.agents[agentID] = agent

	resolved, err := svc.ResolveUniqueByClientID(context.Background(), "unique-client")
	require.NoError(t, err)
	assert.Equal(t, agentID, resolved.ID)
}

func TestResolveUniqueByClientID_Ambiguous(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	a1 := &storage.Agent{ID: id.NewAgentID(), ClientID: ptr.To(id.ClientID("shared")), DisplayName: "A1", Description: "d"}
	a2 := &storage.Agent{ID: id.NewAgentID(), ClientID: ptr.To(id.ClientID("shared")), DisplayName: "A2", Description: "d"}
	repo.agents[a1.ID] = a1
	repo.agents[a2.ID] = a2

	// Mock GetByClientID to return first match
	repo.getByClientIDFn = func(_ context.Context, cid id.ClientID) (*storage.Agent, error) {
		return a1.Copy(), nil
	}

	_, err := svc.ResolveUniqueByClientID(context.Background(), "shared")
	require.Error(t, err)
	require.ErrorIs(t, err, ErrAmbiguousClientID)
	assert.NotContains(t, err.Error(), "shared")
}

func TestResolveUniqueByClientID_NotFound(t *testing.T) {
	repo := newMockAgentRepo()
	svc := newTestService(repo, false)

	_, err := svc.ResolveUniqueByClientID(context.Background(), "nonexistent")
	require.Error(t, err)
}

func TestResolveIDAcceptsUUIDCanonicalAndRejectsUnknown(t *testing.T) {
	repo := newMockAgentRepo()
	service := newTestService(repo, true)
	canonicalID := "research-agent"
	agent := &storage.Agent{ID: id.NewAgentID(), CanonicalID: &canonicalID, DisplayName: "Research", Description: "Research agent"}
	repo.agents[agent.ID] = agent

	for _, value := range []string{agent.ID.String(), canonicalID} {
		resolved, err := service.ResolveID(context.Background(), value)
		require.NoError(t, err)
		assert.Equal(t, agent.ID, resolved)
	}
	_, err := service.ResolveID(context.Background(), "unknown-agent")
	require.Error(t, err)
}

func TestListByExternalIDRejectsInvalidValuesBeforeStorage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   id.ExternalID
		message string
	}{
		{name: "empty", value: "", message: "1 to 255 characters"},
		{name: "too many ASCII code points", value: id.ExternalID(strings.Repeat("x", 256)), message: "1 to 255 characters"},
		{name: "too many Unicode code points", value: id.ExternalID(strings.Repeat("é", 256)), message: "1 to 255 characters"},
		{name: "invalid UTF-8", value: id.ExternalID(string([]byte{0xff})), message: "UTF-8"},
		{name: "NUL", value: "a\x00b", message: "NUL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			called := false
			repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
				called = true
				return []*storage.Agent{}, nil
			}
			agents, err := newTestService(repo, false).ListByExternalID(context.Background(), tc.value)
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)
			assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
			assert.Contains(t, storageErr.Message, tc.message)
			assert.Nil(t, agents)
			assert.False(t, called, "invalid filter must not reach storage")
		})
	}
}

func TestDeleteLogsOnlyActualDeletion(t *testing.T) {
	t.Parallel()
	deleteCause := errors.New("agent delete failed")
	for _, tc := range []struct {
		name    string
		present bool
		err     error
	}{
		{name: "existing then absent", present: true},
		{name: "absent"},
		{name: "repository failure", present: true, err: deleteCause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			agentID := id.NewAgentID()
			repo := newMockAgentRepo()
			if tc.present {
				repo.agents[agentID] = &storage.Agent{ID: agentID}
			}
			if tc.err != nil {
				repo.deleteFn = func(context.Context, id.AgentID) (bool, error) { return false, tc.err }
			}
			var logs bytes.Buffer
			svc := NewService(repo, nil, slog.New(slog.NewJSONHandler(&logs, nil)), false, nil)
			err := svc.Delete(context.Background(), agentID)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				assert.Contains(t, repo.agents, agentID)
			} else {
				require.NoError(t, err)
				require.NoError(t, svc.Delete(context.Background(), agentID))
				assert.NotContains(t, repo.agents, agentID)
			}
			wantRecords := 0
			if tc.present && tc.err == nil {
				wantRecords = 1
			}
			assert.Equal(t, wantRecords, bytes.Count(logs.Bytes(), []byte(`"msg":"agent deleted"`)))
		})
	}
}

type agentAuditContextKey struct{}

type agentAuditCapture struct {
	records  []slog.Record
	contexts []context.Context
}

func (h *agentAuditCapture) Enabled(context.Context, slog.Level) bool { return true }
func (h *agentAuditCapture) Handle(ctx context.Context, record slog.Record) error {
	h.records = append(h.records, record.Clone())
	h.contexts = append(h.contexts, ctx)
	return nil
}
func (h *agentAuditCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *agentAuditCapture) WithGroup(string) slog.Handler      { return h }

func agentAuditFields(t *testing.T, record slog.Record) map[string]any {
	t.Helper()
	fields := make(map[string]any)
	record.Attrs(func(attr slog.Attr) bool {
		fields[attr.Key] = attr.Value.Any()
		return true
	})
	assert.NotContains(t, fields, "actor", "direct domain calls must not invent an actor")
	assert.NotContains(t, fields, "trace_id", "direct domain calls must not invent a trace")
	encoded, err := json.Marshal(fields)
	require.NoError(t, err)
	for _, forbidden := range []string{"PRIVATE_AGENT_METADATA", "PRIVATE_ACCOUNT_CREDENTIAL", "PRIVATE_ACCOUNT_SUMMARY"} {
		assert.NotContains(t, string(encoded), forbidden)
	}
	return fields
}

func TestCreateAuditContainsOnlyDefensiveTypedDefinitions(t *testing.T) {
	repo := newMockAgentRepo()
	capture := &agentAuditCapture{}
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(capture), true, nil)
	ctx := context.WithValue(context.Background(), agentAuditContextKey{}, "operation-context")
	agent := &storage.Agent{
		ID: id.NewAgentID(), ClientID: ptr.To(id.ClientID("PRIVATE_AGENT_METADATA")),
		DisplayName: "PRIVATE_AGENT_METADATA", Description: "PRIVATE_AGENT_METADATA",
		GovernanceURL: ptr.To("https://PRIVATE_AGENT_METADATA.invalid/governance"),
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeMandatory},
		},
		ServiceRequirements: []storage.ServiceRequirement{
			{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"write", "read"}},
			{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeMandatory, RequireAllScopes: true},
		},
	}
	serviceID := id.NewServiceID()
	agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceID: id.NewServiceAccountID()}
	svc.WithServiceAccounts(&linkAccountRepository{get: func(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
		return &model.ServiceAccount{
			ID: accountID, ServiceID: serviceID,
			Credential: model.NewEncryptedSecret([]byte("PRIVATE_ACCOUNT_CREDENTIAL")),
			Summary:    model.CredentialSummary{Fingerprint: "PRIVATE_ACCOUNT_SUMMARY"},
		}, nil
	}})
	want := agent.Copy()
	coverRequirements(svc, agent.ServiceRequirements)
	require.NoError(t, svc.Create(ctx, agent))
	require.Len(t, capture.records, 1)
	assert.Equal(t, "agent created", capture.records[0].Message)
	assert.Equal(t, "operation-context", capture.contexts[0].Value(agentAuditContextKey{}))
	// A handler may retain the record after the caller mutates its input.
	agent.PermissionSets[0].PermissionSetID = id.NewPermissionSetID()
	agent.ServiceRequirements[0].RequiredScopes[0] = "mutated"
	agent.ServiceRequirements[1].RequireAllScopes = false
	agent.ServiceAccountLinks[serviceID] = id.NewServiceAccountID()
	fields := agentAuditFields(t, capture.records[0])
	require.Len(t, fields, 6)
	assert.Equal(t, want.ServiceAccountLinks, fields["service_account_links"])
	assert.Equal(t, "agents.agent.created", fields["event"])
	assert.Equal(t, want.ID, fields["agent_id"])
	assert.Equal(t, want.PermissionSets, fields["permission_sets"])
	assert.Equal(t, want.ServiceRequirements, fields["service_requirements"])
	assert.Equal(t, storage.ConsentGranularityServices, fields["consent_granularity"], "derived when omitted")
}

func TestUpdateAuditPreservesObservedBeforeAndNewDefinitions(t *testing.T) {
	previous := &storage.Agent{
		ID: id.NewAgentID(), DisplayName: "PRIVATE_AGENT_METADATA", Description: "PRIVATE_AGENT_METADATA",
		PermissionSets: testPermissionSets(),
		ServiceRequirements: []storage.ServiceRequirement{
			{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"read", "write"}},
		},
		UpdatedAt: time.Date(2026, 10, 8, 12, 3, 4, 123456789, time.FixedZone("offset", 2*60*60)),
	}
	serviceID := id.NewServiceID()
	previous.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceID: id.NewServiceAccountID()}
	wantPrevious := previous.Copy()
	agent := &storage.Agent{
		DisplayName: "PRIVATE_AGENT_METADATA", Description: "PRIVATE_AGENT_METADATA",
		PermissionSets: testPermissionSets(),
		ServiceRequirements: []storage.ServiceRequirement{
			{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"write"}},
			{ServiceID: id.NewServiceID(), RequirementType: storage.RequirementTypeMandatory, RequireAllScopes: true},
		},
	}
	// A mandatory service requirement needs a mandatory permission set.
	agent.PermissionSets[0].RequirementType = storage.RequirementTypeMandatory
	agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceID: id.NewServiceAccountID()}
	wantNew := agent.Copy()
	writes := 0
	repo := newMockAgentRepo()
	repo.getFn = func(context.Context, id.AgentID) (*storage.Agent, error) { return previous, nil }
	repo.updateFn = func(context.Context, *storage.Agent) error {
		writes++
		// A shared repository object can change during persistence.
		previous.PermissionSets[0].RequirementType = storage.RequirementTypeMandatory
		previous.ServiceRequirements[0].RequiredScopes[0] = "overwritten"
		previous.UpdatedAt = time.Now()
		previous.ServiceAccountLinks[serviceID] = id.NewServiceAccountID()
		return nil
	}
	capture := &agentAuditCapture{}
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(capture), true, nil)
	svc.WithServiceAccounts(&linkAccountRepository{get: func(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
		return &model.ServiceAccount{
			ID: accountID, ServiceID: serviceID,
			Credential: model.NewEncryptedSecret([]byte("PRIVATE_ACCOUNT_CREDENTIAL")),
			Summary:    model.CredentialSummary{Fingerprint: "PRIVATE_ACCOUNT_SUMMARY"},
		}, nil
	}})
	ctx := context.WithValue(context.Background(), agentAuditContextKey{}, "operation-context")
	coverRequirements(svc, agent.ServiceRequirements)
	require.NoError(t, svc.Update(ctx, previous.ID, agent, UpdateInput{}))
	assert.Equal(t, 1, writes)
	require.Len(t, capture.records, 1)
	assert.Equal(t, "agent updated", capture.records[0].Message)
	assert.Equal(t, "operation-context", capture.contexts[0].Value(agentAuditContextKey{}))
	agent.PermissionSets[0].PermissionSetID = id.NewPermissionSetID()
	agent.ServiceRequirements[0].RequiredScopes[0] = "mutated"
	agent.ServiceAccountLinks[serviceID] = id.NewServiceAccountID()
	fields := agentAuditFields(t, capture.records[0])
	require.Len(t, fields, 11)
	assert.Equal(t, wantNew.ServiceAccountLinks, fields["service_account_links"])
	assert.Equal(t, wantPrevious.ServiceAccountLinks, fields["previous_observed_service_account_links"])
	assert.Equal(t, "agents.agent.updated", fields["event"])
	assert.Equal(t, previous.ID, fields["agent_id"])
	assert.Equal(t, wantNew.PermissionSets, fields["permission_sets"])
	assert.Equal(t, wantNew.ServiceRequirements, fields["service_requirements"])
	assert.Equal(t, wantPrevious.PermissionSets, fields["previous_observed_permission_sets"])
	assert.Equal(t, wantPrevious.ServiceRequirements, fields["previous_observed_service_requirements"])
	assert.Equal(t, wantPrevious.UpdatedAt.UTC().Format(time.RFC3339Nano), fields["previous_observed_updated_at"])
	assert.Equal(t, storage.ConsentGranularityServices, fields["consent_granularity"])
	assert.Equal(t, storage.ConsentGranularity(""), fields["previous_observed_consent_granularity"])
}

func TestUpdateAuditsSuccessfulUnchangedDefinition(t *testing.T) {
	repo := newMockAgentRepo()
	agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Agent", Description: "Definition", PermissionSets: testPermissionSets()}
	repo.agents[agent.ID] = agent.Copy()
	writes := 0
	repo.updateFn = func(context.Context, *storage.Agent) error { writes++; return nil }
	capture := &agentAuditCapture{}
	svc := NewService(repo, &mockServiceReqValidator{}, slog.New(capture), true, nil)
	require.NoError(t, svc.Update(context.Background(), agent.ID, agent, UpdateInput{}))
	assert.Equal(t, 1, writes)
	require.Len(t, capture.records, 1)
	assert.Equal(t, "agents.agent.updated", agentAuditFields(t, capture.records[0])["event"])
}

func TestFailedAgentMutationsEmitNoSuccessfulAudit(t *testing.T) {
	cause := errors.New("PRIVATE_AGENT_METADATA")
	for _, tc := range []struct {
		name, operation                          string
		lookupErr, persistenceErr, validationErr error
		invalid                                  bool
	}{
		{name: "create validation", operation: "create", invalid: true},
		{name: "create requirements", operation: "create", validationErr: cause},
		{name: "create persistence", operation: "create", persistenceErr: cause},
		{name: "update lookup", operation: "update", lookupErr: cause},
		{name: "update validation", operation: "update", invalid: true},
		{name: "update requirements", operation: "update", validationErr: cause},
		{name: "update persistence", operation: "update", persistenceErr: cause},
		{name: "delete persistence", operation: "delete", persistenceErr: cause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Agent", Description: "Definition", PermissionSets: testPermissionSets()}
			repo := newMockAgentRepo()
			repo.agents[agent.ID] = agent.Copy()
			repo.getFn = func(context.Context, id.AgentID) (*storage.Agent, error) {
				return repo.agents[agent.ID], tc.lookupErr
			}
			writes := 0
			repo.createFn = func(context.Context, *storage.Agent) error { writes++; return tc.persistenceErr }
			repo.updateFn = func(context.Context, *storage.Agent) error { writes++; return tc.persistenceErr }
			repo.deleteFn = func(context.Context, id.AgentID) (bool, error) { writes++; return false, tc.persistenceErr }
			if tc.invalid {
				agent.DisplayName = ""
			}
			capture := &agentAuditCapture{}
			svc := NewService(repo, &mockServiceReqValidator{err: tc.validationErr}, slog.New(capture), true, nil)
			var err error
			switch tc.operation {
			case "create":
				err = svc.Create(context.Background(), agent)
			case "update":
				err = svc.Update(context.Background(), agent.ID, agent, UpdateInput{})
			case "delete":
				err = svc.Delete(context.Background(), agent.ID)
			}
			require.Error(t, err)
			if tc.persistenceErr != nil {
				assert.Equal(t, 1, writes)
			} else {
				assert.Zero(t, writes)
			}
			assert.Empty(t, capture.records)
		})
	}
}

func TestDeleteAuditCarriesContextAndNoInventedIdentity(t *testing.T) {
	repo := newMockAgentRepo()
	agentID := id.NewAgentID()
	repo.agents[agentID] = &storage.Agent{ID: agentID}
	capture := &agentAuditCapture{}
	svc := NewService(repo, nil, slog.New(capture), true, nil)
	ctx := context.WithValue(context.Background(), agentAuditContextKey{}, "operation-context")
	require.NoError(t, svc.Delete(ctx, agentID))
	require.NoError(t, svc.Delete(ctx, agentID))
	require.Len(t, capture.records, 1)
	assert.Equal(t, "operation-context", capture.contexts[0].Value(agentAuditContextKey{}))
	fields := agentAuditFields(t, capture.records[0])
	require.Len(t, fields, 2)
	assert.Equal(t, "agents.agent.deleted", fields["event"])
	assert.Equal(t, agentID, fields["agent_id"])
}

func TestUpdateReplacesObjectMetadata(t *testing.T) {
	stored, err := model.NewObjectMetadata(map[string]string{"tier": "gold"}, map[string]string{"note": "x"})
	require.NoError(t, err)
	for _, tc := range []struct {
		name  string
		value model.ObjectMetadata
	}{
		{"omitted becomes empty", model.ObjectMetadata{}},
		{"labels only", model.RestoreObjectMetadata(map[string]string{"tier": "silver"}, nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			existing := &storage.Agent{ID: id.NewAgentID(), DisplayName: "A", Description: "A", PermissionSets: testPermissionSets(), ObjectMetadata: stored}
			repo.agents[existing.ID] = existing
			svc := NewService(repo, &mockServiceReqValidator{}, slog.New(slog.DiscardHandler), false, nil)
			desired := &storage.Agent{DisplayName: "A", Description: "A", PermissionSets: testPermissionSets(), ObjectMetadata: tc.value}
			require.NoError(t, svc.Update(context.Background(), existing.ID, desired, UpdateInput{}))
			assert.True(t, repo.agents[existing.ID].ObjectMetadata.Equal(tc.value))
		})
	}
}

// capabilitySets resolves the sets it holds and omits the others.
type capabilitySets map[id.PermissionSetID]*storage.PermissionSet

func (c capabilitySets) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	result := []*storage.PermissionSet{}
	for _, psID := range ids {
		if set, ok := c[psID]; ok {
			result = append(result, set.Copy())
		}
	}
	return result, nil
}

// capabilityFixture is a set with a mandatory capability on service A and an optional one on
// service B.
type capabilityFixture struct {
	catalog            *capabilitytest.Catalog
	set                *storage.PermissionSet
	serviceA, serviceB id.ServiceID
	capA, capB         id.CapabilityID
}

func newCapabilityFixture() capabilityFixture {
	f := capabilityFixture{catalog: capabilitytest.New(), serviceA: id.NewServiceID(), serviceB: id.NewServiceID()}
	f.set = f.catalog.Set(id.NewPermissionSetID(), "Set",
		capabilitytest.ServiceScope{ServiceID: f.serviceA, Scopes: []string{"a"}, RequirementType: storage.RequirementTypeMandatory},
		capabilitytest.ServiceScope{ServiceID: f.serviceB, Scopes: []string{"b"}, RequirementType: storage.RequirementTypeOptional})
	f.capA = f.catalog.ID(f.set.ID, f.serviceA)
	f.capB = f.catalog.ID(f.set.ID, f.serviceB)
	return f
}

func (f capabilityFixture) service(repo ports.AgentRepository) *Service {
	return NewService(repo, &mockServiceReqValidator{}, slog.Default(), true, capabilitySets{f.set.ID: f.set}).WithCapabilities(f.catalog)
}

func (f capabilityFixture) entry(capabilities ...storage.CapabilityEntry) storage.AgentPermissionSetEntry {
	return storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional, Capabilities: capabilities}
}

func listed(capabilityID id.CapabilityID, requirement storage.RequirementType) storage.CapabilityEntry {
	return storage.CapabilityEntry{CapabilityID: capabilityID, RequirementType: requirement}
}

func requireValidationError(t *testing.T, err error, message string) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, storage.ErrorKindValidation, storageErr.Kind)
	assert.Contains(t, err.Error(), message)
}

// writeAgent applies candidate through operation against a repository that holds existing
// under the external ID "registry" unless operation creates.
func writeAgent(t *testing.T, svc *Service, repo *mockAgentRepo, existing, candidate *storage.Agent, operation string) (ReconcileOutcome, error) {
	t.Helper()
	repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
		if operation == "reconcile create" {
			return []*storage.Agent{}, nil
		}
		return []*storage.Agent{existing.Copy()}, nil
	}
	switch operation {
	case "create":
		return 0, svc.Create(context.Background(), candidate)
	case "update":
		return 0, svc.Update(context.Background(), existing.ID, candidate, UpdateInput{})
	default:
		_, outcome, err := svc.ReconcileByExternalID(context.Background(), "registry", candidate, ReconcileInput{})
		return outcome, err
	}
}

var agentWriteOperations = []string{"create", "update", "reconcile create", "reconcile update"}

func TestWritesValidateCapabilityListsAgainstPermissionSet(t *testing.T) {
	f := newCapabilityFixture()
	unknownSet := id.NewPermissionSetID()
	for _, tc := range []struct {
		name    string
		entries []storage.AgentPermissionSetEntry
		reqs    []storage.ServiceRequirement
		message string
	}{
		{name: "capability not in the set", entries: []storage.AgentPermissionSetEntry{f.entry(listed(id.NewCapabilityID(), storage.RequirementTypeMandatory))}, message: "is not in the permission set"},
		{name: "relaxes a set-mandatory capability", entries: []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeOptional))}, message: "cannot be optional"},
		{name: "relaxes one of several", entries: []storage.AgentPermissionSetEntry{f.entry(listed(f.capB, storage.RequirementTypeOptional), listed(f.capA, storage.RequirementTypeOptional))}, message: "capabilities[1]"},
		{name: "lists capabilities of an unresolved set", entries: []storage.AgentPermissionSetEntry{{PermissionSetID: unknownSet, RequirementType: storage.RequirementTypeOptional, Capabilities: []storage.CapabilityEntry{listed(f.capA, storage.RequirementTypeMandatory)}}}, message: "permission set does not exist"},
		{name: "listed capabilities leave a requirement uncovered", entries: []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory))}, reqs: []storage.ServiceRequirement{{ServiceID: f.serviceB, RequirementType: storage.RequirementTypeMandatory}}, message: "not covered by any permission set: [" + f.serviceB.String() + "]"},
	} {
		for _, operation := range agentWriteOperations {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				repo := newMockAgentRepo()
				existing := desiredAgent()
				existing.ID = id.NewAgentID()
				existing.ExternalID = ptr.To(id.ExternalID("registry"))
				existing.PermissionSets = []storage.AgentPermissionSetEntry{f.entry()}
				existing.PermissionSets[0].Capabilities = nil
				repo.agents[existing.ID] = existing.Copy()
				candidate := existing.Copy()
				if operation == "create" {
					candidate.ID = id.NewAgentID()
					candidate.ExternalID = nil
				}
				candidate.PermissionSets = tc.entries
				candidate.ServiceRequirements = tc.reqs
				_, err := writeAgent(t, f.service(repo), repo, existing, candidate, operation)
				requireValidationError(t, err, tc.message)
				assert.Equal(t, map[id.AgentID]*storage.Agent{existing.ID: existing}, repo.agents)
			})
		}
	}
}

func TestWritesAcceptCapabilityListsThatTightenTheSet(t *testing.T) {
	f := newCapabilityFixture()
	for _, tc := range []struct {
		name    string
		entries []storage.AgentPermissionSetEntry
		reqs    []storage.ServiceRequirement
	}{
		{name: "every set capability", entries: []storage.AgentPermissionSetEntry{{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}},
			reqs: []storage.ServiceRequirement{{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional}, {ServiceID: f.serviceB, RequirementType: storage.RequirementTypeOptional}}},
		{name: "subset restating mandatory", entries: []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory))},
			reqs: []storage.ServiceRequirement{{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional}}},
		{name: "makes an optional capability mandatory", entries: []storage.AgentPermissionSetEntry{f.entry(listed(f.capB, storage.RequirementTypeMandatory))},
			reqs: []storage.ServiceRequirement{{ServiceID: f.serviceB, RequirementType: storage.RequirementTypeOptional}}},
		{name: "keeps an optional capability optional", entries: []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory), listed(f.capB, storage.RequirementTypeOptional))}},
	} {
		for _, operation := range agentWriteOperations {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				repo := newMockAgentRepo()
				existing := desiredAgent()
				existing.ID = id.NewAgentID()
				existing.ExternalID = ptr.To(id.ExternalID("registry"))
				existing.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}}
				repo.agents[existing.ID] = existing.Copy()
				candidate := existing.Copy()
				candidate.DisplayName = "Changed"
				if operation == "create" {
					candidate.ID = id.NewAgentID()
					candidate.ExternalID = nil
				}
				candidate.PermissionSets = tc.entries
				candidate.ServiceRequirements = tc.reqs
				_, err := writeAgent(t, f.service(repo), repo, existing, candidate, operation)
				require.NoError(t, err)
				var stored *storage.Agent
				for _, agent := range repo.agents {
					if agent.DisplayName == "Changed" {
						stored = agent
					}
				}
				require.NotNil(t, stored)
				assert.Equal(t, tc.entries, stored.PermissionSets)
			})
		}
	}
}

func TestWritesRequireCapabilityResolverForCapabilityLists(t *testing.T) {
	f := newCapabilityFixture()
	repo := newMockAgentRepo()
	agent := desiredAgent()
	agent.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory))}
	svc := NewService(repo, &mockServiceReqValidator{}, slog.Default(), true, capabilitySets{f.set.ID: f.set})
	requireValidationError(t, svc.Create(context.Background(), agent), "capability resolvers are required")
	assert.Empty(t, repo.agents)
}

func TestWritesCoverServiceRequirementsThroughCapabilities(t *testing.T) {
	f := newCapabilityFixture()
	twoServices := f.catalog.Set(id.NewPermissionSetID(), "Two services")
	shared := id.NewCapabilityID()
	sharedDefinition := storage.Capability{ID: shared, CanonicalID: "shared", Name: "Shared", Description: "Shared",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: f.serviceA, Scopes: []string{"a"}}, {ServiceID: f.serviceB, Scopes: []string{"b"}}}}
	twoServices.Capabilities = []storage.CapabilityEntry{{CapabilityID: shared, RequirementType: storage.RequirementTypeOptional}}
	resolver := capability.NewDefinitions(append([]storage.Capability{sharedDefinition}, mapValues(f.catalog.Definitions())...))
	both := []storage.ServiceRequirement{{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional}, {ServiceID: f.serviceB, RequirementType: storage.RequirementTypeOptional}}

	repo := newMockAgentRepo()
	svc := NewService(repo, &mockServiceReqValidator{}, slog.Default(), true, capabilitySets{f.set.ID: f.set, twoServices.ID: twoServices}).WithCapabilities(definitionsResolver(resolver))
	agent := desiredAgent()
	agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: twoServices.ID, RequirementType: storage.RequirementTypeMandatory}}
	agent.ServiceRequirements = both
	require.NoError(t, svc.Create(context.Background(), agent), "one capability on two services covers both requirements")

	uncovered := desiredAgent()
	uncovered.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory))}
	uncovered.ServiceRequirements = both
	requireValidationError(t, svc.Create(context.Background(), uncovered), "not covered by any permission set: ["+f.serviceB.String()+"]")

	combined := desiredAgent()
	combined.PermissionSets = []storage.AgentPermissionSetEntry{
		f.entry(listed(f.capA, storage.RequirementTypeMandatory)),
		{PermissionSetID: twoServices.ID, RequirementType: storage.RequirementTypeOptional},
	}
	combined.ServiceRequirements = both
	require.NoError(t, svc.Create(context.Background(), combined), "another declared set covers the service the list leaves out")

	onlyA := []storage.ServiceRequirement{{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeOptional}}
	notGrantable := desiredAgent()
	notGrantable.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: twoServices.ID, RequirementType: storage.RequirementTypeOptional}}
	notGrantable.ServiceRequirements = onlyA
	requireValidationError(t, svc.Create(context.Background(), notGrantable), "not covered by any permission set: ["+f.serviceA.String()+"]")

	mandatoryNotGrantable := desiredAgent()
	mandatoryNotGrantable.PermissionSets = []storage.AgentPermissionSetEntry{
		f.entry(listed(f.capA, storage.RequirementTypeMandatory)),
		{PermissionSetID: twoServices.ID, RequirementType: storage.RequirementTypeMandatory},
	}
	mandatoryNotGrantable.ServiceRequirements = onlyA
	requireValidationError(t, svc.Create(context.Background(), mandatoryNotGrantable),
		"permission_sets[1]: mandatory permission set "+twoServices.ID.String()+" has no capability whose services are all among the service requirements")

	optionalNotGrantable := mandatoryNotGrantable.Copy()
	optionalNotGrantable.ID = id.NewAgentID()
	optionalNotGrantable.PermissionSets[1].RequirementType = storage.RequirementTypeOptional
	require.NoError(t, svc.Create(context.Background(), optionalNotGrantable), "an optional set without a grantable capability can be left out of consent")

	missingDefinition := desiredAgent()
	missingDefinition.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}}
	missingDefinition.ServiceRequirements = both
	svc = NewService(repo, &mockServiceReqValidator{}, slog.Default(), true, capabilitySets{f.set.ID: f.set}).WithCapabilities(definitionsResolver{})
	requireValidationError(t, svc.Create(context.Background(), missingDefinition), "capability "+f.capA.String()+" does not exist")
}

func cachedDefinitions(resolver capability.Resolver) *capability.Service {
	return capability.NewService(
		struct {
			ports.CapabilityGroupRepository
		}{},
		definitionRepository{resolver: resolver},
		struct {
			ports.CapabilityGrantReferenceCounter
		}{},
		struct{ capability.ServiceLookup }{},
		slog.Default(),
	)
}

type definitionRepository struct {
	ports.CapabilityRepository
	resolver capability.Resolver
}

func (r definitionRepository) GetByIDs(ctx context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	return r.resolver.GetByIDs(ctx, ids)
}

func TestWritesUseCurrentCapabilitiesDespiteAnotherInstancesCache(t *testing.T) {
	for _, operation := range agentWriteOperations {
		t.Run(operation, func(t *testing.T) {
			f := newCapabilityFixture()
			repo := newMockAgentRepo()
			current := definitionsResolver(f.catalog.Definitions())
			cached := cachedDefinitions(current)
			before, err := cached.GetByIDs(context.Background(), []id.CapabilityID{f.capA})
			require.NoError(t, err)
			require.Len(t, before, 1)
			definition := current[f.capA]
			definition.ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: f.serviceB, Scopes: []string{"b"}}}
			current[f.capA] = definition

			svc := f.service(repo).WithCapabilities(current).WithWriteLock(beforeLock{commit: func() {}})
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			repo.agents[existing.ID] = existing.Copy()
			candidate := desiredAgent()
			candidate.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(listed(f.capA, storage.RequirementTypeMandatory))}
			candidate.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeMandatory}}
			_, err = writeAgent(t, svc, repo, existing, candidate, operation)
			requireValidationError(t, err, "not covered by any permission set")
			after, err := cached.GetByIDs(context.Background(), []id.CapabilityID{f.capA})
			require.NoError(t, err)
			assert.Equal(t, before, after, "ordinary reads keep the other instance's TTL snapshot")
		})
	}
}

func TestWritesRejectMissingCapabilityDefinitions(t *testing.T) {
	for _, operation := range agentWriteOperations {
		for _, mode := range []string{"listed", "inherited", "missing set"} {
			t.Run(operation+"/"+mode, func(t *testing.T) {
				f := newCapabilityFixture()
				repo := newMockAgentRepo()
				svc := f.service(repo).WithCapabilities(definitionsResolver{})
				existing := desiredAgent()
				existing.ID = id.NewAgentID()
				repo.agents[existing.ID] = existing.Copy()
				candidate := desiredAgent()
				entry := f.entry(listed(f.capA, storage.RequirementTypeMandatory))
				if mode != "listed" {
					entry.Capabilities = nil
				}
				if mode == "missing set" {
					svc.permissionSets = capabilitySets{}
				}
				candidate.PermissionSets = []storage.AgentPermissionSetEntry{entry}
				_, err := writeAgent(t, svc, repo, existing, candidate, operation)
				requireValidationError(t, err, "does not exist")
				assert.Equal(t, existing, repo.agents[existing.ID])
			})
		}
	}
}

type definitionsResolver capability.Definitions

func (d definitionsResolver) GetByIDs(_ context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	result := []storage.Capability{}
	for _, capabilityID := range ids {
		if definition, ok := d[capabilityID]; ok {
			result = append(result, definition.Copy())
		}
	}
	return result, nil
}

func mapValues(defs capability.Definitions) []storage.Capability {
	result := make([]storage.Capability, 0, len(defs))
	for _, definition := range defs {
		result = append(result, definition)
	}
	return result
}

func TestReconcileNoOpComparesCapabilityLists(t *testing.T) {
	f := newCapabilityFixture()
	stored := []storage.CapabilityEntry{listed(f.capA, storage.RequirementTypeMandatory), listed(f.capB, storage.RequirementTypeOptional)}
	for _, tc := range []struct {
		name    string
		desired []storage.CapabilityEntry
		want    ReconcileOutcome
	}{
		{name: "identical list", desired: slices.Clone(stored), want: ReconcileUnchanged},
		{name: "tightened requirement", desired: []storage.CapabilityEntry{listed(f.capA, storage.RequirementTypeMandatory), listed(f.capB, storage.RequirementTypeMandatory)}, want: ReconcileUpdated},
		{name: "shorter list", desired: []storage.CapabilityEntry{listed(f.capA, storage.RequirementTypeMandatory)}, want: ReconcileUpdated},
		{name: "reordered list", desired: []storage.CapabilityEntry{listed(f.capB, storage.RequirementTypeOptional), listed(f.capA, storage.RequirementTypeMandatory)}, want: ReconcileUpdated},
		{name: "list removed", desired: nil, want: ReconcileUpdated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newMockAgentRepo()
			existing := desiredAgent()
			existing.ID = id.NewAgentID()
			existing.ExternalID = ptr.To(id.ExternalID("registry"))
			existing.PermissionSets = []storage.AgentPermissionSetEntry{f.entry(stored...)}
			repo.agents[existing.ID] = existing.Copy()
			updates := 0
			repo.updateFn = func(_ context.Context, agent *storage.Agent) error {
				updates++
				repo.agents[agent.ID] = agent
				return nil
			}
			candidate := existing.Copy()
			candidate.ID = id.AgentID{}
			candidate.PermissionSets[0].Capabilities = tc.desired
			outcome, err := writeAgent(t, f.service(repo), repo, existing, candidate, "reconcile update")
			require.NoError(t, err)
			assert.Equal(t, tc.want, outcome)
			if tc.want == ReconcileUnchanged {
				assert.Zero(t, updates)
				assert.Equal(t, existing, repo.agents[existing.ID])
			} else {
				assert.Equal(t, 1, updates)
				assert.Equal(t, tc.desired, repo.agents[existing.ID].PermissionSets[0].Capabilities)
			}
		})
	}
}

func TestReconcileNoOpTreatsEmptyAndAbsentListsAsDifferent(t *testing.T) {
	a := storage.AgentPermissionSetEntry{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeOptional}
	b := a
	b.Capabilities = []storage.CapabilityEntry{}
	assert.False(t, equalPermissionSetEntry(a, b))
	assert.True(t, equalPermissionSetEntry(a, a))
	assert.True(t, equalPermissionSetEntry(b, b))
}

// refusingLock refuses every caller without running it, so an operation that returns
// errLockRefused and leaves storage unchanged did all its reads and writes inside the lock.
type refusingLock struct{ calls int }

var errLockRefused = errors.New("capability model write lock refused")

func (l *refusingLock) WithLock(context.Context, func(context.Context) error) error {
	l.calls++
	return errLockRefused
}

// FR-024: agent writes check and persist under the capability-model write lock.
func TestServiceWritesRunUnderCapabilityModelWriteLock(t *testing.T) {
	repo := newMockAgentRepo()
	existing := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Existing", Description: "Existing", ExternalID: ptr.To(id.ExternalID("ops")), PermissionSets: testPermissionSets()}
	repo.agents[existing.ID] = existing.Copy()
	repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
		return []*storage.Agent{existing.Copy()}, nil
	}
	lock := &refusingLock{}
	svc := newTestService(repo, false).WithWriteLock(lock)

	created := &storage.Agent{DisplayName: "New", Description: "New", PermissionSets: testPermissionSets()}
	require.ErrorIs(t, svc.Create(context.Background(), created), errLockRefused)
	updated := &storage.Agent{DisplayName: "Changed", Description: "Changed", PermissionSets: existing.PermissionSets}
	require.ErrorIs(t, svc.Update(context.Background(), existing.ID, updated, UpdateInput{}), errLockRefused)
	_, _, err := svc.ReconcileByExternalID(context.Background(), "ops", updated, ReconcileInput{})
	require.ErrorIs(t, err, errLockRefused)

	assert.Equal(t, 3, lock.calls)
	require.Len(t, repo.agents, 1)
	assert.Equal(t, "Existing", repo.agents[existing.ID].DisplayName)
}

// beforeLock runs before each locked callback, standing in for a write that commits while the
// caller waits for the lock.
type beforeLock struct{ commit func() }

func (l beforeLock) WithLock(ctx context.Context, fn func(context.Context) error) error {
	l.commit()
	return fn(ctx)
}

// FR-024: a reconcile builds its candidate from the agent as stored once it holds the lock, so it
// keeps a canonical_id that another write committed while it waited.
func TestReconcileReadsAgentUnderCapabilityModelWriteLock(t *testing.T) {
	repo := newMockAgentRepo()
	existing := &storage.Agent{ID: id.NewAgentID(), DisplayName: "Existing", Description: "Existing", ExternalID: ptr.To(id.ExternalID("ops")), PermissionSets: testPermissionSets()}
	repo.agents[existing.ID] = existing.Copy()
	repo.listByExternalIDFn = func(context.Context, id.ExternalID) ([]*storage.Agent, error) {
		return []*storage.Agent{repo.agents[existing.ID].Copy()}, nil
	}
	svc := newTestService(repo, false).WithWriteLock(beforeLock{commit: func() {
		renamed := repo.agents[existing.ID].Copy()
		renamed.CanonicalID = ptr.To("ops-copilot")
		repo.agents[existing.ID] = renamed
	}})

	desired := &storage.Agent{DisplayName: "Changed", Description: "Existing", PermissionSets: existing.PermissionSets}
	agent, outcome, err := svc.ReconcileByExternalID(context.Background(), "ops", desired, ReconcileInput{})
	require.NoError(t, err)
	assert.Equal(t, ReconcileUpdated, outcome)
	require.NotNil(t, agent.CanonicalID)
	assert.Equal(t, "ops-copilot", *agent.CanonicalID)
	require.NotNil(t, repo.agents[existing.ID].CanonicalID)
	assert.Equal(t, "ops-copilot", *repo.agents[existing.ID].CanonicalID)
}

func TestDeriveConsentGranularity(t *testing.T) {
	listed := storage.AgentPermissionSetEntry{PermissionSetID: id.NewPermissionSetID(),
		Capabilities: []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}}}
	whole := storage.AgentPermissionSetEntry{PermissionSetID: id.NewPermissionSetID()}
	empty := storage.AgentPermissionSetEntry{PermissionSetID: id.NewPermissionSetID(), Capabilities: []storage.CapabilityEntry{}}

	assert.Equal(t, storage.ConsentGranularityServices, DeriveConsentGranularity(nil))
	assert.Equal(t, storage.ConsentGranularityServices, DeriveConsentGranularity([]storage.AgentPermissionSetEntry{whole, empty}))
	assert.Equal(t, storage.ConsentGranularityCapabilities, DeriveConsentGranularity([]storage.AgentPermissionSetEntry{whole, listed}))
}

func TestCreateAndUpdateConsentGranularity(t *testing.T) {
	listed := []storage.AgentPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), RequirementType: storage.RequirementTypeMandatory,
		Capabilities: []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeMandatory}}}}
	newAgent := func(granularity storage.ConsentGranularity, sets []storage.AgentPermissionSetEntry) *storage.Agent {
		return &storage.Agent{DisplayName: "Workspace Assistant", Description: "Calendar", PermissionSets: sets, ConsentGranularity: granularity}
	}

	t.Run("create derives an omitted value", func(t *testing.T) {
		repo := newMockAgentRepo()
		svc := newTestService(repo, true)
		agent := newAgent("", testPermissionSets())
		require.NoError(t, svc.Create(context.Background(), agent))
		assert.Equal(t, storage.ConsentGranularityServices, repo.agents[agent.ID].ConsentGranularity)
	})
	t.Run("create keeps an explicit value", func(t *testing.T) {
		repo := newMockAgentRepo()
		svc := newTestService(repo, true)
		agent := newAgent(storage.ConsentGranularityCapabilities, testPermissionSets())
		require.NoError(t, svc.Create(context.Background(), agent))
		assert.Equal(t, storage.ConsentGranularityCapabilities, repo.agents[agent.ID].ConsentGranularity)
	})
	t.Run("replace derives an omitted value again", func(t *testing.T) {
		repo := newMockAgentRepo()
		existing := newAgent(storage.ConsentGranularityCapabilities, testPermissionSets())
		existing.ID = id.NewAgentID()
		repo.agents[existing.ID] = existing.Copy()
		svc := newTestService(repo, true)
		replacement := newAgent("", testPermissionSets())
		require.NoError(t, svc.Update(context.Background(), existing.ID, replacement, UpdateInput{}))
		assert.Equal(t, storage.ConsentGranularityServices, repo.agents[existing.ID].ConsentGranularity)
	})
	t.Run("an agent with capability lists derives capabilities", func(t *testing.T) {
		agent := newAgent("", listed)
		applyConsentGranularity(agent)
		assert.Equal(t, storage.ConsentGranularityCapabilities, agent.ConsentGranularity)
	})
}
