// Package app reassigns buildLocalProvider to non-literal values and parenthesized targets.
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

func providerFactory() func(*oauth2server.SigningKeyService) *oauth2server.Provider {
	return oauth2server.NewProvider
}

func multiFactory() (func(*oauth2server.SigningKeyService) *oauth2server.Provider, error) {
	return oauth2server.NewProvider, nil
}

func Build() *App {
	buildLocalProvider := func(signingKeyService *oauth2server.SigningKeyService) *oauth2server.Provider {
		return oauth2server.NewProvider(signingKeyService)
	}
	buildLocalProvider = providerFactory() // want `^builder\.go assigns a value that is not a function literal to buildLocalProvider; declare buildLocalProvider as a function, method, or function literal so that local and hybrid mode share one inspectable wiring \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`
	(buildLocalProvider) = func(_ *oauth2server.SigningKeyService) *oauth2server.Provider {
		return oauth2server.NewProvider(oauth2server.NewSigningKeyService()) // want `^buildLocalProvider references oauth2server\.NewSigningKeyService; construct the service one time outside buildLocalProvider`
	}
	(buildLocalProvider) = providerFactory() // want `^builder\.go assigns a value that is not a function literal to buildLocalProvider`
	(buildLocalProvider), _ = multiFactory() // want `^builder\.go assigns a value that is not a function literal to buildLocalProvider`
	signingKeyService := oauth2server.NewSigningKeyService()
	clientAuthService := oauth2server.NewClientAuthService()
	return &App{
		ClientCredentials: admin.NewClientCredentialsHandler(oauth2server.NewCredentialService(clientAuthService)),
		SigningKeys:       admin.NewSigningKeysHandler(signingKeyService),
		Provider:          buildLocalProvider(signingKeyService),
	}
}
