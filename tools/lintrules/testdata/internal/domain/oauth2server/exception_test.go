package oauth2server

import (
	_ "github.com/ory/fosite"

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/credentialfile"   // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                       // want depguard `domain-boundary.*Domain code must not import internal/app`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"                  // want depguard `domain-boundary.*internal/testutil holds adapter-backed helpers`
)
