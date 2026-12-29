// Package app holds deliberate violations of the builder wiring rule: a shared service that the
// provider factory constructs, a handler that builder.go constructs two times and uses as a
// function value, and a shared service that builder.go does not construct.
package app // want repolint `^builderwiring: builder\.go does not call oauth2server\.NewClientAuthService; call it one time in builder\.go, so that local and hybrid mode share one instance \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

// Wire references the shared constructors of the local OAuth2 server.
func Wire() []any {
	buildLocalProvider := func() any {
		return oauth2server.NewSigningKeyService // want repolint `^builderwiring: buildLocalProvider references oauth2server\.NewSigningKeyService; construct the service one time outside buildLocalProvider`
	}
	return []any{
		buildLocalProvider(),
		admin.NewClientCredentialsHandler(nil, nil, nil),
		admin.NewSigningKeysHandler(nil, nil),
		admin.NewSigningKeysHandler(nil, nil), // want repolint `^builderwiring: builder\.go calls admin\.NewSigningKeysHandler more than one time; call it one time`
		admin.NewSigningKeysHandler,           // want repolint `^builderwiring: builder\.go uses admin\.NewSigningKeysHandler as a function value; call it one time`
	}
}
