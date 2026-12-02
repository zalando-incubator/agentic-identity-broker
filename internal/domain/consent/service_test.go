package consent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// testEncryption is a non-identity test double for EncryptionPort used in domain-layer
// unit tests. It applies an invertible XOR transformation (key byte 0x55) so that
// ciphertext ≠ plaintext, keeping the Secret value-object state machine honest without
// importing any adapter package.
//
// This is NOT a production noop. The runtime noop fallback was removed in Phase 6.
// Adapter-layer and integration tests should use testutil.NewTestEncryptionAdapter(t)
// for real AES-256-GCM roundtrips.
type testEncryption struct{}

type noopBranchKeyManager struct{}

func newNoopBranchKeyManager() *noopBranchKeyManager {
	return &noopBranchKeyManager{}
}

func (m *noopBranchKeyManager) Create(_ context.Context, _ domainencryption.BranchKeySubject) (string, error) {
	return "", nil
}

func (e *testEncryption) Encrypt(_ context.Context, plaintext []byte, _ map[string]string) ([]byte, error) {
	out := make([]byte, len(plaintext))
	for i, b := range plaintext {
		out[i] = b ^ 0x55
	}
	return out, nil
}

func (e *testEncryption) Decrypt(_ context.Context, ciphertext []byte, _ map[string]string) ([]byte, error) {
	out := make([]byte, len(ciphertext))
	for i, b := range ciphertext {
		out[i] = b ^ 0x55
	}
	return out, nil
}

// newTestProviderService wraps a ThirdpartyOAuth2ProviderRepository in a domain service
// with a non-identity test double for encryption. Used in domain-layer tests that exercise
// consent business logic, not encryption correctness.
func newTestProviderService(repo ports.ThirdpartyOAuth2ProviderRepository) *thirdparty.ThirdpartyOAuth2ProviderService {
	return thirdparty.NewThirdpartyOAuth2ProviderService(repo, &testEncryption{}, newNoopBranchKeyManager(), nil, false, slog.New(slog.DiscardHandler))
}

func newTestConsentService(
	agents ports.AgentRepository,
	providers *thirdparty.ThirdpartyOAuth2ProviderService,
	grants ports.UserGrantRepository,
	sessions ports.UserSessionRepository,
	refresh ports.RefreshTokenSessionRepository,
	permissionSets PermissionSetQuerier,
	logger *slog.Logger,
) *Service {
	return NewService(agents, providers, grants, sessions, refresh, permissionSets, logger).
		WithSessionUsabilityEvaluator(sessionUsabilityEvaluatorFunc(unchangedSessionUsability))
}

func unchangedSessionUsability(_ context.Context, sessions []*storage.UserSession, _ ports.UsabilityMode) (map[id.ServiceID]bool, error) {
	result := make(map[id.ServiceID]bool, len(sessions))
	for _, session := range sessions {
		result[session.ServiceID] = session.RequiresReauthentication()
	}
	return result, nil
}

// Mock implementations for testing

type mockAgentRepo struct {
	agents map[id.AgentID]*storage.Agent
	err    error
	getErr error
}

func (m *mockAgentRepo) Create(ctx context.Context, agent *storage.Agent) error {
	if m.err != nil {
		return m.err
	}
	m.agents[agent.ID] = agent.Copy()
	return nil
}

func (m *mockAgentRepo) Get(ctx context.Context, agentID id.AgentID) (*storage.Agent, error) {
	if m.err != nil {
		return nil, m.err
	}
	if m.getErr != nil {
		return nil, m.getErr
	}
	agent, exists := m.agents[agentID]
	if !exists {
		return nil, ports.ErrNotFound
	}
	return agent.Copy(), nil
}

func (m *mockAgentRepo) GetByIDs(_ context.Context, ids []id.AgentID) ([]*storage.Agent, error) {
	if m.err != nil {
		return nil, m.err
	}
	agents := make([]*storage.Agent, 0, len(ids))
	seen := make(map[id.AgentID]bool)
	for _, agentID := range ids {
		if agent := m.agents[agentID]; agent != nil && !seen[agentID] {
			agents = append(agents, agent.Copy())
			seen[agentID] = true
		}
	}
	return agents, nil
}

func (m *mockAgentRepo) Update(ctx context.Context, agent *storage.Agent) error {
	if m.err != nil {
		return m.err
	}
	if _, exists := m.agents[agent.ID]; !exists {
		return ports.ErrNotFound
	}
	m.agents[agent.ID] = agent.Copy()
	return nil
}

func (m *mockAgentRepo) Delete(ctx context.Context, agentID id.AgentID) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	_, exists := m.agents[agentID]
	delete(m.agents, agentID)
	return exists, nil
}

func (m *mockAgentRepo) List(ctx context.Context) ([]*storage.Agent, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]*storage.Agent, 0, len(m.agents))
	for _, agent := range m.agents {
		result = append(result, agent.Copy())
	}
	return result, nil
}

func (m *mockAgentRepo) GetByExternalID(_ context.Context, externalID id.ExternalID) (*storage.Agent, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, agent := range m.agents {
		if agent.ExternalID != nil && *agent.ExternalID == externalID {
			return agent.Copy(), nil
		}
	}
	return nil, storage.NewStorageError("GetByExternalID", storage.ErrorKindNotFound, ports.ErrNotFound, "agent not found")
}

func (m *mockAgentRepo) GetByClientID(ctx context.Context, clientID id.ClientID) (*storage.Agent, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, agent := range m.agents {
		if agent.ClientID != nil && *agent.ClientID == clientID {
			return agent.Copy(), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (m *mockAgentRepo) GetByClientURI(ctx context.Context, uri string) (*storage.Agent, error) {
	return nil, storage.NewStorageError("GetAgentByClientURI", storage.ErrorKindNotFound, ports.ErrNotFound, "not found")
}

func (m *mockAgentRepo) ExistsOtherWithClientID(_ context.Context, _ id.ClientID, _ *id.AgentID) (bool, error) {
	return false, nil
}

type mockServiceRepo struct {
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
	err      error
}

func (m *mockServiceRepo) Create(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
	if m.err != nil {
		return m.err
	}
	m.services[entity.ID] = entity.Copy()
	return nil
}

func (m *mockServiceRepo) Get(ctx context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if m.err != nil {
		return nil, m.err
	}
	entity, exists := m.services[serviceID]
	if !exists {
		return nil, ports.ErrNotFound
	}
	return entity.Copy(), nil
}

func (m *mockServiceRepo) GetByIDs(_ context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	if m.err != nil {
		return nil, m.err
	}
	services := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(ids))
	seen := make(map[id.ServiceID]bool)
	for _, serviceID := range ids {
		if service := m.services[serviceID]; service != nil && !seen[serviceID] {
			services = append(services, service.Copy())
			seen[serviceID] = true
		}
	}
	return services, nil
}

func (m *mockServiceRepo) Update(ctx context.Context, entity *model.ThirdpartyOAuth2ProviderEntity, expectedVersion *int64) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	if _, exists := m.services[entity.ID]; !exists {
		return false, ports.ErrNotFound
	}
	m.services[entity.ID] = entity.Copy()
	return false, nil
}

func (m *mockServiceRepo) Delete(ctx context.Context, serviceID id.ServiceID) error {
	if m.err != nil {
		return m.err
	}
	delete(m.services, serviceID)
	return nil
}

func (m *mockServiceRepo) List(ctx context.Context) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]*model.ThirdpartyOAuth2ProviderEntity, 0, len(m.services))
	for _, entity := range m.services {
		result = append(result, entity.Copy())
	}
	return result, nil
}

func (m *mockServiceRepo) FindByProtectedResource(ctx context.Context, resourceURI string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, entity := range m.services {
		for _, resource := range entity.ProtectedResources {
			if resource == resourceURI {
				return entity.Copy(), nil
			}
		}
	}
	return nil, ports.ErrNotFound
}

func (m *mockServiceRepo) AddProtectedResource(_ context.Context, _ id.ServiceID, _ string) (ports.ProtectedResourceMutationResult, error) {
	return ports.ProtectedResourceMutationResult{}, m.err
}

func (m *mockServiceRepo) RemoveProtectedResource(_ context.Context, _ id.ServiceID, _ string) (ports.ProtectedResourceMutationResult, error) {
	return ports.ProtectedResourceMutationResult{}, m.err
}

func (m *mockServiceRepo) RenameProtectedResource(_ context.Context, _ id.ServiceID, _, _ string) (ports.ProtectedResourceMutationResult, error) {
	return ports.ProtectedResourceMutationResult{}, m.err
}

func (m *mockServiceRepo) ListProtectedResources(_ context.Context, _ id.ServiceID) ([]string, int64, error) {
	return nil, 0, m.err
}

type mockPermissionSetService struct {
	permissionSets map[id.PermissionSetID]*storage.PermissionSet
	err            error
}

func (m *mockPermissionSetService) Create(ctx context.Context, ps *storage.PermissionSet) error {
	if m.err != nil {
		return m.err
	}
	m.permissionSets[ps.ID] = ps.Copy()
	return nil
}

func (m *mockPermissionSetService) Get(ctx context.Context, psID id.PermissionSetID) (*storage.PermissionSet, error) {
	if m.err != nil {
		return nil, m.err
	}
	ps, exists := m.permissionSets[psID]
	if !exists {
		return nil, ports.ErrNotFound
	}
	return ps.Copy(), nil
}

func (m *mockPermissionSetService) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]*storage.PermissionSet, 0)
	for _, id := range ids {
		if ps, exists := m.permissionSets[id]; exists {
			result = append(result, ps.Copy())
		}
	}
	return result, nil
}

func (m *mockPermissionSetService) Update(ctx context.Context, ps *storage.PermissionSet) error {
	if m.err != nil {
		return m.err
	}
	if _, exists := m.permissionSets[ps.ID]; !exists {
		return ports.ErrNotFound
	}
	m.permissionSets[ps.ID] = ps.Copy()
	return nil
}

func (m *mockPermissionSetService) Delete(ctx context.Context, psID id.PermissionSetID) error {
	if m.err != nil {
		return m.err
	}
	delete(m.permissionSets, psID)
	return nil
}

type mockPermissionSetRepository struct {
	*mockPermissionSetService
}

func (m *mockPermissionSetRepository) Delete(_ context.Context, psID id.PermissionSetID) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	_, exists := m.permissionSets[psID]
	delete(m.permissionSets, psID)
	return exists, nil
}

func (m *mockPermissionSetService) List(ctx context.Context, serviceID id.ServiceID) ([]*storage.PermissionSet, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]*storage.PermissionSet, 0)
	for _, ps := range m.permissionSets {
		result = append(result, ps.Copy())
	}
	return result, nil
}

func (m *mockPermissionSetService) ValidateIDs(ctx context.Context, ids []id.PermissionSetID) error {
	if m.err != nil {
		return m.err
	}
	return nil
}

func (m *mockPermissionSetService) CountAgentsReferencingPermissionSet(_ context.Context, _ id.PermissionSetID) (int, error) {
	return 0, nil
}

func (m *mockPermissionSetService) CountGrantsReferencingPermissionSet(_ context.Context, _ id.PermissionSetID) (int, error) {
	return 0, nil
}

func (m *mockPermissionSetService) CountPermissionSetsForService(_ context.Context, _ id.ServiceID) (int, error) {
	return 0, nil
}

func (m *mockPermissionSetService) Close() {
	// no-op
}

type mockUserSessionRepo struct {
	ports.UserSessionRepository
	sessions map[id.SessionID]*storage.UserSession
	err      error
}

func (m *mockUserSessionRepo) Create(ctx context.Context, session *storage.UserSession) error {
	if m.err != nil {
		return m.err
	}
	m.sessions[session.ID] = session
	return nil
}

func (m *mockUserSessionRepo) Get(ctx context.Context, id id.SessionID) (*storage.UserSession, error) {
	if m.err != nil {
		return nil, m.err
	}
	session, exists := m.sessions[id]
	if !exists {
		return nil, ports.ErrNotFound
	}
	return session, nil
}

func (m *mockUserSessionRepo) FindByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
	if m.err != nil {
		return nil, m.err
	}
	for _, session := range m.sessions {
		if session.Principal == principal && session.ServiceID == serviceID {
			return session, nil
		}
	}
	return nil, nil
}

func (m *mockUserSessionRepo) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]*storage.UserSession, 0)
	for _, session := range m.sessions {
		if session.Principal == principal {
			result = append(result, session)
		}
	}
	return result, nil
}

func (m *mockUserSessionRepo) ListActiveByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := make([]*storage.UserSession, 0)
	for _, session := range m.sessions {
		if session.Principal == principal && !session.RequiresReauthentication() {
			result = append(result, session)
		}
	}
	return result, nil
}

func (m *mockUserSessionRepo) ListSummariesByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error) {
	sessions, err := m.ListByPrincipal(ctx, principal)
	if err != nil {
		return nil, err
	}
	summaries := make([]*storage.UserSessionSummary, 0, len(sessions))
	for _, session := range sessions {
		summaries = append(summaries, storage.NewUserSessionSummary(session, "", 0))
	}
	return summaries, nil
}

func (m *mockUserSessionRepo) Delete(ctx context.Context, id id.SessionID) error {
	if m.err != nil {
		return m.err
	}
	delete(m.sessions, id)
	return nil
}

func (m *mockUserSessionRepo) DeleteByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) error {
	if m.err != nil {
		return m.err
	}
	for sessionID, session := range m.sessions {
		if session.Principal == principal && session.ServiceID == serviceID {
			delete(m.sessions, sessionID)
			return nil
		}
	}
	return ports.ErrNotFound
}

func (m *mockUserSessionRepo) CountByService(ctx context.Context, serviceID id.ServiceID) (int, error) {
	if m.err != nil {
		return 0, m.err
	}
	count := 0
	for _, session := range m.sessions {
		if session.ServiceID == serviceID && !session.RequiresReauthentication() {
			count++
		}
	}
	return count, nil
}

type mockGrantRepo struct {
	grants                      map[id.GrantID]*storage.UserGrant
	err                         error
	createCalls                 int
	updateCalls                 int
	findCalls                   int
	deleteCalls                 int
	findByPrincipalAndAgentFunc func(context.Context, id.Principal, id.AgentID) (*storage.UserGrant, error)
}

func (m *mockGrantRepo) Create(ctx context.Context, grant *storage.UserGrant) error {
	if m.err != nil {
		return m.err
	}
	m.createCalls++
	if grant.ID.IsZero() {
		grant.ID = id.NewGrantID()
	}
	stored := grant.Copy()
	for _, existing := range m.grants {
		if existing.Principal == grant.Principal && existing.AgentID == grant.AgentID {
			stored.ID = existing.ID
			stored.CreatedAt = existing.CreatedAt
			break
		}
	}
	m.grants[stored.ID] = stored
	grant.ID = stored.ID
	grant.CreatedAt = stored.CreatedAt
	grant.UpdatedAt = stored.UpdatedAt
	grant.ValidUntil = nil
	if stored.ValidUntil != nil {
		validUntil := *stored.ValidUntil
		grant.ValidUntil = &validUntil
	}
	return nil
}

func (m *mockGrantRepo) Get(ctx context.Context, grantID id.GrantID) (*storage.UserGrant, error) {
	if m.err != nil {
		return nil, m.err
	}
	grant, exists := m.grants[grantID]
	if !exists {
		return nil, ports.ErrNotFound
	}
	return grant.Copy(), nil
}

func (m *mockGrantRepo) Update(ctx context.Context, grant *storage.UserGrant) error {
	if m.err != nil {
		return m.err
	}
	m.updateCalls++
	existing, exists := m.grants[grant.ID]
	if !exists {
		return ports.ErrNotFound
	}
	stored := grant.Copy()
	stored.CreatedAt = existing.CreatedAt
	m.grants[stored.ID] = stored
	grant.ID = stored.ID
	grant.CreatedAt = stored.CreatedAt
	grant.UpdatedAt = stored.UpdatedAt
	grant.ValidUntil = nil
	if stored.ValidUntil != nil {
		validUntil := *stored.ValidUntil
		grant.ValidUntil = &validUntil
	}
	return nil
}

func (m *mockGrantRepo) Delete(ctx context.Context, grantID id.GrantID) error {
	if m.err != nil {
		return m.err
	}
	delete(m.grants, grantID)
	return nil
}

func (m *mockGrantRepo) ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := []*storage.UserGrant{}
	for _, grant := range m.grants {
		if grant.Principal == principal && grant.AgentID == agentID {
			result = append(result, grant.Copy())
		}
	}
	return result, nil
}

func (m *mockGrantRepo) FindByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	m.findCalls++
	if m.findByPrincipalAndAgentFunc != nil {
		return m.findByPrincipalAndAgentFunc(ctx, principal, agentID)
	}
	if m.err != nil {
		return nil, m.err
	}
	for _, grant := range m.grants {
		if grant.Principal == principal && grant.AgentID == agentID {
			return grant.Copy(), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (m *mockGrantRepo) DeleteByAgent(ctx context.Context, agentID id.AgentID) error {
	if m.err != nil {
		return m.err
	}
	for grantKey, grant := range m.grants {
		if grant.AgentID == agentID {
			delete(m.grants, grantKey)
		}
	}
	return nil
}

func (m *mockGrantRepo) ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := []storage.UserGrant{}
	for _, grant := range m.grants {
		if grant.Principal == principal && grant.IsActive() {
			result = append(result, *grant.Copy())
		}
	}
	return result, nil
}

func (m *mockGrantRepo) CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error) {
	if m.err != nil {
		return 0, m.err
	}
	uniqueAgents := make(map[id.AgentID]bool)
	for _, grant := range m.grants {
		if grant.Principal != principal {
			continue
		}
		for _, entry := range grant.GrantedPermissionSets {
			for _, svcID := range entry.IncludedServiceIDs {
				if svcID == serviceID {
					uniqueAgents[grant.AgentID] = true
				}
			}
		}
	}
	return len(uniqueAgents), nil
}

func (m *mockGrantRepo) ListByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error) {
	if m.err != nil {
		return nil, m.err
	}
	uniqueAgents := make(map[id.AgentID]bool)
	for _, grant := range m.grants {
		if grant.Principal != principal {
			continue
		}
		for _, entry := range grant.GrantedPermissionSets {
			for _, svcID := range entry.IncludedServiceIDs {
				if svcID == serviceID {
					uniqueAgents[grant.AgentID] = true
				}
			}
		}
	}
	agentIDs := make([]id.AgentID, 0, len(uniqueAgents))
	for agentID := range uniqueAgents {
		agentIDs = append(agentIDs, agentID)
	}
	return agentIDs, nil
}

func (m *mockGrantRepo) DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	m.deleteCalls++
	if m.err != nil {
		return nil, m.err
	}
	for grantID, grant := range m.grants {
		if grant.Principal == principal && grant.AgentID == agentID {
			deleted := grant.Copy()
			delete(m.grants, grantID)
			return deleted, nil
		}
	}
	return nil, storage.NewStorageError("DeleteUserGrant", storage.ErrorKindNotFound, ports.ErrNotFound, "grant not found")
}

func (m *mockGrantRepo) CountGrantsReferencingPermissionSet(_ context.Context, psID id.PermissionSetID) (int, error) {
	count := 0
	for _, grant := range m.grants {
		for _, entry := range grant.GrantedPermissionSets {
			if entry.PermissionSetID == psID {
				count++
				break
			}
		}
	}
	return count, nil
}

type mockSessionRepo struct {
	ports.UserSessionRepository
	findFunc  func(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error)
	activeIDs []id.ServiceID
	listErr   error
}

func (m *mockSessionRepo) FindByPrincipalAndService(ctx context.Context, p id.Principal, svcID id.ServiceID) (*storage.UserSession, error) {
	if m.findFunc != nil {
		return m.findFunc(ctx, p, svcID)
	}
	return nil, nil
}

func (m *mockSessionRepo) Create(_ context.Context, _ *storage.UserSession) error { return nil }
func (m *mockSessionRepo) Get(_ context.Context, _ id.SessionID) (*storage.UserSession, error) {
	return nil, nil
}
func (m *mockSessionRepo) ListByPrincipal(_ context.Context, _ id.Principal) ([]*storage.UserSession, error) {
	return nil, nil
}
func (m *mockSessionRepo) ListSummariesByPrincipal(_ context.Context, _ id.Principal) ([]*storage.UserSessionSummary, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	summaries := make([]*storage.UserSessionSummary, 0, len(m.activeIDs))
	for _, serviceID := range m.activeIDs {
		summaries = append(summaries, &storage.UserSessionSummary{ServiceID: serviceID})
	}
	return summaries, nil
}
func (m *mockSessionRepo) Delete(_ context.Context, _ id.SessionID) error { return nil }
func (m *mockSessionRepo) DeleteByPrincipalAndService(_ context.Context, _ id.Principal, _ id.ServiceID) error {
	return nil
}
func (m *mockSessionRepo) CountByService(_ context.Context, _ id.ServiceID) (int, error) {
	return 0, nil
}
func (m *mockSessionRepo) ListActiveByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	sessions := make([]*storage.UserSession, 0, len(m.activeIDs))
	for _, serviceID := range m.activeIDs {
		sessions = append(sessions, &storage.UserSession{Principal: principal, ServiceID: serviceID})
	}
	return sessions, nil
}

// Test cases

func TestService_GetAgentConsentDetail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	principal := id.Principal("user@example.com")

	githubID := id.NewServiceID()
	googleID := id.NewServiceID()
	agentID := id.NewAgentID()
	permissionSetID := id.NewPermissionSetID()
	permissionSetService := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
		permissionSetID: {
			ID:          permissionSetID,
			Name:        "Test Permission Set",
			Description: "Covers the test services",
			ServiceScopes: []storage.ServiceScope{
				{ServiceID: githubID, Scopes: []string{"read:user", "repo"}, RequirementType: storage.RequirementTypeMandatory},
				{ServiceID: googleID, Scopes: []string{"email"}, RequirementType: storage.RequirementTypeOptional},
			},
		},
	}}

	agent := &storage.Agent{
		ID:          agentID,
		ClientID:    ptr.To(id.ClientID("agent-client")),
		DisplayName: "Test Agent",
		Description: "desc",
		ServiceRequirements: []storage.ServiceRequirement{
			{ServiceID: githubID, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"read:user", "repo"}},
			{ServiceID: googleID, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"email"}},
		},
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: permissionSetID,
			RequirementType: storage.RequirementTypeMandatory,
		}},
	}

	github := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          githubID,
		DisplayName: "GitHub",
		Scopes:      []model.OAuthScope{{ScopeValue: "read:user", Description: "Read user"}, {ScopeValue: "repo", Description: "Repos"}},
		Secret:      model.NewEncryptedSecret([]byte("cipher")),
	}
	google := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          googleID,
		DisplayName: "Google",
		Scopes:      []model.OAuthScope{{ScopeValue: "email", Description: "View email"}},
		Secret:      model.NewEncryptedSecret([]byte("cipher")),
	}

	t.Run("agent not found", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		_, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.ErrorIs(t, err, ErrAgentNotFound)
	})

	t.Run("no service requirements returns empty slice", func(t *testing.T) {
		t.Parallel()
		agentNoReqs := &storage.Agent{ID: agentID, ClientID: ptr.To(id.ClientID("c")), DisplayName: "A", PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: permissionSetID, RequirementType: storage.RequirementTypeMandatory}}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agentNoReqs}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.NoError(t, err)
		assert.Equal(t, agentNoReqs.ID, detail.Agent.ID)
		assert.Empty(t, detail.ServiceRequirements)
	})

	t.Run("only active service sessions are connected", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{githubID: github, googleID: google}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{activeIDs: []id.ServiceID{githubID}, findFunc: func(_ context.Context, _ id.Principal, _ id.ServiceID) (*storage.UserSession, error) {
				return nil, storage.NewStorageError("FindByPrincipalAndService", storage.ErrorKindConnection, nil, "unnecessary full session lookup")
			}},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.NoError(t, err)
		require.Len(t, detail.ServiceRequirements, 2)
		assert.Equal(t, []id.ServiceID{githubID}, detail.ActiveSessionServiceIDs)
		connected := make(map[id.ServiceID]bool)
		for _, requirement := range detail.ServiceRequirements {
			connected[requirement.ServiceID] = requirement.IsConnected
		}
		assert.True(t, connected[githubID])
		assert.False(t, connected[googleID])
	})

	t.Run("no session shows IsConnected false", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{githubID: github, googleID: google}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.NoError(t, err)
		require.Len(t, detail.ServiceRequirements, 2)
		for _, r := range detail.ServiceRequirements {
			assert.False(t, r.IsConnected)
		}
	})

	t.Run("missing service is skipped", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{githubID: github}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.NoError(t, err)
		require.Len(t, detail.ServiceRequirements, 1)
		assert.Equal(t, githubID, detail.ServiceRequirements[0].ServiceID)
	})

	t.Run("scope descriptions are populated", func(t *testing.T) {
		t.Parallel()
		singleReqAgent := &storage.Agent{
			ID:       agentID,
			ClientID: ptr.To(id.ClientID("c")),
			ServiceRequirements: []storage.ServiceRequirement{
				{ServiceID: githubID, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"read:user"}},
			},
			PermissionSets: []storage.AgentPermissionSetEntry{{
				PermissionSetID: permissionSetID,
				RequirementType: storage.RequirementTypeMandatory,
			}},
		}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: singleReqAgent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{githubID: github}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.NoError(t, err)
		require.Len(t, detail.ServiceRequirements, 1)
		require.Len(t, detail.ServiceRequirements[0].RequiredScopes, 1)
		assert.Equal(t, "read:user", detail.ServiceRequirements[0].RequiredScopes[0].Name)
		assert.Equal(t, "Read user", detail.ServiceRequirements[0].RequiredScopes[0].Description)
	})

	t.Run("active session lookup error propagates", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{githubID: github, googleID: google}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockSessionRepo{listErr: storage.NewStorageError("ListActiveByPrincipal", storage.ErrorKindConnection, nil, "db down")},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)
		_, err := svc.GetAgentConsentDetail(ctx, agentID, principal)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "failed to list sessions")
	})
}

func TestService_GetAgentConsentDetail_Errors(t *testing.T) {
	t.Parallel()

	agentID := id.NewAgentID()
	permissionlessAgent := &storage.Agent{ID: agentID}
	tests := []struct {
		name   string
		agents map[id.AgentID]*storage.Agent
		want   error
	}{
		{
			name:   "agent not found",
			agents: map[id.AgentID]*storage.Agent{},
			want:   ErrAgentNotFound,
		},
		{
			name:   "agent without permission sets",
			agents: map[id.AgentID]*storage.Agent{agentID: permissionlessAgent},
			want:   ErrMissingMandatoryPS,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestConsentService(&mockAgentRepo{agents: tt.agents}, nil, nil, nil, nil, nil, slog.Default())
			detail, err := svc.GetAgentConsentDetail(context.Background(), agentID, id.Principal("user@example.com"))
			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, detail)
		})
	}
}

func TestService_GrantConsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	agentID := id.NewAgentID()
	serviceID1 := id.NewServiceID()

	permissionSetID := id.NewPermissionSetID()
	agent := &storage.Agent{
		ID:          agentID,
		ClientID:    ptr.To(id.ClientID("test-client")),
		DisplayName: "Test Agent",
		Description: "A test agent",
		PermissionSets: []storage.AgentPermissionSetEntry{{
			PermissionSetID: permissionSetID,
			RequirementType: storage.RequirementTypeOptional,
		}},
	}

	service1 := &model.ThirdpartyOAuth2ProviderEntity{
		ID:          serviceID1,
		DisplayName: "GitHub",
		ClientID:    id.ClientID("github-client"),
		IssuerURI:   "https://github.com",
		Discovery:   model.DiscoveryConfig{EnableDiscovery: true},
		Scopes: []model.OAuthScope{
			{ScopeValue: "repo", Description: "Repository access"},
			{ScopeValue: "user:email", Description: "Email access"},
		},
		Secret: model.NewEncryptedSecret([]byte("test-ciphertext")),
	}

	t.Run("create new grant", func(t *testing.T) {
		t.Parallel()

		future := time.Now().Add(24 * time.Hour)
		includedServiceID := id.NewServiceID()
		sessionID := id.NewSessionID()
		psRepo := &mockPermissionSetService{
			permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
				permissionSetID: {
					ID:          permissionSetID,
					Name:        "Test PS",
					Description: "A test permission set",
					ServiceScopes: []storage.ServiceScope{
						{ServiceID: includedServiceID, Scopes: []string{"repo"}, RequirementType: storage.RequirementTypeOptional},
					},
				},
			},
		}
		sessionRepo := &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{
			sessionID: {
				ID:                    sessionID,
				Principal:             id.Principal("user@example.com"),
				ServiceID:             includedServiceID,
				EncryptedRefreshToken: []byte("refresh"),
			},
		}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{serviceID1: service1}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			sessionRepo,
			&mockConsentRefreshRepo{},
			psRepo,
			slog.Default(),
		)

		req := &GrantRequest{
			Principal:             id.Principal("user@example.com"),
			AgentID:               agentID,
			ValidUntil:            &future,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: permissionSetID, IncludedServiceIDs: []id.ServiceID{includedServiceID}}},
		}

		grant, err := svc.GrantConsent(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, grant)
		assert.Equal(t, id.Principal("user@example.com"), grant.Principal)
		assert.Equal(t, agentID, grant.AgentID)
		assert.Len(t, grant.GrantedPermissionSets, 1)
	})

	t.Run("scope-less mandatory service requires an active session", func(t *testing.T) {
		psID := id.NewPermissionSetID()
		sessionID := id.NewSessionID()
		scopeLessAgent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("scope-less-agent")),
			DisplayName: "Scope-less Agent",
			Description: "Requires a scope-less service",
			ServiceRequirements: []storage.ServiceRequirement{{
				ServiceID:       serviceID1,
				RequirementType: storage.RequirementTypeMandatory,
			}},
			PermissionSets: []storage.AgentPermissionSetEntry{{
				PermissionSetID: psID,
				RequirementType: storage.RequirementTypeMandatory,
			}},
		}
		permissionSet := &storage.PermissionSet{
			ID:          psID,
			Name:        "Scope-less session",
			Description: "Requires only a provider session",
			ServiceScopes: []storage.ServiceScope{{
				ServiceID:       serviceID1,
				RequirementType: storage.RequirementTypeMandatory,
			}},
		}
		newService := func(sessions map[id.SessionID]*storage.UserSession) *Service {
			return newTestConsentService(
				&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: scopeLessAgent}},
				newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{serviceID1: {ID: serviceID1, DisplayName: "Scope-less IdP"}}}),
				&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
				&mockUserSessionRepo{sessions: sessions},
				&mockConsentRefreshRepo{},
				&mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{psID: permissionSet}},
				slog.Default(),
			)
		}
		req := &GrantRequest{
			Principal: id.Principal("user@example.com"),
			AgentID:   agentID,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
				PermissionSetID:    psID,
				IncludedServiceIDs: []id.ServiceID{serviceID1},
			}},
		}

		grant, err := newService(map[id.SessionID]*storage.UserSession{}).GrantConsent(ctx, req)
		require.ErrorIs(t, err, ErrUnconnectedServices)
		assert.Nil(t, grant)

		grant, err = newService(map[id.SessionID]*storage.UserSession{sessionID: {
			ID:                    sessionID,
			Principal:             req.Principal,
			ServiceID:             serviceID1,
			EncryptedRefreshToken: []byte("refresh"),
		}}).GrantConsent(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, grant)
	})

	t.Run("invalid scopes", func(t *testing.T) {
		t.Parallel()

		psID := id.NewPermissionSetID()
		validSvcID := id.NewServiceID()
		invalidSvcID := id.NewServiceID() // not in PS ServiceScopes

		ps := &storage.PermissionSet{
			ID:          psID,
			Name:        "Test PS",
			Description: "A test permission set",
			ServiceScopes: []storage.ServiceScope{
				{ServiceID: validSvcID, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional},
			},
		}
		psRepo := &mockPermissionSetService{
			permissionSets: map[id.PermissionSetID]*storage.PermissionSet{psID: ps},
		}
		psService := permissionset.NewPermissionSetService(&mockPermissionSetRepository{psRepo}, &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}, slog.Default())
		defer psService.Close()

		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{serviceID1: service1}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			nil,
			&mockConsentRefreshRepo{},
			psService,
			slog.Default(),
		)

		req := &GrantRequest{
			Principal:             id.Principal("user@example.com"),
			AgentID:               agentID,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{invalidSvcID}}},
		}

		grant, err := svc.GrantConsent(ctx, req)
		assert.ErrorIs(t, err, ErrInvalidScopes)
		assert.Nil(t, grant)
	})

	t.Run("agent not found", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		req := &GrantRequest{
			Principal:             id.Principal("user@example.com"),
			AgentID:               id.NewAgentID(),
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
		}

		grant, err := svc.GrantConsent(ctx, req)
		assert.Error(t, err)
		assert.Nil(t, grant)
		assert.ErrorIs(t, err, ErrAgentNotFound)
	})

	t.Run("empty included services returns ErrGrantValidation", func(t *testing.T) {
		t.Parallel()
		psID := id.NewPermissionSetID()
		agentWithLocalSet := agent.Copy()
		agentWithLocalSet.PermissionSets = []storage.AgentPermissionSetEntry{{
			PermissionSetID: psID,
			RequirementType: storage.RequirementTypeOptional,
		}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agentWithLocalSet}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{serviceID1: service1}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{}},
			&mockConsentRefreshRepo{},
			&mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
				psID: {
					ID:            psID,
					Name:          "Test PS",
					Description:   "A test permission set",
					ServiceScopes: []storage.ServiceScope{{ServiceID: serviceID1, Scopes: []string{"repo"}, RequirementType: storage.RequirementTypeOptional}},
				},
			}},
			slog.Default(),
		)

		req := &GrantRequest{
			Principal: id.Principal("user@example.com"),
			AgentID:   agentID,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
				{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{}},
			},
		}

		_, err := svc.GrantConsent(ctx, req)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrGrantValidation)
	})

	t.Run("matching existing grant is a no-op", func(t *testing.T) {
		t.Parallel()
		existingGrantID := id.NewGrantID()
		createdAt := time.Now().Add(-2 * time.Hour).UTC().Round(time.Second)
		updatedAt := createdAt.Add(30 * time.Minute)
		validUntil := time.Now().Add(24 * time.Hour).UTC().Round(time.Second)

		existingGrant := &storage.UserGrant{
			ID:         existingGrantID,
			Principal:  id.Principal("user@example.com"),
			AgentID:    agentID,
			ValidUntil: &validUntil,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
				PermissionSetID:    permissionSetID,
				IncludedServiceIDs: []id.ServiceID{serviceID1},
			}},
			CreatedAt: createdAt,
			UpdatedAt: updatedAt,
		}

		grantRepo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{existingGrantID: existingGrant}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{serviceID1: service1}}),
			grantRepo,
			&mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{id.NewSessionID(): {ID: id.NewSessionID(), Principal: id.Principal("user@example.com"), ServiceID: serviceID1, EncryptedRefreshToken: []byte("refresh")}}},
			&mockConsentRefreshRepo{},
			&mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{permissionSetID: {ID: permissionSetID, Name: "Test Permission Set", Description: "Covers the existing grant", ServiceScopes: []storage.ServiceScope{{ServiceID: serviceID1, RequirementType: storage.RequirementTypeOptional}}}}},
			slog.Default(),
		)

		req := &GrantRequest{
			Principal:  id.Principal("user@example.com"),
			AgentID:    agentID,
			ValidUntil: &validUntil,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
				PermissionSetID:    permissionSetID,
				IncludedServiceIDs: []id.ServiceID{serviceID1},
			}},
		}

		grant, err := svc.GrantConsent(ctx, req)
		require.NoError(t, err)
		require.NotNil(t, grant)
		assert.Equal(t, existingGrantID, grant.ID)
		assert.Equal(t, updatedAt, grant.UpdatedAt)
		assert.Equal(t, 0, grantRepo.updateCalls)
		assert.Equal(t, 0, grantRepo.createCalls)
	})

}

func TestService_GrantConsent_RejectsMissingPermissionSets(t *testing.T) {
	t.Parallel()

	agentID := id.NewAgentID()
	permissionSetID := id.NewPermissionSetID()
	serviceID := id.NewServiceID()
	grantRepo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}
	svc := newTestConsentService(
		&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: {
			ID: agentID,
		}}},
		nil,
		grantRepo,
		nil,
		&mockConsentRefreshRepo{},
		&mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
			permissionSetID: {
				ID:          permissionSetID,
				Name:        "Permissionless agent test set",
				Description: "Allows the request to reach the agent guard",
				ServiceScopes: []storage.ServiceScope{{
					ServiceID:       serviceID,
					RequirementType: storage.RequirementTypeOptional,
				}},
			},
		}},
		slog.Default(),
	)

	grant, err := svc.GrantConsent(context.Background(), &GrantRequest{
		Principal: id.Principal("user@example.com"),
		AgentID:   agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
			PermissionSetID:    permissionSetID,
			IncludedServiceIDs: []id.ServiceID{serviceID},
		}},
	})
	require.ErrorIs(t, err, ErrMissingMandatoryPS)
	assert.Nil(t, grant)
	assert.Zero(t, grantRepo.createCalls)
	assert.Zero(t, grantRepo.updateCalls)
}

// toctouPermissionSetQuerier is a GrantConsent test double that simulates a TOCTOU race:
// ValidateIDs reports the permission set as valid, but GetByIDs returns an empty list
// (simulating the PS being deleted between the two calls).
type toctouPermissionSetQuerier struct {
	psID id.PermissionSetID
}

func (q *toctouPermissionSetQuerier) ValidateIDs(_ context.Context, _ []id.PermissionSetID) error {
	return nil
}

func (q *toctouPermissionSetQuerier) GetByIDs(_ context.Context, _ []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	return nil, nil
}

// TestService_GrantConsent_TOCTOUPermissionSetDeleted verifies that GrantConsent rejects
// a consent request when a permission set disappears between ValidateIDs and GetByIDs.
func TestService_GrantConsent_TOCTOUPermissionSetDeleted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	psID := id.NewPermissionSetID()
	svcID := id.NewServiceID()

	tests := []struct {
		name  string
		agent *storage.Agent
	}{
		{
			name: "agent with declared PermissionSets",
			agent: &storage.Agent{
				ID:          id.NewAgentID(),
				ClientID:    ptr.To(id.ClientID("declared-agent")),
				DisplayName: "Declared Agent",
				PermissionSets: []storage.AgentPermissionSetEntry{
					{PermissionSetID: psID, RequirementType: storage.RequirementTypeMandatory},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := &GrantRequest{
				Principal: id.Principal("user@example.com"),
				AgentID:   tc.agent.ID,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
					{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{svcID}},
				},
			}

			// toctouPermissionSetQuerier makes ValidateIDs pass but GetByIDs return empty,
			// simulating a concurrent deletion between the two calls.
			svc := newTestConsentService(
				&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{tc.agent.ID: tc.agent}},
				newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
				&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
				nil,
				&mockConsentRefreshRepo{},
				nil,
				slog.Default(),
			)
			svc.psService = &toctouPermissionSetQuerier{psID: psID}

			grant, err := svc.GrantConsent(ctx, req)
			require.Error(t, err)
			assert.Nil(t, grant)
			assert.ErrorIs(t, err, ErrInvalidServiceInclusion)
		})
	}
}

// TestService_RevokeConsentForPrincipal tests the user-facing revoke method (FR-014).
// This is the dedicated method for DELETE /api/consent/agent/{agent-id}/grants — non-idempotent,
// maps storage not-found to ErrGrantNotFound so the handler can return 404.
func TestService_RevokeConsentForPrincipal(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	agentID := id.NewAgentID()
	grantID := id.NewGrantID()

	existingGrant := &storage.UserGrant{
		ID:                    grantID,
		Principal:             id.Principal("user@example.com"),
		AgentID:               agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
	}

	t.Run("success: grant is deleted", func(t *testing.T) {
		t.Parallel()
		grantRepo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grantID: existingGrant}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			grantRepo,
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		err := svc.RevokeConsentForPrincipal(ctx, id.Principal("user@example.com"), agentID)
		require.NoError(t, err)
		assert.Empty(t, grantRepo.grants)
	})

	t.Run("grant not found: returns ErrGrantNotFound (not raw ErrNotFound)", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		err := svc.RevokeConsentForPrincipal(ctx, id.Principal("user@example.com"), agentID)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrGrantNotFound, "must surface domain sentinel, not raw storage error")
	})

	t.Run("cross-principal: different principal cannot revoke another's grant (SR-001)", func(t *testing.T) {
		t.Parallel()
		grantRepo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grantID: existingGrant}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			grantRepo,
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		// Different principal has no grant for this agent
		err := svc.RevokeConsentForPrincipal(ctx, id.Principal("other@example.com"), agentID)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrGrantNotFound)

		// Original grant still exists
		assert.Len(t, grantRepo.grants, 1)
	})
}

func TestService_RevokeConsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	agentID := id.NewAgentID()
	grantID := id.NewGrantID()

	existingGrant := &storage.UserGrant{
		ID:                    grantID,
		Principal:             id.Principal("user@example.com"),
		AgentID:               agentID,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
	}

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		grantRepo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grantID: existingGrant}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			grantRepo,
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		err := svc.RevokeConsent(ctx, id.Principal("user@example.com"), agentID)
		require.NoError(t, err)
		assert.Empty(t, grantRepo.grants)
	})

	t.Run("grant not found - returns nil (idempotent wrapper)", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		err := svc.RevokeConsent(ctx, id.Principal("user@example.com"), agentID)
		require.NoError(t, err) // Idempotent: absence is not an error
	})
}

func TestService_GetActiveGrants(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	agentID := id.NewAgentID()
	grantID1 := id.NewGrantID()
	grantID2 := id.NewGrantID()
	grantID3 := id.NewGrantID()

	past := time.Now().Add(-24 * time.Hour)
	future := time.Now().Add(24 * time.Hour)

	activeGrant := &storage.UserGrant{
		ID:                    grantID1,
		Principal:             id.Principal("user@example.com"),
		AgentID:               agentID,
		ValidUntil:            &future,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
	}

	expiredGrant := &storage.UserGrant{
		ID:                    grantID2,
		Principal:             id.Principal("user@example.com"),
		AgentID:               agentID,
		ValidUntil:            &past,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
	}

	indefiniteGrant := &storage.UserGrant{
		ID:                    grantID3,
		Principal:             id.Principal("user@example.com"),
		AgentID:               agentID,
		ValidUntil:            nil,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
	}

	t.Run("filters expired grants", func(t *testing.T) {
		t.Parallel()
		grantRepo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{
			grantID1: activeGrant,
			grantID2: expiredGrant,
			grantID3: indefiniteGrant,
		}}
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			grantRepo,
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		grants, err := svc.GetActiveGrants(ctx, id.Principal("user@example.com"), agentID)
		require.NoError(t, err)
		// Should return only active and indefinite grants (not expired)
		assert.Len(t, grants, 2)
	})

	t.Run("no grants - returns empty slice", func(t *testing.T) {
		t.Parallel()
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			nil,
			&mockConsentRefreshRepo{},
			nil,
			slog.Default(),
		)

		grants, err := svc.GetActiveGrants(ctx, id.Principal("user@example.com"), agentID)
		require.NoError(t, err)
		assert.Empty(t, grants)
	})
}

func TestService_GetAgentDelegations(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	agent1ID := id.NewAgentID()
	agent2ID := id.NewAgentID()
	grantID1 := id.NewGrantID()
	grantID2 := id.NewGrantID()

	agent1 := &storage.Agent{
		ID:          agent1ID,
		ClientID:    ptr.To(id.ClientID("test-client-1")),
		DisplayName: "Test Agent 1",
		Description: "First test agent",
	}

	agent2 := &storage.Agent{
		ID:          agent2ID,
		ClientID:    ptr.To(id.ClientID("test-client-2")),
		DisplayName: "Test Agent 2",
		Description: "Second test agent",
	}

	now := time.Now()
	future := now.Add(24 * time.Hour)
	past := now.Add(-24 * time.Hour)

	tests := []struct {
		name          string
		principal     id.Principal
		grants        map[id.GrantID]*storage.UserGrant
		agents        map[id.AgentID]*storage.Agent
		expectedCount int
		expectError   bool
		validate      func(t *testing.T, delegations []AgentDelegation)
	}{
		{
			name:          "empty grants returns empty list",
			principal:     id.Principal("user@example.com"),
			grants:        map[id.GrantID]*storage.UserGrant{},
			agents:        map[id.AgentID]*storage.Agent{agent1ID: agent1},
			expectedCount: 0,
			expectError:   false,
		},
		{
			name:      "single grant returns one delegation",
			principal: id.Principal("user@example.com"),
			grants: map[id.GrantID]*storage.UserGrant{
				grantID1: {
					ID:                    grantID1,
					Principal:             id.Principal("user@example.com"),
					AgentID:               agent1ID,
					ValidUntil:            &future,
					GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
					CreatedAt:             now,
					UpdatedAt:             now,
				},
			},
			agents:        map[id.AgentID]*storage.Agent{agent1ID: agent1},
			expectedCount: 1,
			expectError:   false,
			validate: func(t *testing.T, delegations []AgentDelegation) {
				require.Len(t, delegations, 1)
				assert.Equal(t, agent1ID, delegations[0].AgentID)
				assert.Equal(t, "Test Agent 1", delegations[0].DisplayName)
				assert.Equal(t, 1, delegations[0].ActiveGrantCount)
			},
		},
		{
			name:      "multiple grants for same agent groups correctly",
			principal: id.Principal("user@example.com"),
			grants: map[id.GrantID]*storage.UserGrant{
				grantID1: {
					ID:                    grantID1,
					Principal:             id.Principal("user@example.com"),
					AgentID:               agent1ID,
					ValidUntil:            &future,
					GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
					CreatedAt:             now,
					UpdatedAt:             now,
				},
			},
			agents:        map[id.AgentID]*storage.Agent{agent1ID: agent1},
			expectedCount: 1,
			expectError:   false,
			validate: func(t *testing.T, delegations []AgentDelegation) {
				require.Len(t, delegations, 1)
				assert.Equal(t, agent1ID, delegations[0].AgentID)
				assert.Equal(t, 1, delegations[0].ActiveGrantCount)
			},
		},
		{
			name:      "multiple agents returns multiple delegations",
			principal: id.Principal("user@example.com"),
			grants: map[id.GrantID]*storage.UserGrant{
				grantID1: {
					ID:                    grantID1,
					Principal:             id.Principal("user@example.com"),
					AgentID:               agent1ID,
					ValidUntil:            &future,
					GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
					CreatedAt:             now,
					UpdatedAt:             now,
				},
				grantID2: {
					ID:                    grantID2,
					Principal:             id.Principal("user@example.com"),
					AgentID:               agent2ID,
					ValidUntil:            &future,
					GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
					CreatedAt:             now,
					UpdatedAt:             now.Add(1 * time.Hour),
				},
			},
			agents: map[id.AgentID]*storage.Agent{
				agent1ID: agent1,
				agent2ID: agent2,
			},
			expectedCount: 2,
			expectError:   false,
			validate: func(t *testing.T, delegations []AgentDelegation) {
				require.Len(t, delegations, 2)

				// Find each agent in results
				var agent1Delegation, agent2Delegation *AgentDelegation
				for i := range delegations {
					if delegations[i].AgentID == agent1ID {
						agent1Delegation = &delegations[i]
					}
					if delegations[i].AgentID == agent2ID {
						agent2Delegation = &delegations[i]
					}
				}

				require.NotNil(t, agent1Delegation)
				require.NotNil(t, agent2Delegation)
				assert.Equal(t, "Test Agent 1", agent1Delegation.DisplayName)
				assert.Equal(t, "Test Agent 2", agent2Delegation.DisplayName)
				assert.Equal(t, 1, agent1Delegation.ActiveGrantCount)
				assert.Equal(t, 1, agent2Delegation.ActiveGrantCount)
			},
		},
		{
			name:      "multiple agents are ordered by display name and agent ID",
			principal: id.Principal("user@example.com"),
			grants: map[id.GrantID]*storage.UserGrant{
				id.NewGrantID(): {Principal: id.Principal("user@example.com"), AgentID: id.MustParseAgentID("00000000-0000-0000-0000-000000000004"), ValidUntil: &future},
				id.NewGrantID(): {Principal: id.Principal("user@example.com"), AgentID: id.MustParseAgentID("00000000-0000-0000-0000-000000000003"), ValidUntil: &future},
				id.NewGrantID(): {Principal: id.Principal("user@example.com"), AgentID: id.MustParseAgentID("00000000-0000-0000-0000-000000000005"), ValidUntil: &future},
				id.NewGrantID(): {Principal: id.Principal("user@example.com"), AgentID: id.MustParseAgentID("00000000-0000-0000-0000-000000000002"), ValidUntil: &future},
				id.NewGrantID(): {Principal: id.Principal("user@example.com"), AgentID: id.MustParseAgentID("00000000-0000-0000-0000-000000000001"), ValidUntil: &future},
			},
			agents: map[id.AgentID]*storage.Agent{
				id.MustParseAgentID("00000000-0000-0000-0000-000000000004"): {ID: id.MustParseAgentID("00000000-0000-0000-0000-000000000004"), DisplayName: "Zebra Agent"},
				id.MustParseAgentID("00000000-0000-0000-0000-000000000003"): {ID: id.MustParseAgentID("00000000-0000-0000-0000-000000000003"), DisplayName: "Shared Name"},
				id.MustParseAgentID("00000000-0000-0000-0000-000000000005"): {ID: id.MustParseAgentID("00000000-0000-0000-0000-000000000005"), DisplayName: "Alpha Agent"},
				id.MustParseAgentID("00000000-0000-0000-0000-000000000002"): {ID: id.MustParseAgentID("00000000-0000-0000-0000-000000000002"), DisplayName: "Shared Name"},
				id.MustParseAgentID("00000000-0000-0000-0000-000000000001"): {ID: id.MustParseAgentID("00000000-0000-0000-0000-000000000001"), DisplayName: "Shared Name"},
			},
			expectedCount: 5,
			expectError:   false,
			validate: func(t *testing.T, delegations []AgentDelegation) {
				assert.Equal(t, []id.AgentID{
					id.MustParseAgentID("00000000-0000-0000-0000-000000000005"),
					id.MustParseAgentID("00000000-0000-0000-0000-000000000001"),
					id.MustParseAgentID("00000000-0000-0000-0000-000000000002"),
					id.MustParseAgentID("00000000-0000-0000-0000-000000000003"),
					id.MustParseAgentID("00000000-0000-0000-0000-000000000004"),
				}, []id.AgentID{
					delegations[0].AgentID,
					delegations[1].AgentID,
					delegations[2].AgentID,
					delegations[3].AgentID,
					delegations[4].AgentID,
				})
			},
		},
		{
			name:      "expired grants are filtered out",
			principal: id.Principal("user@example.com"),
			grants: map[id.GrantID]*storage.UserGrant{
				grantID1: {
					ID:                    grantID1,
					Principal:             id.Principal("user@example.com"),
					AgentID:               agent1ID,
					ValidUntil:            &past, // Expired
					GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
					CreatedAt:             now.Add(-48 * time.Hour),
					UpdatedAt:             now.Add(-48 * time.Hour),
				},
			},
			agents:        map[id.AgentID]*storage.Agent{agent1ID: agent1},
			expectedCount: 0,
			expectError:   false,
		},
		{
			name:      "grants for different principal are not included",
			principal: id.Principal("user@example.com"),
			grants: map[id.GrantID]*storage.UserGrant{
				grantID1: {
					ID:                    grantID1,
					Principal:             id.Principal("other@example.com"),
					AgentID:               agent1ID,
					ValidUntil:            &future,
					GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}}},
					CreatedAt:             now,
					UpdatedAt:             now,
				},
			},
			agents:        map[id.AgentID]*storage.Agent{agent1ID: agent1},
			expectedCount: 0,
			expectError:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			svc := newTestConsentService(
				&mockAgentRepo{agents: tt.agents},
				newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
				&mockGrantRepo{grants: tt.grants},
				nil,
				&mockConsentRefreshRepo{},
				nil,
				slog.Default(),
			)

			delegations, err := svc.GetAgentDelegations(ctx, tt.principal)

			if tt.expectError {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Len(t, delegations, tt.expectedCount)

			if tt.validate != nil {
				tt.validate(t, delegations)
			}
		})
	}
}

func TestService_GetAgentDelegations_BatchesExistingAgents(t *testing.T) {
	ctx := context.Background()
	principal := id.Principal("user@example.com")
	firstID, secondID, missingID := id.NewAgentID(), id.NewAgentID(), id.NewAgentID()
	agents := &mockAgentRepo{agents: map[id.AgentID]*storage.Agent{
		firstID:  {ID: firstID, DisplayName: "First"},
		secondID: {ID: secondID, DisplayName: "Second"},
	}, getErr: storage.NewStorageError("Get", storage.ErrorKindConnection, nil, "per-agent read is not available")}
	grants := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}
	for _, agentID := range []id.AgentID{firstID, secondID, missingID} {
		grantID := id.NewGrantID()
		grants.grants[grantID] = &storage.UserGrant{ID: grantID, AgentID: agentID, Principal: principal, UpdatedAt: time.Now()}
	}
	svc := newTestConsentService(agents, newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}), grants, nil, &mockConsentRefreshRepo{}, nil, slog.Default())
	delegations, err := svc.GetAgentDelegations(ctx, principal)
	require.NoError(t, err)
	require.Len(t, delegations, 2)
	names := map[id.AgentID]string{delegations[0].AgentID: delegations[0].DisplayName, delegations[1].AgentID: delegations[1].DisplayName}
	assert.Equal(t, "First", names[firstID])
	assert.Equal(t, "Second", names[secondID])
	assert.NotContains(t, names, missingID)
}

func TestSortAgentDelegations(t *testing.T) {
	t.Parallel()

	oldest := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	newest := oldest.Add(4 * time.Hour)
	delegations := []AgentDelegation{
		{
			AgentID:        id.MustParseAgentID("00000000-0000-0000-0000-000000000004"),
			DisplayName:    "Zebra Agent",
			LastModifiedAt: newest,
		},
		{
			AgentID:        id.MustParseAgentID("00000000-0000-0000-0000-000000000003"),
			DisplayName:    "Shared Name",
			LastModifiedAt: oldest.Add(time.Hour),
		},
		{
			AgentID:        id.MustParseAgentID("00000000-0000-0000-0000-000000000001"),
			DisplayName:    "Shared Name",
			LastModifiedAt: oldest.Add(3 * time.Hour),
		},
		{
			AgentID:        id.MustParseAgentID("00000000-0000-0000-0000-000000000002"),
			DisplayName:    "Shared Name",
			LastModifiedAt: oldest.Add(2 * time.Hour),
		},
		{
			AgentID:        id.MustParseAgentID("00000000-0000-0000-0000-000000000005"),
			DisplayName:    "Alpha Agent",
			LastModifiedAt: oldest,
		},
	}

	sortAgentDelegations(delegations)

	assert.Equal(t, []id.AgentID{
		id.MustParseAgentID("00000000-0000-0000-0000-000000000005"),
		id.MustParseAgentID("00000000-0000-0000-0000-000000000001"),
		id.MustParseAgentID("00000000-0000-0000-0000-000000000002"),
		id.MustParseAgentID("00000000-0000-0000-0000-000000000003"),
		id.MustParseAgentID("00000000-0000-0000-0000-000000000004"),
	}, []id.AgentID{
		delegations[0].AgentID,
		delegations[1].AgentID,
		delegations[2].AgentID,
		delegations[3].AgentID,
		delegations[4].AgentID,
	})
}

func TestService_GetAgentConsentDetail_WithPermissionSets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	agentID := id.NewAgentID()
	serviceID1 := id.NewServiceID()
	sessionID1 := id.NewSessionID()

	now := time.Now()
	permissionSetID := id.NewPermissionSetID()
	permissionSetService := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
		permissionSetID: {
			ID: permissionSetID, Name: "Test Permission Set", Description: "Used by detail tests",
			ServiceScopes: []storage.ServiceScope{{ServiceID: serviceID1, RequirementType: storage.RequirementTypeOptional}},
		},
	}}

	session1 := &storage.UserSession{
		ID:                    sessionID1,
		Principal:             id.Principal("user@example.com"),
		ServiceID:             serviceID1,
		EncryptedRefreshToken: []byte("refresh"),
		TokenType:             "Bearer",
		EncryptedAccessToken:  []byte("test-token"),
		EncryptionContext:     storage.EncryptionContext{ServiceID: serviceID1},
		InitiatedAt:           now,
		CreatedAt:             now,
		UpdatedAt:             now,
	}

	t.Run("returns active session service IDs", func(t *testing.T) {
		t.Parallel()

		agent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			PermissionSets: []storage.AgentPermissionSetEntry{{
				PermissionSetID: permissionSetID,
				RequirementType: storage.RequirementTypeOptional,
			}},
		}

		sessionRepo := &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{
			sessionID1: session1,
		}}

		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			sessionRepo,
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)

		principal := id.Principal("user@example.com")
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)

		require.NoError(t, err)
		require.NotNil(t, detail)
		assert.Equal(t, agentID, detail.Agent.ID)
		require.NotNil(t, detail.ActiveSessionServiceIDs)
		assert.Len(t, detail.ActiveSessionServiceIDs, 1)
		assert.Equal(t, serviceID1, detail.ActiveSessionServiceIDs[0])
	})

	t.Run("handles missing sessions gracefully", func(t *testing.T) {
		t.Parallel()

		agent := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			PermissionSets: []storage.AgentPermissionSetEntry{{
				PermissionSetID: permissionSetID,
				RequirementType: storage.RequirementTypeOptional,
			}},
		}

		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agent}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{}},
			&mockConsentRefreshRepo{},
			permissionSetService,
			slog.Default(),
		)

		principal := id.Principal("user@example.com")
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)

		require.NoError(t, err)
		require.NotNil(t, detail)
		assert.Empty(t, detail.ActiveSessionServiceIDs)
	})

	t.Run("returns resolved permission sets when psService is wired", func(t *testing.T) {
		t.Parallel()

		psID := id.NewPermissionSetID()
		ps := &storage.PermissionSet{
			ID:          psID,
			Name:        "GitHub Read",
			Description: "Read GitHub repos",
			ServiceScopes: []storage.ServiceScope{
				{ServiceID: serviceID1, Scopes: []string{"repo:read"}, RequirementType: storage.RequirementTypeOptional},
			},
		}

		psRepo := &mockPermissionSetService{
			permissionSets: map[id.PermissionSetID]*storage.PermissionSet{psID: ps},
		}
		psService := permissionset.NewPermissionSetService(&mockPermissionSetRepository{psRepo}, &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}, slog.Default())

		agentWithPS := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			PermissionSets: []storage.AgentPermissionSetEntry{
				{PermissionSetID: psID, RequirementType: storage.RequirementTypeMandatory},
			},
		}

		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agentWithPS}},
			newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{}}),
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{}},
			&mockConsentRefreshRepo{},
			psService,
			slog.Default(),
		)

		principal := id.Principal("user@example.com")
		detail, err := svc.GetAgentConsentDetail(ctx, agentID, principal)

		require.NoError(t, err)
		require.NotNil(t, detail)
		require.Len(t, detail.ResolvedPermissionSets, 1)
		assert.Equal(t, psID, detail.ResolvedPermissionSets[0].PermissionSet.ID)
		assert.Equal(t, storage.RequirementTypeMandatory, detail.ResolvedPermissionSets[0].RequirementType)
	})

	t.Run("discloses the all-scopes union for the required service only", func(t *testing.T) {
		t.Parallel()

		serviceID2 := id.NewServiceID()
		psID1 := id.NewPermissionSetID()
		psID2 := id.NewPermissionSetID()
		psService := permissionset.NewPermissionSetService(&mockPermissionSetRepository{&mockPermissionSetService{
			permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
				psID1: {
					ID: psID1,
					ServiceScopes: []storage.ServiceScope{
						{ServiceID: serviceID1, Scopes: []string{"write", "read"}},
						{ServiceID: serviceID2, Scopes: []string{"unrelated"}},
					},
				},
				psID2: {
					ID: psID2,
					ServiceScopes: []storage.ServiceScope{
						{ServiceID: serviceID1, Scopes: []string{"admin", "read"}},
					},
				},
			},
		}}, &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}, slog.Default())
		defer psService.Close()

		agentWithAllScopes := &storage.Agent{
			ID:          agentID,
			ClientID:    ptr.To(id.ClientID("test-client")),
			DisplayName: "Test Agent",
			Description: "A test agent",
			ServiceRequirements: []storage.ServiceRequirement{{
				ServiceID:        serviceID1,
				RequirementType:  storage.RequirementTypeMandatory,
				RequireAllScopes: true,
			}},
			PermissionSets: []storage.AgentPermissionSetEntry{
				{PermissionSetID: psID1, RequirementType: storage.RequirementTypeMandatory},
				{PermissionSetID: psID2, RequirementType: storage.RequirementTypeOptional},
			},
		}
		providerService := newTestProviderService(&mockServiceRepo{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{
			serviceID1: {
				ID: serviceID1,
				Scopes: []model.OAuthScope{
					{ScopeValue: "admin", Description: "Admin access"},
					{ScopeValue: "read", Description: "Read access"},
					{ScopeValue: "write", Description: "Write access"},
				},
			},
		}})
		svc := newTestConsentService(
			&mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: agentWithAllScopes}},
			providerService,
			&mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
			&mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{}},
			&mockConsentRefreshRepo{},
			psService,
			slog.Default(),
		)

		detail, err := svc.GetAgentConsentDetail(ctx, agentID, id.Principal("user@example.com"))

		require.NoError(t, err)
		require.Len(t, detail.ServiceRequirements, 1)
		assert.Equal(t, []ServiceScopeInfo{
			{Name: "admin", Description: "Admin access"},
			{Name: "read", Description: "Read access"},
			{Name: "write", Description: "Write access"},
		}, detail.ServiceRequirements[0].RequiredScopes)
	})
}

func TestValidateSubmissionServices(t *testing.T) {
	t.Parallel()

	svcID1 := id.NewServiceID()
	svcID2 := id.NewServiceID()
	svcID3 := id.NewServiceID()
	psID := id.NewPermissionSetID()

	agent := &storage.Agent{
		ID:          id.NewAgentID(),
		ClientID:    ptr.To(id.ClientID("test-client")),
		DisplayName: "Test Agent",
		Description: "Test agent",
	}

	t.Run("passes when all included services have active sessions", func(t *testing.T) {
		t.Parallel()

		grantedPS := []storage.GrantedPermissionSetEntry{
			{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{svcID1, svcID2}},
		}
		activeSessionServiceIDs := []id.ServiceID{svcID1, svcID2, svcID3}

		err := validateSubmissionServices(submissionServiceIDs(agent, grantedPS), activeSessionServiceIDs)
		assert.NoError(t, err)
	})

	t.Run("fails when included service lacks active session", func(t *testing.T) {
		t.Parallel()

		grantedPS := []storage.GrantedPermissionSetEntry{
			{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{svcID1, svcID2}},
		}
		activeSessionServiceIDs := []id.ServiceID{svcID1} // svcID2 not connected

		err := validateSubmissionServices(submissionServiceIDs(agent, grantedPS), activeSessionServiceIDs)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnconnectedServices)
		assert.Contains(t, err.Error(), svcID2.String())
	})

	t.Run("passes with empty granted permission sets", func(t *testing.T) {
		t.Parallel()

		err := validateSubmissionServices(submissionServiceIDs(agent, nil), nil)
		assert.NoError(t, err)
	})

	t.Run("checks services across multiple permission sets", func(t *testing.T) {
		t.Parallel()

		psID2 := id.NewPermissionSetID()
		grantedPS := []storage.GrantedPermissionSetEntry{
			{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{svcID1}},
			{PermissionSetID: psID2, IncludedServiceIDs: []id.ServiceID{svcID2, svcID3}},
		}
		activeSessionServiceIDs := []id.ServiceID{svcID1, svcID2} // svcID3 not connected

		err := validateSubmissionServices(submissionServiceIDs(agent, grantedPS), activeSessionServiceIDs)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrUnconnectedServices)
		assert.Contains(t, err.Error(), svcID3.String())
	})
}

func TestService_GrantConsent_MandatoryServiceOutsideSelection(t *testing.T) {
	cases := []struct {
		name          string
		optional      bool
		missing       bool
		unusable      bool
		sourceFailure bool
		changeGrant   bool
		wantDenied    bool
	}{
		{name: "unusable mandatory service denies replay", unusable: true, wantDenied: true},
		{name: "missing mandatory service denies replay", missing: true, wantDenied: true},
		{name: "mandatory source failure fails closed", sourceFailure: true, wantDenied: true},
		{name: "usable mandatory service preserves replay"},
		{name: "excluded optional unusable service is not evaluated", optional: true, unusable: true},
		{name: "excluded optional missing service does not block", optional: true, missing: true},
		{name: "excluded optional source failure is not evaluated", optional: true, sourceFailure: true},
		{name: "unusable mandatory service denies grant update", unusable: true, changeGrant: true, wantDenied: true},
		{name: "usable mandatory service permits exact grant update", changeGrant: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newConsentIdentityFixture()
			reportsPS, calendarPS := id.NewPermissionSetID(), id.NewPermissionSetID()
			f.agent.PermissionSets = []storage.AgentPermissionSetEntry{
				{PermissionSetID: reportsPS, RequirementType: storage.RequirementTypeOptional},
				{PermissionSetID: calendarPS, RequirementType: storage.RequirementTypeMandatory},
			}
			if tc.optional {
				f.agent.ServiceRequirements[0].RequirementType = storage.RequirementTypeOptional
			}
			f.service.psService = &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
				reportsPS:  {ID: reportsPS, ServiceScopes: []storage.ServiceScope{{ServiceID: f.reports.ServiceID, Scopes: []string{"reports:read"}, RequirementType: storage.RequirementTypeOptional}}},
				calendarPS: {ID: calendarPS, ServiceScopes: []storage.ServiceScope{{ServiceID: f.calendar.ServiceID, Scopes: []string{"calendar:read"}, RequirementType: storage.RequirementTypeOptional}}},
			}}
			f.grant.GrantedPermissionSets = []storage.GrantedPermissionSetEntry{{PermissionSetID: calendarPS, IncludedServiceIDs: []id.ServiceID{f.calendar.ServiceID}}}
			f.grants.grants[f.grant.ID] = f.grant.Copy()
			beforeGrant := f.grant.Copy()
			beforeReports, beforeCalendar := *f.reports, *f.calendar
			beforeReports.Scope = append([]string(nil), f.reports.Scope...)
			beforeReports.EncryptedAccessToken = append([]byte(nil), f.reports.EncryptedAccessToken...)
			beforeReports.EncryptedRefreshToken = append([]byte(nil), f.reports.EncryptedRefreshToken...)
			beforeCalendar.Scope = append([]string(nil), f.calendar.Scope...)
			beforeAgent := f.agent.Copy()
			if tc.missing {
				delete(f.sessions.sessions, f.reports.ID)
			}
			req := &GrantRequest{
				Principal: f.grant.Principal, AgentID: f.agent.ID, ValidUntil: ptr.To(*f.grant.ValidUntil),
				GrantedPermissionSets: f.grant.Copy().GrantedPermissionSets,
			}
			if tc.changeGrant {
				req.ValidUntil = ptr.To(req.ValidUntil.Add(-time.Minute))
			}
			seen := make(map[id.ServiceID]int)
			sourceErr := errors.New("mandatory identity source unavailable")
			f.service.WithSessionUsabilityEvaluator(sessionUsabilityEvaluatorFunc(func(_ context.Context, sessions []*storage.UserSession, mode ports.UsabilityMode) (map[id.ServiceID]bool, error) {
				assert.Equal(t, ports.UsabilityGate, mode)
				result := make(map[id.ServiceID]bool)
				for _, session := range sessions {
					seen[session.ServiceID]++
					assert.Equal(t, req.Principal, session.Principal)
					if session.ServiceID == f.reports.ServiceID {
						assert.False(t, tc.optional, "excluded optional service must not reach Gate")
						if tc.sourceFailure {
							return nil, sourceErr
						}
						result[session.ServiceID] = tc.unusable
					}
				}
				return result, nil
			}))

			grant, err := f.service.GrantConsent(context.Background(), req)
			if tc.wantDenied {
				if tc.sourceFailure {
					require.ErrorIs(t, err, sourceErr)
					assert.NotErrorIs(t, err, ErrUnconnectedServices)
				} else {
					require.ErrorIs(t, err, ErrUnconnectedServices)
					assert.Contains(t, err.Error(), f.reports.ServiceID.String())
				}
				assert.Nil(t, grant)
				assert.Zero(t, f.grants.findCalls, "deny before reading or mutating the grant")
			} else {
				require.NoError(t, err)
				require.NotNil(t, grant)
				assert.Equal(t, req.GrantedPermissionSets, grant.GrantedPermissionSets)
				assert.Equal(t, req.ValidUntil, grant.ValidUntil)
				assert.Equal(t, beforeGrant.ID, grant.ID)
				assert.Equal(t, beforeGrant.CreatedAt, grant.CreatedAt)
			}
			if !tc.optional && !tc.missing {
				assert.Equal(t, 1, seen[f.reports.ServiceID])
			} else {
				assert.Zero(t, seen[f.reports.ServiceID])
			}
			assert.Zero(t, f.grants.createCalls)
			assert.Zero(t, f.grants.deleteCalls)
			if tc.changeGrant && !tc.wantDenied {
				assert.Equal(t, 1, f.grants.updateCalls)
			} else {
				assert.Zero(t, f.grants.updateCalls)
				assert.Equal(t, beforeGrant, f.grants.grants[f.grant.ID])
			}
			assert.Equal(t, &beforeReports, f.reports)
			assert.Equal(t, &beforeCalendar, f.calendar)
			assert.Equal(t, beforeAgent, f.agent)
		})
	}
}

func TestService_VerifyAgentAccessReturnsDefensiveFoundGrant(t *testing.T) {
	t.Parallel()
	principal := id.Principal("user@example.com")
	agentID := id.NewAgentID()
	for _, expired := range []bool{false, true} {
		name := "active"
		validUntil := time.Now().Add(time.Hour)
		if expired {
			name = "expired"
			validUntil = time.Now().Add(-time.Hour)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stored := &storage.UserGrant{
				ID:         id.NewGrantID(),
				Principal:  principal,
				AgentID:    agentID,
				ValidUntil: &validUntil,
				UpdatedAt:  time.Date(2026, time.January, 1, 2, 3, 4, 123456789, time.UTC),
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
					PermissionSetID:    id.NewPermissionSetID(),
					IncludedServiceIDs: []id.ServiceID{id.NewServiceID()},
				}},
			}
			repo := &mockGrantRepo{findByPrincipalAndAgentFunc: func(_ context.Context, actualPrincipal id.Principal, actualAgentID id.AgentID) (*storage.UserGrant, error) {
				assert.Equal(t, principal, actualPrincipal)
				assert.Equal(t, agentID, actualAgentID)
				return stored, nil
			}}
			service := newTestConsentService(nil, nil, repo, nil, nil, nil, nil)
			grant, err := service.VerifyAgentAccess(context.Background(), principal, agentID)
			if expired {
				require.ErrorIs(t, err, ErrGrantExpired)
			} else {
				require.NoError(t, err)
			}
			require.NotNil(t, grant, "a found expired grant accompanies its error without authorizing access")
			assert.Equal(t, stored, grant)
			assert.NotSame(t, stored, grant)
			assert.NotSame(t, stored.ValidUntil, grant.ValidUntil)
			want := grant.Copy()
			*stored.ValidUntil = stored.ValidUntil.Add(time.Hour)
			stored.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
			stored.UpdatedAt = stored.UpdatedAt.Add(time.Hour)
			assert.Equal(t, want, grant)
			grant.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
			assert.NotEqual(t, stored.GrantedPermissionSets[0].IncludedServiceIDs[0], grant.GrantedPermissionSets[0].IncludedServiceIDs[0])
			assert.Equal(t, 1, repo.findCalls)
		})
	}
}

func TestService_VerifyAgentAccessUnavailableGrantReturnsNil(t *testing.T) {
	t.Parallel()
	dependencyCause := errors.New("grant repository unavailable")
	for _, tc := range []struct {
		name      string
		grant     *storage.UserGrant
		err       error
		wantCause error
	}{
		{name: "not found", err: ports.ErrNotFound, wantCause: ErrAgentAccessDenied},
		{name: "nil result", wantCause: ErrAgentAccessDenied},
		{name: "repository error", err: dependencyCause, wantCause: dependencyCause},
		{name: "repository error with uncommitted result", grant: &storage.UserGrant{ID: id.NewGrantID()}, err: dependencyCause, wantCause: dependencyCause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := &mockGrantRepo{findByPrincipalAndAgentFunc: func(context.Context, id.Principal, id.AgentID) (*storage.UserGrant, error) {
				return tc.grant, tc.err
			}}
			grant, err := newTestConsentService(nil, nil, repo, nil, nil, nil, nil).VerifyAgentAccess(context.Background(), id.Principal("user@example.com"), id.NewAgentID())
			assert.Nil(t, grant)
			assert.ErrorIs(t, err, tc.wantCause)
			assert.Equal(t, 1, repo.findCalls)
		})
	}
}

func TestService_RevokeConsentUsesDeletedGrantWithoutLookup(t *testing.T) {
	t.Parallel()
	for _, idempotent := range []bool{false, true} {
		name := "explicit"
		if idempotent {
			name = "idempotent"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			principal := id.Principal("owner@example.com")
			agentID := id.NewAgentID()
			deletedGrantID := id.NewGrantID()
			unrelatedID := id.NewGrantID()
			staleGrantID := id.NewGrantID()
			updatedAt := time.Date(2026, time.January, 2, 3, 4, 5, 123456789, time.FixedZone("offset", 2*60*60))
			validUntil := time.Now().Add(time.Hour)
			entries := []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID(), id.NewServiceID()}}}
			repo := &mockGrantRepo{
				grants: map[id.GrantID]*storage.UserGrant{
					deletedGrantID: {ID: deletedGrantID, Principal: principal, AgentID: agentID, ValidUntil: &validUntil, UpdatedAt: updatedAt, GrantedPermissionSets: entries},
					unrelatedID:    {ID: unrelatedID, Principal: id.Principal("other@example.com"), AgentID: agentID},
				},
				findByPrincipalAndAgentFunc: func(context.Context, id.Principal, id.AgentID) (*storage.UserGrant, error) {
					return &storage.UserGrant{ID: staleGrantID}, nil
				},
			}
			var logs bytes.Buffer
			svc := newTestConsentService(nil, nil, repo, nil, &mockConsentRefreshRepo{}, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
			revoke := svc.RevokeConsentForPrincipal
			if idempotent {
				revoke = svc.RevokeConsent
			}
			revocationStarted := time.Now()
			require.NoError(t, revoke(context.Background(), principal, agentID))
			err := revoke(context.Background(), principal, agentID)
			if idempotent {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrGrantNotFound)
			}
			assert.Zero(t, repo.findCalls, "revocation must use the atomic deletion result, not a pre-read")
			assert.Equal(t, 2, repo.deleteCalls)
			assert.NotContains(t, repo.grants, deletedGrantID)
			assert.Contains(t, repo.grants, unrelatedID)
			assert.Equal(t, 1, bytes.Count(logs.Bytes(), []byte(`"event":"consent.grant.revoked"`)))
			var record map[string]any
			decoder := json.NewDecoder(&logs)
			for decoder.More() {
				record = nil
				require.NoError(t, decoder.Decode(&record))
				if record["event"] == "consent.grant.revoked" {
					break
				}
			}
			assert.Equal(t, "consent.grant.revoked", record["event"])
			assert.NotContains(t, record, "action")
			assert.Equal(t, string(principal), record["principal"])
			assert.Equal(t, agentID.String(), record["agent_id"])
			assert.Equal(t, deletedGrantID.String(), record["grant_id"])
			assert.Equal(t, validUntil.UTC().Format(time.RFC3339Nano), record["valid_until"])
			assert.Equal(t, updatedAt.UTC().Format(time.RFC3339Nano), record["updated_at"])
			assert.Equal(t, grantAuditEntriesJSON(t, entries), record["granted_permission_sets"])
			require.IsType(t, "", record["revoked_at"])
			revokedAt, parseErr := time.Parse(time.RFC3339Nano, record["revoked_at"].(string))
			require.NoError(t, parseErr)
			assert.True(t, !revokedAt.Before(revocationStarted) && !revokedAt.After(time.Now()))
			assert.Equal(t, revokedAt.UTC().Format(time.RFC3339Nano), record["revoked_at"])
			assert.NotContains(t, record, "actor")
			assert.NotContains(t, record, "trace_id")
		})
	}
}

func TestService_RevokeConsentFailureEmitsNoSuccess(t *testing.T) {
	t.Parallel()
	repositoryCause := errors.New("grant deletion failed")
	for _, tc := range []struct {
		name       string
		idempotent bool
		err        error
		wantErr    error
	}{
		{name: "explicit absent", err: storage.NewStorageError("DeleteGrant", storage.ErrorKindNotFound, ports.ErrNotFound, "grant not found"), wantErr: ErrGrantNotFound},
		{name: "idempotent absent", idempotent: true, err: ports.ErrNotFound},
		{name: "explicit failed", err: repositoryCause, wantErr: repositoryCause},
		{name: "idempotent failed", idempotent: true, err: repositoryCause, wantErr: repositoryCause},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := &mockGrantRepo{err: tc.err}
			var logs bytes.Buffer
			svc := newTestConsentService(nil, nil, repo, nil, &mockConsentRefreshRepo{}, nil, slog.New(slog.NewJSONHandler(&logs, nil)))
			revoke := svc.RevokeConsentForPrincipal
			if tc.idempotent {
				revoke = svc.RevokeConsent
			}
			err := revoke(context.Background(), id.Principal("owner@example.com"), id.NewAgentID())
			if tc.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.wantErr)
			}
			assert.Zero(t, repo.findCalls)
			assert.Equal(t, 1, repo.deleteCalls)
			assert.NotContains(t, logs.String(), `"event":"consent.grant.revoked"`)
		})
	}
}

func TestService_RevokeConsentAuditsDeletionWhenRefreshCleanupFails(t *testing.T) {
	ctx := t.Context()
	principal, agentID, grantID := id.Principal("owner@example.com"), id.NewAgentID(), id.NewGrantID()
	repo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{
		grantID: {ID: grantID, Principal: principal, AgentID: agentID},
	}}
	cleanupErr := errors.New("refresh cleanup unavailable")
	capture := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, nil)}
	svc := newTestConsentService(nil, nil, repo, nil, &mockConsentRefreshRepo{err: cleanupErr}, nil, slog.New(capture))

	require.ErrorIs(t, svc.RevokeConsentForPrincipal(ctx, principal, agentID), cleanupErr)
	assert.NotContains(t, repo.grants, grantID)
	records := capture.JSONRecords(t)
	require.Len(t, records, 1)
	assert.Same(t, ctx, capture.contexts[0])
	assert.Equal(t, "consent.grant.revoked", records[0]["event"])
	assert.NotContains(t, records[0], "action")
	assert.Equal(t, principal.String(), records[0]["principal"])
	assert.Equal(t, agentID.String(), records[0]["agent_id"])
	assert.Equal(t, grantID.String(), records[0]["grant_id"])
	assert.Equal(t, "failed", records[0]["refresh_cleanup"])
	assert.NotContains(t, records[0], "row_count")
	require.ErrorIs(t, svc.RevokeConsentForPrincipal(ctx, principal, agentID), ErrGrantNotFound)
	assert.Len(t, capture.records, 1)
}

func TestService_RefreshRevocationAuditPreservesRequestContext(t *testing.T) {
	ctx := t.Context()
	principal, agentID, grantID := id.Principal("owner@example.com"), id.NewAgentID(), id.NewGrantID()
	repo := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{
		grantID: {ID: grantID, Principal: principal, AgentID: agentID},
	}}
	capture := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&bytes.Buffer{}, nil)}
	svc := newTestConsentService(nil, nil, repo, nil, &mockConsentRefreshRepo{}, nil, slog.New(capture))

	require.NoError(t, svc.RevokeConsentForPrincipal(ctx, principal, agentID))
	records := capture.JSONRecords(t)
	require.Len(t, records, 2)
	assert.Same(t, ctx, capture.contexts[0])
	assert.Equal(t, "consent_revoked", records[0]["trigger"])
	assert.Equal(t, principal.String(), records[0]["principal"])
	assert.Equal(t, agentID.String(), records[0]["agent_id"])
	assert.Equal(t, float64(0), records[0]["row_count"])
}

func TestService_GrantConsentReturnsWinningUpsertMetadata(t *testing.T) {
	t.Parallel()
	principal := id.Principal("owner@example.com")
	agentID := id.NewAgentID()
	psID := id.NewPermissionSetID()
	serviceID := id.NewServiceID()
	winningID := id.NewGrantID()
	createdAt := time.Now().Add(-time.Hour)
	validUntil := time.Now().Add(time.Hour)
	repo := &mockGrantRepo{
		grants: map[id.GrantID]*storage.UserGrant{
			winningID: {ID: winningID, Principal: principal, AgentID: agentID, CreatedAt: createdAt},
		},
		findByPrincipalAndAgentFunc: func(context.Context, id.Principal, id.AgentID) (*storage.UserGrant, error) {
			return nil, ports.ErrNotFound
		},
	}
	psService := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
		psID: {ID: psID, ServiceScopes: []storage.ServiceScope{{ServiceID: serviceID, RequirementType: storage.RequirementTypeOptional}}},
	}}
	sessionID := id.NewSessionID()
	sessionRepo := &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{
		sessionID: {ID: sessionID, Principal: principal, ServiceID: serviceID, EncryptedRefreshToken: []byte("refresh")},
	}}
	agentRepo := &mockAgentRepo{agents: map[id.AgentID]*storage.Agent{
		agentID: {ID: agentID, PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: psID, RequirementType: storage.RequirementTypeOptional}}},
	}}
	svc := newTestConsentService(agentRepo, nil, repo, sessionRepo, &mockConsentRefreshRepo{}, psService, slog.Default())
	grant, err := svc.GrantConsent(context.Background(), &GrantRequest{
		Principal:  principal,
		AgentID:    agentID,
		ValidUntil: &validUntil,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
			PermissionSetID:    psID,
			IncludedServiceIDs: []id.ServiceID{serviceID},
		}},
	})
	require.NoError(t, err)
	require.NotNil(t, grant)
	assert.Equal(t, winningID, grant.ID)
	assert.Equal(t, createdAt, grant.CreatedAt)
	assert.Equal(t, 1, repo.createCalls)
	assert.Zero(t, repo.updateCalls)
	require.Len(t, repo.grants, 1)
	stored, err := repo.Get(context.Background(), winningID)
	require.NoError(t, err)
	assert.Equal(t, stored, grant)
	assert.NotSame(t, repo.grants[winningID].ValidUntil, grant.ValidUntil)
	*grant.ValidUntil = grant.ValidUntil.Add(time.Hour)
	grant.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
	assert.Equal(t, validUntil, *repo.grants[winningID].ValidUntil)
	assert.Equal(t, serviceID, repo.grants[winningID].GrantedPermissionSets[0].IncludedServiceIDs[0])
}

type grantAuditLogHandler struct {
	slog.Handler
	records  []slog.Record
	contexts []context.Context
}

func (h *grantAuditLogHandler) Handle(ctx context.Context, record slog.Record) error {
	h.records = append(h.records, record.Clone())
	h.contexts = append(h.contexts, ctx)
	return nil
}

func (h *grantAuditLogHandler) JSONRecords(t *testing.T) []map[string]any {
	t.Helper()
	var logs bytes.Buffer
	handler := slog.NewJSONHandler(&logs, nil)
	for _, record := range h.records {
		require.NoError(t, handler.Handle(context.Background(), record))
	}
	decoder := json.NewDecoder(&logs)
	records := make([]map[string]any, len(h.records))
	for i := range records {
		require.NoError(t, decoder.Decode(&records[i]))
	}
	return records
}

type grantAuditRepository struct {
	*mockGrantRepo
	createErr error
	updateErr error
	createdAt time.Time
	updatedAt time.Time
	deleted   *storage.UserGrant
}

func (r *grantAuditRepository) Create(ctx context.Context, grant *storage.UserGrant) error {
	if r.createErr != nil {
		return r.createErr
	}
	grant.CreatedAt = r.createdAt
	grant.UpdatedAt = r.updatedAt
	if grant.ValidUntil != nil {
		validUntil := grant.ValidUntil.Truncate(time.Microsecond)
		grant.ValidUntil = &validUntil
	}
	return r.mockGrantRepo.Create(ctx, grant)
}

func (r *grantAuditRepository) Update(ctx context.Context, grant *storage.UserGrant) error {
	if r.updateErr != nil {
		return r.updateErr
	}
	grant.UpdatedAt = r.updatedAt
	if grant.ValidUntil != nil {
		validUntil := grant.ValidUntil.Truncate(time.Microsecond)
		grant.ValidUntil = &validUntil
	}
	return r.mockGrantRepo.Update(ctx, grant)
}

func (r *grantAuditRepository) DeleteByPrincipalAndAgentID(ctx context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	grant, err := r.mockGrantRepo.DeleteByPrincipalAndAgentID(ctx, principal, agentID)
	r.deleted = grant
	return grant, err
}

func newGrantAuditFixture(t *testing.T, repo ports.UserGrantRepository, logger *slog.Logger) (*Service, *GrantRequest) {
	t.Helper()
	principal := id.Principal("grant-owner")
	agentID := id.NewAgentID()
	firstPS, secondPS := id.NewPermissionSetID(), id.NewPermissionSetID()
	firstService, secondService := id.NewServiceID(), id.NewServiceID()
	future := time.Now().Add(time.Hour)
	agentRepo := &mockAgentRepo{agents: map[id.AgentID]*storage.Agent{agentID: {
		ID: agentID, DisplayName: "PRIVATE_PROFILE_SENTINEL", Description: "PRIVATE_DESCRIPTION_SENTINEL",
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: firstPS, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: secondPS, RequirementType: storage.RequirementTypeOptional},
		},
	}}}
	psService := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
		firstPS: {ID: firstPS, ServiceScopes: []storage.ServiceScope{
			{ServiceID: firstService, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional},
			{ServiceID: secondService, Scopes: []string{"write"}, RequirementType: storage.RequirementTypeOptional},
		}},
		secondPS: {ID: secondPS, ServiceScopes: []storage.ServiceScope{{ServiceID: firstService, RequirementType: storage.RequirementTypeOptional}}},
	}}
	sessions := &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{
		id.NewSessionID(): {Principal: principal, ServiceID: firstService, EncryptedRefreshToken: []byte("refresh"), EncryptedAccessToken: []byte("PRIVATE_TOKEN_SENTINEL")},
		id.NewSessionID(): {Principal: principal, ServiceID: secondService, EncryptedRefreshToken: []byte("refresh")},
	}}
	request := &GrantRequest{
		Principal: principal, AgentID: agentID, ValidUntil: &future,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
			{PermissionSetID: secondPS, IncludedServiceIDs: []id.ServiceID{firstService}},
			{PermissionSetID: firstPS, IncludedServiceIDs: []id.ServiceID{secondService, firstService}},
		},
	}
	return newTestConsentService(agentRepo, nil, repo, sessions, &mockConsentRefreshRepo{}, psService, logger), request
}

func grantAuditEntriesJSON(t *testing.T, entries []storage.GrantedPermissionSetEntry) any {
	t.Helper()
	raw, err := json.Marshal(entries)
	require.NoError(t, err)
	var value any
	require.NoError(t, json.Unmarshal(raw, &value))
	return value
}

func assertGrantMutationAudit(t *testing.T, record map[string]any, event string, grant *storage.UserGrant) {
	t.Helper()
	assert.Equal(t, event, record["event"])
	assert.Equal(t, string(grant.Principal), record["principal"])
	assert.Equal(t, grant.AgentID.String(), record["agent_id"])
	assert.Equal(t, grant.ID.String(), record["grant_id"])
	assert.Equal(t, grant.CreatedAt.UTC().Format(time.RFC3339Nano), record["created_at"])
	assert.Equal(t, grant.UpdatedAt.UTC().Format(time.RFC3339Nano), record["updated_at"])
	if grant.ValidUntil == nil {
		assert.Contains(t, record, "valid_until")
		assert.Nil(t, record["valid_until"])
	} else {
		assert.Equal(t, grant.ValidUntil.UTC().Format(time.RFC3339Nano), record["valid_until"])
	}
	assert.Equal(t, grantAuditEntriesJSON(t, grant.GrantedPermissionSets), record["granted_permission_sets"])
	allowed := map[string]bool{
		"time": true, "level": true, "msg": true, "event": true, "principal": true,
		"agent_id": true, "grant_id": true, "valid_until": true, "created_at": true,
		"updated_at": true, "granted_permission_sets": true,
		"previous_observed_valid_until": true, "previous_observed_updated_at": true,
		"previous_observed_granted_permission_sets": true,
	}
	for key := range record {
		assert.True(t, allowed[key], "unexpected grant audit field %s", key)
	}
}

func TestService_GrantConsentLifecycleAudit(t *testing.T) {
	t.Parallel()
	for _, indefinite := range []bool{false, true} {
		name := "finite"
		if indefinite {
			name = "indefinite"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var unused bytes.Buffer
			capture := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&unused, nil)}
			repo := &grantAuditRepository{
				mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}},
				createdAt:     time.Date(2026, time.January, 1, 4, 5, 6, 123456000, time.FixedZone("offset", -3*60*60)),
				updatedAt:     time.Date(2026, time.January, 2, 4, 5, 6, 654321000, time.FixedZone("offset", -3*60*60)),
			}
			svc, request := newGrantAuditFixture(t, repo, slog.New(capture))
			if indefinite {
				request.ValidUntil = nil
			}
			type requestMarker struct{}
			ctx := context.WithValue(context.Background(), requestMarker{}, "request-context")
			created, err := svc.GrantConsent(ctx, request)
			require.NoError(t, err)
			stored, err := repo.Get(ctx, created.ID)
			require.NoError(t, err)
			assert.Equal(t, stored, created)
			creationSnapshot := stored.Copy()
			require.Len(t, capture.records, 1)
			assert.Equal(t, "grant created", capture.records[0].Message)
			assert.Same(t, ctx, capture.contexts[0])

			if request.ValidUntil != nil {
				request.ValidUntil = ptr.To(*created.ValidUntil)
			}
			unchanged, err := svc.GrantConsent(ctx, request)
			require.NoError(t, err)
			assert.Equal(t, created, unchanged)
			assert.Equal(t, 1, repo.createCalls)
			assert.Zero(t, repo.updateCalls)
			require.Len(t, capture.records, 1, "sequential unchanged consent is not a mutation")

			observed := stored.Copy()
			before := observed.Copy()
			repo.findByPrincipalAndAgentFunc = func(context.Context, id.Principal, id.AgentID) (*storage.UserGrant, error) {
				return observed, nil
			}
			newValidity := time.Now().Add(2*time.Hour + 123*time.Nanosecond)
			request.ValidUntil = &newValidity
			request.GrantedPermissionSets = []storage.GrantedPermissionSetEntry{request.GrantedPermissionSets[1]}
			request.GrantedPermissionSets[0].IncludedServiceIDs = []id.ServiceID{request.GrantedPermissionSets[0].IncludedServiceIDs[1]}
			repo.updatedAt = repo.updatedAt.Add(time.Hour)
			updated, err := svc.GrantConsent(ctx, request)
			require.NoError(t, err)
			persisted, err := repo.Get(ctx, updated.ID)
			require.NoError(t, err)
			assert.Equal(t, persisted, updated)
			updateSnapshot := persisted.Copy()
			assert.Equal(t, 1, repo.updateCalls)
			require.Len(t, capture.records, 2)
			assert.Equal(t, "grant updated", capture.records[1].Message)
			assert.Same(t, ctx, capture.contexts[1])

			// Render retained records only after every possible source has been mutated.
			for _, grant := range []*storage.UserGrant{created, unchanged, stored, observed, updated, persisted, repo.grants[updated.ID]} {
				grant.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
				if grant.ValidUntil != nil {
					*grant.ValidUntil = grant.ValidUntil.Add(time.Hour)
				}
			}
			request.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
			records := capture.JSONRecords(t)
			assertGrantMutationAudit(t, records[0], "consent.grant.created", creationSnapshot)
			assert.NotContains(t, records[0], "previous_observed_valid_until")
			assert.NotContains(t, records[0], "previous_observed_updated_at")
			assert.NotContains(t, records[0], "previous_observed_granted_permission_sets")
			assertGrantMutationAudit(t, records[1], "consent.grant.updated", updateSnapshot)
			if before.ValidUntil == nil {
				assert.Contains(t, records[1], "previous_observed_valid_until")
				assert.Nil(t, records[1]["previous_observed_valid_until"])
			} else {
				assert.Equal(t, before.ValidUntil.UTC().Format(time.RFC3339Nano), records[1]["previous_observed_valid_until"])
			}
			assert.Equal(t, before.UpdatedAt.UTC().Format(time.RFC3339Nano), records[1]["previous_observed_updated_at"])
			assert.Equal(t, grantAuditEntriesJSON(t, before.GrantedPermissionSets), records[1]["previous_observed_granted_permission_sets"])
		})
	}
}

func TestService_GrantConsentFailureEmitsNoLifecycleAudit(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"validation", "lookup", "create", "update"} {
		t.Run(failure, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			repo := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}}
			svc, request := newGrantAuditFixture(t, repo, slog.New(slog.NewJSONHandler(&logs, nil)))
			cause := errors.New("PRIVATE_COMMIT_FAILURE_SENTINEL")
			switch failure {
			case "validation":
				request.GrantedPermissionSets = nil
			case "lookup":
				repo.err = cause
			case "create":
				repo.createErr = cause
			case "update":
				existing := &storage.UserGrant{ID: id.NewGrantID(), Principal: request.Principal, AgentID: request.AgentID}
				repo.grants[existing.ID] = existing
				repo.updateErr = cause
			}
			grant, err := svc.GrantConsent(context.Background(), request)
			require.Error(t, err)
			if failure != "validation" {
				assert.ErrorIs(t, err, cause)
			}
			assert.Nil(t, grant)
			assert.Empty(t, logs.String())
		})
	}
}

func TestService_RevokeConsentAuditRetainsOnlyDefensiveOperationalSnapshot(t *testing.T) {
	t.Parallel()
	var unused bytes.Buffer
	capture := &grantAuditLogHandler{Handler: slog.NewJSONHandler(&unused, nil)}
	repo := &grantAuditRepository{mockGrantRepo: &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}}
	svc, request := newGrantAuditFixture(t, repo, slog.New(capture))
	deleted := &storage.UserGrant{
		ID: id.NewGrantID(), Principal: request.Principal, AgentID: request.AgentID,
		GrantedPermissionSets: request.GrantedPermissionSets,
		UpdatedAt:             time.Date(2026, time.February, 3, 4, 5, 6, 123456789, time.FixedZone("offset", 60*60)),
	}
	before := deleted.Copy()
	repo.grants[deleted.ID] = deleted
	type requestMarker struct{}
	ctx := context.WithValue(context.Background(), requestMarker{}, "revoke-context")
	revocationStarted := time.Now()
	require.NoError(t, svc.RevokeConsentForPrincipal(ctx, request.Principal, request.AgentID))
	revocationFinished := time.Now()
	require.NotNil(t, repo.deleted)
	repo.deleted.GrantedPermissionSets[0].IncludedServiceIDs[0] = id.NewServiceID()
	repo.deleted.UpdatedAt = time.Now()
	repo.deleted.Principal = "PRIVATE_REPLACEMENT_OWNER_SENTINEL"
	repo.deleted.ValidUntil = ptr.To(time.Now().Add(time.Hour))
	var record map[string]any
	for i, candidate := range capture.JSONRecords(t) {
		if candidate["event"] == "consent.grant.revoked" {
			require.Nil(t, record, "grant revocation is audited once")
			assert.Same(t, ctx, capture.contexts[i])
			record = candidate
		}
	}
	require.NotNil(t, record)
	assert.Equal(t, "grant revoked", record["msg"])
	assert.Equal(t, "consent.grant.revoked", record["event"])
	assert.NotContains(t, record, "action")
	assert.Equal(t, before.Principal.String(), record["principal"])
	assert.Equal(t, before.AgentID.String(), record["agent_id"])
	assert.Equal(t, before.ID.String(), record["grant_id"])
	assert.Equal(t, before.UpdatedAt.UTC().Format(time.RFC3339Nano), record["updated_at"])
	assert.Equal(t, grantAuditEntriesJSON(t, before.GrantedPermissionSets), record["granted_permission_sets"])
	assert.Contains(t, record, "valid_until")
	assert.Nil(t, record["valid_until"])
	require.IsType(t, "", record["revoked_at"])
	revokedAt, err := time.Parse(time.RFC3339Nano, record["revoked_at"].(string))
	require.NoError(t, err)
	assert.True(t, !revokedAt.Before(revocationStarted) && !revokedAt.After(revocationFinished))
	assert.Equal(t, revokedAt.UTC().Format(time.RFC3339Nano), record["revoked_at"])
	assert.Len(t, record, 11, "revocation contains only its allowed operational fields and slog metadata")
	assert.NotContains(t, record, "actor")
	assert.NotContains(t, record, "trace_id")
	assert.Zero(t, repo.findCalls)
}

func TestService_VerifyAgentAccessUsesInjectedClock(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	expires := now.Add(time.Hour).In(time.FixedZone("offset", 5*60*60))
	agentID, principal := id.NewAgentID(), id.Principal("alice")
	grantID := id.NewGrantID()
	grants := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{grantID: {ID: grantID, Principal: principal, AgentID: agentID, ValidUntil: &expires}}}
	svc := newTestConsentService(nil, nil, grants, nil, nil, nil, slog.Default())
	svc.now = func() time.Time { return now }
	_, err := svc.VerifyAgentAccess(ctx, principal, agentID)
	require.NoError(t, err)
	now = now.Add(time.Hour)
	_, err = svc.VerifyAgentAccess(ctx, principal, agentID)
	require.ErrorIs(t, err, ErrGrantExpired)
}

type mockConsentRefreshRepo struct {
	ports.RefreshTokenSessionRepository
	err error
}

func (r *mockConsentRefreshRepo) RevokeByPrincipalAndAgent(context.Context, id.Principal, id.AgentID) (int, error) {
	return 0, r.err
}
