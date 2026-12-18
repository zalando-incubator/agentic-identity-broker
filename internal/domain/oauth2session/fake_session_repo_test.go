package oauth2session_test

import (
	"bytes"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type testSessionKey struct {
	principal id.Principal
	serviceID id.ServiceID
}

type testSessionRepository struct {
	ports.UserSessionRepository
	providers *testProviderRepository
	mu        sync.RWMutex
	sessions  map[testSessionKey]*storage.UserSession
	gates     map[testSessionKey]chan struct{}
	// beforeLock, when set, runs before each locked refresh acquires the session lock.
	beforeLock func()
	// insideLock, when set, runs before and after each locked callback.
	insideLock func(entering bool)
	// commitErr, when set, fails each write that a locked callback asks for, as a failed commit
	// that leaves the stored row unchanged.
	commitErr error
}

func (r *testSessionRepository) lock(ctx context.Context, key testSessionKey) (func(), error) {
	r.mu.Lock()
	if r.gates == nil {
		r.gates = make(map[testSessionKey]chan struct{})
	}
	gate := r.gates[key]
	if gate == nil {
		gate = make(chan struct{}, 1)
		r.gates[key] = gate
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, err
		}
		return func() { <-gate }, nil
	}
}

func (r *testSessionRepository) Create(ctx context.Context, session *storage.UserSession) error {
	_, err := r.create(ctx, session, true)
	return err
}

func (r *testSessionRepository) CreateIfAbsent(ctx context.Context, session *storage.UserSession) (*storage.UserSession, error) {
	return r.create(ctx, session, false)
}

func (r *testSessionRepository) create(ctx context.Context, session *storage.UserSession, replace bool) (*storage.UserSession, error) {
	if err := session.Validate(); err != nil {
		return nil, err
	}
	key := testSessionKey{session.Principal, session.ServiceID}
	unlock, err := r.lock(ctx, key)
	if err != nil {
		return nil, err
	}
	defer unlock()

	issuer, resource := "", ""
	if r.providers != nil {
		r.providers.mu.RLock()
		defer r.providers.mu.RUnlock()
		provider := r.providers.providers[session.ServiceID]
		if provider == nil {
			return nil, storage.NewStorageError("CreateSession", storage.ErrorKindNotFound, ports.ErrNotFound, "provider not found")
		}
		if provider.Discovery.ResourceURL != nil {
			issuer, resource = provider.IssuerURI, provider.AuthorizationParams["resource"]
		}
	}
	if session.ExpectedIssuerURI != issuer || session.ExpectedResource != resource {
		return nil, storage.NewStorageError("CreateSession", storage.ErrorKindConflict, nil, "provider issuer or audience has changed")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if current := r.sessions[key]; current != nil {
		if !replace {
			return cloneTestSession(current), nil
		}
		session.ID = current.ID
	}
	if r.sessions == nil {
		r.sessions = make(map[testSessionKey]*storage.UserSession)
	}
	stored := cloneTestSession(session)
	stored.ExpectedIssuerURI, stored.ExpectedResource = "", ""
	r.sessions[key] = stored
	if replace {
		return nil, nil
	}
	return cloneTestSession(stored), nil
}

// read returns a copy with ClientIdentitySuperseded derived as the PostgreSQL reads do; a value
// that a test stored directly is kept.
func (r *testSessionRepository) read(session *storage.UserSession) *storage.UserSession {
	current := cloneTestSession(session)
	current.ClientIdentitySuperseded = current.ClientIdentitySuperseded || r.providers.clientIdentitySuperseded(current)
	return current
}

func (r *testSessionRepository) Get(_ context.Context, sessionID id.SessionID) (*storage.UserSession, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, session := range r.sessions {
		if session.ID == sessionID {
			return r.read(session), nil
		}
	}
	return nil, storage.NewStorageError("GetSession", storage.ErrorKindNotFound, ports.ErrNotFound, "session not found")
}

func (r *testSessionRepository) FindByPrincipalAndService(_ context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
	r.mu.RLock()
	session := r.sessions[testSessionKey{principal, serviceID}]
	r.mu.RUnlock()
	if session == nil {
		return nil, nil
	}
	return r.read(session), nil
}

func (r *testSessionRepository) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
	if r.beforeLock != nil {
		r.beforeLock()
	}
	key := testSessionKey{principal, serviceID}
	unlock, err := r.lock(ctx, key)
	if err != nil {
		return nil, err
	}
	defer unlock()

	r.mu.RLock()
	current := r.sessions[key]
	r.mu.RUnlock()
	if current == nil {
		return nil, nil
	}
	session := r.read(current)
	if r.providers != nil {
		r.providers.mu.RLock()
		if provider := r.providers.providers[serviceID]; provider != nil {
			session.LockedService = &storage.LockedServiceState{Version: provider.Version, CredentialSource: provider.CredentialSource, CanonicalID: provider.CanonicalID}
		}
		r.providers.mu.RUnlock()
	}
	if r.insideLock != nil {
		r.insideLock(true)
	}
	updated, err := refresh(ctx, session)
	if r.insideLock != nil {
		r.insideLock(false)
	}
	if err != nil {
		return nil, err
	}
	if updated && r.commitErr != nil {
		return nil, r.commitErr
	}
	if session.CallbackID == current.CallbackID {
		session.UpstreamClientID = cloneTestValue(current.UpstreamClientID)
		session.ClientIdentityEpoch = current.ClientIdentityEpoch
		if current.ClientIDInvalidatedAt != nil {
			session.ClientIDInvalidatedAt = cloneTestValue(current.ClientIDInvalidatedAt)
		}
	}
	if updated {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := session.Validate(); err != nil {
			return nil, err
		}
		stored := cloneTestSession(session)
		stored.LockedService = nil
		stored.ClientIdentitySuperseded = current.ClientIdentitySuperseded && session.CallbackID == current.CallbackID
		r.mu.Lock()
		r.sessions[key] = stored
		r.mu.Unlock()
		if session.CallbackID != current.CallbackID {
			session.ClientIdentitySuperseded = r.providers.clientIdentitySuperseded(session)
		}
	}
	return session, nil
}

func (r *testSessionRepository) Delete(ctx context.Context, sessionID id.SessionID) error {
	r.mu.RLock()
	for key, session := range r.sessions {
		if session.ID == sessionID {
			r.mu.RUnlock()
			return r.delete(ctx, key, sessionID)
		}
	}
	r.mu.RUnlock()
	return nil
}

func (r *testSessionRepository) DeleteByPrincipalAndService(ctx context.Context, principal id.Principal, serviceID id.ServiceID) error {
	return r.delete(ctx, testSessionKey{principal, serviceID}, id.SessionID{})
}

func (r *testSessionRepository) delete(ctx context.Context, key testSessionKey, sessionID id.SessionID) error {
	unlock, err := r.lock(ctx, key)
	if err != nil {
		return err
	}
	defer unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if current := r.sessions[key]; current != nil && (sessionID.IsZero() || current.ID == sessionID) {
		delete(r.sessions, key)
	}
	return nil
}

func (r *testSessionRepository) CountByService(_ context.Context, serviceID id.ServiceID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for key := range r.sessions {
		if key.serviceID == serviceID {
			count++
		}
	}
	return count, nil
}

func (r *testSessionRepository) sessionsFor(principal id.Principal, activeOnly bool) []*storage.UserSession {
	r.mu.RLock()
	var sessions []*storage.UserSession
	for key, stored := range r.sessions {
		session := r.read(stored)
		if key.principal == principal && (!activeOnly || !session.RequiresReauthentication()) {
			sessions = append(sessions, session)
		}
	}
	r.mu.RUnlock()
	slices.SortFunc(sessions, func(a, b *storage.UserSession) int {
		if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
			return order
		}
		return bytes.Compare(a.ID[:], b.ID[:])
	})
	return sessions
}

func (r *testSessionRepository) ListSummariesByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error) {
	sessions := r.sessionsFor(principal, false)
	summaries := make([]*storage.UserSessionSummary, 0, len(sessions))
	for _, session := range sessions {
		summary := storage.NewUserSessionSummary(session, "", 0)
		summary.Scope = slices.Clone(summary.Scope)
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

func (r *testSessionRepository) ListActiveByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	sessions := r.sessionsFor(principal, true)
	for i, session := range sessions {
		sessions[i] = cloneTestSession(session)
	}
	return sessions, nil
}

func (r *testSessionRepository) ListActiveServiceIDsByPrincipal(_ context.Context, principal id.Principal) ([]id.ServiceID, error) {
	sessions := r.sessionsFor(principal, true)
	ids := make([]id.ServiceID, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ServiceID)
	}
	return ids, nil
}

func (r *testSessionRepository) ListExpiringSessions(ctx context.Context, threshold time.Time, cursor storage.SessionExpiryCursor, limit int) ([]*storage.UserSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, storage.NewStorageError("ListExpiringSessions", storage.ErrorKindTimeout, err, "operation canceled")
	}
	r.mu.RLock()
	var due []*storage.UserSession
	for _, session := range r.sessions {
		if session.RefreshRejected() || r.read(session).ClientIDInvalidated() || session.AccessTokenExpiresAt == nil || session.AccessTokenExpiresAt.After(threshold) {
			continue
		}
		if !cursor.ID.IsZero() && compareTestSessionExpiry(session, cursor.AccessTokenExpiresAt, cursor.ID) <= 0 {
			continue
		}
		due = append(due, session)
	}
	r.mu.RUnlock()
	slices.SortFunc(due, func(a, b *storage.UserSession) int {
		return compareTestSessionExpiry(a, *b.AccessTokenExpiresAt, b.ID)
	})
	due = due[:min(len(due), limit)]
	for i, session := range due {
		due[i] = cloneTestSession(session)
	}
	return due, nil
}

func compareTestSessionExpiry(session *storage.UserSession, expiry time.Time, sessionID id.SessionID) int {
	if order := session.AccessTokenExpiresAt.Compare(expiry); order != 0 {
		return order
	}
	return bytes.Compare(session.ID[:], sessionID[:])
}

func cloneTestSession(session *storage.UserSession) *storage.UserSession {
	copy := *session
	copy.UpstreamClientID = cloneTestValue(session.UpstreamClientID)
	copy.AccessTokenExpiresAt = cloneTestValue(session.AccessTokenExpiresAt)
	copy.RefreshRejectedAt = cloneTestValue(session.RefreshRejectedAt)
	copy.ClientIDInvalidatedAt = cloneTestValue(session.ClientIDInvalidatedAt)
	copy.LockedService = cloneTestValue(session.LockedService)
	copy.EncryptedAccessToken = slices.Clone(session.EncryptedAccessToken)
	copy.EncryptedRefreshToken = slices.Clone(session.EncryptedRefreshToken)
	copy.Scope = slices.Clone(session.Scope)
	return &copy
}

func cloneTestValue[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func (r *testSessionRepository) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	panic("unexpected ListByPrincipal")
}
