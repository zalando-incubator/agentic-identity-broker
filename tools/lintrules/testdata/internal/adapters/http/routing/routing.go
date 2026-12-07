// Package routing holds the import of internal/app that HTTP routing keeps, and a deliberate
// import of another adapter subsystem.
package routing

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage" // want depguard `adapters-http.*An adapter subsystem must not import another`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
)
