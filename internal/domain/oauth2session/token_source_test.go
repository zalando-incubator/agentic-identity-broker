package oauth2session

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/testutil"
)

const sourceClientSecret = "SENTINEL s+e/c:r&t" // #nosec G101 -- synthetic secret.

// receivedTokenRequest is the one request a source test expects.
type receivedTokenRequest struct {
	form          url.Values
	authorization string
}

// providerDouble answers every token request with a token and records the requests.
type providerDouble struct {
	*httptest.Server
	requests []receivedTokenRequest
}

func newProviderDouble(t *testing.T) *providerDouble {
	t.Helper()
	p := &providerDouble{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		p.requests = append(p.requests, receivedTokenRequest{form: form, authorization: r.Header.Get("Authorization")})
		_, _ = io.WriteString(w, `{"access_token":"`+providerTokenSentinel+`","token_type":"Bearer","expires_in":3599}`)
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *providerDouble) only(t *testing.T) receivedTokenRequest {
	t.Helper()
	require.Len(t, p.requests, 1)
	return p.requests[0]
}

// sourceAccount returns an account whose encrypted document is the given members plus the format.
func sourceAccount(t *testing.T, encryptor ports.EncryptionPort, kind model.ServiceAccountKind, format model.CredentialFormat, members map[string]string) *model.ServiceAccount {
	t.Helper()
	document := map[string]string{"format": string(format)}
	for name, value := range members {
		document[name] = value
	}
	encoded, err := json.Marshal(document)
	require.NoError(t, err)
	account := &model.ServiceAccount{ID: id.NewServiceAccountID(), ServiceID: id.NewServiceID(), Kind: kind,
		Scopes: []string{"read", "write"}, Summary: model.CredentialSummary{Format: format}, Version: 1}
	ciphertext, err := encryptor.Encrypt(context.Background(), encoded, domainencryption.NewServiceBranchKeySubject(account.ServiceID).EncryptionContext())
	require.NoError(t, err)
	account.Credential = model.NewEncryptedSecret(ciphertext)
	return account
}

func privateKeyMembers(key testAssertionKey, endpoint string) map[string]string {
	return map[string]string{"issuer": "svc-broker", "subject": "svc-subject", "audience": "https://idp.example.com/oauth2/token",
		"token_endpoint": endpoint, "algorithm": key.algorithm.String(), "key_id": "2026-11", "private_key_pem": key.pem}
}

func googleMembers(t *testing.T, key testAssertionKey, endpoint string) map[string]string {
	t.Helper()
	file, err := json.Marshal(map[string]string{"type": "service_account", "private_key_id": "4f2a", "private_key": key.pem,
		"client_id": "1", "client_email": "reporting@acme.example", "token_uri": endpoint})
	require.NoError(t, err)
	return map[string]string{"service_account_json": string(file)}
}

func newTestJWTBearerSource(t *testing.T, encryptor ports.EncryptionPort) *JWTBearerSource {
	t.Helper()
	source, err := NewJWTBearerSource(encryptor, noRedirectClient(), false, func() time.Time { return tokenRequestNow })
	require.NoError(t, err)
	return source
}

func assertProviderToken(t *testing.T, token *ServiceAccountToken, scopes []string) {
	t.Helper()
	plaintext, err := token.AccessToken.GetPlaintext()
	require.NoError(t, err)
	assert.Equal(t, providerTokenSentinel, plaintext)
	assert.Equal(t, "Bearer", token.TokenType)
	assert.Equal(t, scopes, token.Scopes, "the scopes requested, not the ceiling")
	require.NotNil(t, token.ExpiresAt)
	assert.Equal(t, tokenRequestNow.Add(3599*time.Second), *token.ExpiresAt)
}

func TestJWTBearerSource_PrivateKey(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	for _, algorithm := range []string{model.AlgorithmRS256, model.AlgorithmES256} {
		t.Run(algorithm, func(t *testing.T) {
			provider, key := newProviderDouble(t), newTestAssertionKey(t, algorithm)
			account := sourceAccount(t, encryptor, model.ServiceAccountKindJWTBearer, model.CredentialFormatPrivateKey, privateKeyMembers(key, provider.URL))

			token, err := newTestJWTBearerSource(t, encryptor).Token(context.Background(), account, []string{"write", "read", "read"})

			require.NoError(t, err)
			assertProviderToken(t, token, []string{"read", "write"})
			request := provider.only(t)
			assert.Empty(t, request.authorization)
			assertion := request.form.Get("assertion")
			assert.Equal(t, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}, "scope": {"read write"}}, request.form)
			header, claims := key.verify(t, assertion)
			assert.Equal(t, map[string]any{"alg": algorithm, "typ": "JWT", "kid": "2026-11"}, header)
			delete(claims, "jti")
			assert.Equal(t, map[string]any{"iss": "svc-broker", "sub": "svc-subject", "aud": "https://idp.example.com/oauth2/token",
				"iat": float64(tokenRequestNow.Unix()), "exp": float64(tokenRequestNow.Unix() + 300)}, claims, "the scopes are no claim")
		})
	}
}

func TestJWTBearerSource_Google(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	provider, key := newProviderDouble(t), newTestAssertionKey(t, model.AlgorithmRS256)
	account := sourceAccount(t, encryptor, model.ServiceAccountKindJWTBearer, model.CredentialFormatGoogleServiceAccountJSON, googleMembers(t, key, provider.URL))
	source := newTestJWTBearerSource(t, encryptor)

	token, err := source.Token(context.Background(), account, []string{"write", "read"})

	require.NoError(t, err)
	assertProviderToken(t, token, []string{"read", "write"})
	assertion := provider.only(t).form.Get("assertion")
	assert.Equal(t, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}, provider.only(t).form, "no scope parameter")
	header, claims := key.verify(t, assertion)
	assert.Equal(t, map[string]any{"alg": "RS256", "typ": "JWT", "kid": "4f2a"}, header)
	delete(claims, "jti")
	assert.Equal(t, map[string]any{"iss": "reporting@acme.example", "aud": provider.URL, "scope": "read write",
		"iat": float64(tokenRequestNow.Unix()), "exp": float64(tokenRequestNow.Unix() + 300)}, claims, "no sub")

	_, err = source.Token(context.Background(), account, nil)
	require.NoError(t, err)
	_, claims = key.verify(t, provider.requests[1].form.Get("assertion"))
	assert.NotContains(t, claims, "scope", "no scope without effective scopes")
}

func TestJWTBearerSource_ChecksTheStoredEndpointBeforeEveryRequest(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	key := newTestAssertionKey(t, model.AlgorithmRS256)
	const insecure = "http://idp.example.com/token"
	for name, account := range map[string]*model.ServiceAccount{
		"private_key": sourceAccount(t, encryptor, model.ServiceAccountKindJWTBearer, model.CredentialFormatPrivateKey, privateKeyMembers(key, insecure)),
		"google":      sourceAccount(t, encryptor, model.ServiceAccountKindJWTBearer, model.CredentialFormatGoogleServiceAccountJSON, googleMembers(t, key, insecure)),
	} {
		t.Run(name, func(t *testing.T) {
			transport := &recordingTransport{}
			source := newTestJWTBearerSource(t, encryptor)
			source.client = &http.Client{Transport: transport}

			_, err := source.Token(context.Background(), account, []string{"read"})
			var operationErr *OperationError
			require.ErrorAs(t, err, &operationErr)
			assert.Equal(t, OperationServiceAccountToken, operationErr.Metadata().Operation())
			assert.Equal(t, DetailConfiguration, operationErr.Metadata().Detail())
			assert.Empty(t, transport.requests, "no assertion leaves the broker over plain HTTP once the setting is off")

			_, err = source.present(context.Background(), insecure, nil, true, func() (string, error) {
				t.Error("an assertion was signed for an endpoint that is refused")
				return "", nil
			})
			require.Error(t, err)

			source.allowInsecure = true
			_, err = source.Token(context.Background(), account, []string{"read"})
			require.NoError(t, err)
			assert.Len(t, transport.requests, 1)
		})
	}
}

func TestTokenSources_UnusableDocumentsSendNothing(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	provider, key := newProviderDouble(t), newTestAssertionKey(t, model.AlgorithmRS256)
	elliptic := newTestAssertionKey(t, model.AlgorithmES256)
	reader := &serviceReaderDouble{service: manualService(provider.URL)}
	const jwtBearer, clientCredentials = model.ServiceAccountKindJWTBearer, model.ServiceAccountKindClientCredentials
	wrongContext := sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatPrivateKey, privateKeyMembers(key, provider.URL))
	wrongContext.ServiceID = id.NewServiceID()
	relabelled := func(account *model.ServiceAccount, format model.CredentialFormat) *model.ServiceAccount {
		account.Summary.Format = format
		return account
	}
	unusableKey := privateKeyMembers(key, provider.URL)
	unusableKey["private_key_pem"] = "SENTINEL no key"
	secret := map[string]string{"client_id": "c", "client_secret": sourceClientSecret, "token_endpoint_auth_method": "client_secret_basic"}
	for _, tc := range []struct {
		name    string
		account *model.ServiceAccount
	}{
		{"wrong encryption context", wrongContext},
		{"format differs from the summary", relabelled(sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatPrivateKey, privateKeyMembers(key, provider.URL)), model.CredentialFormatSignedJWT)},
		{"summary without a format", relabelled(sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatPrivateKey, privateKeyMembers(key, provider.URL)), "")},
		{"format of the other kind on jwt_bearer", sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatClientSecret, secret)},
		{"incomplete private_key document", sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatPrivateKey, map[string]string{"issuer": "SENTINEL"})},
		{"unusable private key", sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatPrivateKey, unusableKey)},
		{"unusable Google file", sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatGoogleServiceAccountJSON, map[string]string{"service_account_json": "SENTINEL"})},
		{"Google file with an EC key", sourceAccount(t, encryptor, jwtBearer, model.CredentialFormatGoogleServiceAccountJSON, googleMembers(t, elliptic, provider.URL))},
		{"format of the other kind on client_credentials", sourceAccount(t, encryptor, clientCredentials, model.CredentialFormatPrivateKey, privateKeyMembers(key, provider.URL))},
		{"client secret labelled private_key_jwt", relabelled(sourceAccount(t, encryptor, clientCredentials, model.CredentialFormatClientSecret, secret), model.CredentialFormatPrivateKeyJWT)},
		{"incomplete client_secret document", sourceAccount(t, encryptor, clientCredentials, model.CredentialFormatClientSecret, map[string]string{"client_id": "SENTINEL"})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var source TokenSource = newTestJWTBearerSource(t, encryptor)
			if tc.account.Kind == clientCredentials {
				source = newTestClientCredentialsSource(t, encryptor, reader, nil, false)
			}
			token, err := source.Token(context.Background(), tc.account, []string{"read"})
			require.ErrorIs(t, err, ErrServiceAccountDecryption)
			assert.Nil(t, token)
			assert.NotContains(t, err.Error(), "SENTINEL")
			assert.Empty(t, provider.requests, "nothing is sent")
		})
	}
}

// clearingEncryptor returns the same decrypted slice it keeps, so a test can see it cleared.
type clearingEncryptor struct {
	ports.EncryptionPort
	plaintext []byte
}

func (e *clearingEncryptor) Decrypt(context.Context, []byte, map[string]string) ([]byte, error) {
	return e.plaintext, nil
}

func TestTokenSources_ClearTheDecryptedDocument(t *testing.T) {
	encryptor := &clearingEncryptor{plaintext: []byte(signedJWTDocument(storedJWTFixture))}
	account := &model.ServiceAccount{ServiceID: id.NewServiceID(), Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read"},
		Credential: model.NewEncryptedSecret([]byte("ciphertext")), Summary: model.CredentialSummary{Format: model.CredentialFormatSignedJWT}}
	_, err := newTestJWTBearerSource(t, encryptor).Token(context.Background(), account, nil)
	require.NoError(t, err)
	assert.Equal(t, make([]byte, len(encryptor.plaintext)), encryptor.plaintext)
}

type serviceReaderDouble struct {
	service *model.ThirdpartyOAuth2ProviderEntity
	err     error
}

func (d *serviceReaderDouble) Get(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	return d.service, d.err
}

func manualService(endpoint string) *model.ThirdpartyOAuth2ProviderEntity {
	return &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID(), Endpoints: model.OAuth2Endpoints{TokenEndpoint: endpoint}}
}

func newTestClientCredentialsSource(t *testing.T, encryptor ports.EncryptionPort, services ServiceReader, discovery *http.Client, allowInsecure bool) *ClientCredentialsSource {
	t.Helper()
	if discovery == nil {
		discovery = &http.Client{Transport: refusingTransport{}}
	}
	source, err := NewClientCredentialsSource(encryptor, services, noRedirectClient(), discovery, allowInsecure, func() time.Time { return tokenRequestNow })
	require.NoError(t, err)
	return source
}

// refusingTransport fails a test that uses the client of the other service type.
type refusingTransport struct{}

func (refusingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("this client must not be used")
}

func clientSecretAccount(t *testing.T, encryptor ports.EncryptionPort, method string) *model.ServiceAccount {
	t.Helper()
	return sourceAccount(t, encryptor, model.ServiceAccountKindClientCredentials, model.CredentialFormatClientSecret,
		map[string]string{"client_id": "broker billing", "client_secret": sourceClientSecret, "token_endpoint_auth_method": method})
}

func TestClientCredentialsSource_Requests(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	key := newTestAssertionKey(t, model.AlgorithmES256)
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(url.QueryEscape("broker billing")+":"+url.QueryEscape(sourceClientSecret)))
	for _, tc := range []struct {
		name          string
		account       *model.ServiceAccount
		authorization string
		form          url.Values
	}{
		{"client_secret_basic", clientSecretAccount(t, encryptor, "client_secret_basic"), basic, url.Values{}},
		{"client_secret_post", clientSecretAccount(t, encryptor, "client_secret_post"), "", url.Values{"client_id": {"broker billing"}, "client_secret": {sourceClientSecret}}},
		{"private_key_jwt", sourceAccount(t, encryptor, model.ServiceAccountKindClientCredentials, model.CredentialFormatPrivateKeyJWT,
			map[string]string{"client_id": "broker-billing", "key_id": "2026-11", "private_key_pem": key.pem}), "",
			url.Values{"client_id": {"broker-billing"}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := newProviderDouble(t)
			service := manualService(provider.URL)
			service.AuthorizationParams = map[string]string{"audience": "https://api.example.com", "scope": "admin", "Client_ID": "other", "grant_type": "password",
				"client_assertion": "other", "Client_Assertion_Type": "other"}

			token, err := newTestClientCredentialsSource(t, encryptor, &serviceReaderDouble{service: service}, nil, false).
				Token(context.Background(), tc.account, []string{"write", "read"})

			require.NoError(t, err)
			assertProviderToken(t, token, []string{"read", "write"})
			request := provider.only(t)
			assert.Equal(t, tc.authorization, request.authorization)
			want := url.Values{"grant_type": {"client_credentials"}, "scope": {"read write"}, "audience": {"https://api.example.com"}}
			for name, value := range tc.form {
				want[name] = value
			}
			if assertion := request.form.Get("client_assertion"); tc.name == "private_key_jwt" {
				want.Set("client_assertion", assertion)
				header, claims := key.verify(t, assertion)
				assert.Equal(t, map[string]any{"alg": "ES256", "typ": "JWT", "kid": "2026-11"}, header)
				delete(claims, "jti")
				assert.Equal(t, map[string]any{"iss": "broker-billing", "sub": "broker-billing", "aud": []any{provider.URL},
					"iat": float64(tokenRequestNow.Unix()), "exp": float64(tokenRequestNow.Unix() + 300)}, claims)
			}
			assert.Equal(t, want, request.form, "service parameters without a reserved name or another client assertion")
		})
	}
}

// discoveredService is a discovery-backed service with one effective resource.
func discoveredService() *model.ThirdpartyOAuth2ProviderEntity {
	service := manualService("https://login.example.com/token")
	service.Discovery.ResourceURL = new("https://mcp.example.com")
	service.AuthorizationParams = map[string]string{"resource": "https://mcp.example.com"}
	return service
}

type recordingTransport struct{ requests []receivedTokenRequest }

func (t *recordingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(body))
	t.requests = append(t.requests, receivedTokenRequest{form: form})
	recorder := httptest.NewRecorder()
	_, _ = io.WriteString(recorder, `{"access_token":"`+providerTokenSentinel+`","token_type":"Bearer","expires_in":3599}`)
	return recorder.Result(), nil
}

func TestClientCredentialsSource_DiscoveryBackedServiceUsesTheGuardedClient(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	guarded := &recordingTransport{}
	source := newTestClientCredentialsSource(t, encryptor, &serviceReaderDouble{service: discoveredService()}, &http.Client{Transport: guarded}, false)

	token, err := source.Token(context.Background(), clientSecretAccount(t, encryptor, "client_secret_basic"), []string{"read"})

	require.NoError(t, err)
	assertProviderToken(t, token, []string{"read"})
	require.Len(t, guarded.requests, 1)
	assert.Equal(t, url.Values{"grant_type": {"client_credentials"}, "scope": {"read"}, "resource": {"https://mcp.example.com"}}, guarded.requests[0].form, "exactly one resource")
}

func TestClientCredentialsSource_ConfigurationFailuresSendNothing(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	discovered := func(mutate func(*model.ThirdpartyOAuth2ProviderEntity)) *model.ThirdpartyOAuth2ProviderEntity {
		service := discoveredService()
		mutate(service)
		return service
	}
	google := manualService("http://oauth2.example.com/token")
	google.Flavor = model.OAuth2FlavorGoogle
	for _, tc := range []struct {
		name    string
		service *model.ThirdpartyOAuth2ProviderEntity
	}{
		{"no token endpoint", manualService("")},
		{"HTTP token_uri of a google service", google},
		{"user information in the endpoint", manualService("https://user:SENTINEL@login.example.com/token")},
		{"missing resource", discovered(func(s *model.ThirdpartyOAuth2ProviderEntity) { s.AuthorizationParams = nil })},
		{"duplicated resource", discovered(func(s *model.ThirdpartyOAuth2ProviderEntity) {
			s.AuthorizationParams["Resource"] = "https://other.example.com"
		})},
		{"resource in the endpoint query", discovered(func(s *model.ThirdpartyOAuth2ProviderEntity) {
			s.Endpoints.TokenEndpoint = "https://login.example.com/token?resource=x"
		})},
		{"discovered endpoint that is not public", discovered(func(s *model.ThirdpartyOAuth2ProviderEntity) { s.Endpoints.TokenEndpoint = "https://127.0.0.1/token" })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guarded := &recordingTransport{}
			source := newTestClientCredentialsSource(t, encryptor, &serviceReaderDouble{service: tc.service}, &http.Client{Transport: guarded}, false)
			source.client = &http.Client{Transport: guarded}
			token, err := source.Token(context.Background(), clientSecretAccount(t, encryptor, "client_secret_basic"), []string{"read"})
			assert.Nil(t, token)
			var operationErr *OperationError
			require.ErrorAs(t, err, &operationErr)
			assert.Equal(t, OperationServiceAccountToken, operationErr.Metadata().Operation())
			assert.Equal(t, DetailConfiguration, operationErr.Metadata().Detail())
			assert.Equal(t, DependencyNone, operationErr.Metadata().Dependency())
			assert.NotContains(t, errors.Unwrap(operationErr).Error(), "SENTINEL")
			assert.Empty(t, guarded.requests)
		})
	}
	t.Run("HTTP endpoint under the development setting", func(t *testing.T) {
		transport := &recordingTransport{}
		source := newTestClientCredentialsSource(t, encryptor, &serviceReaderDouble{service: google}, nil, true)
		source.client = &http.Client{Transport: transport}
		_, err := source.Token(context.Background(), clientSecretAccount(t, encryptor, "client_secret_basic"), []string{"read"})
		require.NoError(t, err)
		assert.Len(t, transport.requests, 1)
	})
}

func TestClientCredentialsSource_ServiceReadFailure(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	source := newTestClientCredentialsSource(t, encryptor, &serviceReaderDouble{err: errors.New("connection refused")}, nil, false)
	_, err := source.Token(context.Background(), clientSecretAccount(t, encryptor, "client_secret_basic"), []string{"read"})
	var operationErr *OperationError
	require.ErrorAs(t, err, &operationErr)
	assert.Equal(t, OperationServiceAccountToken, operationErr.Metadata().Operation())
	assert.Equal(t, DetailRepositoryUnavailable, operationErr.Metadata().Detail())
	assert.Equal(t, DependencyProviderRepository, operationErr.Metadata().Dependency())
}

func TestClientCredentialsSource_RefusesAnotherKind(t *testing.T) {
	encryptor := testutil.NewTestEncryptionAdapter(t)
	account := clientSecretAccount(t, encryptor, "client_secret_basic")
	account.Kind = model.ServiceAccountKindJWTBearer
	_, err := newTestClientCredentialsSource(t, encryptor, &serviceReaderDouble{}, nil, false).Token(context.Background(), account, nil)
	require.ErrorIs(t, err, ErrServiceAccountKindUnsupported)
}
