package app // want package:`admin.go:10 GET /api/agents, .*admin.go:52 POST /api/block\}$`

// The fact of this package carries the comments of the handler packages to routing.

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"

type AdminHandlers struct {
	Agents   *admin.AgentsHandler
	Sessions *admin.SessionsHandler
}
