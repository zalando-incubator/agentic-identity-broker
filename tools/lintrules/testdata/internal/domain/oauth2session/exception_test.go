package oauth2session

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/encryption/noop" // want depguard `domain-tests-oauth2session.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-tests-oauth2session.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)
