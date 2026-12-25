package oauth2session

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// ServiceReader reads the service a service account belongs to.
type ServiceReader interface {
	Get(ctx context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error)
}

// ClientCredentialsSource is the TokenSource of client_credentials accounts. It requests a token
// with the client-credentials grant at the token endpoint of the account's service.
type ClientCredentialsSource struct {
	encryptor       ports.EncryptionPort
	services        ServiceReader
	client          *http.Client
	discoveryClient *http.Client
	allowInsecure   bool
	now             func() time.Time
}

var _ TokenSource = (*ClientCredentialsSource)(nil)

// NewClientCredentialsSource creates the source of client_credentials accounts. client must not
// follow redirects; discoveryClient is the guarded client of discovery-backed services.
// allowInsecureTokenEndpoints accepts an HTTP token endpoint on a host other than loopback.
func NewClientCredentialsSource(encryptor ports.EncryptionPort, services ServiceReader, client, discoveryClient *http.Client,
	allowInsecureTokenEndpoints bool, now func() time.Time) (*ClientCredentialsSource, error) {
	if encryptor == nil || services == nil || client == nil || discoveryClient == nil || now == nil {
		return nil, errors.New("oauth2session.NewClientCredentialsSource: every dependency is required")
	}
	return &ClientCredentialsSource{encryptor: encryptor, services: services, client: client, discoveryClient: discoveryClient,
		allowInsecure: allowInsecureTokenEndpoints, now: now}, nil
}

// Token obtains a token with the account's client credential.
func (s *ClientCredentialsSource) Token(context.Context, *model.ServiceAccount, []string) (*ServiceAccountToken, error) {
	return nil, errors.New("not implemented")
}
