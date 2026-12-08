package consent

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop"  // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                  // want depguard `domain-boundary.*internal/testutil holds adapter-backed helpers`
)
