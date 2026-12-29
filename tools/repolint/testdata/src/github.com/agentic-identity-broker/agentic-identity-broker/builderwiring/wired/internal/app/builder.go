// Package app holds the wiring that builderwiring accepts.
package app

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

type App struct {
	ClientCredentials *admin.ClientCredentialsHandler
	SigningKeys       *admin.SigningKeysHandler
	Local             *oauth2server.Provider
	Hybrid            *oauth2server.Provider
}

func Build(mode string) *App {
	app := &App{}
	buildLocalProvider := func(signingKeyService *oauth2server.SigningKeyService) *oauth2server.Provider {
		return oauth2server.NewProvider(signingKeyService)
	}
	wireLocalAdminHandlers := func() *oauth2server.SigningKeyService {
		signingKeyService := oauth2server.NewSigningKeyService()
		clientAuthService := oauth2server.NewClientAuthService()
		app.ClientCredentials = admin.NewClientCredentialsHandler(oauth2server.NewCredentialService(clientAuthService))
		app.SigningKeys = admin.NewSigningKeysHandler(signingKeyService)
		return signingKeyService
	}
	switch mode {
	case "local":
		app.Local = buildLocalProvider(wireLocalAdminHandlers())
	case "hybrid":
		app.Hybrid = buildLocalProvider(wireLocalAdminHandlers())
	}
	return app
}
