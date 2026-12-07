package consent

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop" // want depguard `domain-tests-consent.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-tests-consent.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                  // want depguard `domain-tests-consent.*Only the packages that internal/AGENTS.md lists`
)
