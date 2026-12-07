// Package fixture holds a permitted intra-subsystem import and a deliberate cross-adapter import.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/branchkey"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `adapters-encryption.*An adapter subsystem must not import another`
)
