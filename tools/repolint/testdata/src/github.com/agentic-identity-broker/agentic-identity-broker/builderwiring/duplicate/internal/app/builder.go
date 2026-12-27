// Package app wires a shared constructor one time for each mode. The imports have an alias and a
// dot, so the names in the source are not the names of the constructors.
package app

import (
	handlers "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	. "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

type App struct {
	ClientCredentials *handlers.ClientCredentialsHandler
	SigningKeys       *handlers.SigningKeysHandler
	Provider          *Provider
}

func Build(mode string) *App {
	app := &App{}
	buildLocalProvider := func(signingKeyService *SigningKeyService) *Provider {
		return NewProvider(signingKeyService)
	}
	switch mode {
	case "local":
		signingKeyService := NewSigningKeyService()
		app.ClientCredentials = handlers.NewClientCredentialsHandler(NewCredentialService(NewClientAuthService()))
		app.SigningKeys = handlers.NewSigningKeysHandler(signingKeyService)
		app.Provider = buildLocalProvider(signingKeyService)
	case "hybrid":
		signingKeyService := NewSigningKeyService()                                                           // want `^builder\.go calls oauth2server\.NewSigningKeyService more than one time; call it one time, so that local and hybrid mode share one instance \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`
		clientAuthService := NewClientAuthService()                                                           // want `^builder\.go calls oauth2server\.NewClientAuthService more than one time; call it one time`
		app.ClientCredentials = handlers.NewClientCredentialsHandler(NewCredentialService(clientAuthService)) // want `^builder\.go calls admin\.NewClientCredentialsHandler more than one time; call it one time`
		app.SigningKeys = handlers.NewSigningKeysHandler(signingKeyService)                                   // want `^builder\.go calls admin\.NewSigningKeysHandler more than one time; call it one time`
		app.Provider = buildLocalProvider(signingKeyService)
	}
	return app
}
