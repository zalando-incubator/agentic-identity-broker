// Package fixture holds a deliberate import of the test helpers in cmd/ production code.
package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil" // want depguard `testutil-production.*Production code must not import internal/testutil`
)
