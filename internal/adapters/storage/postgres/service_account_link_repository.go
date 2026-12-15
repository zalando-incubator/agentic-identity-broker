package postgres

import (
	"context"
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceAccountLinkRepository is an unimplemented Agent account-link query scaffold.
type ServiceAccountLinkRepository struct {
	adapter *Adapter
}

var _ ports.ServiceAccountLinkRepository = (*ServiceAccountLinkRepository)(nil)

func NewServiceAccountLinkRepository(adapter *Adapter) *ServiceAccountLinkRepository {
	return &ServiceAccountLinkRepository{adapter: adapter}
}

func (*ServiceAccountLinkRepository) IsLinked(context.Context, id.ServiceAccountID) (bool, error) {
	return false, errors.New("service account link queries are not implemented")
}
