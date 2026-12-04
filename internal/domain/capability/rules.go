package capability

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Definitions indexes capability definitions by ID.
type Definitions map[id.CapabilityID]storage.Capability

// NewDefinitions indexes capabilities by ID.
func NewDefinitions(capabilities []storage.Capability) Definitions {
	defs := make(Definitions, len(capabilities))
	for _, capability := range capabilities {
		defs[capability.ID] = capability
	}
	return defs
}
