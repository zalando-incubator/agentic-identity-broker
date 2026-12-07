package oauth2server

import (
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory" // want depguard `domain-tests-oauth2server-strategies.*The strategy tests use local port doubles`
)
