// Package app holds deliberate violations of the builder wiring rule: a shared service that the
// provider factory constructs, a handler that builder.go wires two times, and a shared service
// that builder.go does not wire.
package app // want repolint `^builderwiring: builder\.go does not reference oauth2server\.NewClientAuthService; wire it one time in builder\.go, so that local and hybrid mode share one instance \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

// Wire references the shared constructors of the local OAuth2 server.
func Wire() []any {
	buildLocalProvider := func() any {
		return oauth2server.NewSigningKeyService // want repolint `^builderwiring: buildLocalProvider references oauth2server\.NewSigningKeyService; construct the service one time outside buildLocalProvider and pass it in`
	}
	return []any{
		buildLocalProvider(),
		admin.NewClientCredentialsHandler,
		admin.NewSigningKeysHandler,
		admin.NewSigningKeysHandler, // want repolint `^builderwiring: builder\.go references admin\.NewSigningKeysHandler more than one time; wire it one time`
	}
}
