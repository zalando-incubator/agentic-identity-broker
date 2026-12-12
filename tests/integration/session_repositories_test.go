package integration

import (
	"context"
	"sync"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type sessionKey struct {
	principal id.Principal
	serviceID id.ServiceID
}

type inMemorySessionRepo struct {
	ports.UserSessionRepository
	mu       sync.Mutex
	sessions map[sessionKey]storage.UserSession
}

func newInMemorySessionRepo() *inMemorySessionRepo {
	return &inMemorySessionRepo{sessions: make(map[sessionKey]storage.UserSession)}
}

func (r *inMemorySessionRepo) Create(_ context.Context, session *storage.UserSession) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[sessionKey{session.Principal, session.ServiceID}] = *session
	return nil
}

func (r *inMemorySessionRepo) CreateIfAbsent(_ context.Context, session *storage.UserSession) (*storage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := sessionKey{session.Principal, session.ServiceID}
	if existing, ok := r.sessions[key]; ok {
		return &existing, nil
	}
	r.sessions[key] = *session
	return session, nil
}

func (r *inMemorySessionRepo) FindByPrincipalAndService(_ context.Context, principal id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if session, ok := r.sessions[sessionKey{principal, serviceID}]; ok {
		return &session, nil
	}
	return nil, nil
}

func (r *inMemorySessionRepo) DeleteByPrincipalAndService(_ context.Context, principal id.Principal, serviceID id.ServiceID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, sessionKey{principal, serviceID})
	return nil
}

func (r *inMemorySessionRepo) ListSummariesByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSessionSummary, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var summaries []*storage.UserSessionSummary
	for key, session := range r.sessions {
		if key.principal == principal {
			summaries = append(summaries, storage.NewUserSessionSummary(&session, "", 0))
		}
	}
	return summaries, nil
}

func (r *inMemorySessionRepo) ListActiveByPrincipal(_ context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sessions []*storage.UserSession
	for key, session := range r.sessions {
		if key.principal == principal && !session.RequiresReauthentication() {
			sessions = append(sessions, &session)
		}
	}
	return sessions, nil
}

func (r *inMemorySessionRepo) WithLockedSession(ctx context.Context, principal id.Principal, serviceID id.ServiceID, refresh func(context.Context, *storage.UserSession) (bool, error)) (*storage.UserSession, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := sessionKey{principal, serviceID}
	session, ok := r.sessions[key]
	if !ok {
		return nil, nil
	}
	changed, err := refresh(ctx, &session)
	if err != nil {
		return nil, err
	}
	if changed {
		r.sessions[key] = session
	}
	return &session, nil
}

type inMemoryProviderRepo struct {
	ports.ThirdpartyOAuth2ProviderRepository
	providers map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
}

func newInMemoryProviderRepo() *inMemoryProviderRepo {
	return &inMemoryProviderRepo{providers: make(map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity)}
}

func (r *inMemoryProviderRepo) Create(_ context.Context, entity *model.ThirdpartyOAuth2ProviderEntity) error {
	r.providers[entity.ID] = entity.Copy()
	return nil
}

func (r *inMemoryProviderRepo) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if entity, ok := r.providers[serviceID]; ok {
		return entity.Copy(), nil
	}
	return nil, ports.ErrNotFound
}

func (r *inMemoryProviderRepo) GetByIDs(_ context.Context, ids []id.ServiceID) ([]*model.ThirdpartyOAuth2ProviderEntity, error) {
	var entities []*model.ThirdpartyOAuth2ProviderEntity
	for _, serviceID := range ids {
		if entity, ok := r.providers[serviceID]; ok {
			entities = append(entities, entity.Copy())
		}
	}
	return entities, nil
}

func (r *inMemorySessionRepo) ListByPrincipal(ctx context.Context, principal id.Principal) ([]*storage.UserSession, error) {
	panic("unexpected ListByPrincipal")
}

func (r *inMemorySessionRepo) ListActiveServiceIDsByPrincipal(ctx context.Context, principal id.Principal) ([]id.ServiceID, error) {
	panic("unexpected ListActiveServiceIDsByPrincipal")
}
