// Package app wires each shared constructor one time in builder.go. The rule applies to builder.go
// only: wiring.go and the test file can reference the constructors.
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
	buildLocalProvider := func(signingKeyService *oauth2server.SigningKeyService) *oauth2server.Provider {
		return oauth2server.NewProvider(signingKeyService)
	}
	signingKeyService := oauth2server.NewSigningKeyService()
	clientAuthService := oauth2server.NewClientAuthService()
	return &App{
		ClientCredentials: admin.NewClientCredentialsHandler(oauth2server.NewCredentialService(clientAuthService)),
		SigningKeys:       admin.NewSigningKeysHandler(signingKeyService),
		Provider:          buildLocalProvider(signingKeyService),
	}
}
