package oauth2server

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// Embed the repository ports so unexpected calls to methods not needed by these tests fail.
type testAgentRepo struct {
	ports.AgentRepository
	rows map[id.AgentID]*storage.Agent
}

func (r *testAgentRepo) Create(_ context.Context, agent *storage.Agent) error {
	if r.rows == nil {
		r.rows = make(map[id.AgentID]*storage.Agent)
	}
	r.rows[agent.ID] = agent.Copy()
	return nil
}

func (r *testAgentRepo) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	agent := r.rows[agentID]
	if agent == nil {
		return nil, ports.ErrNotFound
	}
	return agent.Copy(), nil
}

func (r *testAgentRepo) Update(_ context.Context, agent *storage.Agent) error {
	if r.rows[agent.ID] == nil {
		return ports.ErrNotFound
	}
	r.rows[agent.ID] = agent.Copy()
	return nil
}

func (r *testAgentRepo) GetByClientURI(_ context.Context, uri string) (*storage.Agent, error) {
	for _, agent := range r.rows {
		if slices.Contains(agent.ClientURIs, uri) {
			return agent.Copy(), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (r *testAgentRepo) Delete(_ context.Context, agentID id.AgentID) (bool, error) {
	_, exists := r.rows[agentID]
	delete(r.rows, agentID)
	return exists, nil
}

type testCredentialRepo struct {
	ports.ClientCredentialRepository
	mu   sync.Mutex
	rows map[id.AgentID]storage.ClientCredential
}

func (r *testCredentialRepo) Create(_ context.Context, credential *storage.ClientCredential) error {
	row := *credential
	row.RotatedAt = cloneTestPointer(row.RotatedAt)
	r.mu.Lock()
	defer r.mu.Unlock()
	return insertTestRow(&r.rows, row.AgentID, row, "Create credential")
}

func (r *testCredentialRepo) GetByAgentID(_ context.Context, agentID id.AgentID) (*storage.ClientCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[agentID]
	if !ok {
		return nil, testRepoNotFound("Get credential", "credential not found")
	}
	row.RotatedAt = cloneTestPointer(row.RotatedAt)
	return &row, nil
}

func (r *testCredentialRepo) Delete(_ context.Context, agentID id.AgentID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.rows[agentID]; !ok {
		return testRepoNotFound("Delete credential", "credential not found")
	}
	delete(r.rows, agentID)
	return nil
}

type testCodeRepo struct {
	ports.AuthorizationCodeRepository
	mu   sync.Mutex
	rows map[string]storage.AuthorizationCode
}

func (r *testCodeRepo) Create(_ context.Context, code *storage.AuthorizationCode) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return insertTestRow(&r.rows, code.CodeHash, cloneTestCode(*code), "Create code")
}

func (r *testCodeRepo) FindByCodeHash(_ context.Context, hash string) (*storage.AuthorizationCode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[hash]
	if !ok {
		return nil, testRepoNotFound("Find code", "code not found")
	}
	row = cloneTestCode(row)
	return &row, nil
}

func (r *testCodeRepo) MarkUsed(_ context.Context, codeID id.AuthorizationCodeID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for hash, row := range r.rows {
		if row.ID == codeID && row.UsedAt == nil {
			row.UsedAt = ptr.To(time.Now())
			r.rows[hash] = row
			return nil
		}
	}
	return testRepoNotFound("Mark code used", "code not found or already used")
}

func cloneTestCode(row storage.AuthorizationCode) storage.AuthorizationCode {
	row.Email = cloneTestPointer(row.Email)
	row.UsedAt = cloneTestPointer(row.UsedAt)
	return row
}

type testPKCERepo struct {
	ports.PKCESessionRepository
	mu   sync.Mutex
	rows map[string]storage.PKCESession
}

func (r *testPKCERepo) Create(_ context.Context, session *storage.PKCESession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return insertTestRow(&r.rows, session.Signature, *session, "Create PKCE session")
}

func (r *testPKCERepo) FindBySignature(_ context.Context, signature string) (*storage.PKCESession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[signature]
	if !ok {
		return nil, testRepoNotFound("Find PKCE session", "PKCE session not found")
	}
	return &row, nil
}

func (r *testPKCERepo) Delete(_ context.Context, signature string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.rows[signature]; !ok {
		return testRepoNotFound("Delete PKCE session", "PKCE session not found")
	}
	delete(r.rows, signature)
	return nil
}

type testRefreshRepo struct {
	ports.RefreshTokenSessionRepository
	mu   sync.Mutex
	rows map[string]testRefreshRow
}

type testRefreshRow struct {
	storage.RefreshTokenSession
	revoked bool // A revoked predecessor cannot issue a successor, even if it was already used.
}

func (r *testRefreshRepo) Create(_ context.Context, session *storage.RefreshTokenSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return insertTestRow(&r.rows, session.Signature, newTestRefreshRow(session), "Create refresh session")
}

func (r *testRefreshRepo) CreateSuccessor(_ context.Context, session *storage.RefreshTokenSession, previousSignature string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	previous, ok := r.rows[previousSignature]
	if !ok || previous.revoked || previous.UsedAt == nil || previous.RequestID != session.RequestID {
		return testRepoNotFound("Create refresh successor", "refresh chain is no longer active")
	}
	return insertTestRow(&r.rows, session.Signature, newTestRefreshRow(session), "Create refresh successor")
}

func newTestRefreshRow(session *storage.RefreshTokenSession) testRefreshRow {
	return testRefreshRow{RefreshTokenSession: cloneTestRefreshSession(*session)}
}

func (r *testRefreshRepo) FindBySignature(_ context.Context, signature string) (*storage.RefreshTokenSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[signature]
	if !ok {
		return nil, testRepoNotFound("Find refresh session", "refresh session not found")
	}
	session := cloneTestRefreshSession(row.RefreshTokenSession)
	return &session, nil
}

func (r *testRefreshRepo) MarkUsed(_ context.Context, signature string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.rows[signature]
	if !ok || row.UsedAt != nil {
		return testRepoNotFound("Mark refresh session used", "refresh session not found or already used")
	}
	row.UsedAt = ptr.To(time.Now())
	r.rows[signature] = row
	return nil
}

func (r *testRefreshRepo) RevokeByRequestID(_ context.Context, requestID string) error {
	r.revoke(func(row testRefreshRow) bool { return row.RequestID == requestID })
	return nil
}

func (r *testRefreshRepo) RevokeByPrincipalAndAgent(_ context.Context, principal id.Principal, agentID id.AgentID) (int, error) {
	return r.revoke(func(row testRefreshRow) bool { return row.AgentID == agentID && row.Principal == principal }), nil
}

func (r *testRefreshRepo) RevokeByAgent(_ context.Context, agentID id.AgentID) (int, error) {
	return r.revoke(func(row testRefreshRow) bool { return row.AgentID == agentID }), nil
}

func (r *testRefreshRepo) revoke(matches func(testRefreshRow) bool) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	count := 0
	for signature, row := range r.rows {
		if !matches(row) {
			continue
		}
		row.revoked = true
		if row.UsedAt == nil {
			row.UsedAt = &now
			count++
		}
		r.rows[signature] = row
	}
	return count
}

func cloneTestRefreshSession(row storage.RefreshTokenSession) storage.RefreshTokenSession {
	row.GrantID = cloneTestPointer(row.GrantID)
	row.Email = cloneTestPointer(row.Email)
	row.ClientAuthMethod = cloneTestPointer(row.ClientAuthMethod)
	row.UsedAt = cloneTestPointer(row.UsedAt)
	return row
}

type testGrantKey struct {
	principal id.Principal
	agentID   id.AgentID
}

type testGrantRepo struct {
	ports.UserGrantRepository
	mu   sync.Mutex
	rows map[testGrantKey]*storage.UserGrant
}

func (r *testGrantRepo) Create(_ context.Context, grant *storage.UserGrant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rows == nil {
		r.rows = make(map[testGrantKey]*storage.UserGrant)
	}
	key := testGrantKey{grant.Principal, grant.AgentID}
	if previous := r.rows[key]; previous != nil {
		grant.ID, grant.CreatedAt = previous.ID, previous.CreatedAt
	}
	r.rows[key] = grant.Copy()
	return nil
}

func (r *testGrantRepo) Update(_ context.Context, grant *storage.UserGrant) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := testGrantKey{grant.Principal, grant.AgentID}
	previous := r.rows[key]
	if previous == nil || previous.ID != grant.ID {
		return testRepoNotFound("Update grant", "grant not found")
	}
	grant.CreatedAt = previous.CreatedAt
	r.rows[key] = grant.Copy()
	return nil
}

func (r *testGrantRepo) FindByPrincipalAndAgent(_ context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	grant := r.rows[testGrantKey{principal, agentID}]
	if grant == nil {
		return nil, ports.ErrNotFound
	}
	return grant.Copy(), nil
}

func (r *testGrantRepo) DeleteByPrincipalAndAgentID(_ context.Context, principal id.Principal, agentID id.AgentID) (*storage.UserGrant, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := testGrantKey{principal, agentID}
	grant := r.rows[key]
	if grant == nil {
		return nil, testRepoNotFound("Delete grant", "grant not found")
	}
	delete(r.rows, key)
	return grant, nil
}

type testConsentSessionRepo struct {
	ports.UserSessionRepository
	session storage.UserSession
}

func (r *testConsentSessionRepo) ListActiveByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	if r.session.Principal != principal || r.session.RequiresReauthentication() {
		return nil, nil
	}
	row := r.session
	row.EncryptedAccessToken = slices.Clone(row.EncryptedAccessToken)
	row.EncryptedRefreshToken = slices.Clone(row.EncryptedRefreshToken)
	return []*storage.UserSession{&row}, nil
}

type testConsentPermissionSetRepo struct {
	ports.PermissionSetRepository
	set storage.PermissionSet
}

func (r *testConsentPermissionSetRepo) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	if slices.Contains(ids, r.set.ID) {
		return []*storage.PermissionSet{r.set.Copy()}, nil
	}
	return nil, nil
}

func cloneTestPointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return ptr.To(*value)
}

func testRepoNotFound(operation, message string) error {
	return storage.NewStorageError(operation, storage.ErrorKindNotFound, ports.ErrNotFound, message)
}

func insertTestRow[K comparable, V any](rows *map[K]V, key K, row V, operation string) error {
	if _, exists := (*rows)[key]; exists {
		return storage.NewStorageError(operation, storage.ErrorKindConflict, nil, "row already exists")
	}
	if *rows == nil {
		*rows = make(map[K]V)
	}
	(*rows)[key] = row
	return nil
}

func (r *testGrantRepo) ListByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) ([]*storage.UserGrant, error) {
	panic("unexpected ListByPrincipalAndAgent")
}

func (r *testGrantRepo) ListByPrincipal(ctx context.Context, principal id.Principal) ([]storage.UserGrant, error) {
	panic("unexpected ListByPrincipal")
}

func (r *testGrantRepo) CountAgentsByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) (int, error) {
	panic("unexpected CountAgentsByPrincipalAndServiceID")
}

func (r *testGrantRepo) ListByPrincipalAndServiceID(ctx context.Context, principal id.Principal, serviceID id.ServiceID) ([]id.AgentID, error) {
	panic("unexpected ListByPrincipalAndServiceID")
}

func (r *testGrantRepo) CountGrantsReferencingPermissionSet(ctx context.Context, psID id.PermissionSetID) (int, error) {
	panic("unexpected CountGrantsReferencingPermissionSet")
}

func (r *testConsentSessionRepo) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	panic("unexpected ListByPrincipal")
}

func (r *testConsentSessionRepo) ListSummariesByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error) {
	panic("unexpected ListSummariesByPrincipal")
}

func (r *testConsentSessionRepo) ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) ([]id.ServiceID, error) {
	panic("unexpected ListActiveServiceIDsByPrincipal")
}
