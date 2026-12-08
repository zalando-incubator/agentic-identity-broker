package consent

import (
	"context"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

type lifecycleRefreshRepo struct {
	ports.RefreshTokenSessionRepository
	rows map[string]storage.RefreshTokenSession
}

func (r *lifecycleRefreshRepo) Create(_ context.Context, session *storage.RefreshTokenSession) error {
	if r.rows == nil {
		r.rows = make(map[string]storage.RefreshTokenSession)
	}
	r.rows[session.Signature] = cloneLifecycleRefreshSession(*session)
	return nil
}

func (r *lifecycleRefreshRepo) FindBySignature(_ context.Context, signature string) (*storage.RefreshTokenSession, error) {
	row, ok := r.rows[signature]
	if !ok {
		return nil, ports.ErrNotFound
	}
	row = cloneLifecycleRefreshSession(row)
	return &row, nil
}

func (r *lifecycleRefreshRepo) MarkUsed(_ context.Context, signature string) error {
	row, ok := r.rows[signature]
	if !ok || row.UsedAt != nil {
		return storage.NewStorageError("Mark refresh session used", storage.ErrorKindNotFound, ports.ErrNotFound, "refresh session not found or already used")
	}
	row.UsedAt = ptr.To(time.Now())
	r.rows[signature] = row
	return nil
}

func (r *lifecycleRefreshRepo) RevokeByPrincipalAndAgent(_ context.Context, principal id.Principal, agentID id.AgentID) (int, error) {
	now := time.Now()
	count := 0
	for signature, row := range r.rows {
		if row.Principal == principal && row.AgentID == agentID && row.UsedAt == nil {
			row.UsedAt = &now
			r.rows[signature] = row
			count++
		}
	}
	return count, nil
}

func cloneLifecycleRefreshSession(row storage.RefreshTokenSession) storage.RefreshTokenSession {
	if row.UsedAt != nil {
		row.UsedAt = ptr.To(*row.UsedAt)
	}
	return row
}
