package permissionset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockPermissionSetRepository is a hand-rolled mock for testing.
type mockPermissionSetRepository struct {
	createFunc                        func(ctx context.Context, ps *storage.PermissionSet) error
	getFunc                           func(ctx context.Context, id id.PermissionSetID) (*storage.PermissionSet, error)
	getByCanonicalIDFunc              func(ctx context.Context, canonicalID string) (*storage.PermissionSet, error)
	getByIDsFunc                      func(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error)
	updateFunc                        func(ctx context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) error
	deleteFunc                        func(ctx context.Context, id id.PermissionSetID) (bool, error)
	listFunc                          func(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error)
	countAgentsReferencingFunc        func(ctx context.Context, id id.PermissionSetID) (int, error)
	countPermissionSetsForServiceFunc func(ctx context.Context, serviceID id.ServiceID) (int, error)
}

func (m *mockPermissionSetRepository) Create(ctx context.Context, ps *storage.PermissionSet) error {
	if m.createFunc != nil {
		return m.createFunc(ctx, ps)
	}
	return nil
}

func (m *mockPermissionSetRepository) Get(ctx context.Context, id id.PermissionSetID) (*storage.PermissionSet, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, id)
	}
	return nil, ports.ErrNotFound
}

func (m *mockPermissionSetRepository) GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.PermissionSet, error) {
	if m.getByCanonicalIDFunc != nil {
		return m.getByCanonicalIDFunc(ctx, canonicalID)
	}
	return nil, ports.ErrNotFound
}

func (m *mockPermissionSetRepository) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	if m.getByIDsFunc != nil {
		return m.getByIDsFunc(ctx, ids)
	}
	return []*storage.PermissionSet{}, nil
}

func (m *mockPermissionSetRepository) GetCanonicalIDs(_ context.Context, _ []id.PermissionSetID) (map[id.PermissionSetID]string, error) {
	return map[id.PermissionSetID]string{}, nil
}

func (m *mockPermissionSetRepository) Update(ctx context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) error {
	if m.updateFunc != nil {
		return m.updateFunc(ctx, ps, expected)
	}
	return nil
}

func (m *mockPermissionSetRepository) Delete(ctx context.Context, id id.PermissionSetID) (bool, error) {
	if m.deleteFunc != nil {
		return m.deleteFunc(ctx, id)
	}
	return false, nil
}

func (m *mockPermissionSetRepository) List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error) {
	if m.listFunc != nil {
		return m.listFunc(ctx, serviceID)
	}
	return []*storage.PermissionSet{}, nil
}

func (m *mockPermissionSetRepository) CountAgentsReferencingPermissionSet(ctx context.Context, id id.PermissionSetID) (int, error) {
	if m.countAgentsReferencingFunc != nil {
		return m.countAgentsReferencingFunc(ctx, id)
	}
	return 0, nil
}

func (m *mockPermissionSetRepository) CountGrantsReferencingPermissionSet(_ context.Context, _ id.PermissionSetID) (int, error) {
	return 0, nil
}

func (m *mockPermissionSetRepository) CountPermissionSetsForService(ctx context.Context, serviceID id.ServiceID) (int, error) {
	if m.countPermissionSetsForServiceFunc != nil {
		return m.countPermissionSetsForServiceFunc(ctx, serviceID)
	}
	return 0, nil
}

// stubGrantRepository is a no-op grant repository used as the second argument to
// NewPermissionSetService in tests that don't exercise grant-based deletion protection.
type stubGrantRepository struct{}

func (s *stubGrantRepository) Create(_ context.Context, _ *storage.UserGrant) error { return nil }
func (s *stubGrantRepository) Get(_ context.Context, _ id.GrantID) (*storage.UserGrant, error) {
	return nil, nil
}
func (s *stubGrantRepository) Update(_ context.Context, _ *storage.UserGrant) error { return nil }
func (s *stubGrantRepository) Delete(_ context.Context, _ id.GrantID) error         { return nil }
func (s *stubGrantRepository) ListByPrincipalAndAgent(_ context.Context, _ id.Principal, _ id.AgentID) ([]*storage.UserGrant, error) {
	return nil, nil
}
func (s *stubGrantRepository) FindByPrincipalAndAgent(_ context.Context, _ id.Principal, _ id.AgentID) (*storage.UserGrant, error) {
	return nil, nil
}
func (s *stubGrantRepository) DeleteByAgent(_ context.Context, _ id.AgentID) error { return nil }
func (s *stubGrantRepository) DeleteByPrincipalAndAgentID(_ context.Context, _ id.Principal, _ id.AgentID) (*storage.UserGrant, error) {
	return nil, ports.ErrNotFound
}
func (s *stubGrantRepository) ListByPrincipal(_ context.Context, _ id.Principal) ([]storage.UserGrant, error) {
	return nil, nil
}
func (s *stubGrantRepository) ListIncludingExpiredByPrincipal(_ context.Context, _ id.Principal) ([]storage.UserGrant, error) {
	return nil, nil
}

func (s *stubGrantRepository) CountGrantsReferencingPermissionSet(_ context.Context, _ id.PermissionSetID) (int, error) {
	return 0, nil
}
func (s *stubGrantRepository) CountActiveGrantsReferencingCapability(_ context.Context, _ id.CapabilityID) (int, error) {
	return 0, nil
}

// stubAgentReferences returns a fixed list of agents declaring any permission set.
type stubAgentReferences struct {
	agents []*storage.Agent
	err    error
}

func (s *stubAgentReferences) ListByPermissionSet(_ context.Context, _ id.PermissionSetID) ([]*storage.Agent, error) {
	return s.agents, s.err
}

func scope(serviceID id.ServiceID, requirement storage.RequirementType, scopes ...string) capabilitytest.ServiceScope {
	return capabilitytest.ServiceScope{ServiceID: serviceID, Scopes: scopes, RequirementType: requirement}
}

// unresolvedEntries returns entries for tests that never resolve capabilities.
func unresolvedEntries() []storage.CapabilityEntry {
	return []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}}
}

// TestGetByIDsCacheMiss tests that GetByIDs fetches from repo when cache misses.
func TestGetByIDsCacheMiss(t *testing.T) {
	psID := id.NewPermissionSetID()
	ps := &storage.PermissionSet{
		ID:           psID,
		Name:         "Test PS",
		Description:  "Test",
		Capabilities: unresolvedEntries(),
	}

	callCount := 0
	repo := &mockPermissionSetRepository{
		getByIDsFunc: func(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
			callCount++
			return []*storage.PermissionSet{ps}, nil
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())
	result, err := service.GetByIDs(context.Background(), []id.PermissionSetID{psID})

	require.NoError(t, err)
	require.Len(t, result, 1)
	assert.Equal(t, psID, result[0].ID)
	assert.Equal(t, 1, callCount)
}

// TestGetByIDsCacheHit tests that GetByIDs uses cache within TTL.
func TestGetByIDsCacheHit(t *testing.T) {
	psID := id.NewPermissionSetID()
	ps := &storage.PermissionSet{
		ID:           psID,
		Name:         "Test PS",
		Description:  "Test",
		Capabilities: unresolvedEntries(),
	}

	callCount := 0
	repo := &mockPermissionSetRepository{
		getByIDsFunc: func(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
			callCount++
			return []*storage.PermissionSet{ps}, nil
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())

	// First call - fetches from repo
	result1, err := service.GetByIDs(context.Background(), []id.PermissionSetID{psID})
	require.NoError(t, err)
	require.Len(t, result1, 1)
	assert.Equal(t, 1, callCount)

	// Second call immediately - should use cache
	result2, err := service.GetByIDs(context.Background(), []id.PermissionSetID{psID})
	require.NoError(t, err)
	require.Len(t, result2, 1)
	assert.Equal(t, 1, callCount) // No additional call
}

// TestGetByIDsCacheExpiry tests that cache expires after TTL.
func TestGetByIDsCacheExpiry(t *testing.T) {
	psID := id.NewPermissionSetID()
	ps := &storage.PermissionSet{
		ID:           psID,
		Name:         "Test PS",
		Description:  "Test",
		Capabilities: unresolvedEntries(),
	}

	callCount := 0
	repo := &mockPermissionSetRepository{
		getByIDsFunc: func(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
			callCount++
			return []*storage.PermissionSet{ps}, nil
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())
	defer service.Close()

	// Override cache TTL to a very short duration for testing
	service.mu.Lock()
	service.cacheTTL = 10 * time.Millisecond
	service.mu.Unlock()

	// First call - fetches from repo
	result1, err := service.GetByIDs(context.Background(), []id.PermissionSetID{psID})
	require.NoError(t, err)
	require.Len(t, result1, 1)
	assert.Equal(t, 1, callCount)

	// Wait for cache to expire
	time.Sleep(20 * time.Millisecond)

	// Second call after TTL - should fetch from repo again
	result2, err := service.GetByIDs(context.Background(), []id.PermissionSetID{psID})
	require.NoError(t, err)
	require.Len(t, result2, 1)
	assert.Equal(t, 2, callCount, "expected second repo call after cache expiry")
}

// TestValidateIDsReturnsMissingIDs tests that ValidateIDs returns errors for missing IDs.
func TestValidateIDsReturnsMissingIDs(t *testing.T) {
	psID1 := id.NewPermissionSetID()
	psID2 := id.NewPermissionSetID()
	psID3 := id.NewPermissionSetID()

	// Only return one of three
	repo := &mockPermissionSetRepository{
		getByIDsFunc: func(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
			ps := &storage.PermissionSet{
				ID:           psID1,
				Name:         "PS1",
				Description:  "Test",
				Capabilities: unresolvedEntries(),
			}
			return []*storage.PermissionSet{ps}, nil
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())
	err := service.ValidateIDs(context.Background(), []id.PermissionSetID{psID1, psID2, psID3})

	// Should error with details about missing IDs
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing")
}

// TestDeleteWithAgentReferenceReturnsConflict tests deletion protection.
func TestDeleteWithAgentReferenceReturnsConflict(t *testing.T) {
	psID := id.NewPermissionSetID()

	repo := &mockPermissionSetRepository{
		countAgentsReferencingFunc: func(ctx context.Context, id id.PermissionSetID) (int, error) {
			return 2, nil // 2 agents reference this permission set
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())
	err := service.Delete(context.Background(), psID)

	require.Error(t, err)
	// The StorageError with KindConflict - check it's a StorageError with conflict kind
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr, "expected StorageError")
	assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
	assert.Contains(t, err.Error(), "2")
}

// TestDeleteWithGrantReferenceReturnsConflict tests grant-based deletion protection.
func TestDeleteWithGrantReferenceReturnsConflict(t *testing.T) {
	psID := id.NewPermissionSetID()

	repo := &mockPermissionSetRepository{
		countAgentsReferencingFunc: func(ctx context.Context, id id.PermissionSetID) (int, error) {
			return 0, nil // No agents reference it
		},
	}

	// Grant repository that reports 1 active grant referencing the permission set.
	grantRepo := &countingGrantRepository{count: 1}

	service := NewPermissionSetService(repo, grantRepo, slog.Default())
	err := service.Delete(context.Background(), psID)

	require.Error(t, err)
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr, "expected StorageError")
	assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
	assert.Contains(t, err.Error(), "1")
}

// countingGrantRepository is a minimal UserGrantRepository stub whose
// CountGrantsReferencingPermissionSet returns a configurable count.
type countingGrantRepository struct {
	stubGrantRepository
	err   error
	count int
}

func (r *countingGrantRepository) CountGrantsReferencingPermissionSet(_ context.Context, _ id.PermissionSetID) (int, error) {
	return r.count, r.err
}

// TestCreateEmitsAuditLog tests that Create emits structured audit logs.
func TestCreateEmitsAuditLog(t *testing.T) {
	psID := id.NewPermissionSetID()
	catalog := capabilitytest.New()
	ps := &storage.PermissionSet{
		ID:           psID,
		Name:         "Test PS",
		Description:  "Test",
		Capabilities: catalog.Entries(psID, scope(id.NewServiceID(), storage.RequirementTypeOptional, "read")),
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	callCount := 0
	repo := &mockPermissionSetRepository{
		createFunc: func(ctx context.Context, input *storage.PermissionSet) error {
			callCount++
			return nil
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default()).WithCapabilities(catalog, &stubAgentReferences{})
	err := service.Create(context.Background(), ps)

	require.NoError(t, err)
	assert.Equal(t, 1, callCount)
}

// TestUpdateEmitsAuditLog tests that Update emits structured audit logs.
func TestUpdateEmitsAuditLog(t *testing.T) {
	psID := id.NewPermissionSetID()
	catalog := capabilitytest.New()
	ps := &storage.PermissionSet{
		ID:           psID,
		Name:         "Updated PS",
		Description:  "Updated",
		Capabilities: catalog.Entries(psID, scope(id.NewServiceID(), storage.RequirementTypeOptional, "write")),
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
	}

	callCount := 0
	repo := &mockPermissionSetRepository{
		getFunc: func(context.Context, id.PermissionSetID) (*storage.PermissionSet, error) {
			return ps.Copy(), nil
		},
		updateFunc: func(ctx context.Context, input *storage.PermissionSet, expected []storage.AgentReference) error {
			callCount++
			assert.Empty(t, expected)
			return nil
		},
	}

	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default()).WithCapabilities(catalog, &stubAgentReferences{})
	err := service.Update(context.Background(), ps)

	require.NoError(t, err)
	assert.Equal(t, 1, callCount)
}

// TestDeleteEmitsAuditLog tests that Delete emits structured audit logs.
func TestDeleteEmitsAuditLog(t *testing.T) {
	psID := id.NewPermissionSetID()

	callCount := 0
	repo := &mockPermissionSetRepository{
		countAgentsReferencingFunc: func(ctx context.Context, id id.PermissionSetID) (int, error) {
			return 0, nil // No agents reference it
		},
		deleteFunc: func(ctx context.Context, id id.PermissionSetID) (bool, error) {
			callCount++
			return true, nil
		},
	}

	var logs bytes.Buffer
	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	defer service.Close()
	err := service.Delete(context.Background(), psID)

	require.NoError(t, err)
	assert.Equal(t, 1, callCount)
	assert.Equal(t, 1, bytes.Count(logs.Bytes(), []byte(`"msg":"permission set deleted"`)))
	assert.Contains(t, logs.String(), `"event":"permissionset.permission_set.deleted"`)
	assert.Contains(t, logs.String(), psID.String())
}

func TestResolveIDAcceptsUUIDCanonicalAndRejectsUnknown(t *testing.T) {
	permissionSetID := id.NewPermissionSetID()
	canonicalID := "repository-read"
	repo := &mockPermissionSetRepository{getByCanonicalIDFunc: func(_ context.Context, value string) (*storage.PermissionSet, error) {
		if value == canonicalID {
			return &storage.PermissionSet{ID: permissionSetID}, nil
		}
		return nil, ports.ErrNotFound
	}}
	service := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())
	defer service.Close()
	for _, value := range []string{permissionSetID.String(), canonicalID} {
		resolved, err := service.ResolveID(context.Background(), value)
		require.NoError(t, err)
		assert.Equal(t, permissionSetID, resolved)
	}
	_, err := service.ResolveID(context.Background(), "unknown-permission-set")
	require.Error(t, err)
}

func TestDeleteLogsOnlyActualDeletionAndInvalidatesCache(t *testing.T) {
	t.Parallel()
	deleteCause := errors.New("permission set delete failed")
	referenceCause := errors.New("reference lookup failed")
	for _, tc := range []struct {
		name        string
		present     bool
		deleteErr   error
		agentCount  int
		grantCount  int
		agentErr    error
		grantErr    error
		wantRecords int
		wantCache   bool
	}{
		{name: "existing then absent", present: true, wantRecords: 1},
		{name: "absent"},
		{name: "repository failure", present: true, deleteErr: deleteCause, wantCache: true},
		{name: "agent reference conflict", present: true, agentCount: 1, wantCache: true},
		{name: "grant reference conflict", present: true, grantCount: 1, wantCache: true},
		{name: "agent reference lookup failure", present: true, agentErr: referenceCause, wantCache: true},
		{name: "grant reference lookup failure", present: true, grantErr: referenceCause, wantCache: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			psID := id.NewPermissionSetID()
			deleteCalls := 0
			present := tc.present
			repo := &mockPermissionSetRepository{
				countAgentsReferencingFunc: func(context.Context, id.PermissionSetID) (int, error) {
					return tc.agentCount, tc.agentErr
				},
				deleteFunc: func(_ context.Context, actualID id.PermissionSetID) (bool, error) {
					assert.Equal(t, psID, actualID)
					deleteCalls++
					if tc.deleteErr != nil {
						return false, tc.deleteErr
					}
					deleted := present
					present = false
					return deleted, nil
				},
			}
			var logs bytes.Buffer
			svc := NewPermissionSetService(repo, &countingGrantRepository{count: tc.grantCount, err: tc.grantErr}, slog.New(slog.NewJSONHandler(&logs, nil)))
			defer svc.Close()
			svc.mu.Lock()
			svc.cache[psID] = psCacheEntry{ps: &storage.PermissionSet{ID: psID}, expiresAt: time.Now().Add(time.Hour)}
			svc.mu.Unlock()
			err := svc.Delete(context.Background(), psID)
			if tc.wantCache {
				require.Error(t, err)
				if tc.deleteErr != nil {
					require.ErrorIs(t, err, tc.deleteErr)
				} else if tc.agentErr != nil || tc.grantErr != nil {
					require.ErrorIs(t, err, referenceCause)
				} else {
					var storageErr *storage.StorageError
					require.ErrorAs(t, err, &storageErr)
					assert.Equal(t, storage.ErrorKindConflict, storageErr.Kind)
				}
				assert.Equal(t, tc.present, present)
			} else {
				require.NoError(t, err)
				require.NoError(t, svc.Delete(context.Background(), psID))
				assert.False(t, present)
			}
			wantDeleteCalls := 0
			if tc.agentCount == 0 && tc.grantCount == 0 && tc.agentErr == nil && tc.grantErr == nil {
				wantDeleteCalls = 1
				if tc.deleteErr == nil {
					wantDeleteCalls = 2
				}
			}
			assert.Equal(t, wantDeleteCalls, deleteCalls)
			svc.mu.RLock()
			_, cached := svc.cache[psID]
			svc.mu.RUnlock()
			assert.Equal(t, tc.wantCache, cached)
			assert.Equal(t, tc.wantRecords, bytes.Count(logs.Bytes(), []byte(`"msg":"permission set deleted"`)))
		})
	}
}

type permissionSetAuditContextKey struct{}

type permissionSetAuditCapture struct {
	records  []slog.Record
	contexts []context.Context
}

func (h *permissionSetAuditCapture) Enabled(context.Context, slog.Level) bool { return true }
func (h *permissionSetAuditCapture) Handle(ctx context.Context, record slog.Record) error {
	h.records = append(h.records, record.Clone())
	h.contexts = append(h.contexts, ctx)
	return nil
}
func (h *permissionSetAuditCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *permissionSetAuditCapture) WithGroup(string) slog.Handler      { return h }

func permissionSetAuditFields(t *testing.T, record slog.Record) map[string]any {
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
	assert.NotContains(t, string(encoded), "PRIVATE_PERMISSION_SET_METADATA")
	return fields
}

func TestCreateAuditContainsOnlyDefensiveTypedCapabilities(t *testing.T) {
	catalog := capabilitytest.New()
	psID := id.NewPermissionSetID()
	ps := &storage.PermissionSet{
		ID: psID, Name: "PRIVATE_PERMISSION_SET_METADATA", Description: "PRIVATE_PERMISSION_SET_METADATA",
		Capabilities: catalog.Entries(psID,
			scope(id.NewServiceID(), storage.RequirementTypeOptional, "write", "read"),
			scope(id.NewServiceID(), storage.RequirementTypeMandatory)),
	}
	want := ps.Copy()
	capture := &permissionSetAuditCapture{}
	svc := NewPermissionSetService(&mockPermissionSetRepository{}, &stubGrantRepository{}, slog.New(capture)).WithCapabilities(catalog, &stubAgentReferences{})
	defer svc.Close()
	ctx := context.WithValue(context.Background(), permissionSetAuditContextKey{}, "operation-context")
	require.NoError(t, svc.Create(ctx, ps))
	require.Len(t, capture.records, 1)
	assert.Equal(t, "permission set created", capture.records[0].Message)
	assert.Equal(t, "operation-context", capture.contexts[0].Value(permissionSetAuditContextKey{}))
	ps.Capabilities[0].RequirementType = storage.RequirementTypeMandatory
	ps.Capabilities[1].CapabilityID = id.NewCapabilityID()
	fields := permissionSetAuditFields(t, capture.records[0])
	require.Len(t, fields, 4)
	assert.Equal(t, "permissionset.permission_set.created", fields["event"])
	assert.Equal(t, id.NewPrincipal(security.AnonymousActor), fields["operator_principal"], "a call without an operator is attributed to the anonymous actor")
	assert.Equal(t, want.ID, fields["permission_set_id"])
	assert.Equal(t, want.Capabilities, fields["capabilities"])
	assert.NotContains(t, fields, "service_scopes")
}

func TestUpdateAuditReadsRepositoryInsteadOfStaleTTLAndPreservesSnapshots(t *testing.T) {
	catalog := capabilitytest.New()
	psID := id.NewPermissionSetID()
	stale := &storage.PermissionSet{
		ID: psID, Name: "PRIVATE_PERMISSION_SET_METADATA", Description: "PRIVATE_PERMISSION_SET_METADATA",
		Capabilities: catalog.Entries(psID, scope(id.NewServiceID(), storage.RequirementTypeOptional, "stale")),
		UpdatedAt:    time.Date(2026, 10, 7, 12, 3, 4, 123456789, time.UTC),
	}
	previous := stale.Copy()
	previous.Capabilities = catalog.Entries(psID,
		scope(id.NewServiceID(), storage.RequirementTypeMandatory, "read", "write"),
		scope(id.NewServiceID(), storage.RequirementTypeOptional, "read"))
	previous.UpdatedAt = time.Date(2026, 10, 8, 12, 3, 4, 987654321, time.FixedZone("offset", 2*60*60))
	wantPrevious := previous.Copy()
	ps := previous.Copy()
	ps.Capabilities = ps.Capabilities[1:]
	ps.Capabilities[0].RequirementType = storage.RequirementTypeMandatory
	wantNew := ps.Copy()
	current := stale
	reads, writes := 0, 0
	repo := &mockPermissionSetRepository{
		getFunc: func(context.Context, id.PermissionSetID) (*storage.PermissionSet, error) {
			reads++
			return current, nil
		},
		updateFunc: func(context.Context, *storage.PermissionSet, []storage.AgentReference) error {
			writes++
			previous.Capabilities[0].RequirementType = storage.RequirementTypeOptional
			previous.Capabilities[1].CapabilityID = id.NewCapabilityID()
			previous.UpdatedAt = time.Now()
			return nil
		},
	}
	capture := &permissionSetAuditCapture{}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(capture)).WithCapabilities(catalog, &stubAgentReferences{})
	defer svc.Close()
	ctx := context.WithValue(context.Background(), permissionSetAuditContextKey{}, "operation-context")
	_, err := svc.Get(ctx, ps.ID)
	require.NoError(t, err)
	current = previous
	require.NoError(t, svc.Update(ctx, ps))
	assert.Equal(t, 2, reads, "Update must bypass the unexpired stale cache")
	assert.Equal(t, 1, writes)
	require.Len(t, capture.records, 1)
	assert.Equal(t, "permission set updated", capture.records[0].Message)
	assert.Equal(t, "operation-context", capture.contexts[0].Value(permissionSetAuditContextKey{}))
	ps.Capabilities[0].RequirementType = storage.RequirementTypeOptional
	ps.Capabilities[0].CapabilityID = id.NewCapabilityID()
	fields := permissionSetAuditFields(t, capture.records[0])
	require.Len(t, fields, 6)
	assert.Equal(t, "permissionset.permission_set.updated", fields["event"])
	assert.Equal(t, id.NewPrincipal(security.AnonymousActor), fields["operator_principal"])
	assert.Equal(t, ps.ID, fields["permission_set_id"])
	assert.Equal(t, wantNew.Capabilities, fields["capabilities"])
	assert.Equal(t, wantPrevious.Capabilities, fields["previous_observed_capabilities"])
	assert.Equal(t, wantPrevious.UpdatedAt.UTC().Format(time.RFC3339Nano), fields["previous_observed_updated_at"])
	assert.NotContains(t, fields, "service_scopes")
	assert.NotContains(t, fields, "previous_observed_service_scopes")
	svc.mu.RLock()
	_, cached := svc.cache[ps.ID]
	svc.mu.RUnlock()
	assert.False(t, cached)
}

func TestUpdateAuditsSuccessfulUnchangedDefinition(t *testing.T) {
	catalog := capabilitytest.New()
	psID := id.NewPermissionSetID()
	ps := &storage.PermissionSet{
		ID: psID, Name: "Definition", Description: "Definition",
		Capabilities: catalog.Entries(psID, scope(id.NewServiceID(), storage.RequirementTypeOptional, "read")),
	}
	writes := 0
	repo := &mockPermissionSetRepository{
		getFunc:    func(context.Context, id.PermissionSetID) (*storage.PermissionSet, error) { return ps.Copy(), nil },
		updateFunc: func(context.Context, *storage.PermissionSet, []storage.AgentReference) error { writes++; return nil },
	}
	capture := &permissionSetAuditCapture{}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(capture)).WithCapabilities(catalog, &stubAgentReferences{})
	defer svc.Close()
	require.NoError(t, svc.Update(context.Background(), ps))
	assert.Equal(t, 1, writes)
	require.Len(t, capture.records, 1)
	assert.Equal(t, "permissionset.permission_set.updated", permissionSetAuditFields(t, capture.records[0])["event"])
}

func TestFailedPermissionSetMutationsEmitNoSuccessfulAudit(t *testing.T) {
	cause := errors.New("PRIVATE_PERMISSION_SET_METADATA")
	for _, tc := range []struct {
		name, operation           string
		lookupErr, persistenceErr error
		invalid                   bool
	}{
		{name: "create validation", operation: "create", invalid: true},
		{name: "create persistence", operation: "create", persistenceErr: cause},
		{name: "update validation", operation: "update", invalid: true},
		{name: "update lookup despite cached value", operation: "update", lookupErr: cause},
		{name: "update persistence", operation: "update", persistenceErr: cause},
		{name: "delete persistence", operation: "delete", persistenceErr: cause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := capabilitytest.New()
			psID := id.NewPermissionSetID()
			ps := &storage.PermissionSet{
				ID: psID, Name: "Definition", Description: "Definition",
				Capabilities: catalog.Entries(psID, scope(id.NewServiceID(), storage.RequirementTypeOptional, "read")),
			}
			writes := 0
			repo := &mockPermissionSetRepository{
				getFunc: func(context.Context, id.PermissionSetID) (*storage.PermissionSet, error) {
					return ps.Copy(), tc.lookupErr
				},
				createFunc: func(context.Context, *storage.PermissionSet) error { writes++; return tc.persistenceErr },
				updateFunc: func(context.Context, *storage.PermissionSet, []storage.AgentReference) error {
					writes++
					return tc.persistenceErr
				},
				deleteFunc: func(context.Context, id.PermissionSetID) (bool, error) { writes++; return false, tc.persistenceErr },
			}
			capture := &permissionSetAuditCapture{}
			svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(capture)).WithCapabilities(catalog, &stubAgentReferences{})
			defer svc.Close()
			svc.mu.Lock()
			svc.cache[ps.ID] = psCacheEntry{ps: ps.Copy(), expiresAt: time.Now().Add(time.Hour)}
			svc.mu.Unlock()
			if tc.invalid {
				ps.Name = ""
			}
			var err error
			switch tc.operation {
			case "create":
				err = svc.Create(context.Background(), ps)
			case "update":
				err = svc.Update(context.Background(), ps)
			case "delete":
				err = svc.Delete(context.Background(), ps.ID)
			}
			require.Error(t, err)
			if tc.persistenceErr != nil {
				assert.Equal(t, 1, writes)
			} else {
				assert.Zero(t, writes)
			}
			assert.Empty(t, capture.records)
			svc.mu.RLock()
			_, cached := svc.cache[ps.ID]
			svc.mu.RUnlock()
			assert.True(t, cached, "failed mutation must retain the existing cache entry")
		})
	}
}

func TestDeleteAuditCarriesContextAndOperatorPrincipal(t *testing.T) {
	psID := id.NewPermissionSetID()
	present := true
	repo := &mockPermissionSetRepository{deleteFunc: func(context.Context, id.PermissionSetID) (bool, error) {
		deleted := present
		present = false
		return deleted, nil
	}}
	capture := &permissionSetAuditCapture{}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(capture))
	defer svc.Close()
	ctx := principal.WithPrincipal(context.WithValue(context.Background(), permissionSetAuditContextKey{}, "operation-context"), id.NewPrincipal("operator@example.com"))
	require.NoError(t, svc.Delete(ctx, psID))
	require.NoError(t, svc.Delete(ctx, psID))
	require.Len(t, capture.records, 1)
	assert.Equal(t, "operation-context", capture.contexts[0].Value(permissionSetAuditContextKey{}))
	fields := permissionSetAuditFields(t, capture.records[0])
	require.Len(t, fields, 3)
	assert.Equal(t, "permissionset.permission_set.deleted", fields["event"])
	assert.Equal(t, id.NewPrincipal("operator@example.com"), fields["operator_principal"])
	assert.Equal(t, psID, fields["permission_set_id"])
}

func requireStorageErrorKind(t *testing.T, err error, kind storage.ErrorKind) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
}

func TestCreateAndUpdateRejectUnknownCapability(t *testing.T) {
	catalog := capabilitytest.New()
	psID := id.NewPermissionSetID()
	known := catalog.Entries(psID, scope(id.NewServiceID(), storage.RequirementTypeMandatory, "read"))
	unknown := storage.CapabilityEntry{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}
	ps := &storage.PermissionSet{ID: psID, Name: "Set", Description: "Set", Capabilities: append(known, unknown)}
	writes := 0
	repo := &mockPermissionSetRepository{
		getFunc:    func(context.Context, id.PermissionSetID) (*storage.PermissionSet, error) { return ps.Copy(), nil },
		createFunc: func(context.Context, *storage.PermissionSet) error { writes++; return nil },
		updateFunc: func(context.Context, *storage.PermissionSet, []storage.AgentReference) error { writes++; return nil },
	}
	capture := &permissionSetAuditCapture{}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(capture)).WithCapabilities(catalog, &stubAgentReferences{})
	defer svc.Close()

	err := svc.Create(context.Background(), ps)
	requireStorageErrorKind(t, err, storage.ErrorKindValidation)
	assert.Contains(t, err.Error(), unknown.CapabilityID.String())
	err = svc.Update(context.Background(), ps)
	requireStorageErrorKind(t, err, storage.ErrorKindValidation)
	assert.Contains(t, err.Error(), unknown.CapabilityID.String())
	assert.Zero(t, writes)
	assert.Empty(t, capture.records)
}

func TestCreateAndUpdateRequireCapabilityResolver(t *testing.T) {
	ps := &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: "Set", Description: "Set", Capabilities: unresolvedEntries()}
	writes := 0
	repo := &mockPermissionSetRepository{
		getFunc:    func(context.Context, id.PermissionSetID) (*storage.PermissionSet, error) { return ps.Copy(), nil },
		createFunc: func(context.Context, *storage.PermissionSet) error { writes++; return nil },
		updateFunc: func(context.Context, *storage.PermissionSet, []storage.AgentReference) error { writes++; return nil },
	}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default())
	defer svc.Close()
	requireStorageErrorKind(t, svc.Create(context.Background(), ps), storage.ErrorKindValidation)
	requireStorageErrorKind(t, svc.Update(context.Background(), ps), storage.ErrorKindValidation)
	assert.Zero(t, writes)
}

// fr021Fixture is a set with capabilities on services A and B, plus another set covering C.
type fr021Fixture struct {
	catalog          *capabilitytest.Catalog
	set, other       *storage.PermissionSet
	alsoA            *storage.PermissionSet
	serviceA         id.ServiceID
	serviceB         id.ServiceID
	serviceC         id.ServiceID
	capA, capB, capC id.CapabilityID
}

func newFR021Fixture() fr021Fixture {
	f := fr021Fixture{catalog: capabilitytest.New(), serviceA: id.NewServiceID(), serviceB: id.NewServiceID(), serviceC: id.NewServiceID()}
	f.set = f.catalog.Set(id.NewPermissionSetID(), "Set",
		scope(f.serviceA, storage.RequirementTypeOptional, "a"),
		scope(f.serviceB, storage.RequirementTypeOptional, "b"))
	f.other = f.catalog.Set(id.NewPermissionSetID(), "Other", scope(f.serviceC, storage.RequirementTypeOptional, "c"))
	f.alsoA = f.catalog.Set(id.NewPermissionSetID(), "Also A", scope(f.serviceA, storage.RequirementTypeOptional, "a"))
	f.capA = f.catalog.ID(f.set.ID, f.serviceA)
	f.capB = f.catalog.ID(f.set.ID, f.serviceB)
	f.capC = f.catalog.ID(f.other.ID, f.serviceC)
	return f
}

func (f fr021Fixture) without(capabilityID id.CapabilityID) *storage.PermissionSet {
	updated := f.set.Copy()
	updated.Capabilities = slices.DeleteFunc(updated.Capabilities, func(entry storage.CapabilityEntry) bool { return entry.CapabilityID == capabilityID })
	return updated
}

func (f fr021Fixture) withMandatory(capabilityID id.CapabilityID) *storage.PermissionSet {
	updated := f.set.Copy()
	for i := range updated.Capabilities {
		if updated.Capabilities[i].CapabilityID == capabilityID {
			updated.Capabilities[i].RequirementType = storage.RequirementTypeMandatory
		}
	}
	return updated
}

func (f fr021Fixture) describedAs(description string) *storage.PermissionSet {
	updated := f.set.Copy()
	updated.Description = description
	return updated
}

func (f fr021Fixture) repo(writes *int, gotExpected *[]storage.AgentReference) *mockPermissionSetRepository {
	sets := map[id.PermissionSetID]*storage.PermissionSet{f.set.ID: f.set, f.other.ID: f.other, f.alsoA.ID: f.alsoA}
	return &mockPermissionSetRepository{
		getFunc: func(_ context.Context, psID id.PermissionSetID) (*storage.PermissionSet, error) {
			if set, ok := sets[psID]; ok {
				return set.Copy(), nil
			}
			return nil, ports.ErrNotFound
		},
		getByIDsFunc: func(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
			var result []*storage.PermissionSet
			for _, psID := range ids {
				if set, ok := sets[psID]; ok {
					result = append(result, set.Copy())
				}
			}
			return result, nil
		},
		updateFunc: func(_ context.Context, _ *storage.PermissionSet, expected []storage.AgentReference) error {
			*writes++
			*gotExpected = expected
			return nil
		},
	}
}

func agentDeclaring(entries ...storage.AgentPermissionSetEntry) *storage.Agent {
	return &storage.Agent{ID: id.NewAgentID(), DisplayName: "Agent", PermissionSets: entries, UpdatedAt: time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)}
}

func requires(agent *storage.Agent, services ...id.ServiceID) *storage.Agent {
	for _, serviceID := range services {
		agent.ServiceRequirements = append(agent.ServiceRequirements, storage.ServiceRequirement{ServiceID: serviceID, RequirementType: storage.RequirementTypeOptional})
	}
	return agent
}

func TestUpdateRejectsChangesThatInvalidateDeclaringAgents(t *testing.T) {
	f := newFR021Fixture()
	for _, tc := range []struct {
		name    string
		agent   *storage.Agent
		updated *storage.PermissionSet
		reason  string
	}{
		{
			name:   "drops an agent-listed capability",
			reason: "which the update removes",
			agent: agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional,
				Capabilities: []storage.CapabilityEntry{{CapabilityID: f.capA, RequirementType: storage.RequirementTypeOptional}}}),
			updated: f.without(f.capA),
		},
		{
			name:   "makes mandatory an agent-optional capability",
			reason: "which the update makes mandatory",
			agent: agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional,
				Capabilities: []storage.CapabilityEntry{{CapabilityID: f.capA, RequirementType: storage.RequirementTypeOptional}}}),
			updated: f.withMandatory(f.capA),
		},
		{
			name:   "leaves a service requirement uncovered",
			reason: "service requirements no capability covers: [" + f.serviceB.String() + "]",
			agent: requires(agentDeclaring(
				storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional},
				storage.AgentPermissionSetEntry{PermissionSetID: f.other.ID, RequirementType: storage.RequirementTypeOptional},
			), f.serviceB, f.serviceC),
			updated: f.without(f.capB),
		},
		{
			name:   "leaves a mandatory set without a capability consent can grant",
			reason: "mandatory permission set " + f.set.ID.String() + " without a capability whose services are all among its service requirements",
			agent: requires(agentDeclaring(
				storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeMandatory},
				storage.AgentPermissionSetEntry{PermissionSetID: f.alsoA.ID, RequirementType: storage.RequirementTypeOptional},
			), f.serviceA),
			updated: f.without(f.capA),
		},
		{
			name:   "leaves a mandatory service requirement to optional sets only",
			reason: "service requirements no capability covers: [" + f.serviceA.String() + "] (a mandatory service requirement needs a mandatory permission set)",
			agent: &storage.Agent{
				ID: id.NewAgentID(), ConsentGranularity: storage.ConsentGranularityCapabilities,
				PermissionSets: []storage.AgentPermissionSetEntry{
					{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeMandatory},
					{PermissionSetID: f.alsoA.ID, RequirementType: storage.RequirementTypeOptional},
				},
				ServiceRequirements: []storage.ServiceRequirement{
					{ServiceID: f.serviceA, RequirementType: storage.RequirementTypeMandatory},
					{ServiceID: f.serviceB, RequirementType: storage.RequirementTypeOptional},
				},
			},
			updated: f.without(f.capA),
		},
		{
			name:   "uncovers a requirement while another one was already uncovered",
			reason: "service requirements no capability covers: [" + f.serviceB.String() + "]",
			agent: requires(agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}),
				f.serviceB, id.MustParseServiceID("0e000000-0000-4000-8000-00000000000d")),
			updated: f.without(f.capB),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			var expected []storage.AgentReference
			capture := &permissionSetAuditCapture{}
			svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.New(capture)).
				WithCapabilities(f.catalog, &stubAgentReferences{agents: []*storage.Agent{tc.agent}})
			defer svc.Close()
			svc.mu.Lock()
			svc.cache[f.set.ID] = psCacheEntry{ps: f.set.Copy(), expiresAt: time.Now().Add(time.Hour)}
			svc.mu.Unlock()

			err := svc.Update(context.Background(), tc.updated)
			requireStorageErrorKind(t, err, storage.ErrorKindConflict)
			assert.Contains(t, err.Error(), tc.agent.ID.String())
			assert.Contains(t, err.Error(), tc.reason)
			assert.Zero(t, writes, "the repository must not be updated")
			assert.Empty(t, capture.records)
			svc.mu.RLock()
			_, cached := svc.cache[f.set.ID]
			svc.mu.RUnlock()
			assert.True(t, cached, "a rejected update must keep the cache entry")
		})
	}
}

func TestUpdateAllowsChangesThatKeepDeclaringAgentsValid(t *testing.T) {
	f := newFR021Fixture()
	for _, tc := range []struct {
		name    string
		agent   *storage.Agent
		updated *storage.PermissionSet
	}{
		{
			name: "drops a capability the agent does not list",
			agent: agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional,
				Capabilities: []storage.CapabilityEntry{{CapabilityID: f.capA, RequirementType: storage.RequirementTypeOptional}}}),
			updated: f.without(f.capB),
		},
		{
			name: "makes mandatory a capability the agent already marks mandatory",
			agent: agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional,
				Capabilities: []storage.CapabilityEntry{{CapabilityID: f.capA, RequirementType: storage.RequirementTypeMandatory}}}),
			updated: f.withMandatory(f.capA),
		},
		{
			name:    "drops a capability whose service another capability still covers",
			agent:   requires(agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}), f.serviceA),
			updated: f.without(f.capB),
		},
		{
			name: "keeps an agent whose mandatory set consent could already not grant",
			agent: requires(agentDeclaring(
				storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeMandatory},
				storage.AgentPermissionSetEntry{PermissionSetID: f.other.ID, RequirementType: storage.RequirementTypeOptional},
			), f.serviceC),
			updated: f.describedAs("Only the description changes"),
		},
		{
			name: "keeps an agent whose service requirement no capability already covered",
			agent: requires(agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional}),
				f.serviceA, id.MustParseServiceID("0e000000-0000-4000-8000-00000000000d")),
			updated: f.describedAs("Only the description changes"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			var expected []storage.AgentReference
			svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
				WithCapabilities(f.catalog, &stubAgentReferences{agents: []*storage.Agent{tc.agent}})
			defer svc.Close()
			require.NoError(t, svc.Update(context.Background(), tc.updated))
			assert.Equal(t, 1, writes)
		})
	}
}

// grantHoldingRepository reports that grants hold every capability and reference every permission set.
type grantHoldingRepository struct {
	stubGrantRepository
	calls int
}

func (r *grantHoldingRepository) CountActiveGrantsReferencingCapability(context.Context, id.CapabilityID) (int, error) {
	r.calls++
	return 3, nil
}

func (r *grantHoldingRepository) CountGrantsReferencingPermissionSet(context.Context, id.PermissionSetID) (int, error) {
	r.calls++
	return 3, nil
}

func TestUpdateAllowsDroppingCapabilityOnlyGrantsReference(t *testing.T) {
	f := newFR021Fixture()
	writes := 0
	var expected []storage.AgentReference
	grants := &grantHoldingRepository{}
	svc := NewPermissionSetService(f.repo(&writes, &expected), grants, slog.Default()).WithCapabilities(f.catalog, &stubAgentReferences{})
	defer svc.Close()
	require.NoError(t, svc.Update(context.Background(), f.without(f.capB)))
	assert.Equal(t, 1, writes)
	assert.Zero(t, grants.calls, "grant references do not block a permission-set update")
}

func TestUpdatePassesDeclaringAgentReferencesToRepository(t *testing.T) {
	f := newFR021Fixture()
	first := agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional})
	second := requires(agentDeclaring(storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeMandatory,
		Capabilities: []storage.CapabilityEntry{{CapabilityID: f.capB, RequirementType: storage.RequirementTypeMandatory}}}), f.serviceB)
	second.UpdatedAt = time.Date(2026, 12, 1, 9, 30, 0, 123, time.UTC)
	writes := 0
	var expected []storage.AgentReference
	svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
		WithCapabilities(f.catalog, &stubAgentReferences{agents: []*storage.Agent{first, second}})
	defer svc.Close()
	require.NoError(t, svc.Update(context.Background(), f.withMandatory(f.capB)))
	assert.Equal(t, 1, writes)
	assert.Equal(t, []storage.AgentReference{
		{AgentID: first.ID, UpdatedAt: first.UpdatedAt},
		{AgentID: second.ID, UpdatedAt: second.UpdatedAt},
	}, expected)
}

func TestUpdatePropagatesConcurrentAgentChangeConflict(t *testing.T) {
	f := newFR021Fixture()
	writes := 0
	var expected []storage.AgentReference
	repo := f.repo(&writes, &expected)
	conflict := storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindConflict, nil, "declaring agents changed")
	repo.updateFunc = func(context.Context, *storage.PermissionSet, []storage.AgentReference) error {
		writes++
		return conflict
	}
	capture := &permissionSetAuditCapture{}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.New(capture)).WithCapabilities(f.catalog, &stubAgentReferences{})
	defer svc.Close()
	err := svc.Update(context.Background(), f.without(f.capB))
	requireStorageErrorKind(t, err, storage.ErrorKindConflict)
	assert.Equal(t, 1, writes)
	assert.Empty(t, capture.records)
}

func TestUpdateFailsWhenDeclaringAgentsCannotBeListed(t *testing.T) {
	f := newFR021Fixture()
	cause := errors.New("agent lookup failed")
	writes := 0
	var expected []storage.AgentReference
	svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
		WithCapabilities(f.catalog, &stubAgentReferences{err: cause})
	defer svc.Close()
	require.ErrorIs(t, svc.Update(context.Background(), f.without(f.capB)), cause)
	assert.Zero(t, writes)
}

// refusingLock refuses every caller without running it, so an update that returns
// errLockRefused and writes nothing did its checks and its write inside the lock.
type refusingLock struct{}

var errLockRefused = errors.New("capability model write lock refused")

func (refusingLock) WithLock(context.Context, func(context.Context) error) error {
	return errLockRefused
}

// FR-024: the declaring-agent check and the write run under the capability-model write lock.
func TestUpdateRunsUnderCapabilityModelWriteLock(t *testing.T) {
	f := newFR021Fixture()
	writes := 0
	var expected []storage.AgentReference
	svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
		WithCapabilities(f.catalog, &stubAgentReferences{}).
		WithWriteLock(refusingLock{})
	defer svc.Close()

	require.ErrorIs(t, svc.Update(context.Background(), f.without(f.capB)), errLockRefused)
	assert.Zero(t, writes)
}

// FR-024: the coverage check reads the agent's other sets from storage. A cached copy that still
// covers the service, as another replica's update may have left it, must not hide that the
// stored set no longer does.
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
	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			f := newFR021Fixture()
			current := capabilitytest.New()
			current.Entries(f.set.ID, scope(f.serviceA, storage.RequirementTypeOptional, "a"))
			capabilityID := current.ID(f.set.ID, f.serviceA)
			stored := &definitionRepository{resolver: current}
			cached := cachedDefinitions(stored)
			before, err := cached.GetByIDs(context.Background(), []id.CapabilityID{capabilityID})
			require.NoError(t, err)
			require.Len(t, before, 1)
			// A second instance deletes this definition without invalidating the first cache.
			stored.resolver = capabilitytest.New()
			writes := 0
			var expected []storage.AgentReference
			svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
				WithCapabilities(stored, &stubAgentReferences{})
			defer svc.Close()
			candidate := f.set.Copy()
			candidate.Capabilities = []storage.CapabilityEntry{{CapabilityID: capabilityID, RequirementType: storage.RequirementTypeOptional}}
			if operation == "create" {
				candidate.ID = id.PermissionSetID{}
				err = svc.Create(context.Background(), candidate)
			} else {
				err = svc.Update(context.Background(), candidate)
			}
			requireStorageErrorKind(t, err, storage.ErrorKindValidation)
			assert.Contains(t, err.Error(), "does not exist")
			assert.Zero(t, writes)
			after, err := cached.GetByIDs(context.Background(), []id.CapabilityID{capabilityID})
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}

type omittingDefinitions struct {
	capability.Resolver
	omit id.CapabilityID
}

func (r omittingDefinitions) GetByIDs(ctx context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	defs, err := r.Resolver.GetByIDs(ctx, ids)
	return slices.DeleteFunc(defs, func(definition storage.Capability) bool { return definition.ID == r.omit }), err
}

func TestUpdateRejectsMissingDefinitionsInOtherDeclaredSets(t *testing.T) {
	f := newFR021Fixture()
	stored := &definitionRepository{resolver: f.catalog}
	cached := cachedDefinitions(stored)
	before, err := cached.GetByIDs(context.Background(), []id.CapabilityID{f.capC})
	require.NoError(t, err)
	require.Len(t, before, 1)
	stored.resolver = omittingDefinitions{Resolver: f.catalog, omit: f.capC}
	agent := requires(agentDeclaring(
		storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional},
		storage.AgentPermissionSetEntry{PermissionSetID: f.other.ID, RequirementType: storage.RequirementTypeOptional},
	), f.serviceA)
	writes := 0
	var expected []storage.AgentReference
	svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
		WithCapabilities(stored, &stubAgentReferences{agents: []*storage.Agent{agent}})
	defer svc.Close()
	err = svc.Update(context.Background(), f.describedAs("Changed"))
	requireStorageErrorKind(t, err, storage.ErrorKindValidation)
	assert.Contains(t, err.Error(), f.capC.String()+" does not exist")
	assert.Zero(t, writes)
	after, err := cached.GetByIDs(context.Background(), []id.CapabilityID{f.capC})
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestUpdateRejectsMissingOtherDeclaredSetBeforeDerivingCoverage(t *testing.T) {
	f := newFR021Fixture()
	agent := requires(agentDeclaring(
		storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional},
		storage.AgentPermissionSetEntry{PermissionSetID: f.other.ID, RequirementType: storage.RequirementTypeOptional},
	), f.serviceA)
	writes := 0
	var expected []storage.AgentReference
	repo := f.repo(&writes, &expected)
	repo.getByIDsFunc = func(context.Context, []id.PermissionSetID) ([]*storage.PermissionSet, error) {
		return nil, nil
	}
	svc := NewPermissionSetService(repo, &stubGrantRepository{}, slog.Default()).
		WithCapabilities(f.catalog, &stubAgentReferences{agents: []*storage.Agent{agent}})
	defer svc.Close()
	err := svc.Update(context.Background(), f.describedAs("Changed"))
	requireStorageErrorKind(t, err, storage.ErrorKindValidation)
	assert.Contains(t, err.Error(), f.other.ID.String()+" does not exist")
	assert.Zero(t, writes)
}

func TestUpdateChecksCoverageAgainstStoredSetsNotTheCache(t *testing.T) {
	f := newFR021Fixture()
	staleOther := f.catalog.Set(f.other.ID, "Other",
		scope(f.serviceC, storage.RequirementTypeOptional, "c"),
		scope(f.serviceB, storage.RequirementTypeOptional, "b"))
	agent := requires(agentDeclaring(
		storage.AgentPermissionSetEntry{PermissionSetID: f.set.ID, RequirementType: storage.RequirementTypeOptional},
		storage.AgentPermissionSetEntry{PermissionSetID: f.other.ID, RequirementType: storage.RequirementTypeOptional},
	), f.serviceB)
	writes := 0
	var expected []storage.AgentReference
	svc := NewPermissionSetService(f.repo(&writes, &expected), &stubGrantRepository{}, slog.Default()).
		WithCapabilities(f.catalog, &stubAgentReferences{agents: []*storage.Agent{agent}})
	defer svc.Close()
	svc.mu.Lock()
	svc.cache[f.other.ID] = psCacheEntry{ps: staleOther, expiresAt: time.Now().Add(time.Hour)}
	svc.mu.Unlock()

	err := svc.Update(context.Background(), f.without(f.capB))
	requireStorageErrorKind(t, err, storage.ErrorKindConflict)
	assert.Contains(t, err.Error(), f.serviceB.String())
	assert.Zero(t, writes)
}
