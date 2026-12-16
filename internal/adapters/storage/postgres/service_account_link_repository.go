package postgres

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceAccountLinkRepository queries Agent account links in PostgreSQL.
type ServiceAccountLinkRepository struct {
	adapter *Adapter
}

var _ ports.ServiceAccountLinkRepository = (*ServiceAccountLinkRepository)(nil)

func NewServiceAccountLinkRepository(adapter *Adapter) *ServiceAccountLinkRepository {
	return &ServiceAccountLinkRepository{adapter: adapter}
}

func (r *ServiceAccountLinkRepository) IsLinked(ctx context.Context, accountID id.ServiceAccountID) (_ bool, err error) {
	const operation = "ServiceAccountLinkRepository.IsLinked"
	ctx, endSpan := startStorageSpan(ctx, "storage.is_linked.service_account_link", "IsLinked")
	defer func() { endSpan(err) }()
	if r.adapter == nil || r.adapter.db == nil {
		return false, storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	queryCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Read)
	defer cancel()
	var linked bool
	if err := r.adapter.db.GetContext(queryCtx, &linked, `SELECT EXISTS (
		SELECT 1 FROM agent_service_account_links WHERE service_account_id = $1)`, accountID); err != nil {
		return false, classifyServiceAccountError(operation, err)
	}
	return linked, nil
}
