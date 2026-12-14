// Package fixture holds a deliberate import of internal/app and a deliberate repository call in a
// non-routing HTTP adapter package.
package fixture

import (
	"context"

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app" // want depguard `adapters-app.*Only internal/adapters/http/routing receives handler structs`
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// GetAgent reads an agent from storage instead of through a domain service.
func GetAgent(ctx context.Context, agents ports.AgentRepository, agentID id.AgentID) (*storage.Agent, error) {
	return agents.Get(ctx, agentID) // want repolint `^portbypass: agents\.Get uses method Get of driven port ports\.AgentRepository; call a domain service that owns the operation \(constitution Principle VI, tools/repolint/portbypass\.go\)$`
}
