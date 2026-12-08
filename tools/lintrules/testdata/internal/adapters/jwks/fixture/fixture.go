// Package fixture holds a permitted intra-subsystem import and a deliberate cross-adapter import.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/jwks"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `adapters-jwks.*An adapter subsystem must not import another`
)
