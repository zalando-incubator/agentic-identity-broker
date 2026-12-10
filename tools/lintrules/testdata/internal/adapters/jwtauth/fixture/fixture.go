// Package fixture holds a permitted intra-subsystem import and a deliberate cross-adapter import.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/jwks" // want depguard `adapters-jwtauth.*An adapter subsystem must not import another`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/jwtauth"
)
