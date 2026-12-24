package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	brokerbootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	brokerfixtures "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	brokerhelpers "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// OPABroker owns a migrated database clone and the production broker behind a recording proxy.
// The proxy's URL is the configured public PDP identifier, including during discovery.
type OPABroker struct {
	Storage            *storageadapter.Adapter
	Subject, Assertion string
	Upstream           *brokerhelpers.MockUpstreamOAuth2Server
	URL                string
	WaitForExchange    bool
	application        *app.App
	factory            *brokerbootstrap.StorageFactory
	issuer             *brokerhelpers.MockJWKSServer
	enduser, admin     *brokerbootstrap.TestServer
	proxy              *httptest.Server
	dir                string
	mu                 sync.Mutex
	requests           map[string]int
	responses          map[string][]brokerhelpers.AuthZENResponse
	exchangeDone       chan struct{}
	exchangeOnce       sync.Once
}

func NewOPABroker(ctx context.Context, logger *slog.Logger) (_ *OPABroker, err error) {
	b := &OPABroker{factory: brokerbootstrap.NewStorageFactory(logger), requests: map[string]int{}, responses: map[string][]brokerhelpers.AuthZENResponse{}, exchangeDone: make(chan struct{})}
	defer func() {
		if err != nil {
			_ = b.Close()
		}
	}()
	b.Storage, err = b.factory.NewTestStorage()
	if err != nil {
		return nil, err
	}
	b.dir, err = os.MkdirTemp("", "extproc-opa-broker-")
	if err != nil {
		return nil, err
	}
	b.Upstream = brokerhelpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse().WithAccessToken(brokerfixtures.OPACallerPolicySyntheticProviderValue)
	b.issuer = brokerhelpers.NewMockJWKSServer()
	b.proxy = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.requests[r.URL.Path]++
		b.mu.Unlock()
		target, parseErr := url.Parse(b.enduser.BaseURL())
		if parseErr != nil {
			http.Error(w, "invalid test target", 500)
			return
		}
		if b.WaitForExchange && r.URL.Path == "/access/v1/evaluation" {
			select {
			case <-b.exchangeDone:
			case <-r.Context().Done():
				return
			}
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		proxy.ModifyResponse = func(response *http.Response) error {
			raw, err := io.ReadAll(response.Body)
			if err != nil {
				return err
			}
			if err := response.Body.Close(); err != nil {
				return err
			}
			response.Body = io.NopCloser(bytes.NewReader(raw))
			captured := brokerhelpers.AuthZENResponse{StatusCode: response.StatusCode, Header: response.Header.Clone(), Raw: string(raw)}
			if len(raw) != 0 {
				if err := json.Unmarshal(raw, &captured.Body); err != nil {
					return err
				}
			}
			b.mu.Lock()
			b.responses[r.URL.Path] = append(b.responses[r.URL.Path], captured)
			b.mu.Unlock()
			if r.URL.Path == "/oauth2/token" {
				b.exchangeOnce.Do(func() { close(b.exchangeDone) })
			}
			return nil
		}
		proxy.ServeHTTP(w, r)
	}))
	b.URL = b.proxy.URL
	return b, nil
}

func (b *OPABroker) Start(ctx context.Context, logger *slog.Logger, presentGrant, exchangeAllow bool) error {
	now := time.Now().UTC()
	service := brokerfixtures.OPATokenExchangeService(b.Upstream.URL())
	service.NormalizeProtectedResources()
	if err := b.Storage.Services().Create(ctx, service); err != nil {
		return err
	}
	if err := b.Storage.CapabilityGroups().Create(ctx, brokerfixtures.OPATokenExchangeCapabilityGroup()); err != nil {
		return err
	}
	if err := b.Storage.PermissionSets().Create(ctx, brokerfixtures.OPATokenExchangePermissionSet()); err != nil {
		return err
	}
	if err := b.Storage.Agents().Create(ctx, brokerfixtures.OPATokenExchangeAgent()); err != nil {
		return err
	}
	if presentGrant {
		grant := brokerfixtures.OPATokenExchangeGrant()
		until := now.Add(time.Hour)
		grant.ValidUntil = &until
		if err := b.Storage.UserGrants().Create(ctx, grant); err != nil {
			return err
		}
	}
	session := brokerfixtures.OPATokenExchangeSession(now)
	session.UpstreamClientID = &service.ClientID
	if err := b.Storage.UserSessions().Create(ctx, session); err != nil {
		return err
	}
	var err error
	b.Subject, err = brokerhelpers.SignTestJWT(map[string]any{"iss": b.Upstream.URL(), "sub": brokerfixtures.OPACallerPolicyPrincipal, "azp": brokerfixtures.OPACallerPolicyAgentID, "aud": brokerfixtures.OPACallerPolicyAudience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()}, b.Upstream.GetPrivateKeyPEM())
	if err != nil {
		return err
	}
	b.Assertion, err = b.issuer.SignJWT(map[string]any{"iss": brokerfixtures.OPACallerPolicyAssertionIssuer, "sub": brokerfixtures.OPACallerPolicyGateway, "aud": brokerfixtures.OPACallerPolicyAudience, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	if err != nil {
		return err
	}
	policy := fmt.Sprintf(`package aib.broker.token_exchange
import rego.v1
default result := {"action":"deny"}
result := {"action":"allow"} if { input.operation == "exchange"; %t }
`, exchangeAllow)
	bundle := filepath.Join(b.dir, "bundle")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundle, "policy.rego"), []byte(policy), 0o600); err != nil {
		return err
	}
	authorization := map[string]any{"type": "opa", "opa": map[string]any{"policy": map[string]any{"path": bundle}, "package": brokerfixtures.OPACallerPolicyPackage, "decision": "result", "evaluation_timeout": "1s"}}
	document := brokerfixtures.OPATokenExchangeConfigDocument(b.Upstream.URL(), b.issuer.JWKSURL(), brokerbootstrap.ConnectionURLForStorage(b.Storage), authorization)
	config, err := brokerhelpers.LoadBrokerConfigOverlay(ctx, filepath.Join(b.dir, "broker.yaml"), document, "")
	if err != nil {
		return err
	}
	config.Server.EndUser.PublicURL = b.URL
	config.Telemetry.Enabled = false
	return b.startApp(ctx, config, logger)
}

func (b *OPABroker) startApp(ctx context.Context, config *ports.Config, logger *slog.Logger) error {
	application, err := brokerbootstrap.NewServerFactory(config, logger).BuildApp(b.Storage)
	if err != nil {
		return err
	}
	b.application = application
	b.enduser, err = brokerbootstrap.NewEndUserTestServer(application, logger)
	if err != nil {
		return err
	}
	b.admin, err = brokerbootstrap.NewAdminTestServer(application, logger)
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return application.AwaitStartup(startup)
}

func (b *OPABroker) Count(path string) int { b.mu.Lock(); defer b.mu.Unlock(); return b.requests[path] }

func (b *OPABroker) Responses(path string) []brokerhelpers.AuthZENResponse {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]brokerhelpers.AuthZENResponse(nil), b.responses[path]...)
}

func (b *OPABroker) Close() error {
	var result error
	if b.proxy != nil {
		b.proxy.Close()
	}
	if b.admin != nil {
		b.admin.CloseListener()
	}
	if b.enduser != nil {
		b.enduser.CloseListener()
	}
	if b.application != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		result = errors.Join(result, b.application.Shutdown(ctx))
	}
	if b.issuer != nil {
		b.issuer.Close()
	}
	if b.Upstream != nil {
		b.Upstream.Close()
	}
	if b.dir != "" {
		result = errors.Join(result, os.RemoveAll(b.dir))
	}
	if b.Storage != nil {
		result = errors.Join(result, b.factory.CloseStorage(b.Storage))
	}
	return result
}
