// Package app constructs shared services in the provider factory.
package app

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

type App struct {
	ClientCredentials *admin.ClientCredentialsHandler
	SigningKeys       *admin.SigningKeysHandler
	Provider          *oauth2server.Provider
}

func Build() *App {
	app := &App{}
	buildLocalProvider := func() *oauth2server.Provider {
		signingKeyService := oauth2server.NewSigningKeyService() // want `^buildLocalProvider references oauth2server\.NewSigningKeyService; construct the service one time outside buildLocalProvider and pass it in, so that local and hybrid mode share one instance \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`
		wire := func() *oauth2server.CredentialService {
			return oauth2server.NewCredentialService(oauth2server.NewClientAuthService()) // want `^buildLocalProvider references oauth2server\.NewClientAuthService; construct the service one time outside buildLocalProvider`
		}
		app.ClientCredentials = admin.NewClientCredentialsHandler(wire())
		app.SigningKeys = admin.NewSigningKeysHandler(signingKeyService)
		return oauth2server.NewProvider(signingKeyService)
	}
	app.Provider = buildLocalProvider()
	return app
}
