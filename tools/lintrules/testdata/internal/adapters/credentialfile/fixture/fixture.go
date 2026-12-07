// Package fixture holds a permitted intra-subsystem import and a deliberate cross-adapter import.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `adapters-credentialfile.*An adapter subsystem must not import another`
)
