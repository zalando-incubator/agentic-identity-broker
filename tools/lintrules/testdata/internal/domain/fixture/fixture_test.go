package fixture

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop" // want depguard `domain-boundary.*Tests use local port doubles`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                 // want depguard `domain-boundary.*internal/testutil holds adapter-backed helpers`
)
