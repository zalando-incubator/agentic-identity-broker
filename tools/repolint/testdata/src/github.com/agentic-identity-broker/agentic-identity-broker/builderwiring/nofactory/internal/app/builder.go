// Package app assigns the provider factory a value that is not a function literal.
package app // want `^builder\.go does not declare the function buildLocalProvider; local and hybrid mode build the local provider with this one function, which receives the shared services \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`

import (
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers/admin"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"
)

type App struct {
	ClientCredentials *admin.ClientCredentialsHandler
	SigningKeys       *admin.SigningKeysHandler
	Provider          *oauth2server.Provider
}

func providerFactory() func(*oauth2server.SigningKeyService) *oauth2server.Provider {
	return oauth2server.NewProvider
}

func Build() *App {
	buildLocalProvider := providerFactory()
	signingKeyService := oauth2server.NewSigningKeyService()
	clientAuthService := oauth2server.NewClientAuthService()
	return &App{
		ClientCredentials: admin.NewClientCredentialsHandler(oauth2server.NewCredentialService(clientAuthService)),
		SigningKeys:       admin.NewSigningKeysHandler(signingKeyService),
		Provider:          buildLocalProvider(signingKeyService),
	}
}
