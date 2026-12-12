package storage

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	"github.com/stretchr/testify/assert"
)

func TestSplitStorageAccessorsReturnIndependentPorts(t *testing.T) {
	grants := postgres.NewUserGrantRepository(nil)
	grantQueries := postgres.NewUserGrantRepository(nil)
	permissionSetReferences := postgres.NewUserGrantRepository(nil)
	capabilityReferences := postgres.NewUserGrantRepository(nil)
	sessions := postgres.NewUserSessionRepository(nil)
	sessionQueries := postgres.NewUserSessionRepository(nil)
	serviceReferences := postgres.NewUserSessionRepository(nil)
	adapter := &Adapter{
		userGrants:                   grants,
		userGrantQueries:             grantQueries,
		permissionSetGrantReferences: permissionSetReferences,
		capabilityGrantReferences:    capabilityReferences,
		userSessions:                 sessions,
		userSessionQueries:           sessionQueries,
		serviceSessionReferences:     serviceReferences,
	}
	assert.Same(t, grants, adapter.UserGrants())
	assert.Same(t, grantQueries, adapter.UserGrantQueries())
	assert.Same(t, permissionSetReferences, adapter.PermissionSetGrantReferences())
	assert.Same(t, capabilityReferences, adapter.CapabilityGrantReferences())
	assert.Same(t, sessions, adapter.UserSessions())
	assert.Same(t, sessionQueries, adapter.UserSessionQueries())
	assert.Same(t, serviceReferences, adapter.ServiceSessionReferences())
}
