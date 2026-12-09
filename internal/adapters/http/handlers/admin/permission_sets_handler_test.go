package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// MockPermissionSetRepository is a mock implementation of ports.PermissionSetRepository
type MockPermissionSetRepository struct {
	mock.Mock
}

func (m *MockPermissionSetRepository) Create(ctx context.Context, ps *storage.PermissionSet) error {
	args := m.Called(ctx, ps)
	return args.Error(0)
}

func (m *MockPermissionSetRepository) Get(ctx context.Context, id id.PermissionSetID) (*storage.PermissionSet, error) {
	args := m.Called(ctx, id)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.PermissionSet), args.Error(1)
}

func (m *MockPermissionSetRepository) GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.PermissionSet, error) {
	args := m.Called(ctx, canonicalID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.PermissionSet), args.Error(1)
}

func (m *MockPermissionSetRepository) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	args := m.Called(ctx, ids)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]*storage.PermissionSet), args.Error(1)
}

func (m *MockPermissionSetRepository) GetCanonicalIDs(ctx context.Context, ids []id.PermissionSetID) (map[id.PermissionSetID]string, error) {
	args := m.Called(ctx, ids)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(map[id.PermissionSetID]string), args.Error(1)
}

func (m *MockPermissionSetRepository) Update(ctx context.Context, ps *storage.PermissionSet, expected []storage.AgentReference) error {
	args := m.Called(ctx, ps, expected)
	return args.Error(0)
}

func (m *MockPermissionSetRepository) Delete(ctx context.Context, id id.PermissionSetID) (bool, error) {
	args := m.Called(ctx, id)
	return args.Bool(0), args.Error(1)
}

func (m *MockPermissionSetRepository) List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error) {
	args := m.Called(ctx, serviceID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]*storage.PermissionSet), args.Error(1)
}

func (m *MockPermissionSetRepository) CountAgentsReferencingPermissionSet(ctx context.Context, id id.PermissionSetID) (int, error) {
	args := m.Called(ctx, id)
	return args.Int(0), args.Error(1)
}

func (m *MockPermissionSetRepository) CountGrantsReferencingPermissionSet(ctx context.Context, id id.PermissionSetID) (int, error) {
	args := m.Called(ctx, id)
	return args.Int(0), args.Error(1)
}

func (m *MockPermissionSetRepository) CountPermissionSetsForService(ctx context.Context, serviceID id.ServiceID) (int, error) {
	args := m.Called(ctx, serviceID)
	return args.Int(0), args.Error(1)
}

// nopGrantRepo satisfies ports.UserGrantRepository with no-op implementations.
// Used in tests where grant-based deletion protection is not under test.
type nopGrantRepo struct {
	countGrantsReferencingFunc   func(ctx context.Context, id id.PermissionSetID) (int, error)
	countCapabilityReferenceFunc func(ctx context.Context, id id.CapabilityID) (int, error)
}

func (n *nopGrantRepo) Create(_ context.Context, _ *storage.UserGrant) error { return nil }
func (n *nopGrantRepo) Get(_ context.Context, _ id.GrantID) (*storage.UserGrant, error) {
	return nil, nil
}
func (n *nopGrantRepo) Update(_ context.Context, _ *storage.UserGrant) error { return nil }
func (n *nopGrantRepo) Delete(_ context.Context, _ id.GrantID) error         { return nil }
func (n *nopGrantRepo) ListByPrincipalAndAgent(_ context.Context, _ id.Principal, _ id.AgentID) ([]*storage.UserGrant, error) {
	return nil, nil
}
func (n *nopGrantRepo) FindByPrincipalAndAgent(_ context.Context, _ id.Principal, _ id.AgentID) (*storage.UserGrant, error) {
	return nil, nil
}
func (n *nopGrantRepo) DeleteByAgent(_ context.Context, _ id.AgentID) error { return nil }
func (n *nopGrantRepo) DeleteByPrincipalAndAgentID(_ context.Context, _ id.Principal, _ id.AgentID) (*storage.UserGrant, error) {
	return nil, storage.NewStorageError("DeleteByPrincipalAndAgentID", storage.ErrorKindNotFound, ports.ErrNotFound, "grant not found")
}
func (n *nopGrantRepo) ListByPrincipal(_ context.Context, _ id.Principal) ([]storage.UserGrant, error) {
	return nil, nil
}
func (n *nopGrantRepo) CountAgentsByPrincipalAndServiceID(_ context.Context, _ id.Principal, _ id.ServiceID) (int, error) {
	return 0, nil
}
func (n *nopGrantRepo) ListByPrincipalAndServiceID(_ context.Context, _ id.Principal, _ id.ServiceID) ([]id.AgentID, error) {
	return nil, nil
}
func (n *nopGrantRepo) CountGrantsReferencingPermissionSet(ctx context.Context, psID id.PermissionSetID) (int, error) {
	if n.countGrantsReferencingFunc != nil {
		return n.countGrantsReferencingFunc(ctx, psID)
	}
	return 0, nil
}
func (n *nopGrantRepo) CountActiveGrantsReferencingCapability(ctx context.Context, capabilityID id.CapabilityID) (int, error) {
	if n.countCapabilityReferenceFunc != nil {
		return n.countCapabilityReferenceFunc(ctx, capabilityID)
	}
	return 0, nil
}

type providerScopeValidatorFunc func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)

func (f providerScopeValidatorFunc) Get(ctx context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	return f(ctx, serviceID)
}

// agentReferencesFunc lists the agents that declare a permission set.
type agentReferencesFunc func(context.Context, id.PermissionSetID) ([]*storage.Agent, error)

func (f agentReferencesFunc) ListByPermissionSet(ctx context.Context, psID id.PermissionSetID) ([]*storage.Agent, error) {
	return f(ctx, psID)
}

func noDeclaringAgents(context.Context, id.PermissionSetID) ([]*storage.Agent, error) {
	return nil, nil
}

// handlerCapabilityCatalog holds the capabilities that the permission-set handler tests
// reference: "repo-read" needs service A, "repo-write" needs services A and B.
type handlerCapabilityCatalog struct {
	service            *capability.Service
	read, write        storage.Capability
	serviceA, serviceB id.ServiceID
}

var permissionSetCapabilities = newHandlerCapabilityCatalog()

func newHandlerCapabilityCatalog() handlerCapabilityCatalog {
	serviceA, serviceB := id.NewServiceID(), id.NewServiceID()
	repo := &adminCapabilityRepository{}
	group := &storage.CapabilityGroup{ID: id.NewCapabilityGroupID(), Name: "Repositories", Description: "Repository access", Capabilities: []storage.Capability{
		{CanonicalID: "repo-read", Name: "Read", Description: "Read repositories", ReadOnly: true, ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceA, Scopes: []string{"repo:read"}}}},
		{CanonicalID: "repo-write", Name: "Write", Description: "Write repositories", ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: serviceA, Scopes: []string{"repo:write"}}, {ServiceID: serviceB, Scopes: []string{"deploy"}}}},
	}}
	if err := repo.Create(context.Background(), group); err != nil {
		panic(err)
	}
	services := providerScopeValidatorFunc(func(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
		return &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID}, nil
	})
	return handlerCapabilityCatalog{
		service:  capability.NewService(repo, repo, &nopGrantRepo{}, services, slog.New(slog.DiscardHandler)),
		read:     group.Capabilities[0],
		write:    group.Capabilities[1],
		serviceA: serviceA,
		serviceB: serviceB,
	}
}

func capabilityEntry(capability storage.Capability, requirement storage.RequirementType) storage.CapabilityEntry {
	return storage.CapabilityEntry{CapabilityID: capability.ID, RequirementType: requirement}
}

// newPermissionSetsHandlerForTest creates a PermissionSetsHandler backed by a real service
// wrapping a mock repository. This ensures the architecture invariant holds in tests:
// the handler always goes through the domain service, never raw storage.
func newPermissionSetsHandlerForTest(mockRepo *MockPermissionSetRepository, logger *slog.Logger) *PermissionSetsHandler {
	return newPermissionSetsHandlerWithAgents(mockRepo, &nopGrantRepo{}, noDeclaringAgents, logger)
}

func newPermissionSetsHandlerWithGrantRepo(mockRepo *MockPermissionSetRepository, grantRepo *nopGrantRepo, logger *slog.Logger) *PermissionSetsHandler {
	return newPermissionSetsHandlerWithAgents(mockRepo, grantRepo, noDeclaringAgents, logger)
}

func newPermissionSetsHandlerWithAgents(mockRepo *MockPermissionSetRepository, grantRepo *nopGrantRepo, agents agentReferencesFunc, logger *slog.Logger) *PermissionSetsHandler {
	svc := permissionset.NewPermissionSetService(mockRepo, grantRepo, logger).WithCapabilities(permissionSetCapabilities.service, agents)
	return NewPermissionSetsHandler(svc, providerScopeValidatorFunc(func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
		return &model.ThirdpartyOAuth2ProviderEntity{Scopes: []model.OAuthScope{{ScopeValue: "read"}}}, nil
	}), logger).WithCapabilities(permissionSetCapabilities.service).WithServices(permissionSetServiceReferences{})
}

// permissionSetServiceReferences gives serviceA the canonical ID "repositories"; serviceB has none.
type permissionSetServiceReferences struct{ canonicalServiceReferences }

func (permissionSetServiceReferences) CanonicalIDs(_ context.Context, ids []id.ServiceID) (map[id.ServiceID]string, error) {
	canonical := map[id.ServiceID]string{}
	for _, serviceID := range ids {
		if serviceID == permissionSetCapabilities.serviceA {
			canonical[serviceID] = "repositories"
		}
	}
	return canonical, nil
}

func withURLParam(req *http.Request, key, value string) *http.Request {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, value)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func decodeErrorResponse(t *testing.T, w *httptest.ResponseRecorder) ErrorResponse {
	t.Helper()
	var resp ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	return resp
}

func TestPermissionSetsHandler_Create(t *testing.T) {
	logger := slog.Default()
	read, write := permissionSetCapabilities.read, permissionSetCapabilities.write

	t.Run("successful creation resolves UUID and canonical capability references", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		reqBody := CreatePermissionSetRequest{
			Name:        "GitHub Access",
			Description: "Read and write repositories",
			Capabilities: []CapabilityEntryRequest{
				{CapabilityID: write.ID.String(), RequirementType: "optional"},
				{CapabilityID: "repo-read", RequirementType: "mandatory"},
			},
		}
		bodyBytes, _ := json.Marshal(reqBody)

		wantEntries := []storage.CapabilityEntry{
			capabilityEntry(write, storage.RequirementTypeOptional),
			capabilityEntry(read, storage.RequirementTypeMandatory),
		}
		mockRepo.On("Create", mock.Anything, mock.MatchedBy(func(ps *storage.PermissionSet) bool {
			return ps.Name == "GitHub Access" && assert.ObjectsAreEqual(wantEntries, ps.Capabilities)
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPost, "/api/permission-sets", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.Create(w, req)

		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.NotEmpty(t, resp.ID)
		assert.Equal(t, "/api/permission-sets/"+resp.ID, w.Header().Get("Location"))
		assert.Equal(t, "GitHub Access", resp.Name)
		assert.Equal(t, []CapabilityEntryResponse{
			{CapabilityID: write.ID.String(), CanonicalID: "repo-write", RequirementType: "optional"},
			{CapabilityID: read.ID.String(), CanonicalID: "repo-read", RequirementType: "mandatory"},
		}, resp.Capabilities)

		mockRepo.AssertExpectations(t)
	})

	t.Run("name conflict returns 409", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		reqBody := CreatePermissionSetRequest{
			Name:         "GitHub Read Access",
			Description:  "Read repository contents",
			Capabilities: []CapabilityEntryRequest{{CapabilityID: "repo-read", RequirementType: "optional"}},
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Create", mock.Anything, mock.Anything).Return(
			storage.NewStorageError("Create", storage.ErrorKindConflict, nil, "permission set name already exists"),
		)

		req := httptest.NewRequest(http.MethodPost, "/api/permission-sets", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.Create(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)
		mockRepo.AssertExpectations(t)
	})

	for _, tc := range []struct {
		name    string
		body    string
		message string
	}{
		{name: "empty capabilities", body: `{"name":"Set","description":"Set","capabilities":[]}`, message: "capabilities"},
		{name: "missing capabilities", body: `{"name":"Set","description":"Set"}`, message: "capabilities"},
		{name: "service_scopes without capabilities", body: `{"name":"Set","description":"Set","service_scopes":[{"service_id":"` + permissionSetCapabilities.serviceA.String() + `","scopes":["read"],"requirement_type":"optional"}]}`, message: "capabilities"},
		{name: "unknown canonical capability", body: `{"name":"Set","description":"Set","capabilities":[{"capability_id":"missing-capability","requirement_type":"optional"}]}`, message: "missing-capability"},
		{name: "unknown capability UUID", body: `{"name":"Set","description":"Set","capabilities":[{"capability_id":"` + id.NewCapabilityID().String() + `","requirement_type":"optional"}]}`, message: "does not exist"},
		{name: "missing capability_id", body: `{"name":"Set","description":"Set","capabilities":[{"requirement_type":"optional"}]}`, message: "capability_id"},
		{name: "invalid requirement_type", body: `{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"sometimes"}]}`, message: "requirement_type"},
		{name: "duplicate entry", body: `{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"},{"capability_id":"` + read.ID.String() + `","requirement_type":"mandatory"}]}`, message: "duplicate"},
		{name: "malformed JSON", body: `{"name":`, message: ""},
	} {
		t.Run(tc.name+" returns 400", func(t *testing.T) {
			mockRepo := new(MockPermissionSetRepository)
			handler := newPermissionSetsHandlerForTest(mockRepo, logger)
			w := httptest.NewRecorder()

			handler.Create(w, httptest.NewRequest(http.MethodPost, "/api/permission-sets", strings.NewReader(tc.body)))

			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Contains(t, decodeErrorResponse(t, w).Message, tc.message)
			mockRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
		})
	}
}

func TestPermissionSetsHandler_Get(t *testing.T) {
	logger := slog.Default()
	read, write := permissionSetCapabilities.read, permissionSetCapabilities.write

	psID := id.MustParsePermissionSetID("a1b2c3d4-e5f6-7890-abcd-ef1234567890")
	ps := &storage.PermissionSet{
		ID:           psID,
		Name:         "GitHub Read Access",
		Description:  "Read repository contents",
		Capabilities: []storage.CapabilityEntry{capabilityEntry(read, storage.RequirementTypeMandatory), capabilityEntry(write, storage.RequirementTypeOptional)},
		CreatedAt:    time.Now().UTC(),
		UpdatedAt:    time.Now().UTC(),
	}

	t.Run("successful get", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(ps, nil)

		w := httptest.NewRecorder()
		handler.Get(w, withURLParam(httptest.NewRequest(http.MethodGet, "/api/permission-sets/"+psID.String(), nil), "id", psID.String()))

		require.Equal(t, http.StatusOK, w.Code)
		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, psID.String(), resp.ID)
		assert.Equal(t, "GitHub Read Access", resp.Name)
		assert.Equal(t, []CapabilityEntryResponse{
			{CapabilityID: read.ID.String(), CanonicalID: "repo-read", RequirementType: "mandatory"},
			{CapabilityID: write.ID.String(), CanonicalID: "repo-write", RequirementType: "optional"},
		}, resp.Capabilities, "capability_id is a UUID by default and canonical_id is always present")
		assert.Empty(t, w.Header().Get("Preference-Applied"))
		mockRepo.AssertExpectations(t)
	})

	t.Run("Prefer reference-id=canonical renders capability canonical IDs", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(ps, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/permission-sets/"+psID.String(), nil)
		req.Header.Set("Prefer", "reference-id=canonical")

		w := httptest.NewRecorder()
		handler.Get(w, withURLParam(req, "id", psID.String()))

		require.Equal(t, http.StatusOK, w.Code)
		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, []CapabilityEntryResponse{
			{CapabilityID: "repo-read", CanonicalID: "repo-read", RequirementType: "mandatory"},
			{CapabilityID: "repo-write", CanonicalID: "repo-write", RequirementType: "optional"},
		}, resp.Capabilities)
		assert.Equal(t, "reference-id=canonical", w.Header().Get("Preference-Applied"))
		assert.Contains(t, w.Header().Values("Vary"), "Prefer")
	})

	t.Run("response carries the deprecated service_scopes derived from the capabilities", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(ps, nil)

		w := httptest.NewRecorder()
		handler.Get(w, withURLParam(httptest.NewRequest(http.MethodGet, "/api/permission-sets/"+psID.String(), nil), "id", psID.String()))

		require.Equal(t, http.StatusOK, w.Code)
		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, []ServiceScopeResponse{
			{ServiceID: permissionSetCapabilities.serviceA.String(), Scopes: []string{"repo:read", "repo:write"}, RequirementType: "mandatory"},
			{ServiceID: permissionSetCapabilities.serviceB.String(), Scopes: []string{"deploy"}, RequirementType: "optional"},
		}, resp.ServiceScopes)
	})

	t.Run("Prefer reference-id=canonical renders service_scopes service canonical IDs", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(ps, nil)
		req := httptest.NewRequest(http.MethodGet, "/api/permission-sets/"+psID.String(), nil)
		req.Header.Set("Prefer", "reference-id=canonical")

		w := httptest.NewRecorder()
		handler.Get(w, withURLParam(req, "id", psID.String()))

		require.Equal(t, http.StatusOK, w.Code)
		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		require.Len(t, resp.ServiceScopes, 2)
		assert.Equal(t, "repositories", resp.ServiceScopes[0].ServiceID)
		assert.Equal(t, permissionSetCapabilities.serviceB.String(), resp.ServiceScopes[1].ServiceID, "a service without a canonical ID keeps its UUID")
	})

	t.Run("not found returns 404", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		mockRepo.On("Get", mock.Anything, psID).Return(
			nil,
			storage.NewStorageError("Get", storage.ErrorKindNotFound, nil, "permission set not found"),
		)

		w := httptest.NewRecorder()
		handler.Get(w, withURLParam(httptest.NewRequest(http.MethodGet, "/api/permission-sets/"+psID.String(), nil), "id", psID.String()))

		assert.Equal(t, http.StatusNotFound, w.Code)
		mockRepo.AssertExpectations(t)
	})
}

func TestPermissionSetsHandler_List(t *testing.T) {
	logger := slog.Default()
	read := permissionSetCapabilities.read

	t.Run("list all permission sets", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		ps := &storage.PermissionSet{
			ID:           id.MustParsePermissionSetID("a1b2c3d4-e5f6-7890-abcd-ef1234567890"),
			Name:         "GitHub Read Access",
			Description:  "Read repository contents",
			Capabilities: []storage.CapabilityEntry{capabilityEntry(read, storage.RequirementTypeOptional)},
			CreatedAt:    time.Now().UTC(),
			UpdatedAt:    time.Now().UTC(),
		}

		mockRepo.On("List", mock.Anything, id.ServiceID{}).Return([]*storage.PermissionSet{ps}, nil)

		w := httptest.NewRecorder()
		handler.List(w, httptest.NewRequest(http.MethodGet, "/api/permission-sets", nil))

		require.Equal(t, http.StatusOK, w.Code)

		var resp PermissionSetListResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		require.Len(t, resp.Items, 1)
		assert.Equal(t, "GitHub Read Access", resp.Items[0].Name)
		assert.Equal(t, []CapabilityEntryResponse{{CapabilityID: read.ID.String(), CanonicalID: "repo-read", RequirementType: "optional"}}, resp.Items[0].Capabilities)

		mockRepo.AssertExpectations(t)
	})

	t.Run("list with service_id filter", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		serviceID := id.MustParseServiceID("550e8400-e29b-41d4-a716-446655440000")

		mockRepo.On("List", mock.Anything, serviceID).Return([]*storage.PermissionSet{}, nil)

		w := httptest.NewRecorder()
		handler.List(w, httptest.NewRequest(http.MethodGet, "/api/permission-sets?service_id=550e8400-e29b-41d4-a716-446655440000", nil))

		assert.Equal(t, http.StatusOK, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("invalid service_id filter returns 400", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		w := httptest.NewRecorder()
		handler.List(w, httptest.NewRequest(http.MethodGet, "/api/permission-sets?service_id=not-a-uuid", nil))

		assert.Equal(t, http.StatusBadRequest, w.Code)
		mockRepo.AssertNotCalled(t, "List", mock.Anything, mock.Anything)
	})
}

func TestPermissionSetsHandler_Update(t *testing.T) {
	logger := slog.Default()
	read, write := permissionSetCapabilities.read, permissionSetCapabilities.write
	psID := id.MustParsePermissionSetID("a1b2c3d4-e5f6-7890-abcd-ef1234567890")
	existing := func() *storage.PermissionSet {
		return &storage.PermissionSet{
			ID:           psID,
			Name:         "Old Name",
			Description:  "Old description",
			Capabilities: []storage.CapabilityEntry{capabilityEntry(read, storage.RequirementTypeOptional), capabilityEntry(write, storage.RequirementTypeOptional)},
			CreatedAt:    time.Now().UTC().Add(-1 * time.Hour),
			UpdatedAt:    time.Now().UTC().Add(-1 * time.Hour),
		}
	}
	updateRequest := func(body string) *http.Request {
		return withURLParam(httptest.NewRequest(http.MethodPut, "/api/permission-sets/"+psID.String(), strings.NewReader(body)), "id", psID.String())
	}

	t.Run("successful update passes the declaring agents to the repository", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		agentUpdatedAt := time.Now().UTC().Add(-time.Minute)
		declaring := &storage.Agent{ID: id.NewAgentID(), UpdatedAt: agentUpdatedAt, PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: psID, RequirementType: storage.RequirementTypeOptional}}}
		handler := newPermissionSetsHandlerWithAgents(mockRepo, &nopGrantRepo{}, func(_ context.Context, requested id.PermissionSetID) ([]*storage.Agent, error) {
			require.Equal(t, psID, requested)
			return []*storage.Agent{declaring}, nil
		}, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil)
		mockRepo.On("Update", mock.Anything, mock.MatchedBy(func(ps *storage.PermissionSet) bool {
			return ps.ID == psID && ps.Name == "GitHub Access Updated" &&
				assert.ObjectsAreEqual([]storage.CapabilityEntry{capabilityEntry(write, storage.RequirementTypeMandatory)}, ps.Capabilities)
		}), []storage.AgentReference{{AgentID: declaring.ID, UpdatedAt: agentUpdatedAt}}).Return(nil)

		w := httptest.NewRecorder()
		handler.Update(w, updateRequest(`{"name":"GitHub Access Updated","description":"Updated description","capabilities":[{"capability_id":"repo-write","requirement_type":"mandatory"}]}`))

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, []CapabilityEntryResponse{{CapabilityID: write.ID.String(), CanonicalID: "repo-write", RequirementType: "mandatory"}}, resp.Capabilities)
		mockRepo.AssertExpectations(t)
	})

	t.Run("service_scopes in the body is ignored", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil)
		mockRepo.On("Update", mock.Anything, mock.MatchedBy(func(ps *storage.PermissionSet) bool {
			return assert.ObjectsAreEqual([]storage.CapabilityEntry{capabilityEntry(read, storage.RequirementTypeOptional)}, ps.Capabilities)
		}), mock.Anything).Return(nil)

		w := httptest.NewRecorder()
		handler.Update(w, updateRequest(`{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}],"service_scopes":[{"service_id":"`+permissionSetCapabilities.serviceB.String()+`","scopes":["deploy"],"requirement_type":"mandatory"}]}`))

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp PermissionSetResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, []ServiceScopeResponse{{ServiceID: permissionSetCapabilities.serviceA.String(), Scopes: []string{"repo:read"}, RequirementType: "optional"}}, resp.ServiceScopes)
		mockRepo.AssertExpectations(t)
	})

	t.Run("name conflict returns 409", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil)
		mockRepo.On("Update", mock.Anything, mock.Anything, mock.Anything).Return(
			storage.NewStorageError("Update", storage.ErrorKindConflict, nil, "permission set name already exists"),
		)

		w := httptest.NewRecorder()
		handler.Update(w, updateRequest(`{"name":"GitHub Read Access","description":"Updated","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}`))

		assert.Equal(t, http.StatusConflict, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("changed declaring agents return 409", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil)
		mockRepo.On("Update", mock.Anything, mock.Anything, mock.Anything).Return(
			storage.NewStorageError("UpdatePermissionSet", storage.ErrorKindConflict, nil, "agents referencing the permission set changed during the update"),
		)

		w := httptest.NewRecorder()
		handler.Update(w, updateRequest(`{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}`))

		require.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, decodeErrorResponse(t, w).Message, "agents referencing")
	})

	for _, tc := range []struct {
		name  string
		entry storage.AgentPermissionSetEntry
		body  string
	}{
		{
			name:  "dropping an agent-listed capability",
			entry: storage.AgentPermissionSetEntry{PermissionSetID: psID, RequirementType: storage.RequirementTypeOptional, Capabilities: []storage.CapabilityEntry{capabilityEntry(write, storage.RequirementTypeOptional)}},
			body:  `{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}`,
		},
		{
			name:  "making mandatory an agent-optional capability",
			entry: storage.AgentPermissionSetEntry{PermissionSetID: psID, RequirementType: storage.RequirementTypeOptional, Capabilities: []storage.CapabilityEntry{capabilityEntry(write, storage.RequirementTypeOptional)}},
			body:  `{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-write","requirement_type":"mandatory"}]}`,
		},
	} {
		t.Run(tc.name+" returns 409 without writing", func(t *testing.T) {
			mockRepo := new(MockPermissionSetRepository)
			agent := &storage.Agent{ID: id.NewAgentID(), PermissionSets: []storage.AgentPermissionSetEntry{tc.entry}}
			handler := newPermissionSetsHandlerWithAgents(mockRepo, &nopGrantRepo{}, func(context.Context, id.PermissionSetID) ([]*storage.Agent, error) {
				return []*storage.Agent{agent}, nil
			}, logger)
			mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil)

			w := httptest.NewRecorder()
			handler.Update(w, updateRequest(tc.body))

			require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
			assert.Contains(t, decodeErrorResponse(t, w).Message, agent.ID.String())
			mockRepo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything, mock.Anything)
		})
	}

	t.Run("newly leaving an agent service requirement uncovered returns 409", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		agent := &storage.Agent{
			ID: id.NewAgentID(),
			ServiceRequirements: []storage.ServiceRequirement{
				{ServiceID: permissionSetCapabilities.serviceA, RequirementType: storage.RequirementTypeOptional},
				{ServiceID: permissionSetCapabilities.serviceB, RequirementType: storage.RequirementTypeOptional},
			},
			PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: psID, RequirementType: storage.RequirementTypeOptional}},
		}
		handler := newPermissionSetsHandlerWithAgents(mockRepo, &nopGrantRepo{}, func(context.Context, id.PermissionSetID) ([]*storage.Agent, error) {
			return []*storage.Agent{agent}, nil
		}, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil)
		mockRepo.On("GetByIDs", mock.Anything, mock.Anything).Return([]*storage.PermissionSet{}, nil).Maybe()

		w := httptest.NewRecorder()
		handler.Update(w, updateRequest(`{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}`))

		require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
		assert.Contains(t, decodeErrorResponse(t, w).Message, permissionSetCapabilities.serviceB.String())
		mockRepo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything, mock.Anything)
	})

	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "empty capabilities", body: `{"name":"Set","description":"Set","capabilities":[]}`},
		{name: "unknown capability", body: `{"name":"Set","description":"Set","capabilities":[{"capability_id":"missing-capability","requirement_type":"optional"}]}`},
	} {
		t.Run(tc.name+" returns 400", func(t *testing.T) {
			mockRepo := new(MockPermissionSetRepository)
			handler := newPermissionSetsHandlerForTest(mockRepo, logger)
			mockRepo.On("Get", mock.Anything, psID).Return(existing(), nil).Maybe()

			w := httptest.NewRecorder()
			handler.Update(w, updateRequest(tc.body))

			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			mockRepo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything, mock.Anything)
		})
	}

	t.Run("unknown permission set returns 404", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)
		mockRepo.On("Get", mock.Anything, psID).Return(nil, storage.NewStorageError("Get", storage.ErrorKindNotFound, ports.ErrNotFound, "permission set not found"))

		w := httptest.NewRecorder()
		handler.Update(w, updateRequest(`{"name":"Set","description":"Set","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}`))

		assert.Equal(t, http.StatusNotFound, w.Code)
	})
}

func TestPermissionSetsHandler_Delete(t *testing.T) {
	logger := slog.Default()
	psID := id.MustParsePermissionSetID("a1b2c3d4-e5f6-7890-abcd-ef1234567890")
	deleteRequest := func() *http.Request {
		return withURLParam(httptest.NewRequest(http.MethodDelete, "/api/permission-sets/"+psID.String(), nil), "id", psID.String())
	}

	for _, tc := range []struct {
		name    string
		deleted bool
	}{
		{name: "successful delete", deleted: true},
		{name: "absent permission set remains idempotent", deleted: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := new(MockPermissionSetRepository)
			handler := newPermissionSetsHandlerForTest(mockRepo, logger)

			mockRepo.On("CountAgentsReferencingPermissionSet", mock.Anything, psID).Return(0, nil)
			mockRepo.On("Delete", mock.Anything, psID).Return(tc.deleted, nil)

			w := httptest.NewRecorder()
			handler.Delete(w, deleteRequest())

			assert.Equal(t, http.StatusNoContent, w.Code)
			assert.Empty(t, w.Body.String())
			mockRepo.AssertExpectations(t)
		})
	}

	t.Run("deletion protection returns 409", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		handler := newPermissionSetsHandlerForTest(mockRepo, logger)

		mockRepo.On("CountAgentsReferencingPermissionSet", mock.Anything, psID).Return(2, nil)

		w := httptest.NewRecorder()
		handler.Delete(w, deleteRequest())

		assert.Equal(t, http.StatusConflict, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("active grant reference returns 409", func(t *testing.T) {
		mockRepo := new(MockPermissionSetRepository)
		grantRepo := &nopGrantRepo{
			countGrantsReferencingFunc: func(_ context.Context, _ id.PermissionSetID) (int, error) {
				return 1, nil
			},
		}
		handler := newPermissionSetsHandlerWithGrantRepo(mockRepo, grantRepo, logger)

		mockRepo.On("CountAgentsReferencingPermissionSet", mock.Anything, psID).Return(0, nil)

		w := httptest.NewRecorder()
		handler.Delete(w, deleteRequest())

		assert.Equal(t, http.StatusConflict, w.Code)
		var body map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Contains(t, body["message"], "grant")
		mockRepo.AssertExpectations(t)
	})
}

func TestPermissionSetsHandler_CanonicalIDPresentation(t *testing.T) {
	mockRepo := new(MockPermissionSetRepository)
	permissionSetID := id.NewPermissionSetID()
	canonicalID := "canonical-permission-set"
	read := permissionSetCapabilities.read
	permissionSet := &storage.PermissionSet{ID: permissionSetID, CanonicalID: &canonicalID, Name: "Canonical Permission Set", Description: "Permission set", Capabilities: []storage.CapabilityEntry{capabilityEntry(read, storage.RequirementTypeMandatory)}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	mockRepo.On("GetByCanonicalID", mock.Anything, canonicalID).Return(permissionSet, nil)
	mockRepo.On("Get", mock.Anything, permissionSetID).Return(permissionSet, nil)
	handler := newPermissionSetsHandlerForTest(mockRepo, slog.Default())
	req := httptest.NewRequest(http.MethodGet, "/api/permission-sets/"+canonicalID, nil)
	req.Header.Set("Prefer", "reference-id=canonical")
	w := httptest.NewRecorder()
	handler.Get(w, withURLParam(req, "id", canonicalID))
	require.Equal(t, http.StatusOK, w.Code)
	var response PermissionSetResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
	assert.Equal(t, permissionSetID.String(), response.ID)
	require.NotNil(t, response.CanonicalID)
	assert.Equal(t, canonicalID, *response.CanonicalID)
	assert.Equal(t, "repo-read", response.Capabilities[0].CapabilityID)
	assert.Equal(t, "reference-id=canonical", w.Header().Get("Preference-Applied"))
	assert.Contains(t, w.Header().Get("Vary"), "Prefer")
	mockRepo.AssertExpectations(t)
}

func TestPermissionSetsHandler_CanonicalListDefaultRepresentation(t *testing.T) {
	repo := new(MockPermissionSetRepository)
	canonicalID := "listed-permission-set"
	permissionSet := &storage.PermissionSet{ID: id.NewPermissionSetID(), CanonicalID: &canonicalID, Name: "Listed Permission Set", Description: "Permission set", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	repo.On("List", mock.Anything, id.ServiceID{}).Return([]*storage.PermissionSet{permissionSet}, nil)
	handler := newPermissionSetsHandlerForTest(repo, slog.Default())
	w := httptest.NewRecorder()
	handler.List(w, httptest.NewRequest(http.MethodGet, "/api/permission-sets", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var response PermissionSetListResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
	require.Len(t, response.Items, 1)
	assert.Equal(t, permissionSet.ID.String(), response.Items[0].ID)
	require.NotNil(t, response.Items[0].CanonicalID)
	assert.Equal(t, canonicalID, *response.Items[0].CanonicalID)
	assert.Contains(t, w.Header().Get("Vary"), "Prefer")
	repo.AssertExpectations(t)
}

func TestPermissionSetsHandler_CanonicalListPresentation(t *testing.T) {
	repo := new(MockPermissionSetRepository)
	read, write := permissionSetCapabilities.read, permissionSetCapabilities.write
	permissionSet := &storage.PermissionSet{ID: id.NewPermissionSetID(), Name: "Presentation", Description: "Canonical references", Capabilities: []storage.CapabilityEntry{capabilityEntry(write, storage.RequirementTypeOptional), capabilityEntry(read, storage.RequirementTypeMandatory)}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	handler := newPermissionSetsHandlerForTest(repo, slog.Default())
	repo.On("List", mock.Anything, id.ServiceID{}).Return([]*storage.PermissionSet{permissionSet}, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/permission-sets", nil)
	req.Header.Set("Prefer", "reference-id=canonical")
	writer := httptest.NewRecorder()
	handler.List(writer, req)
	require.Equal(t, http.StatusOK, writer.Code)
	var response PermissionSetListResponse
	require.NoError(t, json.NewDecoder(writer.Body).Decode(&response))
	require.Len(t, response.Items, 1)
	assert.Nil(t, response.Items[0].CanonicalID)
	assert.Equal(t, []CapabilityEntryResponse{
		{CapabilityID: "repo-write", CanonicalID: "repo-write", RequirementType: "optional"},
		{CapabilityID: "repo-read", CanonicalID: "repo-read", RequirementType: "mandatory"},
	}, response.Items[0].Capabilities)
	assert.Equal(t, "reference-id=canonical", writer.Header().Get("Preference-Applied"))
	assert.Contains(t, writer.Header().Get("Vary"), "Prefer")
	repo.AssertExpectations(t)
}

// failingCapabilityReferences delegates to the test catalog but fails canonical reference
// resolution with resolveErr and canonical-ID lookups with canonicalErr when they are set.
type failingCapabilityReferences struct {
	CapabilityReferences
	resolveErr, canonicalErr error
}

func (f failingCapabilityReferences) ResolveCapabilityID(ctx context.Context, value string) (id.CapabilityID, error) {
	if _, err := id.ParseCapabilityID(value); err != nil && f.resolveErr != nil {
		return id.CapabilityID{}, f.resolveErr
	}
	return f.CapabilityReferences.ResolveCapabilityID(ctx, value)
}

func (f failingCapabilityReferences) CanonicalIDs(ctx context.Context, ids []id.CapabilityID) (map[id.CapabilityID]string, error) {
	if f.canonicalErr != nil {
		return nil, f.canonicalErr
	}
	return f.CapabilityReferences.CanonicalIDs(ctx, ids)
}

func TestPermissionSetsHandler_CapabilityLookupFailuresAreServerErrors(t *testing.T) {
	outage := storage.NewStorageError("GetCapabilityCanonicalIDs", storage.ErrorKindConnection, nil, "connection refused")
	for _, tc := range []struct {
		name                     string
		resolveErr, canonicalErr error
		status                   int
	}{
		{name: "unknown canonical reference", resolveErr: storage.NewStorageError("ResolveCapabilityCanonicalID", storage.ErrorKindNotFound, nil, "capability not found"), status: http.StatusBadRequest},
		{name: "reference lookup outage", resolveErr: outage, status: http.StatusInternalServerError},
		{name: "non-storage reference lookup failure", resolveErr: errors.New("connection refused"), status: http.StatusInternalServerError},
		{name: "canonical ID lookup outage", canonicalErr: outage, status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := new(MockPermissionSetRepository)
			logger := slog.New(slog.DiscardHandler)
			svc := permissionset.NewPermissionSetService(mockRepo, &nopGrantRepo{}, logger).WithCapabilities(permissionSetCapabilities.service, agentReferencesFunc(noDeclaringAgents))
			t.Cleanup(svc.Close)
			refs := failingCapabilityReferences{CapabilityReferences: permissionSetCapabilities.service, resolveErr: tc.resolveErr, canonicalErr: tc.canonicalErr}
			handler := NewPermissionSetsHandler(svc, providerScopeValidatorFunc(func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
				return &model.ThirdpartyOAuth2ProviderEntity{}, nil
			}), logger).WithCapabilities(refs)
			body := `{"name":"Repositories","description":"Read repositories","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}`

			create := httptest.NewRecorder()
			handler.Create(create, httptest.NewRequest(http.MethodPost, "/api/permission-sets", strings.NewReader(body)))
			assert.Equal(t, tc.status, create.Code, create.Body.String())
			assert.NotContains(t, create.Body.String(), "connection refused")

			psID := id.NewPermissionSetID().String()
			update := httptest.NewRecorder()
			handler.Update(update, withURLParam(httptest.NewRequest(http.MethodPut, "/api/permission-sets/"+psID, strings.NewReader(body)), "id", psID))
			assert.Equal(t, tc.status, update.Code, update.Body.String())

			mockRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
			mockRepo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything, mock.Anything)
		})
	}
}
