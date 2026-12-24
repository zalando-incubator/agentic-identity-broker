// Package admin is a minimal stub of the broker's admin handlers for analyzer tests.
package admin

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2server"

type ClientCredentialsHandler struct{}

type SigningKeysHandler struct{}

func NewClientCredentialsHandler(*oauth2server.CredentialService) *ClientCredentialsHandler {
	return &ClientCredentialsHandler{}
}

func NewSigningKeysHandler(*oauth2server.SigningKeyService) *SigningKeysHandler {
	return &SigningKeysHandler{}
}
