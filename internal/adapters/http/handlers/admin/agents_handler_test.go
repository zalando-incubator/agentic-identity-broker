package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	encryptionnoop "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// MockAgentRepository is a mock implementation of ports.AgentRepository
type MockAgentRepository struct {
	ports.AgentRepository
	mock.Mock
}

func (m *MockAgentRepository) Create(ctx context.Context, agent *storage.Agent) error {
	args := m.Called(ctx, agent)
	return args.Error(0)
}

func (m *MockAgentRepository) Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	args := m.Called(ctx, agentID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.Agent), args.Error(1)
}

func (m *MockAgentRepository) GetByCanonicalID(ctx context.Context, canonicalID string) (*storage.Agent, error) {
	args := m.Called(ctx, canonicalID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.Agent), args.Error(1)
}

func (m *MockAgentRepository) Update(ctx context.Context, agent *storage.Agent) error {
	args := m.Called(ctx, agent)
	return args.Error(0)
}

func (m *MockAgentRepository) Delete(ctx context.Context, agentID id.AgentID) (bool, error) {
	args := m.Called(ctx, agentID)
	return args.Bool(0), args.Error(1)
}

func (m *MockAgentRepository) List(ctx context.Context) ([]*storage.Agent, error) {
	args := m.Called(ctx)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]*storage.Agent), args.Error(1)
}

func (m *MockAgentRepository) GetByExternalID(ctx context.Context, externalID id.ExternalID) (*storage.Agent, error) {
	args := m.Called(ctx, externalID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.Agent), args.Error(1)
}

func (m *MockAgentRepository) GetByClientID(ctx context.Context, clientID id.ClientID) (*storage.Agent, error) {
	args := m.Called(ctx, clientID)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.Agent), args.Error(1)
}

func (m *MockAgentRepository) GetByClientURI(ctx context.Context, uri string) (*storage.Agent, error) {
	args := m.Called(ctx, uri)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*storage.Agent), args.Error(1)
}

func (m *MockAgentRepository) ExistsOtherWithClientID(ctx context.Context, clientID id.ClientID, excludeAgentID *id.AgentID) (bool, error) {
	args := m.Called(ctx, clientID, excludeAgentID)
	return args.Bool(0), args.Error(1)
}

// newAgentsHandlerForTest creates an AgentsHandler backed by a real domain service
// wrapping a mock repository. This ensures the architecture invariant holds in tests:
// the handler always goes through the domain service, never raw storage.
//
// MockProviderRepository and newTestEncryption are defined in services_handler_test.go
// and are available here because both files share the same package admin.
func newAgentsHandlerForTest(mockRepo *MockAgentRepository, mockServiceRepo *MockProviderRepository, logger *slog.Logger, coveredServices ...id.ServiceID) *AgentsHandler {
	providerSvc := thirdparty.NewThirdpartyOAuth2ProviderService(mockServiceRepo, newTestEncryption(), &encryptionnoop.BranchKeyManager{}, nil, false, logger)
	// Use multiAgentEnabled=true so existing CRUD tests don't need ExistsOtherWithClientID expectations.
	// T033 tests use newAgentsHandlerForTestWithMultiAgent with explicit flags.
	agentSvc := agents.NewService(mockRepo, providerSvc, logger, true, handlerCoverage(coveredServices)).WithCapabilities(testCapabilities)
	return NewAgentsHandler(agentSvc, providerSvc, nil, logger)
}

// newAgentsHandlerForTestWithMultiAgent creates an AgentsHandler with the given multiAgentEnabled flag.
func newAgentsHandlerForTestWithMultiAgent(mockRepo *MockAgentRepository, mockServiceRepo *MockProviderRepository, logger *slog.Logger, multiAgentEnabled bool) *AgentsHandler {
	providerSvc := thirdparty.NewThirdpartyOAuth2ProviderService(mockServiceRepo, newTestEncryption(), &encryptionnoop.BranchKeyManager{}, nil, false, logger)
	agentSvc := agents.NewService(mockRepo, providerSvc, logger, multiAgentEnabled, nil)
	return NewAgentsHandler(agentSvc, providerSvc, nil, logger)
}

func validPermissionSetRequests() []PermissionSetRequest {
	return []PermissionSetRequest{{
		PermissionSetID: id.NewPermissionSetID().String(),
		RequirementType: "optional",
	}}
}

func TestAgentsHandler_CreateAgent(t *testing.T) {
	logger := slog.Default()

	t.Run("successful creation", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		reqBody := AgentRequest{
			ClientID:       ptr.To("test-client"),
			DisplayName:    "Test Agent",
			Description:    "Test agent description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Create", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ClientID != nil && *a.ClientID == "test-client" && a.DisplayName == "Test Agent"
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)
		assert.Equal(t, "application/json", w.Header().Get("Content-Type"))

		var resp AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.NotEmpty(t, resp.ID)
		require.NotNil(t, resp.ClientID)
		assert.Equal(t, "test-client", *resp.ClientID)
		assert.Equal(t, "Test Agent", resp.DisplayName)

		mockRepo.AssertExpectations(t)
	})

	t.Run("with optional fields", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		externalID := "ext-123"
		govURL := "https://example.com/gov"
		reqBody := AgentRequest{
			ClientID:       ptr.To("test-client-2"),
			ExternalID:     &externalID,
			DisplayName:    "Test Agent 2",
			Description:    "Test description",
			GovernanceURL:  &govURL,
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Create", mock.Anything, mock.Anything).Return(nil)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var resp AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, externalID, *resp.ExternalID)
		assert.Equal(t, govURL, *resp.GovernanceURL)

		mockRepo.AssertExpectations(t)
	})

	t.Run("invalid request body", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader([]byte("invalid json")))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "invalid request body", resp.Error)
	})

	t.Run("nil client_id when omitted from request", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		reqBody := AgentRequest{
			DisplayName:    "Test Agent",
			Description:    "Test description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Create", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ClientID == nil
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		var resp AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Nil(t, resp.ClientID)

		mockRepo.AssertExpectations(t)
	})

	t.Run("blank client_id returns 400 validation failed", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		emptyClientID := ""
		reqBody := AgentRequest{
			ClientID:       &emptyClientID,
			DisplayName:    "Test Agent",
			Description:    "Test description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "validation failed", resp.Error)
		mockRepo.AssertNotCalled(t, "Create")
	})

	t.Run("conflict error", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		reqBody := AgentRequest{
			ClientID:       ptr.To("duplicate-client"),
			DisplayName:    "Test Agent",
			Description:    "Test description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Create", mock.Anything, mock.Anything).Return(
			storage.NewStorageError("CreateAgent", storage.ErrorKindConflict, nil, "agent with this client_id already exists"),
		)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "conflict", resp.Error)

		mockRepo.AssertExpectations(t)
	})

	t.Run("require_all_scopes round-trips in response", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		serviceID := id.NewServiceID()
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger, serviceID)
		service := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, DisplayName: "Test Service"}

		mockServiceRepo.On("Get", mock.Anything, serviceID).Return(service, nil)
		mockRepo.On("Create", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return len(a.ServiceRequirements) == 1 && a.ServiceRequirements[0].RequireAllScopes
		})).Return(nil)

		bodyBytes, err := json.Marshal(AgentRequest{
			ClientID:    ptr.To("all-scopes-client"),
			DisplayName: "All Scopes Agent",
			Description: "Test agent",
			ServiceRequirements: []ServiceRequirementRequest{{
				ServiceID:        serviceID.String(),
				RequirementType:  "optional",
				RequireAllScopes: true,
			}},
			PermissionSets: validPermissionSetRequests(),
		})
		require.NoError(t, err)

		w := httptest.NewRecorder()
		handler.CreateAgent(w, httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes)))

		require.Equal(t, http.StatusCreated, w.Code)
		var resp AgentResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		require.Len(t, resp.ServiceRequirements, 1)
		assert.True(t, resp.ServiceRequirements[0].RequireAllScopes)
		mockRepo.AssertExpectations(t)
		mockServiceRepo.AssertExpectations(t)
	})

	t.Run("require_all_scopes with required_scopes returns 400", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		bodyBytes, err := json.Marshal(AgentRequest{
			ClientID:    ptr.To("invalid-all-scopes-client"),
			DisplayName: "Invalid All Scopes Agent",
			Description: "Test agent",
			ServiceRequirements: []ServiceRequirementRequest{{
				ServiceID:        id.NewServiceID().String(),
				RequirementType:  "mandatory",
				RequiredScopes:   []string{"x"},
				RequireAllScopes: true,
			}},
			PermissionSets: validPermissionSetRequests(),
		})
		require.NoError(t, err)

		w := httptest.NewRecorder()
		handler.CreateAgent(w, httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes)))

		require.Equal(t, http.StatusBadRequest, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Contains(t, resp.Message, "required_scopes must be empty when require_all_scopes is true")
		mockRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})
}

func TestAgentsHandler_GetAgent(t *testing.T) {
	logger := slog.Default()

	t.Run("successful retrieval", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		agent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "Test description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		mockRepo.On("Get", mock.Anything, agentID).Return(agent, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentID.String(), nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.GetAgent(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, agentID.String(), resp.ID)
		require.NotNil(t, resp.ClientID)
		assert.Equal(t, "test-client", *resp.ClientID)

		mockRepo.AssertExpectations(t)
	})

	t.Run("agent not found", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		notFoundID := id.NewAgentID()
		mockRepo.On("Get", mock.Anything, notFoundID).Return(
			nil,
			storage.NewStorageError("GetAgent", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found"),
		)

		req := httptest.NewRequest(http.MethodGet, "/api/agents/"+notFoundID.String(), nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", notFoundID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.GetAgent(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "agent not found", resp.Error)

		mockRepo.AssertExpectations(t)
	})

	t.Run("empty agent ID", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		req := httptest.NewRequest(http.MethodGet, "/api/agents/", nil)
		rctx := chi.NewRouteContext()
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.GetAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "agent ID is required", resp.Error)
	})
}

func TestAgentsHandler_UpdateAgent(t *testing.T) {
	logger := slog.Default()

	t.Run("successful update", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		existingAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Old Name",
			Description: "Old description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		reqBody := AgentRequest{
			ClientID:       ptr.To("test-client"),
			DisplayName:    "Updated Name",
			Description:    "Updated description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Get", mock.Anything, agentID).Return(existingAgent, nil)
		mockRepo.On("Update", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ID == agentID && a.DisplayName == "Updated Name"
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, agentID.String(), resp.ID)
		assert.Equal(t, "Updated Name", resp.DisplayName)

		mockRepo.AssertExpectations(t)
	})

	t.Run("omitted client_id preserves existing value and passes uniqueness in single-agent mode", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTestWithMultiAgent(mockRepo, mockServiceRepo, logger, false)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		existingAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("existing-client-id")),
			DisplayName: "Old Name",
			Description: "Old description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		reqBody := AgentRequest{
			// ClientID intentionally omitted — should preserve "existing-client-id"
			DisplayName:    "Updated Name",
			Description:    "Updated description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Get", mock.Anything, agentID).Return(existingAgent, nil)
		mockRepo.On("ExistsOtherWithClientID", mock.Anything, id.ClientID("existing-client-id"), &agentID).Return(false, nil)
		mockRepo.On("Update", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ClientID != nil && *a.ClientID == "existing-client-id" && a.DisplayName == "Updated Name"
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		require.NotNil(t, resp.ClientID)
		assert.Equal(t, "existing-client-id", *resp.ClientID)
		assert.Equal(t, "Updated Name", resp.DisplayName)

		mockRepo.AssertExpectations(t)
	})

	t.Run("explicit null client_id clears the stored value", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		existingAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("existing-client")),
			DisplayName: "Old Name",
			Description: "Old description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		bodyBytes := []byte(`{"client_id": null, "display_name": "Updated Name", "description": "Updated description", "permission_sets": [{"permission_set_id": "00000000-0000-0000-0000-000000000001", "requirement_type": "optional"}]}`)

		mockRepo.On("Get", mock.Anything, agentID).Return(existingAgent, nil)
		mockRepo.On("Update", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ClientID == nil && a.DisplayName == "Updated Name"
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		var resp AgentResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Nil(t, resp.ClientID)
		mockRepo.AssertExpectations(t)
	})

	t.Run("agent not found", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		notFoundID := id.NewAgentID()
		reqBody := AgentRequest{
			ClientID:       ptr.To("test-client"),
			DisplayName:    "Test Agent",
			Description:    "Test description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Get", mock.Anything, notFoundID).Return(
			nil,
			storage.NewStorageError("GetAgent", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found"),
		)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+notFoundID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", notFoundID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusNotFound, w.Code)

		mockRepo.AssertExpectations(t)
	})

	t.Run("invalid request body", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader([]byte("invalid json")))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})

	t.Run("blank client_id returns 400 validation failed", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		existingAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("existing-client")),
			DisplayName: "Existing Agent",
			Description: "Existing description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		mockRepo.On("Get", mock.Anything, agentID).Return(existingAgent, nil)

		emptyClientID := ""
		reqBody := AgentRequest{
			ClientID:       &emptyClientID,
			DisplayName:    "Updated Name",
			Description:    "Updated description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "validation failed", resp.Error)
		mockRepo.AssertNotCalled(t, "Update")
		mockRepo.AssertExpectations(t)
	})

	t.Run("preserves CIMD snapshot fields on update", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		existingAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("https://agent.example.com/client")),
			DisplayName: "Test Agent",
			Description: "Test description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		reqBody := AgentRequest{
			ClientID:       ptr.To("https://agent.example.com/client"),
			DisplayName:    "Updated Name",
			Description:    "Updated description",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		mockRepo.On("Get", mock.Anything, agentID).Return(existingAgent, nil)
		mockRepo.On("Update", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ID == agentID && a.DisplayName == "Updated Name"
		})).Return(nil)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()
		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		mockRepo.AssertExpectations(t)
	})
}

func TestAgentsHandler_DeleteAgent(t *testing.T) {
	logger := slog.Default()

	for _, tc := range []struct {
		name    string
		deleted bool
	}{
		{name: "successful deletion", deleted: true},
		{name: "absent agent remains idempotent", deleted: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockRepo := new(MockAgentRepository)
			mockServiceRepo := new(MockProviderRepository)
			handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

			agentID := id.NewAgentID()
			mockRepo.On("Delete", mock.Anything, agentID).Return(tc.deleted, nil)

			req := httptest.NewRequest(http.MethodDelete, "/api/agents/"+agentID.String(), nil)
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("agent-id", agentID.String())
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

			w := httptest.NewRecorder()

			handler.DeleteAgent(w, req)

			assert.Equal(t, http.StatusNoContent, w.Code)
			assert.Empty(t, w.Body.String())

			mockRepo.AssertExpectations(t)
		})
	}

	t.Run("empty agent ID", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		req := httptest.NewRequest(http.MethodDelete, "/api/agents/", nil)
		rctx := chi.NewRouteContext()
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.DeleteAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

func TestAgentsHandler_ListAgents(t *testing.T) {
	logger := slog.Default()

	t.Run("successful list", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID1 := id.NewAgentID()
		agentID2 := id.NewAgentID()
		now := time.Now().UTC()
		agents := []*storage.Agent{
			{
				ID:          agentID1,
				ClientID:    ptr.To(id.ClientID("client-1")),
				DisplayName: "Agent 1",
				Description: "First agent",
				CreatedAt:   now,
				UpdatedAt:   now,
			},
			{
				ID:          agentID2,
				ClientID:    ptr.To(id.ClientID("client-2")),
				DisplayName: "Agent 2",
				Description: "Second agent",
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		}

		mockRepo.On("List", mock.Anything).Return(agents, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
		w := httptest.NewRecorder()

		handler.ListAgents(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp []AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Len(t, resp, 2)
		assert.Equal(t, agentID1.String(), resp[0].ID)
		assert.Equal(t, agentID2.String(), resp[1].ID)

		mockRepo.AssertExpectations(t)
	})

	t.Run("empty list", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		mockRepo.On("List", mock.Anything).Return([]*storage.Agent{}, nil)

		req := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
		w := httptest.NewRecorder()

		handler.ListAgents(w, req)

		assert.Equal(t, http.StatusOK, w.Code)

		var resp []AgentResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Empty(t, resp)

		mockRepo.AssertExpectations(t)
	})

	t.Run("storage error", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		mockRepo.On("List", mock.Anything).Return(
			nil,
			storage.NewStorageError("ListAgents", storage.ErrorKindConnection, nil, "connection failed"),
		)

		req := httptest.NewRequest(http.MethodGet, "/api/agents", nil)
		w := httptest.NewRecorder()

		handler.ListAgents(w, req)

		assert.Equal(t, http.StatusInternalServerError, w.Code)

		mockRepo.AssertExpectations(t)
	})
}

// T033: Unit tests for admin agents handler client_id uniqueness gating.
func TestAgentsHandler_ClientIDUniqueness(t *testing.T) {
	logger := slog.Default()

	t.Run("Create: !multiAgentEnabled + duplicate client_id → 409 Conflict", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTestWithMultiAgent(mockRepo, mockServiceRepo, logger, false)

		mockRepo.On("ExistsOtherWithClientID", mock.Anything, id.ClientID("shared-client"), (*id.AgentID)(nil)).Return(true, nil)

		reqBody := AgentRequest{
			ClientID:       ptr.To("shared-client"),
			DisplayName:    "New Agent",
			Description:    "Duplicate client_id",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("Create: multiAgentEnabled=true + duplicate client_id → no 409", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTestWithMultiAgent(mockRepo, mockServiceRepo, logger, true)

		// GetByClientID must NOT be called when feature is enabled
		mockRepo.On("Create", mock.Anything, mock.Anything).Return(nil)

		reqBody := AgentRequest{
			ClientID:       ptr.To("shared-client"),
			DisplayName:    "New Agent",
			Description:    "Allowed duplicate",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)
		mockRepo.AssertNotCalled(t, "ExistsOtherWithClientID")
		mockRepo.AssertExpectations(t)
	})

	t.Run("Update: !multiAgentEnabled + client_id taken by another agent → 409 Conflict", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTestWithMultiAgent(mockRepo, mockServiceRepo, logger, false)

		targetAgentID := id.NewAgentID()

		targetAgent := &storage.Agent{
			ID:          targetAgentID,
			ClientID:    ptr.To(id.ClientID("old-client")),
			DisplayName: "Target Agent",
			Description: "Being updated",
		}

		mockRepo.On("Get", mock.Anything, targetAgentID).Return(targetAgent, nil)
		mockRepo.On("ExistsOtherWithClientID", mock.Anything, id.ClientID("shared-client"), &targetAgentID).Return(true, nil)

		reqBody := AgentRequest{
			ClientID:       ptr.To("shared-client"),
			DisplayName:    "Target Agent Updated",
			Description:    "Trying to steal client_id",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+targetAgentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		// Inject chi URL param
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", targetAgentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()
		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)
		mockRepo.AssertExpectations(t)
	})

	t.Run("Update: !multiAgentEnabled + client_id belongs to self → no 409", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTestWithMultiAgent(mockRepo, mockServiceRepo, logger, false)

		targetAgentID := id.NewAgentID()
		targetAgent := &storage.Agent{
			ID:          targetAgentID,
			ClientID:    ptr.To(id.ClientID("my-client")),
			DisplayName: "Target Agent",
			Description: "Being updated",
		}

		mockRepo.On("Get", mock.Anything, targetAgentID).Return(targetAgent, nil)
		mockRepo.On("ExistsOtherWithClientID", mock.Anything, id.ClientID("my-client"), &targetAgentID).Return(false, nil)
		mockRepo.On("Update", mock.Anything, mock.Anything).Return(nil)

		reqBody := AgentRequest{
			ClientID:       ptr.To("my-client"),
			DisplayName:    "Target Agent Updated",
			Description:    "Self-update allowed",
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+targetAgentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")

		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", targetAgentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()
		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusOK, w.Code)
		mockRepo.AssertNotCalled(t, "GetByClientID")
		mockRepo.AssertExpectations(t)
	})
}

// T027a: Unit tests for admin handler client_uris validation mapping.
func TestAgentsHandler_ClientURIsValidation(t *testing.T) {
	logger := slog.Default()

	t.Run("Create: malformed client_uri returns 400", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		reqBody := AgentRequest{
			ClientID:       ptr.To("cimd-client"),
			DisplayName:    "CIMD Agent",
			Description:    "Test description",
			ClientURIs:     []string{"not-a-valid-url"},
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "validation failed", resp.Error)
		mockRepo.AssertNotCalled(t, "Create")
	})

	t.Run("Create: duplicate client_uri returns 409", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		mockRepo.On("Create", mock.Anything, mock.Anything).Return(
			storage.NewStorageError("CreateAgent", storage.ErrorKindConflict, nil, "client_uri already registered by another agent"),
		)

		reqBody := AgentRequest{
			DisplayName:    "CIMD Agent",
			Description:    "Test description",
			ClientURIs:     []string{"https://example.com/taken"},
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "conflict", resp.Error)
		mockRepo.AssertExpectations(t)
	})

	t.Run("Update: malformed client_uri returns 400", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()

		reqBody := AgentRequest{
			ClientID:       ptr.To("cimd-update-client"),
			DisplayName:    "CIMD Agent",
			Description:    "Updated description",
			ClientURIs:     []string{"http://bad-scheme.example.com"},
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "validation failed", resp.Error)
		mockRepo.AssertNotCalled(t, "Get")
	})

	t.Run("Update: duplicate client_uri returns 409", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, logger)

		agentID := id.NewAgentID()
		existing := &storage.Agent{
			ID:          agentID,
			DisplayName: "CIMD Agent",
			Description: "Test description",
		}
		mockRepo.On("Get", mock.Anything, agentID).Return(existing, nil)
		mockRepo.On("Update", mock.Anything, mock.Anything).Return(
			storage.NewStorageError("UpdateAgent", storage.ErrorKindConflict, nil, "client_uri already registered by another agent"),
		)

		reqBody := AgentRequest{
			DisplayName:    "CIMD Agent",
			Description:    "Updated description",
			ClientURIs:     []string{"https://example.com/already-taken"},
			PermissionSets: validPermissionSetRequests(),
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusConflict, w.Code)
		var resp ErrorResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
		assert.Equal(t, "conflict", resp.Error)
		mockRepo.AssertExpectations(t)
	})
}

// MockPermissionSetValidator is a mock implementation of PermissionSetValidator.
type MockPermissionSetValidator struct {
	mock.Mock
}

func (m *MockPermissionSetValidator) ValidateIDs(ctx context.Context, ids []id.PermissionSetID) error {
	args := m.Called(ctx, ids)
	return args.Error(0)
}

func (m *MockPermissionSetValidator) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	args := m.Called(ctx, ids)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).([]*storage.PermissionSet), args.Error(1)
}

func (m *MockPermissionSetValidator) ResolveID(_ context.Context, value string) (id.PermissionSetID, error) {
	return id.ParsePermissionSetID(value)
}

func (m *MockPermissionSetValidator) CanonicalIDs(_ context.Context, _ []id.PermissionSetID) (map[id.PermissionSetID]string, error) {
	return map[id.PermissionSetID]string{}, nil
}

// newAgentsHandlerForFR019Test creates an AgentsHandler with a real domain service
// and a non-nil MockPermissionSetValidator so FR-019 coverage checks are exercised.
func newAgentsHandlerForFR019Test(
	mockRepo *MockAgentRepository,
	mockServiceRepo *MockProviderRepository,
	mockPS *MockPermissionSetValidator,
	logger *slog.Logger,
) *AgentsHandler {
	svc := thirdparty.NewThirdpartyOAuth2ProviderService(mockServiceRepo, newTestEncryption(), &encryptionnoop.BranchKeyManager{}, nil, false, logger)
	agentSvc := agents.NewService(mockRepo, svc, logger, true, mockPS).WithCapabilities(testCapabilities)
	return NewAgentsHandler(agentSvc, svc, mockPS, logger)
}

func TestAgentsHandler_FR019_CoverageInvariant(t *testing.T) {
	logger := slog.Default()

	// Shared IDs used across subtests
	serviceAID := id.NewServiceID()
	serviceBID := id.NewServiceID()
	psID1 := id.NewPermissionSetID()

	// Helper: entity returned by provider repo for ValidateServiceRequirements
	serviceAEntity := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceAID,
		DisplayName: "Service A",
		Scopes:      []model.OAuthScope{{ScopeValue: "read"}},
	}

	t.Run("create agent with SR service not covered by any PS returns 400", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		mockPS := new(MockPermissionSetValidator)
		handler := newAgentsHandlerForFR019Test(mockRepo, mockServiceRepo, mockPS, logger)

		// providerService.ValidateServiceRequirements will look up serviceA
		mockServiceRepo.On("Get", mock.Anything, serviceAID).Return(serviceAEntity, nil)

		// convertPermissionSetRequests calls ValidateIDs
		mockPS.On("ValidateIDs", mock.Anything, mock.Anything).Return(nil)

		// validateServiceRequirementsCoverage calls GetByIDs — return PS covering serviceB only
		mockPS.On("GetByIDs", mock.Anything, mock.Anything).Return([]*storage.PermissionSet{
			{
				ID:   psID1,
				Name: "PS1",
				Capabilities: testCapabilities.Entries(psID1,
					capabilitytest.ServiceScope{ServiceID: serviceBID, Scopes: []string{"write"}},
				),
			},
		}, nil)

		reqBody := AgentRequest{
			ClientID:    ptr.To("test-fr019-uncovered"),
			DisplayName: "FR019 Agent",
			Description: "Test agent",
			ServiceRequirements: []ServiceRequirementRequest{
				{ServiceID: serviceAID.String(), RequirementType: "mandatory", RequiredScopes: []string{"read"}},
			},
			PermissionSets: []PermissionSetRequest{
				{PermissionSetID: psID1.String(), RequirementType: "mandatory"},
			},
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "validation failed", resp.Error)
		assert.Contains(t, resp.Message, serviceAID.String())

		mockPS.AssertExpectations(t)
	})

	t.Run("create agent with all SR services covered by PS returns 201", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		mockPS := new(MockPermissionSetValidator)
		handler := newAgentsHandlerForFR019Test(mockRepo, mockServiceRepo, mockPS, logger)

		// providerService.ValidateServiceRequirements looks up serviceA
		mockServiceRepo.On("Get", mock.Anything, serviceAID).Return(serviceAEntity, nil)

		mockPS.On("ValidateIDs", mock.Anything, mock.Anything).Return(nil)

		// PS covers serviceA — invariant satisfied
		mockPS.On("GetByIDs", mock.Anything, mock.Anything).Return([]*storage.PermissionSet{
			{
				ID:   psID1,
				Name: "PS1",
				Capabilities: testCapabilities.Entries(psID1,
					capabilitytest.ServiceScope{ServiceID: serviceAID, Scopes: []string{"read"}},
				),
			},
		}, nil)

		mockRepo.On("Create", mock.Anything, mock.MatchedBy(func(a *storage.Agent) bool {
			return a.ClientID != nil && string(*a.ClientID) == "test-fr019-covered" && len(a.ServiceRequirements) == 1 && len(a.PermissionSets) == 1
		})).Return(nil)

		reqBody := AgentRequest{
			ClientID:    ptr.To("test-fr019-covered"),
			DisplayName: "FR019 Covered Agent",
			Description: "Test agent",
			ServiceRequirements: []ServiceRequirementRequest{
				{ServiceID: serviceAID.String(), RequirementType: "mandatory", RequiredScopes: []string{"read"}},
			},
			PermissionSets: []PermissionSetRequest{
				{PermissionSetID: psID1.String(), RequirementType: "mandatory"},
			},
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusCreated, w.Code)

		mockRepo.AssertExpectations(t)
		mockPS.AssertExpectations(t)
	})

	t.Run("creates an agent with omitted required_scopes for a scope-less service", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		mockPS := new(MockPermissionSetValidator)
		handler := newAgentsHandlerForFR019Test(mockRepo, mockServiceRepo, mockPS, logger)
		scopeLessService := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceAID, DisplayName: "Scope-less Service"}
		mockServiceRepo.On("Get", mock.Anything, serviceAID).Return(scopeLessService, nil)
		mockPS.On("ValidateIDs", mock.Anything, mock.Anything).Return(nil)
		mockPS.On("GetByIDs", mock.Anything, mock.Anything).Return([]*storage.PermissionSet{{
			ID: psID1,
			Capabilities: testCapabilities.Entries(psID1, capabilitytest.ServiceScope{
				ServiceID:       serviceAID,
				RequirementType: storage.RequirementTypeMandatory,
			}),
		}}, nil)
		mockRepo.On("Create", mock.Anything, mock.MatchedBy(func(agent *storage.Agent) bool {
			return len(agent.ServiceRequirements) == 1 && len(agent.ServiceRequirements[0].RequiredScopes) == 0
		})).Return(nil)
		rawBody := fmt.Sprintf(`{
			"client_id": "scope-less-agent",
			"display_name": "Scope-less Agent",
			"description": "Uses a scope-less service",
			"service_requirements": [{"service_id": %q, "requirement_type": "mandatory"}],
			"permission_sets": [{"permission_set_id": %q, "requirement_type": "mandatory"}]
		}`, serviceAID.String(), psID1.String())
		w := httptest.NewRecorder()
		handler.CreateAgent(w, httptest.NewRequest(http.MethodPost, "/api/agents", strings.NewReader(rawBody)))

		require.Equal(t, http.StatusCreated, w.Code)
		mockRepo.AssertExpectations(t)
		mockPS.AssertExpectations(t)
	})

	t.Run("update agent with uncovered SR service returns 400", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		mockPS := new(MockPermissionSetValidator)
		handler := newAgentsHandlerForFR019Test(mockRepo, mockServiceRepo, mockPS, logger)

		agentID := id.NewAgentID()
		now := time.Now().UTC()
		existingAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-fr019-update")),
			DisplayName: "Old Name",
			Description: "Old description",
			CreatedAt:   now,
			UpdatedAt:   now,
		}

		mockRepo.On("Get", mock.Anything, agentID).Return(existingAgent, nil)
		mockServiceRepo.On("Get", mock.Anything, serviceAID).Return(serviceAEntity, nil)
		mockPS.On("ValidateIDs", mock.Anything, mock.Anything).Return(nil)

		// PS covers only serviceB, not serviceA
		mockPS.On("GetByIDs", mock.Anything, mock.Anything).Return([]*storage.PermissionSet{
			{
				ID:   psID1,
				Name: "PS1",
				Capabilities: testCapabilities.Entries(psID1,
					capabilitytest.ServiceScope{ServiceID: serviceBID, Scopes: []string{"write"}},
				),
			},
		}, nil)

		reqBody := AgentRequest{
			ClientID:    ptr.To("test-fr019-update"),
			DisplayName: "Updated Name",
			Description: "Updated description",
			ServiceRequirements: []ServiceRequirementRequest{
				{ServiceID: serviceAID.String(), RequirementType: "mandatory", RequiredScopes: []string{"read"}},
			},
			PermissionSets: []PermissionSetRequest{
				{PermissionSetID: psID1.String(), RequirementType: "mandatory"},
			},
		}
		bodyBytes, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID.String(), bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("agent-id", agentID.String())
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))

		w := httptest.NewRecorder()

		handler.UpdateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "validation failed", resp.Error)
		assert.Contains(t, resp.Message, serviceAID.String())

		mockPS.AssertExpectations(t)
	})

	t.Run("agent with empty permission_sets returns 400 when psService is available", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		mockPS := new(MockPermissionSetValidator)
		handler := newAgentsHandlerForFR019Test(mockRepo, mockServiceRepo, mockPS, logger)

		// providerService.ValidateServiceRequirements looks up serviceA
		mockServiceRepo.On("Get", mock.Anything, serviceAID).Return(serviceAEntity, nil)

		// Use raw JSON with explicit empty permission_sets array — cannot use struct marshaling
		// because omitempty omits nil/empty slices, and we need "permission_sets": [] explicitly.
		rawBody := fmt.Sprintf(`{
			"client_id": "test-fr019-empty-ps",
			"display_name": "FR019 Empty PS Agent",
			"description": "Test agent",
			"service_requirements": [{"service_id": "%s", "requirement_type": "mandatory", "required_scopes": ["read"]}],
			"permission_sets": []
		}`, serviceAID.String())

		req := httptest.NewRequest(http.MethodPost, "/api/agents", strings.NewReader(rawBody))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "validation failed", resp.Error)
		assert.Contains(t, resp.Message, "at least one permission set entry is required")

		// Create should NOT be called when PS list is explicitly empty
		mockRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})

	t.Run("agent with omitted permission_sets (nil) returns 400 when psService is available", func(t *testing.T) {
		mockRepo := new(MockAgentRepository)
		mockServiceRepo := new(MockProviderRepository)
		mockPS := new(MockPermissionSetValidator)
		handler := newAgentsHandlerForFR019Test(mockRepo, mockServiceRepo, mockPS, logger)

		// Use a struct body without permission_sets (omitted via omitempty → nil on decode).
		// FR-006 requires at least one entry; both nil and explicit-empty are rejected.
		rawBody := fmt.Sprintf(`{
			"client_id": "test-fr006-nil-ps",
			"display_name": "FR006 Nil PS Agent",
			"description": "Test agent",
			"service_requirements": [{"service_id": "%s", "requirement_type": "mandatory", "required_scopes": ["read"]}]
		}`, serviceAID.String())

		req := httptest.NewRequest(http.MethodPost, "/api/agents", strings.NewReader(rawBody))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()

		handler.CreateAgent(w, req)

		assert.Equal(t, http.StatusBadRequest, w.Code)

		var resp ErrorResponse
		err := json.NewDecoder(w.Body).Decode(&resp)
		require.NoError(t, err)
		assert.Equal(t, "validation failed", resp.Error)
		// Rejected by FR-006: at least one permission set entry is required
		assert.Contains(t, resp.Message, "at least one permission set entry is required")

		// Create should NOT be called
		mockRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
	})
}

func TestAgentsHandler_CanonicalIDPresentation(t *testing.T) {
	mockRepo := new(MockAgentRepository)
	mockServiceRepo := new(MockProviderRepository)
	handler := newAgentsHandlerForTest(mockRepo, mockServiceRepo, slog.Default())
	agentID := id.NewAgentID()
	serviceID := id.NewServiceID()
	canonicalID := "canonical-agent"
	serviceCanonicalID := "canonical-service"
	agent := &storage.Agent{ID: agentID, CanonicalID: &canonicalID, DisplayName: "Canonical Agent", Description: "Agent", ServiceRequirements: []storage.ServiceRequirement{{ServiceID: serviceID, RequirementType: storage.RequirementTypeMandatory}}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	service := encryptedEntity(serviceID, "Canonical Service", "canonical-service-client", "secret", "https://service.example.com", nil)
	service.CanonicalID = &serviceCanonicalID
	mockRepo.On("GetByCanonicalID", mock.Anything, canonicalID).Return(agent, nil)
	mockRepo.On("Get", mock.Anything, agentID).Return(agent, nil)
	mockServiceRepo.On("Get", mock.Anything, serviceID).Return(service, nil)
	mockServiceRepo.On("GetCanonicalIDs", mock.Anything, []id.ServiceID{serviceID}).Return(map[id.ServiceID]string{serviceID: serviceCanonicalID}, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+canonicalID, nil)
	req.Header.Set("Prefer", "reference-id=canonical")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("agent-id", canonicalID)
	w := httptest.NewRecorder()
	handler.GetAgent(w, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
	require.Equal(t, http.StatusOK, w.Code)
	var response AgentResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
	assert.Equal(t, agentID.String(), response.ID)
	require.NotNil(t, response.CanonicalID)
	assert.Equal(t, canonicalID, *response.CanonicalID)
	assert.Equal(t, serviceCanonicalID, response.ServiceRequirements[0].ServiceID)
	assert.Equal(t, "reference-id=canonical", w.Header().Get("Preference-Applied"))
	assert.Contains(t, w.Header().Get("Vary"), "Prefer")
	mockRepo.AssertExpectations(t)
	mockServiceRepo.AssertExpectations(t)
}

func TestAgentsHandler_CanonicalCreateValidationAndReferenceResolution(t *testing.T) {
	logger := slog.Default()
	t.Run("creates with canonical metadata and a canonical service reference", func(t *testing.T) {
		agentRepo := new(MockAgentRepository)
		serviceRepo := new(MockProviderRepository)
		serviceID := id.NewServiceID()
		handler := newAgentsHandlerForTest(agentRepo, serviceRepo, logger, serviceID)
		canonicalID := "canonical-agent"
		serviceCanonicalID := "canonical-service"
		service := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, DisplayName: "Service"}
		serviceRepo.On("GetByCanonicalID", mock.Anything, serviceCanonicalID).Return(service, nil)
		serviceRepo.On("Get", mock.Anything, serviceID).Return(service, nil)
		agentRepo.On("Create", mock.Anything, mock.MatchedBy(func(agent *storage.Agent) bool {
			return agent.CanonicalID != nil && *agent.CanonicalID == canonicalID && len(agent.ServiceRequirements) == 1 && agent.ServiceRequirements[0].ServiceID == serviceID
		})).Return(nil)
		body, err := json.Marshal(AgentRequest{CanonicalID: &canonicalID, ClientID: ptr.To("canonical-agent-client"), DisplayName: "Canonical Agent", Description: "Agent", ServiceRequirements: []ServiceRequirementRequest{{ServiceID: serviceCanonicalID, RequirementType: "optional"}}, PermissionSets: validPermissionSetRequests()})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		handler.CreateAgent(w, httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(body)))
		require.Equal(t, http.StatusCreated, w.Code)
		var response AgentResponse
		require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
		require.NotNil(t, response.CanonicalID)
		assert.Equal(t, canonicalID, *response.CanonicalID)
		assert.Equal(t, serviceID.String(), response.ServiceRequirements[0].ServiceID)
		agentRepo.AssertExpectations(t)
		serviceRepo.AssertExpectations(t)
	})

	t.Run("rejects a UUID-shaped canonical ID before mutation", func(t *testing.T) {
		agentRepo := new(MockAgentRepository)
		handler := newAgentsHandlerForTest(agentRepo, new(MockProviderRepository), logger)
		invalidCanonicalID := id.NewAgentID().String()
		body, err := json.Marshal(AgentRequest{CanonicalID: &invalidCanonicalID, ClientID: ptr.To("invalid-canonical-client"), DisplayName: "Invalid", Description: "Agent", PermissionSets: validPermissionSetRequests()})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		handler.CreateAgent(w, httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(body)))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		agentRepo.AssertNotCalled(t, "Create")
	})
}

func TestAgentsHandler_CanonicalListDefaultRepresentation(t *testing.T) {
	repo := new(MockAgentRepository)
	handler := newAgentsHandlerForTest(repo, new(MockProviderRepository), slog.Default())
	agent := &storage.Agent{ID: id.NewAgentID(), DisplayName: "UUID Agent", Description: "Agent", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	repo.On("List", mock.Anything).Return([]*storage.Agent{agent}, nil)
	w := httptest.NewRecorder()
	handler.ListAgents(w, httptest.NewRequest(http.MethodGet, "/api/agents", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var response []AgentResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
	require.Len(t, response, 1)
	assert.Equal(t, agent.ID.String(), response[0].ID)
	assert.Nil(t, response[0].CanonicalID)
	assert.Contains(t, w.Header().Get("Vary"), "Prefer")
	repo.AssertExpectations(t)
}

func TestAgentsHandler_CanonicalPreferenceFallback(t *testing.T) {
	repo := new(MockAgentRepository)
	serviceRepo := new(MockProviderRepository)
	handler := newAgentsHandlerForTest(repo, serviceRepo, slog.Default())
	agentID := id.NewAgentID()
	serviceID := id.NewServiceID()
	canonicalID := "fallback-agent"
	agent := &storage.Agent{ID: agentID, CanonicalID: &canonicalID, DisplayName: "Fallback Agent", Description: "Agent", ServiceRequirements: []storage.ServiceRequirement{{ServiceID: serviceID, RequirementType: storage.RequirementTypeMandatory}}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	serviceRepo.On("Get", mock.Anything, serviceID).Return(&model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, DisplayName: "Service"}, nil)
	repo.On("GetByCanonicalID", mock.Anything, canonicalID).Return(agent, nil)
	repo.On("Get", mock.Anything, agentID).Return(agent, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/agents/"+canonicalID, nil)
	request.Header.Set("Prefer", "reference-id=uuid")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("agent-id", canonicalID)
	w := httptest.NewRecorder()
	handler.GetAgent(w, request.WithContext(context.WithValue(request.Context(), chi.RouteCtxKey, rctx)))
	require.Equal(t, http.StatusOK, w.Code)
	var response AgentResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&response))
	assert.Equal(t, serviceID.String(), response.ServiceRequirements[0].ServiceID)
	assert.Empty(t, w.Header().Get("Preference-Applied"))
	assert.Contains(t, w.Header().Get("Vary"), "Prefer")
	repo.AssertExpectations(t)
	serviceRepo.AssertExpectations(t)
}

type canonicalPermissionSetValidator struct {
	ids          map[string]id.PermissionSetID
	sets         map[id.PermissionSetID]*storage.PermissionSet
	canonicalIDs map[id.PermissionSetID]string
}

func (v canonicalPermissionSetValidator) ResolveID(_ context.Context, value string) (id.PermissionSetID, error) {
	if resolved, ok := v.ids[value]; ok {
		return resolved, nil
	}
	return id.ParsePermissionSetID(value)
}

func (v canonicalPermissionSetValidator) ValidateIDs(_ context.Context, ids []id.PermissionSetID) error {
	for _, permissionSetID := range ids {
		if _, ok := v.sets[permissionSetID]; !ok {
			return storage.NewStorageError("ValidateIDs", storage.ErrorKindNotFound, nil, "permission set not found")
		}
	}
	return nil
}

func (v canonicalPermissionSetValidator) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	result := make([]*storage.PermissionSet, 0, len(ids))
	for _, permissionSetID := range ids {
		permissionSet, ok := v.sets[permissionSetID]
		if !ok {
			return nil, storage.NewStorageError("GetByIDs", storage.ErrorKindNotFound, nil, "permission set not found")
		}
		result = append(result, permissionSet)
	}
	return result, nil
}

func (v canonicalPermissionSetValidator) CanonicalIDs(_ context.Context, _ []id.PermissionSetID) (map[id.PermissionSetID]string, error) {
	return v.canonicalIDs, nil
}

func newAgentsHandlerWithCanonicalPermissionSets(agentRepo *MockAgentRepository, serviceRepo *MockProviderRepository, permissionSets interface {
	PermissionSetValidator
	agents.PermissionSetResolver
}) *AgentsHandler {
	providerService := thirdparty.NewThirdpartyOAuth2ProviderService(serviceRepo, newTestEncryption(), &encryptionnoop.BranchKeyManager{}, nil, false, slog.Default())
	agentService := agents.NewService(agentRepo, providerService, slog.Default(), true, permissionSets).WithCapabilities(testCapabilities)
	return NewAgentsHandler(agentService, providerService, permissionSets, slog.Default())
}

func TestAgentsHandler_ResolvesCanonicalReferencesBeforeCreate(t *testing.T) {
	serviceID := id.NewServiceID()
	permissionSetID := id.NewPermissionSetID()
	serviceCanonicalID := "canonical-service"
	permissionSetCanonicalID := "canonical-permission-set"
	service := &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID, DisplayName: "Service"}
	permissionSet := testCapabilities.Set(permissionSetID, "Canonical", capabilitytest.ServiceScope{ServiceID: serviceID})

	for _, tc := range []struct {
		name       string
		serviceRef string
		psRef      string
	}{
		{name: "canonical references", serviceRef: serviceCanonicalID, psRef: permissionSetCanonicalID},
		{name: "UUID references", serviceRef: serviceID.String(), psRef: permissionSetID.String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentRepo := new(MockAgentRepository)
			serviceRepo := new(MockProviderRepository)
			validator := canonicalPermissionSetValidator{ids: map[string]id.PermissionSetID{permissionSetCanonicalID: permissionSetID}, sets: map[id.PermissionSetID]*storage.PermissionSet{permissionSetID: permissionSet}}
			handler := newAgentsHandlerWithCanonicalPermissionSets(agentRepo, serviceRepo, validator)
			if tc.serviceRef == serviceCanonicalID {
				serviceRepo.On("GetByCanonicalID", mock.Anything, serviceCanonicalID).Return(service, nil)
			}
			serviceRepo.On("Get", mock.Anything, serviceID).Return(service, nil)
			agentRepo.On("Create", mock.Anything, mock.MatchedBy(func(agent *storage.Agent) bool {
				return len(agent.ServiceRequirements) == 1 && agent.ServiceRequirements[0].ServiceID == serviceID && len(agent.PermissionSets) == 1 && agent.PermissionSets[0].PermissionSetID == permissionSetID
			})).Return(nil)
			body, err := json.Marshal(AgentRequest{ClientID: ptr.To("reference-agent"), DisplayName: "Reference Agent", Description: "Resolves references", ServiceRequirements: []ServiceRequirementRequest{{ServiceID: tc.serviceRef, RequirementType: "mandatory"}}, PermissionSets: []PermissionSetRequest{{PermissionSetID: tc.psRef, RequirementType: "mandatory"}}})
			require.NoError(t, err)
			writer := httptest.NewRecorder()
			handler.CreateAgent(writer, httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(body)))
			require.Equal(t, http.StatusCreated, writer.Code)
			agentRepo.AssertExpectations(t)
			serviceRepo.AssertExpectations(t)
		})
	}

	t.Run("rejects wrong-type references without creating an agent", func(t *testing.T) {
		agentRepo := new(MockAgentRepository)
		serviceRepo := new(MockProviderRepository)
		handler := newAgentsHandlerForTest(agentRepo, serviceRepo, slog.Default())
		serviceRepo.On("GetByCanonicalID", mock.Anything, "permission-set-id").Return(nil, storage.NewStorageError("GetByCanonicalID", storage.ErrorKindNotFound, nil, "service not found"))
		body, err := json.Marshal(AgentRequest{ClientID: ptr.To("invalid-reference-agent"), DisplayName: "Invalid Reference Agent", Description: "Rejects references", ServiceRequirements: []ServiceRequirementRequest{{ServiceID: "permission-set-id", RequirementType: "mandatory"}}, PermissionSets: validPermissionSetRequests()})
		require.NoError(t, err)
		writer := httptest.NewRecorder()
		handler.CreateAgent(writer, httptest.NewRequest(http.MethodPost, "/api/agents", bytes.NewReader(body)))
		assert.Equal(t, http.StatusBadRequest, writer.Code)
		agentRepo.AssertNotCalled(t, "Create")
		serviceRepo.AssertExpectations(t)
	})
}

func TestAgentsHandler_CanonicalPresentationRendersNestedReferencesSelectively(t *testing.T) {
	agentRepo := new(MockAgentRepository)
	serviceRepo := new(MockProviderRepository)
	canonicalServiceID, fallbackServiceID := id.NewServiceID(), id.NewServiceID()
	canonicalPermissionSetID, fallbackPermissionSetID := id.NewPermissionSetID(), id.NewPermissionSetID()
	agentCanonicalID := "canonical-agent"
	agent := &storage.Agent{ID: id.NewAgentID(), CanonicalID: &agentCanonicalID, DisplayName: "Canonical Agent", Description: "Presentation", ServiceRequirements: []storage.ServiceRequirement{{ServiceID: canonicalServiceID}, {ServiceID: fallbackServiceID}}, PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: canonicalPermissionSetID}, {PermissionSetID: fallbackPermissionSetID}}, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	validator := canonicalPermissionSetValidator{canonicalIDs: map[id.PermissionSetID]string{canonicalPermissionSetID: "canonical-permission-set"}}
	handler := newAgentsHandlerWithCanonicalPermissionSets(agentRepo, serviceRepo, validator)
	agentRepo.On("GetByCanonicalID", mock.Anything, agentCanonicalID).Return(agent, nil)
	agentRepo.On("Get", mock.Anything, agent.ID).Return(agent, nil)
	serviceRepo.On("Get", mock.Anything, canonicalServiceID).Return(&model.ThirdpartyOAuth2ProviderEntity{ID: canonicalServiceID}, nil)
	serviceRepo.On("Get", mock.Anything, fallbackServiceID).Return(&model.ThirdpartyOAuth2ProviderEntity{ID: fallbackServiceID}, nil)
	serviceRepo.On("GetCanonicalIDs", mock.Anything, mock.Anything).Return(map[id.ServiceID]string{canonicalServiceID: "canonical-service"}, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/agents/"+agentCanonicalID, nil)
	req.Header.Set("Prefer", "reference-id=canonical")
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("agent-id", agentCanonicalID)
	writer := httptest.NewRecorder()
	handler.GetAgent(writer, req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx)))
	require.Equal(t, http.StatusOK, writer.Code)
	var response AgentResponse
	require.NoError(t, json.NewDecoder(writer.Body).Decode(&response))
	assert.Equal(t, agent.ID.String(), response.ID)
	assert.Equal(t, "canonical-service", response.ServiceRequirements[0].ServiceID)
	assert.Equal(t, fallbackServiceID.String(), response.ServiceRequirements[1].ServiceID)
	assert.Equal(t, "canonical-permission-set", response.PermissionSets[0].PermissionSetID)
	assert.Equal(t, fallbackPermissionSetID.String(), response.PermissionSets[1].PermissionSetID)
	assert.Equal(t, "reference-id=canonical", writer.Header().Get("Preference-Applied"))
	assert.Contains(t, writer.Header().Get("Vary"), "Prefer")
	agentRepo.AssertExpectations(t)
	serviceRepo.AssertExpectations(t)
}

// agentCapabilityFixture holds a harness with a permission set whose "agent-read" capability is
// mandatory and "agent-write" optional, both on one service.
type agentCapabilityFixture struct {
	*metadataHarness
	setID, readID, writeID string
}

func newAgentCapabilityFixture(t *testing.T) agentCapabilityFixture {
	t.Helper()
	h := newMetadataHarness(t)
	h.createNamedService("agent-service", "agent-service-client")
	group := h.createGroup(`{"name":"Agent","description":"Agent","capabilities":[` +
		`{"canonical_id":"agent-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"agent-service","scopes":["read"]}]},` +
		`{"canonical_id":"agent-write","name":"Write","description":"Write","read_only":false,"service_scopes":[{"service_id":"agent-service","scopes":["read"]}]}]}`)
	set := h.do(http.MethodPost, "/api/permission-sets", `{"canonical_id":"agent-set","name":"Agent set","description":"Agent set","capabilities":[`+
		`{"capability_id":"agent-read","requirement_type":"mandatory"},{"capability_id":"agent-write","requirement_type":"optional"}]}`)
	require.Equal(t, http.StatusCreated, set.Code, set.Body.String())
	return agentCapabilityFixture{metadataHarness: h, setID: h.decode(set)["id"].(string), readID: group.Capabilities[0].ID, writeID: group.Capabilities[1].ID}
}

func agentWithCapabilities(displayName, capabilities string) string {
	entry := `{"permission_set_id":"agent-set","requirement_type":"optional"`
	if capabilities != "" {
		entry += `,"capabilities":` + capabilities
	}
	return `{"display_name":"` + displayName + `","description":"Definition","permission_sets":[` + entry + `}]}`
}

func TestAgentsHandler_PermissionSetCapabilities(t *testing.T) {
	t.Run("stores a tightened subset given by UUID and canonical capability IDs", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Tightened",
			`[{"capability_id":"agent-write","requirement_type":"mandatory"},{"capability_id":"`+f.readID+`","requirement_type":"mandatory"}]`))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		var response AgentResponse
		require.NoError(t, json.Unmarshal(created.Body.Bytes(), &response))
		require.Len(t, response.PermissionSets, 1)
		assert.Equal(t, []AgentCapabilityEntryResponse{
			{CapabilityID: f.writeID, RequirementType: "mandatory"},
			{CapabilityID: f.readID, RequirementType: "mandatory"},
		}, response.PermissionSets[0].Capabilities)

		agentID, err := id.ParseAgentID(response.ID)
		require.NoError(t, err)
		stored, err := f.agents.Get(context.Background(), agentID)
		require.NoError(t, err)
		writeID, err := id.ParseCapabilityID(f.writeID)
		require.NoError(t, err)
		readID, err := id.ParseCapabilityID(f.readID)
		require.NoError(t, err)
		assert.Equal(t, []storage.CapabilityEntry{
			{CapabilityID: writeID, RequirementType: storage.RequirementTypeMandatory},
			{CapabilityID: readID, RequirementType: storage.RequirementTypeMandatory},
		}, stored.PermissionSets[0].Capabilities)

		req := httptest.NewRequest(http.MethodGet, "/api/agents/"+response.ID, nil)
		req.Header.Set("Prefer", "reference-id=canonical")
		got := httptest.NewRecorder()
		f.router.ServeHTTP(got, req)
		require.Equal(t, http.StatusOK, got.Code, got.Body.String())
		var canonical AgentResponse
		require.NoError(t, json.Unmarshal(got.Body.Bytes(), &canonical))
		assert.Equal(t, "agent-set", canonical.PermissionSets[0].PermissionSetID)
		assert.Equal(t, []AgentCapabilityEntryResponse{
			{CapabilityID: "agent-write", RequirementType: "mandatory"},
			{CapabilityID: "agent-read", RequirementType: "mandatory"},
		}, canonical.PermissionSets[0].Capabilities)
		assert.Equal(t, "reference-id=canonical", got.Header().Get("Preference-Applied"))
	})

	t.Run("an entry without capabilities stays without them in responses", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Whole set", ""))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		var raw struct {
			PermissionSets []map[string]json.RawMessage `json:"permission_sets"`
		}
		require.NoError(t, json.Unmarshal(created.Body.Bytes(), &raw))
		require.Len(t, raw.PermissionSets, 1)
		assert.NotContains(t, raw.PermissionSets[0], "capabilities")
	})

	for _, tc := range []struct {
		name         string
		capabilities func(f agentCapabilityFixture) string
		message      string
	}{
		{name: "empty capability list", capabilities: func(agentCapabilityFixture) string { return `[]` }, message: "at least one entry"},
		{name: "null capability list", capabilities: func(agentCapabilityFixture) string { return `null` }, message: "capabilities must not be null"},
		{name: "capability outside the set", capabilities: func(agentCapabilityFixture) string {
			return `[{"capability_id":"read-unknown","requirement_type":"mandatory"}]`
		}, message: "unknown capability_id"},
		{name: "relaxing a mandatory capability", capabilities: func(agentCapabilityFixture) string {
			return `[{"capability_id":"agent-read","requirement_type":"optional"}]`
		}, message: "cannot be optional"},
		{name: "duplicate capability", capabilities: func(f agentCapabilityFixture) string {
			return `[{"capability_id":"agent-write","requirement_type":"optional"},{"capability_id":"` + f.writeID + `","requirement_type":"mandatory"}]`
		}, message: "duplicate"},
		{name: "invalid requirement type", capabilities: func(agentCapabilityFixture) string {
			return `[{"capability_id":"agent-write","requirement_type":"sometimes"}]`
		}, message: "requirement_type"},
	} {
		for _, operation := range []string{"POST", "PUT", "collection PUT"} {
			t.Run(operation+" "+tc.name+" returns 400", func(t *testing.T) {
				f := newAgentCapabilityFixture(t)
				method, path := http.MethodPost, "/api/agents"
				switch operation {
				case "PUT":
					created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Existing", ""))
					require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
					method, path = http.MethodPut, "/api/agents/"+f.decode(created)["id"].(string)
				case "collection PUT":
					method, path = http.MethodPut, "/api/agents?external_id=registry"
				}
				before := f.snapshot()

				recorder := f.do(method, path, agentWithCapabilities("Invalid", tc.capabilities(f)))

				require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				assert.Contains(t, errorMessage(t, recorder).Message, tc.message)
				assert.Equal(t, before, f.snapshot(), "nothing changes")
			})
		}
	}

	t.Run("a capability of another set is rejected", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		f.createGroup(`{"name":"Other","description":"Other","capabilities":[{"canonical_id":"other-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"agent-service","scopes":["read"]}]}]}`)
		recorder := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Foreign", `[{"capability_id":"other-read","requirement_type":"mandatory"}]`))
		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Contains(t, errorMessage(t, recorder).Message, "not in the permission set")
	})

	t.Run("a set update that drops an agent-listed capability returns 409", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Lister", `[{"capability_id":"agent-write","requirement_type":"optional"}]`))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())

		recorder := f.do(http.MethodPut, "/api/permission-sets/agent-set", `{"canonical_id":"agent-set","name":"Agent set","description":"Agent set","capabilities":[{"capability_id":"agent-read","requirement_type":"mandatory"}]}`)
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())

		recorder = f.do(http.MethodPut, "/api/permission-sets/agent-set", `{"canonical_id":"agent-set","name":"Agent set renamed","description":"Agent set","capabilities":[{"capability_id":"agent-read","requirement_type":"mandatory"},{"capability_id":"agent-write","requirement_type":"optional"}]}`)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	})
}

type agentLinksFixture struct {
	agentCapabilityFixture
	serviceID id.ServiceID
	accountID id.ServiceAccountID
}

func newAgentLinksFixture(t *testing.T) agentLinksFixture {
	t.Helper()
	f := newAgentCapabilityFixture(t)
	service := f.do(http.MethodGet, "/api/services/agent-service", "")
	require.Equal(t, http.StatusOK, service.Code, service.Body.String())
	serviceID, err := id.ParseServiceID(f.decode(service)["id"].(string))
	require.NoError(t, err)
	accountID := id.NewServiceAccountID()
	f.agentService.WithServiceAccounts(agentLinksAccountReader{serviceID: serviceID, accountID: accountID})
	return agentLinksFixture{agentCapabilityFixture: f, serviceID: serviceID, accountID: accountID}
}

type agentLinksAccountReader struct {
	serviceID id.ServiceID
	accountID id.ServiceAccountID
}

var _ agents.ServiceAccountReader = agentLinksAccountReader{}

func (r agentLinksAccountReader) Get(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
	if serviceID != r.serviceID || accountID != r.accountID {
		return nil, storage.NewStorageError("GetServiceAccount", storage.ErrorKindNotFound, nil, "account not found")
	}
	return &model.ServiceAccount{ID: r.accountID, ServiceID: r.serviceID}, nil
}

func (f agentLinksFixture) linksJSON() string {
	return `{"` + f.serviceID.String() + `":"` + f.accountID.String() + `"}`
}

func (f agentLinksFixture) body(links string) string {
	body := agentWithCapabilities("Linked agent", "")
	if links == "" {
		return body
	}
	return strings.TrimSuffix(body, "}") + `,"service_account_links":` + links + `}`
}

func (f agentLinksFixture) seed(t *testing.T, links map[id.ServiceID]id.ServiceAccountID) *storage.Agent {
	t.Helper()
	created := f.do(http.MethodPut, "/api/agents?external_id=registry", f.body(""))
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	agentID, err := id.ParseAgentID(f.decode(created)["id"].(string))
	require.NoError(t, err)
	stored, err := f.agents.Get(context.Background(), agentID)
	require.NoError(t, err)
	// Seed through storage so response and clearing tests do not depend on request mapping.
	stored.ServiceAccountLinks = links
	require.NoError(t, f.agents.Update(context.Background(), stored))
	return stored
}

func assertAgentLinksResponse(t *testing.T, recorder *httptest.ResponseRecorder, want map[string]string, list bool) {
	t.Helper()
	var response map[string]json.RawMessage
	if list {
		var responses []map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &responses))
		require.Len(t, responses, 1)
		response = responses[0]
	} else {
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	}
	require.Contains(t, response, "service_account_links", "every Agent response includes the map")
	var got map[string]string
	require.NoError(t, json.Unmarshal(response["service_account_links"], &got))
	require.NotNil(t, got, "an unlinked Agent returns {}, never null")
	assert.Equal(t, want, got)
}

func TestAgentsHandler_ServiceAccountLinksWriteReplacement(t *testing.T) {
	for _, operation := range []string{"POST", "PUT", "reconcile create", "reconcile update", "reconcile replay"} {
		for _, member := range []string{"UUID map", "omitted", "null", "empty"} {
			for _, prefer := range []string{"", "reference-id=canonical"} {
				t.Run(operation+"/"+member+"/"+prefer, func(t *testing.T) {
					f := newAgentLinksFixture(t)
					links := map[id.ServiceID]id.ServiceAccountID{f.serviceID: f.accountID}
					wantStored := map[id.ServiceID]id.ServiceAccountID{}
					wantResponse := map[string]string{}
					memberJSON := ""
					switch member {
					case "UUID map":
						memberJSON = f.linksJSON()
						wantStored = links
						wantResponse[f.serviceID.String()] = f.accountID.String()
					case "null":
						memberJSON = "null"
					case "empty":
						memberJSON = "{}"
					}
					method, path, status := http.MethodPost, "/api/agents", http.StatusCreated
					var existing *storage.Agent
					switch operation {
					case "PUT", "reconcile update", "reconcile replay":
						seedLinks := links
						if operation == "reconcile replay" {
							seedLinks = wantStored
						} else if member == "UUID map" {
							seedLinks = map[id.ServiceID]id.ServiceAccountID{f.serviceID: id.NewServiceAccountID()}
						}
						existing = f.seed(t, seedLinks)
						method, path, status = http.MethodPut, "/api/agents?external_id=registry", http.StatusOK
						if operation == "PUT" {
							path = "/api/agents/" + existing.ID.String()
						}
					case "reconcile create":
						method, path = http.MethodPut, "/api/agents?external_id=registry"
					}
					f.logs.Reset()
					req := httptest.NewRequest(method, path, strings.NewReader(f.body(memberJSON)))
					req.Header.Set("Prefer", prefer)
					recorder := httptest.NewRecorder()
					f.router.ServeHTTP(recorder, req)
					require.Equal(t, status, recorder.Code, recorder.Body.String())
					agentID, err := id.ParseAgentID(f.decode(recorder)["id"].(string))
					require.NoError(t, err)
					stored, err := f.agents.Get(context.Background(), agentID)
					require.NoError(t, err)
					if len(wantStored) == 0 {
						assert.Empty(t, stored.ServiceAccountLinks, "omission, null and {} replace all stored links")
					} else {
						assert.Equal(t, wantStored, stored.ServiceAccountLinks)
					}
					if existing != nil {
						assert.Equal(t, existing.ID, stored.ID)
					}
					if operation == "reconcile replay" {
						assert.Equal(t, existing.CreatedAt, stored.CreatedAt)
						assert.Equal(t, existing.UpdatedAt, stored.UpdatedAt)
						assert.Empty(t, f.logs.String(), "unchanged reconciliation emits no mutation audit")
					}
					assertAgentLinksResponse(t, recorder, wantResponse, false)
				})
			}
		}
	}
}

func TestAgentsHandler_ServiceAccountLinksReadPresentation(t *testing.T) {
	for _, state := range []string{"nil", "empty", "linked"} {
		for _, path := range []string{"read", "list", "filtered list"} {
			for _, prefer := range []string{"", "reference-id=canonical"} {
				t.Run(state+"/"+path+"/"+prefer, func(t *testing.T) {
					f := newAgentLinksFixture(t)
					var links map[id.ServiceID]id.ServiceAccountID
					want := map[string]string{}
					if state != "nil" {
						links = map[id.ServiceID]id.ServiceAccountID{}
					}
					if state == "linked" {
						links[f.serviceID] = f.accountID
						want[f.serviceID.String()] = f.accountID.String()
					}
					stored := f.seed(t, links)
					url := "/api/agents"
					switch path {
					case "read":
						url += "/" + stored.ID.String()
					case "filtered list":
						url += "?external_id=registry"
					}
					req := httptest.NewRequest(http.MethodGet, url, nil)
					req.Header.Set("Prefer", prefer)
					recorder := httptest.NewRecorder()
					f.router.ServeHTTP(recorder, req)
					require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
					if prefer != "" {
						assert.Equal(t, prefer, recorder.Header().Get("Preference-Applied"))
					}
					assertAgentLinksResponse(t, recorder, want, path != "read")
					after, err := f.agents.Get(context.Background(), stored.ID)
					require.NoError(t, err)
					assert.Equal(t, stored, after, "presentation does not rewrite link UUIDs")
				})
			}
		}
	}
}

func TestAgentsHandler_ServiceAccountLinksRejectInvalidMaps(t *testing.T) {
	const serviceID = "880e8400-e29b-41d4-a716-446655440010"
	const accountID = "990e8400-e29b-41d4-a716-446655440020"
	for _, tc := range []struct {
		name, value string
		uuidError   bool
	}{
		{"canonical service key", `{"agent-service":"` + accountID + `"}`, true},
		{"canonical account value", `{"` + serviceID + `":"robot-account"}`, true},
		{"invalid service key", `{"not a UUID":"` + accountID + `"}`, true},
		{"invalid account value", `{"` + serviceID + `":"not a UUID"}`, true},
		{"empty service key", `{"":"` + accountID + `"}`, true},
		{"empty account value", `{"` + serviceID + `":""}`, true},
		{"array", `[]`, false},
		{"string", `"links"`, false},
		{"number", `42`, false},
		{"boolean", `true`, false},
		{"null account", `{"` + serviceID + `":null}`, false},
		{"numeric account", `{"` + serviceID + `":42}`, false},
		{"boolean account", `{"` + serviceID + `":true}`, false},
		{"array account", `{"` + serviceID + `":[]}`, false},
		{"object account", `{"` + serviceID + `":{}}`, false},
	} {
		for _, operation := range []string{"POST", "PUT", "reconcile create", "reconcile update"} {
			t.Run(operation+"/"+tc.name, func(t *testing.T) {
				f := newAgentLinksFixture(t)
				stored := f.seed(t, map[id.ServiceID]id.ServiceAccountID{f.serviceID: f.accountID})
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				method, path := http.MethodPost, "/api/agents"
				switch operation {
				case "PUT":
					method, path = http.MethodPut, "/api/agents/"+stored.ID.String()
				case "reconcile create":
					method, path = http.MethodPut, "/api/agents?external_id=new-registry"
				case "reconcile update":
					method, path = http.MethodPut, "/api/agents?external_id=registry"
				}
				recorder := f.do(method, path, f.body(tc.value))
				assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				if tc.uuidError && recorder.Code == http.StatusBadRequest {
					var response ErrorResponse
					require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
					assert.Equal(t, "validation failed", response.Error)
					assert.Equal(t, "service_account_links keys and values must be UUIDs", response.Message)
				}
				after, err := f.agents.List(context.Background())
				require.NoError(t, err)
				assert.Equal(t, before, after, "invalid link maps cannot partially write an Agent")
			})
		}
	}
}

func TestAgentsHandler_ServiceAccountLinksRejectDuplicateServiceIDs(t *testing.T) {
	for _, operation := range []string{"POST", "PUT", "reconcile create", "reconcile update"} {
		t.Run(operation, func(t *testing.T) {
			f := newAgentLinksFixture(t)
			stored := f.seed(t, map[id.ServiceID]id.ServiceAccountID{f.serviceID: f.accountID})
			before, err := f.agents.List(context.Background())
			require.NoError(t, err)
			serviceID := f.serviceID.String()
			require.NotEqual(t, serviceID, strings.ToUpper(serviceID))
			links := `{"` + serviceID + `":"` + f.accountID.String() + `","` + strings.ToUpper(serviceID) + `":"` + f.accountID.String() + `"}`
			method, path := http.MethodPost, "/api/agents"
			switch operation {
			case "PUT":
				method, path = http.MethodPut, "/api/agents/"+stored.ID.String()
			case "reconcile create":
				method, path = http.MethodPut, "/api/agents?external_id=new-registry"
			case "reconcile update":
				method, path = http.MethodPut, "/api/agents?external_id=registry"
			}
			response := f.do(method, path, f.body(links))
			assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			after, err := f.agents.List(context.Background())
			require.NoError(t, err)
			assert.Equal(t, before, after)
		})
	}
}

func TestAgentsHandler_CapabilityLookupFailuresAreServerErrors(t *testing.T) {
	outage := storage.NewStorageError("ResolveCapabilityCanonicalID", storage.ErrorKindConnection, nil, "connection refused")
	for _, tc := range []struct {
		name       string
		resolveErr error
		status     int
	}{
		{name: "unknown canonical reference", resolveErr: storage.NewStorageError("ResolveCapabilityCanonicalID", storage.ErrorKindNotFound, nil, "capability not found"), status: http.StatusBadRequest},
		{name: "reference lookup outage", resolveErr: outage, status: http.StatusInternalServerError},
		{name: "reference lookup timeout", resolveErr: storage.NewStorageError("ResolveCapabilityCanonicalID", storage.ErrorKindTimeout, nil, "connection refused"), status: http.StatusGatewayTimeout},
		{name: "non-storage reference lookup failure", resolveErr: errors.New("connection refused"), status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agentRepo := new(MockAgentRepository)
			handler := newAgentsHandlerForTest(agentRepo, new(MockProviderRepository), slog.New(slog.DiscardHandler)).
				WithCapabilities(failingCapabilityReferences{CapabilityReferences: permissionSetCapabilities.service, resolveErr: tc.resolveErr})
			body := `{"display_name":"Agent","description":"Agent","permission_sets":[{"permission_set_id":"` + id.NewPermissionSetID().String() +
				`","requirement_type":"optional","capabilities":[{"capability_id":"repo-read","requirement_type":"optional"}]}]}`
			agentID := id.NewAgentID().String()
			for operation, call := range map[string]func(http.ResponseWriter){
				"create": func(w http.ResponseWriter) {
					handler.CreateAgent(w, httptest.NewRequest(http.MethodPost, "/api/agents", strings.NewReader(body)))
				},
				"update": func(w http.ResponseWriter) {
					handler.UpdateAgent(w, withURLParam(httptest.NewRequest(http.MethodPut, "/api/agents/"+agentID, strings.NewReader(body)), "agent-id", agentID))
				},
				"reconcile": func(w http.ResponseWriter) {
					handler.ReconcileAgent(w, httptest.NewRequest(http.MethodPut, "/api/agents?external_id=registry", strings.NewReader(body)))
				},
			} {
				w := httptest.NewRecorder()
				call(w)
				assert.Equal(t, tc.status, w.Code, "%s: %s", operation, w.Body.String())
				if tc.status != http.StatusBadRequest {
					assert.NotContains(t, w.Body.String(), "connection refused", operation)
				}
			}
			agentRepo.AssertNotCalled(t, "Create", mock.Anything, mock.Anything)
			agentRepo.AssertNotCalled(t, "Update", mock.Anything, mock.Anything)
		})
	}
}

// contracts/admin-api.md §§ 2, 5 (FR-014): consent_granularity is optional on writes, derived
// when omitted, and required on responses.
func TestAgentsHandler_ConsentGranularity(t *testing.T) {
	withGranularity := func(body, value string) string {
		return strings.TrimSuffix(body, "}") + `,"consent_granularity":` + value + `}`
	}
	granularity := func(t *testing.T, f agentCapabilityFixture, recorder *httptest.ResponseRecorder) string {
		t.Helper()
		value, ok := f.decode(recorder)["consent_granularity"].(string)
		require.True(t, ok, "the response carries consent_granularity")
		return value
	}
	listed := `[{"capability_id":"agent-write","requirement_type":"optional"}]`

	t.Run("derived as services for a definition without capability lists", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Docs Helper", ""))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		assert.Equal(t, "services", granularity(t, f, created))
	})

	t.Run("derived as capabilities for a definition with a capability list", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Workspace Assistant", listed))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		assert.Equal(t, "capabilities", granularity(t, f, created))
	})

	t.Run("an explicit value is stored", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", withGranularity(agentWithCapabilities("Ops Copilot", ""), `"capabilities"`))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		assert.Equal(t, "capabilities", granularity(t, f, created))
		got := f.do(http.MethodGet, "/api/agents/"+f.decode(created)["id"].(string), "")
		require.Equal(t, http.StatusOK, got.Code, got.Body.String())
		assert.Equal(t, "capabilities", granularity(t, f, got))
	})

	t.Run("a replace that omits the member derives it again", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		created := f.do(http.MethodPost, "/api/agents", withGranularity(agentWithCapabilities("Docs Helper", ""), `"capabilities"`))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		replaced := f.do(http.MethodPut, "/api/agents/"+f.decode(created)["id"].(string), agentWithCapabilities("Docs Helper", ""))
		require.Equal(t, http.StatusOK, replaced.Code, replaced.Body.String())
		assert.Equal(t, "services", granularity(t, f, replaced))
	})

	t.Run("a reconcile that omits the member derives it again", func(t *testing.T) {
		f := newAgentCapabilityFixture(t)
		first := f.do(http.MethodPut, "/api/agents?external_id=registry", withGranularity(agentWithCapabilities("Docs Helper", ""), `"capabilities"`))
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, first.Code, first.Body.String())
		assert.Equal(t, "capabilities", granularity(t, f, first))
		second := f.do(http.MethodPut, "/api/agents?external_id=registry", agentWithCapabilities("Docs Helper", ""))
		require.Equal(t, http.StatusOK, second.Code, second.Body.String())
		assert.Equal(t, "services", granularity(t, f, second))
	})

	for _, value := range []string{`null`, `"other"`, `true`} {
		for _, operation := range []string{"POST", "PUT", "collection PUT"} {
			t.Run(operation+" rejects "+value, func(t *testing.T) {
				f := newAgentCapabilityFixture(t)
				method, path := http.MethodPost, "/api/agents"
				switch operation {
				case "PUT":
					created := f.do(http.MethodPost, "/api/agents", agentWithCapabilities("Existing", ""))
					require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
					method, path = http.MethodPut, "/api/agents/"+f.decode(created)["id"].(string)
				case "collection PUT":
					method, path = http.MethodPut, "/api/agents?external_id=registry"
				}
				before := f.snapshot()

				recorder := f.do(method, path, withGranularity(agentWithCapabilities("Invalid", ""), value))

				require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				assert.Equal(t, "validation failed", errorMessage(t, recorder).Error)
				assert.Contains(t, errorMessage(t, recorder).Message, "consent_granularity")
				assert.Equal(t, before, f.snapshot(), "nothing changes")
			})
		}
	}
}
