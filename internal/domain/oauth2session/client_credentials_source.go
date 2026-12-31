package oauth2session

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const clientAssertionTypeJWTBearer = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" // #nosec G101 -- RFC 7523 assertion type URI, not a credential.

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

var (
	errServiceTokenEndpointUnusable = errors.New("service has no usable token endpoint")
	errServiceResourceUnusable      = errors.New("discovery-backed service has no usable resource or token endpoint")
)

// Token obtains a token with the account's client credential. The service's token endpoint passes
// the URL rule again before every request, because a service write does not check every endpoint.
// Errors never quote the credential.
func (s *ClientCredentialsSource) Token(ctx context.Context, account *model.ServiceAccount, scopes []string) (*ServiceAccountToken, error) {
	if account.Kind != model.ServiceAccountKindClientCredentials {
		return nil, ErrServiceAccountKindUnsupported
	}
	service, err := s.services.Get(ctx, account.ServiceID)
	if err != nil {
		return nil, NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailRepositoryUnavailable).WithDependency(DependencyProviderRepository), err)
	}
	endpoint := service.Endpoints.TokenEndpoint
	if !model.IsAcceptableTokenEndpoint(endpoint, s.allowInsecure) {
		return nil, NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailConfiguration), errServiceTokenEndpointUnusable)
	}
	client, err := selectTokenHTTPClient(service, s.client, s.discoveryClient)
	if err != nil {
		return nil, NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailConfiguration), errServiceResourceUnusable)
	}
	document, err := decryptServiceAccountCredential(ctx, s.encryptor, account)
	if err != nil {
		return nil, err
	}
	request := serviceAccountTokenRequest{client: client, endpoint: endpoint, form: serviceTokenParameters(service), scopes: scopes, scopeParameter: true, now: s.now}
	request.form.Set("grant_type", "client_credentials")
	switch document.Format {
	case model.CredentialFormatClientSecret:
		err = authenticateWithSecret(&request, document.ClientSecret)
	case model.CredentialFormatPrivateKeyJWT:
		err = s.authenticateWithAssertion(&request, document.PrivateKeyJWT)
	default:
		err = errUndecodableCredential
	}
	if err != nil {
		return nil, err
	}
	return request.send(ctx)
}

// serviceTokenParameters returns the service's authorization parameters, as the code exchange and
// the refresh send them. A client assertion among them is dropped: only the account authenticates
// the request.
func serviceTokenParameters(service *model.ThirdpartyOAuth2ProviderEntity) url.Values {
	form := url.Values{}
	addProviderAuthorizationParams(form, service.AuthorizationParams)
	for name := range form {
		if strings.EqualFold(name, "client_assertion") || strings.EqualFold(name, "client_assertion_type") {
			delete(form, name)
		}
	}
	return form
}

func authenticateWithSecret(request *serviceAccountTokenRequest, credential *model.StoredClientSecret) error {
	switch credential.TokenEndpointAuthMethod {
	case model.TokenEndpointAuthMethodClientSecretBasic:
		request.basic = &clientSecretBasic{clientID: credential.ClientID, clientSecret: credential.ClientSecret}
		return nil
	case model.TokenEndpointAuthMethodClientSecretPost:
		secret, err := credential.ClientSecret.GetPlaintext()
		if err != nil {
			return errUndecodableCredential
		}
		request.form.Set("client_id", credential.ClientID)
		request.form.Set("client_secret", secret)
		return nil
	default:
		return errUndecodableCredential
	}
}

// authenticateWithAssertion signs a client assertion with the audience and lifetime of the
// broker's other client assertions.
func (s *ClientCredentialsSource) authenticateWithAssertion(request *serviceAccountTokenRequest, credential *model.StoredPrivateKeyJWT) error {
	key, err := newAssertionKey(credential.PrivateKeyPEM, credential.KeyID)
	if err != nil {
		return err
	}
	assertion, err := key.sign(assertionClaims{issuer: credential.ClientID, subject: credential.ClientID, audience: request.endpoint}, s.now())
	if err != nil {
		return err
	}
	request.form.Set("client_id", credential.ClientID)
	request.form.Set("client_assertion_type", clientAssertionTypeJWTBearer)
	request.form.Set("client_assertion", assertion)
	return nil
}
