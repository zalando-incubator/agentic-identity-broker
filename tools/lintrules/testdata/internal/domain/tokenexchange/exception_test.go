package tokenexchange

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-tests-tokenexchange.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                  // want depguard `domain-tests-tokenexchange.*Only the packages that internal/AGENTS.md lists`
)
