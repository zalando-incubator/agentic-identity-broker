// Package app holds each shared constructor one time, but as a function value that the two modes
// call separately.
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

func Build(mode string) *App {
	app := &App{}
	newSigningKeyService := oauth2server.NewSigningKeyService // want `^builder\.go uses oauth2server\.NewSigningKeyService as a function value; call it one time, so that local and hybrid mode share one instance \(constitution Principle XII, tools/repolint/builderwiring\.go\)$`
	newSigningKeysHandler := (admin.NewSigningKeysHandler)    // want `^builder\.go uses admin\.NewSigningKeysHandler as a function value; call it one time`
	buildLocalProvider := func() *oauth2server.Provider {
		return oauth2server.NewProvider(newSigningKeyService())
	}
	clientAuthService := (oauth2server.NewClientAuthService)()
	app.ClientCredentials = admin.NewClientCredentialsHandler(oauth2server.NewCredentialService(clientAuthService))
	switch mode {
	case "local":
		app.SigningKeys = newSigningKeysHandler(newSigningKeyService())
	case "hybrid":
		app.SigningKeys = newSigningKeysHandler(newSigningKeyService())
	}
	app.Provider = buildLocalProvider()
	return app
}
