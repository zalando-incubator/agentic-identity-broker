// Package oauth2server is a minimal stub of the broker's local OAuth2 server services for analyzer
// tests.
package oauth2server

type SigningKeyService struct{}

type ClientAuthService struct{}

type CredentialService struct{}

type Provider struct{}

func NewSigningKeyService() *SigningKeyService { return &SigningKeyService{} }

func NewClientAuthService() *ClientAuthService { return &ClientAuthService{} }

func NewCredentialService(*ClientAuthService) *CredentialService { return &CredentialService{} }

func NewProvider(*SigningKeyService) *Provider { return &Provider{} }
