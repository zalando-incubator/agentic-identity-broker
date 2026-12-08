// Package fixture holds a deliberate import of internal/app in a non-routing HTTP adapter package.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app" // want depguard `adapters-app.*Only internal/adapters/http/routing receives handler structs`
)
