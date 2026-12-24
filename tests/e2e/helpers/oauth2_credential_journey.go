package helpers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

type OAuth2CredentialJourney struct {
	Directory   string
	ConfigPath  string
	Principal   string
	Upstream    *MockUpstreamOAuth2Server
	Storage     *storageadapter.Adapter
	Application *app.App
	Config      *ports.Config
	Admin       *bootstrap.TestServer
	EndUser     *bootstrap.TestServer
	Logger      *slog.Logger
	Logs        *bootstrap.BufferedLogCapture
}

func NewOAuth2CredentialJourney() (*OAuth2CredentialJourney, error) {
	directory, err := os.MkdirTemp("", "broker-credential-journey-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(directory, 0o755); err != nil { // #nosec G302 -- the non-root E2E broker process must traverse this directory.
		_ = os.RemoveAll(directory)
		return nil, err
	}
	logger, logs := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
	return &OAuth2CredentialJourney{
		Directory:  directory,
		ConfigPath: filepath.Join(directory, "config.yaml"),
		Principal:  fixtures.DefaultPrincipal().String(),
		Upstream:   NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse(),
		Logger:     logger,
		Logs:       logs,
	}, nil
}

func (j *OAuth2CredentialJourney) WritePair(clientID, clientSecret string) (map[string]string, error) {
	directory, err := os.MkdirTemp(j.Directory, "unrelated-pair-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(directory, 0o755); err != nil { // #nosec G302 -- the non-root E2E broker process must traverse this directory.
		return nil, err
	}
	binding := map[string]string{
		"client_id_file":     filepath.Join(directory, "identity"),
		"client_secret_file": filepath.Join(directory, "credential"),
	}
	if err := PublishCredentialPair(binding, clientID, clientSecret); err != nil {
		return nil, err
	}
	for name, target := range map[string]string{"identity": "..data/identity", "credential": "..data/credential"} { // #nosec G101 -- credential file names and symlink targets, not credentials.
		if err := os.Symlink(target, filepath.Join(directory, name)); err != nil {
			return nil, err
		}
	}
	return binding, nil
}

func PublishCredentialPair(binding map[string]string, clientID, clientSecret string) error {
	directory := filepath.Dir(binding["client_id_file"])
	generation, err := os.MkdirTemp(directory, "generation-")
	if err != nil {
		return err
	}
	if err := os.Chmod(generation, 0o755); err != nil { // #nosec G302 -- the non-root E2E broker process must traverse this directory.
		return err
	}
	for name, value := range map[string]string{"identity": clientID, "credential": clientSecret} {
		if err := os.WriteFile(filepath.Join(generation, name), []byte(value), 0o644); err != nil { // #nosec G306 -- the non-root E2E broker process must read these fake credentials.
			return err
		}
	}
	next := filepath.Join(directory, "..data.next")
	if err := os.Symlink(filepath.Base(generation), next); err != nil {
		return err
	}
	return os.Rename(next, filepath.Join(directory, "..data"))
}

func (j *OAuth2CredentialJourney) Start(bindings map[string]map[string]string) error {
	if bindings == nil {
		bindings = map[string]map[string]string{}
	}
	return j.StartDocument(fixtures.CredentialConfigurationDocument(j.Upstream.URL(), bindings, 8000, 14000))
}

func (j *OAuth2CredentialJourney) StartDocument(document map[string]any) error {
	if err := j.load(document); err != nil {
		return err
	}
	var err error
	j.Storage, err = bootstrap.NewStorageFactory(j.Logger).NewTestStorage()
	if err != nil {
		return err
	}
	return j.serve(func(factory *bootstrap.ServerFactory) (*app.App, error) { return factory.BuildApp(j.Storage) })
}

// StartWithProtectedResource starts the broker with the CIMD public URL and the DCR client name of the
// scenario. Protected-resource discovery reaches only hosts; every other provider stays reachable as in
// StartDocument.
func (j *OAuth2CredentialJourney) StartWithProtectedResource(provider *MockProtectedResourceProvider, clientName string, hosts ...string) error {
	document := fixtures.CredentialConfigurationDocument(j.Upstream.URL(), map[string]map[string]string{}, 8000, 14000)
	document["server"].(map[string]any)["enduser"].(map[string]any)["public_url"] = fixtures.CIMDEndUserPublicURL
	document["third_party_oauth2"].(map[string]any)["client_name"] = clientName
	if err := j.load(document); err != nil {
		return err
	}
	var err error
	j.Storage, err = bootstrap.NewStorageFactory(j.Logger).NewTestStorage()
	if err != nil {
		return err
	}
	return j.serve(func(factory *bootstrap.ServerFactory) (*app.App, error) {
		return factory.BuildAppWithProtectedResource(j.Storage, provider.Server, hosts...)
	})
}

// StartOnDatabase starts the broker with the domain event ledger on a database that the caller owns
// and closes after Close. An empty publicURL keeps the default end-user URL.
func (j *OAuth2CredentialJourney) StartOnDatabase(connectionURL, publicURL string) error {
	document := fixtures.CredentialConfigurationDocument(j.Upstream.URL(), map[string]map[string]string{}, 8000, 14000)
	if publicURL != "" {
		document["server"].(map[string]any)["enduser"].(map[string]any)["public_url"] = publicURL
	}
	document["storage"].(map[string]any)["postgres"] = map[string]any{"connection_url": connectionURL}
	document["domain_events"] = map[string]any{"enabled": true}
	if err := j.load(document); err != nil {
		return err
	}
	var err error
	j.Storage, err = storageadapter.NewAdapter(&j.Config.Storage, j.Logger)
	if err != nil {
		return err
	}
	return j.serve(func(factory *bootstrap.ServerFactory) (*app.App, error) { return factory.BuildApp(j.Storage) })
}

// The schema versions on both sides of the credential_changed_at column.
const (
	beforeCredentialChangedAt uint = 65
	credentialChangedAt       uint = 66
)

// StartUpgraded stores one static confidential service on the schema before credential_changed_at,
// applies the migration that adds it, and starts the broker on the upgraded database.
func (j *OAuth2CredentialJourney) StartUpgraded(ctx context.Context, fixture *bootstrap.PostgresFixture, clientID, clientSecret string) (id.ServiceID, error) {
	serviceID := id.NewServiceID()
	ciphertext, err := fixtures.EncryptedSecret(serviceID.String(), clientSecret).GetCiphertext()
	if err != nil {
		return serviceID, err
	}
	db, err := sql.Open("pgx", fixture.ConnectionURL)
	if err != nil {
		return serviceID, err
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO thirdparty_oauth2_services (id, canonical_id, display_name, client_id, client_secret_encrypted,
			issuer_uri, enable_discovery, token_endpoint, authorize_endpoint, scopes)
		VALUES ($1, 'before-upgrade', 'Set before the upgrade', $2, $3, $4, FALSE, $5, $6,
			'[{"scope_value":"profile","description":"Synthetic profile"}]')`,
		serviceID, clientID, ciphertext, j.Upstream.URL(), j.Upstream.URL()+"/oauth/token", j.Upstream.URL()+"/oauth/authorize"); err != nil {
		return serviceID, err
	}
	if err := fixture.MigrateTo(credentialChangedAt); err != nil {
		return serviceID, err
	}
	return serviceID, j.StartOnDatabase(fixture.ConnectionURL, "")
}

// NewPreUpgradeFixture returns a database on the last schema before credential_changed_at.
func NewPreUpgradeFixture(ctx context.Context) (*bootstrap.PostgresFixture, error) {
	return bootstrap.NewPostgresFixtureAtVersion(ctx, beforeCredentialChangedAt)
}

func (j *OAuth2CredentialJourney) load(document map[string]any) error {
	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(j.ConfigPath, encoded, 0o600); err != nil {
		return err
	}
	j.Config, err = bootstrap.LoadCredentialConfiguration(j.ConfigPath, nil, nil)
	return err
}

func (j *OAuth2CredentialJourney) serve(build func(*bootstrap.ServerFactory) (*app.App, error)) error {
	var err error
	j.Application, err = build(bootstrap.NewServerFactory(j.Config, j.Logger))
	if err != nil {
		return err
	}
	j.Admin, err = bootstrap.NewAdminTestServer(j.Application, j.Logger)
	if err != nil {
		return err
	}
	j.EndUser, err = bootstrap.NewEndUserTestServer(j.Application, j.Logger)
	return err
}

// AdminRequest sends one Admin API request with an optional If-Match and reads the whole response.
func (j *OAuth2CredentialJourney) AdminRequest(method, path, ifMatch string, body any) (CapturedResponse, error) {
	return ServiceAccountRequest(j.Admin, method, path, j.Principal, ifMatch, body)
}

// ReadCredential reads the credential resource of a service by UUID or canonical ID.
func (j *OAuth2CredentialJourney) ReadCredential(serviceRef string) (CapturedResponse, error) {
	return j.AdminRequest(http.MethodGet, "/api/services/"+serviceRef+"/credential", "", nil)
}

// WriteCredential replaces the credential of a service. If-Match is sent only when ifMatch is not empty.
func (j *OAuth2CredentialJourney) WriteCredential(serviceRef, ifMatch string, body any) (CapturedResponse, error) {
	return j.AdminRequest(http.MethodPut, "/api/services/"+serviceRef+"/credential", ifMatch, body)
}

// CompleteAtBroker authorizes a service like Complete, but answers for the provider's authorization
// endpoint itself, so that it also works for a flavor whose authorization endpoint is fixed.
func (j *OAuth2CredentialJourney) CompleteAtBroker(serviceID id.ServiceID) (*http.Response, error) {
	response, err := j.Authorize(serviceID)
	if err != nil {
		return nil, err
	}
	location := response.Header.Get("Location")
	_ = response.Body.Close()
	if response.StatusCode != http.StatusFound {
		return nil, fmt.Errorf("authorization initiation returned HTTP %d", response.StatusCode)
	}
	authorization, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	callback, err := url.Parse(authorization.Query().Get("redirect_uri"))
	if err != nil {
		return nil, err
	}
	callback.RawQuery = url.Values{"code": {"mock-auth-code-123"}, "state": {authorization.Query().Get("state")}}.Encode()
	return j.EndUser.AuthenticatedGET(callback.RequestURI(), j.Principal)
}

func (j *OAuth2CredentialJourney) AdminJSON(method, path string, body any) (*http.Response, error) {
	var encoded []byte
	var err error
	if body != nil {
		encoded, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	return j.Admin.DirectRequest(method, path, j.Principal, map[string]string{"Content-Type": "application/json"}, bytes.NewReader(encoded))
}

func CredentialResponseObject(response *http.Response) (map[string]any, error) {
	defer func() { _ = response.Body.Close() }()
	var body map[string]any
	err := json.NewDecoder(response.Body).Decode(&body)
	return body, err
}

// ServiceCredential returns the credential block of a service that an Admin API read returned. A
// credential member outside the block, a secret or a placeholder for one is an error.
func ServiceCredential(service map[string]any) (map[string]any, error) {
	for _, member := range []string{"client_id", "client_secret", "credential_source", "client_registration", "token_endpoint_auth_method"} {
		if _, present := service[member]; present {
			return nil, fmt.Errorf("service states %s outside its credential block", member)
		}
	}
	credential, ok := service["credential"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("service has no credential block: %v", service["credential"])
	}
	if _, present := credential["client_secret"]; present {
		return nil, errors.New("credential block states a client_secret")
	}
	encoded, err := json.Marshal(service)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(encoded, []byte("REDACTED")) {
		return nil, errors.New("service states a secret placeholder")
	}
	return credential, nil
}

func (j *OAuth2CredentialJourney) Register(request map[string]any) (id.ServiceID, map[string]any, error) {
	response, err := j.AdminJSON(http.MethodPost, "/api/services", request)
	if err != nil {
		return id.ServiceID{}, nil, err
	}
	body, err := CredentialResponseObject(response)
	if err != nil {
		return id.ServiceID{}, nil, err
	}
	if response.StatusCode != http.StatusCreated {
		return id.ServiceID{}, body, fmt.Errorf("service registration returned HTTP %d", response.StatusCode)
	}
	value, _ := body["id"].(string)
	serviceID, err := id.ParseServiceID(value)
	return serviceID, body, err
}

func (j *OAuth2CredentialJourney) Authorize(serviceID id.ServiceID) (*http.Response, error) {
	return j.EndUser.AuthenticatedGET("/api/third-party/"+serviceID.String()+"/oauth2/authorize?redirect_uri="+url.QueryEscape(j.Config.Server.EndUser.PublicURL+"/done"), j.Principal)
}

func ProviderAuthorizationCallback(authorizationURL string) (*url.URL, error) {
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(authorizationURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusFound {
		return nil, fmt.Errorf("provider authorization returned HTTP %d", response.StatusCode)
	}
	return url.Parse(response.Header.Get("Location"))
}

func (j *OAuth2CredentialJourney) Complete(serviceID id.ServiceID) (*http.Response, error) {
	response, err := j.Authorize(serviceID)
	if err != nil {
		return nil, err
	}
	location := response.Header.Get("Location")
	_ = response.Body.Close()
	if response.StatusCode != http.StatusFound {
		return nil, fmt.Errorf("authorization initiation returned HTTP %d", response.StatusCode)
	}
	callback, err := ProviderAuthorizationCallback(location)
	if err != nil {
		return nil, err
	}
	return j.EndUser.AuthenticatedGET(callback.RequestURI(), j.Principal)
}

func (j *OAuth2CredentialJourney) Refresh(serviceID id.ServiceID) (*http.Response, error) {
	return j.EndUser.AuthenticatedPOST("/api/third-party/"+serviceID.String()+"/session/refresh", j.Principal, "application/json", nil)
}

func CredentialTokenRequest(request CapturedTokenRequest) (string, string, error) {
	form, err := url.ParseQuery(request.Body)
	if err != nil {
		return "", "", err
	}
	httpRequest := &http.Request{Header: request.Header}
	clientID, clientSecret, basic := httpRequest.BasicAuth()
	if !basic {
		return form.Get("client_id"), form.Get("client_secret"), nil
	}
	clientID, err = url.QueryUnescape(clientID)
	if err != nil {
		return "", "", err
	}
	clientSecret, err = url.QueryUnescape(clientSecret)
	return clientID, clientSecret, err
}

func (j *OAuth2CredentialJourney) Close() error {
	var shutdownErr, storageErr error
	if j.EndUser != nil {
		j.EndUser.Close()
	}
	if j.Admin != nil {
		j.Admin.Close()
	}
	if j.Application != nil && j.Application.Shutdown != nil {
		shutdownErr = j.Application.Shutdown(context.Background())
	}
	if j.Storage != nil {
		storageErr = bootstrap.NewStorageFactory(j.Logger).CloseStorage(j.Storage)
		j.Storage = nil
	}
	if j.Upstream != nil {
		j.Upstream.Close()
	}
	return errors.Join(shutdownErr, storageErr, os.RemoveAll(j.Directory))
}
