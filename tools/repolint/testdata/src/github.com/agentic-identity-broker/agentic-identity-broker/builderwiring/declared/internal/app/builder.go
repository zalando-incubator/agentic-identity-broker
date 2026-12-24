// Package app declares the provider factory as a method, and a second time as a variable.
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

type Builder struct{}

func (Builder) buildLocalProvider() *oauth2server.Provider {
	return oauth2server.NewProvider(oauth2server.NewSigningKeyService()) // want `^buildLocalProvider references oauth2server\.NewSigningKeyService; construct the service one time outside buildLocalProvider`
}

func (b Builder) Build() *App {
	var buildLocalProvider = func() *oauth2server.Provider {
		_ = oauth2server.NewClientAuthService // want `^buildLocalProvider references oauth2server\.NewClientAuthService; construct the service one time outside buildLocalProvider`
		return b.buildLocalProvider()
	}
	signingKeyService := oauth2server.NewSigningKeyService()
	clientAuthService := oauth2server.NewClientAuthService()
	return &App{
		ClientCredentials: admin.NewClientCredentialsHandler(oauth2server.NewCredentialService(clientAuthService)),
		SigningKeys:       admin.NewSigningKeysHandler(signingKeyService),
		Provider:          buildLocalProvider(),
	}
}
