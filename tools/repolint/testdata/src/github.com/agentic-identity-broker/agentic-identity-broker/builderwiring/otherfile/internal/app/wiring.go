package app

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"

func buildLocalProvider() *oauth2server.Provider {
	return oauth2server.NewProvider(oauth2server.NewSigningKeyService())
}
