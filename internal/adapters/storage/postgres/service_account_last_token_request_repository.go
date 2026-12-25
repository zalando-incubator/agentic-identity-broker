package postgres

import (
	"context"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceAccountLastTokenRequestRepository records the outcome of a service account's last token
// request in PostgreSQL. It writes only the three last-token-request columns.
type ServiceAccountLastTokenRequestRepository struct {
	adapter *Adapter
}

var _ ports.ServiceAccountLastTokenRequestRepository = (*ServiceAccountLastTokenRequestRepository)(nil)

// NewServiceAccountLastTokenRequestRepository creates the repository.
func NewServiceAccountLastTokenRequestRepository(adapter *Adapter) *ServiceAccountLastTokenRequestRepository {
	return &ServiceAccountLastTokenRequestRepository{adapter: adapter}
}

// noLaterTokenRequest holds while no outcome at or after $4 is recorded. GREATEST ignores NULL.
const noLaterTokenRequest = `COALESCE(GREATEST(last_token_success_at, last_token_failure_at) < $4, TRUE)` // #nosec G101 -- SQL condition, not a credential.

// RecordTokenSuccess implements ports.ServiceAccountLastTokenRequestRepository.
func (r *ServiceAccountLastTokenRequestRepository) RecordTokenSuccess(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID, version int64, at time.Time) error {
	return r.record(ctx, "RecordTokenSuccess", `UPDATE service_accounts
		SET last_token_success_at = $4, last_token_failure_at = NULL, last_token_failure_class = NULL
		WHERE id = $1 AND service_id = $2 AND version = $3 AND `+noLaterTokenRequest,
		accountID, serviceID, version, postgresTime(at))
}

// RecordTokenFailure implements ports.ServiceAccountLastTokenRequestRepository.
func (r *ServiceAccountLastTokenRequestRepository) RecordTokenFailure(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID, version int64, at time.Time, class model.TokenRequestFailureClass) error {
	return r.record(ctx, "RecordTokenFailure", `UPDATE service_accounts
		SET last_token_failure_at = $4, last_token_failure_class = $5
		WHERE id = $1 AND service_id = $2 AND version = $3 AND `+noLaterTokenRequest,
		accountID, serviceID, version, postgresTime(at), string(class))
}

// postgresTime cuts the time to the precision that PostgreSQL stores, so that equal instants
// compare equal in the no-later-outcome condition.
func postgresTime(at time.Time) time.Time {
	return at.UTC().Truncate(time.Microsecond)
}

func (r *ServiceAccountLastTokenRequestRepository) record(ctx context.Context, method, statement string, args ...any) (err error) {
	operation := "ServiceAccountLastTokenRequestRepository." + method
	ctx, endSpan := startStorageSpan(ctx, "storage.record_last_token_request.service_account", method)
	defer func() { endSpan(err) }()
	if r.adapter == nil || r.adapter.db == nil {
		return storage.NewStorageError(operation, storage.ErrorKindConnection, nil, "database not initialized")
	}
	execCtx, cancel := context.WithTimeout(ctx, r.adapter.timeouts.Write)
	defer cancel()
	if _, err := r.adapter.db.ExecContext(execCtx, statement, args...); err != nil {
		return classifyServiceAccountError(operation, err)
	}
	return nil
}
