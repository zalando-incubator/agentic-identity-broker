// Package fixture holds deliberate imports from one adapter subsystem of another and of app.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop" // want depguard `adapters-storage.*An adapter subsystem must not import another`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app" // want depguard `adapters-app.*Only internal/adapters/http/routing receives handler structs`
)
