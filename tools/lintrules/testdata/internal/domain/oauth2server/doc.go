// Package oauth2server holds deliberate production boundary violations and domain test imports that
// internal/AGENTS.md permits or forbids for internal/domain/oauth2server.
package oauth2server

import (
	_ "net/http"

	_ "github.com/jmoiron/sqlx" // want depguard `domain-infrastructure.*Domain code must not import a database client`
	_ "github.com/ory/fosite"

	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/postgres" // want depguard `domain-boundary.*Domain code depends on ports, not adapters`
	_ "github.com/agentic-identity-broker/agentic-identity-broker/internal/app"                       // want depguard `domain-boundary.*Domain code must not import internal/app`
)
