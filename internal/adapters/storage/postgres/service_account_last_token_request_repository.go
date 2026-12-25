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
// request in PostgreSQL.
type ServiceAccountLastTokenRequestRepository struct {
	adapter *Adapter
}

var _ ports.ServiceAccountLastTokenRequestRepository = (*ServiceAccountLastTokenRequestRepository)(nil)

// NewServiceAccountLastTokenRequestRepository creates the repository.
func NewServiceAccountLastTokenRequestRepository(adapter *Adapter) *ServiceAccountLastTokenRequestRepository {
	return &ServiceAccountLastTokenRequestRepository{adapter: adapter}
}

// RecordTokenSuccess implements ports.ServiceAccountLastTokenRequestRepository.
func (r *ServiceAccountLastTokenRequestRepository) RecordTokenSuccess(context.Context, id.ServiceID, id.ServiceAccountID, int64, time.Time) error {
	return storage.NewStorageError("RecordTokenSuccess", storage.ErrorKindUnknown, nil, "not implemented")
}

// RecordTokenFailure implements ports.ServiceAccountLastTokenRequestRepository.
func (r *ServiceAccountLastTokenRequestRepository) RecordTokenFailure(context.Context, id.ServiceID, id.ServiceAccountID, int64, time.Time, model.TokenRequestFailureClass) error {
	return storage.NewStorageError("RecordTokenFailure", storage.ErrorKindUnknown, nil, "not implemented")
}
