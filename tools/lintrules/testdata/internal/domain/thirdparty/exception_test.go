package thirdparty

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile" // want depguard `domain-tests-thirdparty.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-tests-thirdparty.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)
