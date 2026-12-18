package postgres

import (
	"context"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceAccountSessionRepository stores agent-kind sessions (Service Account Sessions) in
// user_sessions. It has its own column list and row scanner; human session statements are
// separate.
type ServiceAccountSessionRepository struct {
	adapter *Adapter
}

var (
	_ ports.ServiceAccountSessionRepository      = (*ServiceAccountSessionRepository)(nil)
	_ ports.ServiceAccountSessionSweepRepository = (*ServiceAccountSessionRepository)(nil)
)

// NewServiceAccountSessionRepository creates the repository for agent-kind sessions.
func NewServiceAccountSessionRepository(adapter *Adapter) *ServiceAccountSessionRepository {
	return &ServiceAccountSessionRepository{adapter: adapter}
}

func (r *ServiceAccountSessionRepository) FindByAgentAndService(context.Context, id.AgentID, id.ServiceID) (*storage.UserSession, error) {
	return nil, storage.NewStorageError("ServiceAccountSessionRepository.FindByAgentAndService", storage.ErrorKindUnknown, nil, "not implemented")
}

func (r *ServiceAccountSessionRepository) WithLockedServiceAccountSession(context.Context, id.AgentID, id.ServiceID,
	func(context.Context, *storage.UserSession) (*storage.UserSession, error)) (*storage.UserSession, error) {
	return nil, storage.NewStorageError("ServiceAccountSessionRepository.WithLockedServiceAccountSession", storage.ErrorKindUnknown, nil, "not implemented")
}

func (r *ServiceAccountSessionRepository) ListServiceAccountSessions(context.Context, id.SessionID, int) ([]*storage.UserSession, error) {
	return nil, storage.NewStorageError("ServiceAccountSessionRepository.ListServiceAccountSessions", storage.ErrorKindUnknown, nil, "not implemented")
}

func (r *ServiceAccountSessionRepository) DeleteUnchanged(context.Context, id.SessionID, time.Time) (bool, error) {
	return false, storage.NewStorageError("ServiceAccountSessionRepository.DeleteUnchanged", storage.ErrorKindUnknown, nil, "not implemented")
}
