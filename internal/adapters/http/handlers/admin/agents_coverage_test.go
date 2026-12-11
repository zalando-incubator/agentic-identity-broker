package admin

import (
	"context"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

// testCapabilities defines the capabilities of the permission sets that the agent handler tests
// build; it resolves them for the agent and permission-set domain services.
var testCapabilities = capabilitytest.New()

// handlerCoverage resolves every requested permission set to a set whose capabilities need
// each of the listed services.
type handlerCoverage []id.ServiceID

func (services handlerCoverage) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	sets := make([]*storage.PermissionSet, len(ids))
	for i, psID := range ids {
		scopes := make([]capabilitytest.ServiceScope, len(services))
		for j, serviceID := range services {
			scopes[j] = capabilitytest.ServiceScope{ServiceID: serviceID}
		}
		sets[i] = testCapabilities.Set(psID, "Coverage", scopes...)
	}
	return sets, nil
}
