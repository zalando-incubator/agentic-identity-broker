// Package app does not wire two of the shared constructors.
package app // want `^builder\.go does not reference oauth2server\.NewClientAuthService; wire it one time in builder\.go, so that local and hybrid mode share one instance \(constitution Principle XII, tools/repolint/builderwiring\.go\)$` `^builder\.go does not reference admin\.NewClientCredentialsHandler; wire it one time in builder\.go`

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

type App struct {
	SigningKeys *admin.SigningKeysHandler
	Provider    *oauth2server.Provider
}

func Build() *App {
	app := &App{}
	buildLocalProvider := func(signingKeyService *oauth2server.SigningKeyService) *oauth2server.Provider {
		return oauth2server.NewProvider(signingKeyService)
	}
	signingKeyService := oauth2server.NewSigningKeyService()
	app.SigningKeys = admin.NewSigningKeysHandler(signingKeyService)
	app.Provider = buildLocalProvider(signingKeyService)
	return app
}
