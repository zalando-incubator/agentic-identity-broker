package oauth2server

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile" // want depguard `domain-tests-oauth2server.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-tests-oauth2server.*Only the adapters that internal/AGENTS.md lists`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                       // want depguard `domain-tests-oauth2server.*Domain tests must not import internal/app`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                  // want depguard `domain-tests-oauth2server.*Only the packages that internal/AGENTS.md lists`
)
