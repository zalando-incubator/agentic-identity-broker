package oauth2session

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
)

const (
	providerTokenSentinel       = "SENTINEL-provider-access-token" // #nosec G101 -- synthetic token.
	providerDescriptionSentinel = "SENTINEL provider description"
)

var tokenRequestNow = time.Date(2026, 12, 23, 10, 0, 5, 0, time.UTC)

// recordTestSpans installs an in-memory span recorder for the test.
func recordTestSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous); _ = provider.Shutdown(context.Background()) })
	return recorder
}

// noRedirectClient is a client as the builder derives it for token requests.
func noRedirectClient() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func testTokenRequest(endpoint string, scopes ...string) serviceAccountTokenRequest {
	return serviceAccountTokenRequest{
		client: noRedirectClient(), endpoint: endpoint, form: url.Values{"grant_type": {"client_credentials"}, "client_assertion": {"SENTINEL-assertion"}},
		scopes: scopes, scopeParameter: true, now: func() time.Time { return tokenRequestNow },
	}
}

func answering(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func TestServiceAccountTokenRequest_SendsTheForm(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mutate  func(*serviceAccountTokenRequest)
		form    url.Values
		headers map[string]string
	}{
		{"scopes sorted and unique", func(r *serviceAccountTokenRequest) { r.scopes = []string{"write", "read", "write"} },
			url.Values{"grant_type": {"client_credentials"}, "client_assertion": {"SENTINEL-assertion"}, "scope": {"read write"}}, map[string]string{"Authorization": ""}},
		{"no scope parameter without scopes", func(r *serviceAccountTokenRequest) { r.scopes = nil },
			url.Values{"grant_type": {"client_credentials"}, "client_assertion": {"SENTINEL-assertion"}}, nil},
		{"scopes that travel elsewhere", func(r *serviceAccountTokenRequest) { r.scopeParameter = false },
			url.Values{"grant_type": {"client_credentials"}, "client_assertion": {"SENTINEL-assertion"}}, nil},
		{"form-encoded Basic credentials", func(r *serviceAccountTokenRequest) {
			r.form = url.Values{"grant_type": {"client_credentials"}}
			r.basic = &clientSecretBasic{clientID: "a client", clientSecret: model.NewPlaintextSecret("s+e/c:r&t")}
		}, url.Values{"grant_type": {"client_credentials"}, "scope": {"read"}}, map[string]string{"Authorization": "Basic YStjbGllbnQ6cyUyQmUlMkZjJTNBciUyNnQ="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var form url.Values
			var header http.Header
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ = url.ParseQuery(string(body))
				header = r.Header.Clone()
				if r.Method == http.MethodPost {
					_, _ = io.WriteString(w, `{"access_token":"t","token_type":"Bearer"}`)
				}
			}))
			defer server.Close()
			request := testTokenRequest(server.URL, "read")
			tc.mutate(&request)
			_, err := request.send(context.Background())
			require.NoError(t, err)
			assert.Equal(t, tc.form, form)
			assert.Equal(t, "application/x-www-form-urlencoded", header.Get("Content-Type"))
			assert.Equal(t, "application/json", header.Get("Accept"))
			for name, value := range tc.headers {
				assert.Equal(t, value, header.Get(name), name)
			}
		})
	}
}

func TestServiceAccountTokenRequest_Success(t *testing.T) {
	expiry := func(seconds int) *time.Time {
		at := tokenRequestNow.Add(time.Duration(seconds) * time.Second)
		return &at
	}
	for _, tc := range []struct {
		name, body string
		expiresAt  *time.Time
		scopes     []string
	}{
		{"with a lifetime and a refresh token", `{"access_token":"` + providerTokenSentinel + `","token_type":"Bearer","expires_in":3599,"refresh_token":"SENTINEL-refresh","id_token":"x"}`, expiry(3599), []string{"read", "write"}},
		{"numeric string lifetime and lower-case type", `{"access_token":"` + providerTokenSentinel + `","token_type":"bearer","expires_in":"60"}`, expiry(60), []string{"read", "write"}},
		{"without a lifetime", `{"access_token":"` + providerTokenSentinel + `","token_type":"BEARER"}`, nil, []string{"read", "write"}},
		{"null lifetime", `{"access_token":"` + providerTokenSentinel + `","token_type":"Bearer","expires_in":null}`, nil, []string{"read", "write"}},
		{"stated scopes", `{"access_token":"` + providerTokenSentinel + `","token_type":"Bearer","scope":"write read"}`, nil, []string{"read", "write"}},
		{"additional scopes", `{"access_token":"` + providerTokenSentinel + `","token_type":"Bearer","scope":"write admin read admin"}`, nil, []string{"admin", "read", "write"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, calls := answering(t, http.StatusOK, tc.body)
			token, err := testTokenRequest(server.URL, "write", "read").send(context.Background())
			require.NoError(t, err)
			plaintext, err := token.AccessToken.GetPlaintext()
			require.NoError(t, err)
			assert.Equal(t, providerTokenSentinel, plaintext)
			assert.Equal(t, "Bearer", token.TokenType)
			assert.Equal(t, tc.expiresAt, token.ExpiresAt)
			assert.Equal(t, tc.scopes, token.Scopes)
			assert.Equal(t, int32(1), calls.Load())
			assert.NotContains(t, fmt.Sprintf("%+v", token), "SENTINEL", "neither token is printed or kept")
		})
	}
	t.Run("no scopes requested or stated", func(t *testing.T) {
		server, _ := answering(t, http.StatusCreated, `{"access_token":"t","token_type":"Bearer"}`)
		token, err := testTokenRequest(server.URL).send(context.Background())
		require.NoError(t, err)
		assert.Equal(t, []string{}, token.Scopes)
	})
}

func TestServiceAccountTokenRequest_Failures(t *testing.T) {
	oauthError := func(code string) string {
		return `{"error":"` + code + `","error_description":"` + providerDescriptionSentinel + `"}`
	}
	success := func(members string) string {
		return `{"access_token":"` + providerTokenSentinel + `","token_type":"Bearer"` + members + `}`
	}
	for _, tc := range []struct {
		name   string
		status int
		body   string
		detail ErrorDetail
		code   string
	}{
		{"429", 429, oauthError("invalid_client"), DetailProviderUnavailable, "invalid_client"},
		{"500", 500, oauthError("server_error"), DetailProviderUnavailable, "unknown"},
		{"503 without JSON", 503, "<html>" + providerDescriptionSentinel, DetailProviderUnavailable, ""},
		{"invalid_client", 401, oauthError("invalid_client"), DetailProviderClientRejected, "invalid_client"},
		{"unauthorized_client", 400, oauthError("unauthorized_client"), DetailProviderClientRejected, "unauthorized_client"},
		{"invalid_grant", 400, oauthError("invalid_grant"), DetailProviderRejected, "invalid_grant"},
		{"invalid_scope", 400, oauthError("invalid_scope"), DetailProviderRejected, "invalid_scope"},
		{"unregistered code", 400, oauthError("SENTINEL_code"), DetailProviderRejected, "unknown"},
		{"4xx without JSON", 404, providerDescriptionSentinel, DetailProviderRejected, ""},
		{"4xx over 64 KiB", 400, `{"error":"invalid_client","p":"` + strings.Repeat("p", maxThirdpartyErrorBodyBytes) + `"}`, DetailProviderRejected, ""},
		{"304", 304, "", DetailProviderResponseInvalid, ""},
		{"not JSON", 200, "<html>" + providerDescriptionSentinel, DetailProviderResponseInvalid, ""},
		{"not an object", 200, `["` + providerDescriptionSentinel + `"]`, DetailProviderResponseInvalid, ""},
		{"data after the object", 200, success("") + "{}", DetailProviderResponseInvalid, ""},
		{"over 1 MiB", 200, success(`,"p":"` + strings.Repeat("p", maxTokenResponseBytes) + `"`), DetailProviderResponseInvalid, ""},
		{"no access token", 200, `{"token_type":"Bearer"}`, DetailProviderResponseInvalid, ""},
		{"no token type", 200, `{"access_token":"` + providerTokenSentinel + `"}`, DetailProviderResponseInvalid, ""},
		{"DPoP", 200, `{"access_token":"` + providerTokenSentinel + `","token_type":"DPoP"}`, DetailProviderResponseInvalid, ""},
		{"zero lifetime", 200, success(`,"expires_in":0`), DetailProviderResponseInvalid, ""},
		{"negative lifetime", 200, success(`,"expires_in":-5`), DetailProviderResponseInvalid, ""},
		{"malformed lifetime", 200, success(`,"expires_in":"soon"`), DetailProviderResponseInvalid, ""},
		{"missing requested scope", 200, success(`,"scope":"write"`), DetailProviderResponseInvalid, ""},
		{"empty scope", 200, success(`,"scope":""`), DetailProviderResponseInvalid, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := recordTestSpans(t)
			server, calls := answering(t, tc.status, tc.body)
			token, err := testTokenRequest(server.URL, "read").send(context.Background())
			assert.Nil(t, token)
			var operationErr *OperationError
			require.ErrorAs(t, err, &operationErr)
			metadata := operationErr.Metadata()
			assert.Equal(t, OperationServiceAccountToken, metadata.Operation())
			assert.Equal(t, tc.detail, metadata.Detail())
			assert.Equal(t, DependencyProvider, metadata.Dependency())
			assert.Equal(t, tc.status, metadata.StatusCode())
			assert.Equal(t, tc.code, metadata.OAuthCode())
			assert.Equal(t, int32(1), calls.Load(), "one attempt")
			assert.NotContains(t, fmt.Sprintf("%v %v", err, operationErr.Unwrap()), "SENTINEL")
			assertTokenRequestSpan(t, recorder, string(tc.detail))
		})
	}
}

func assertTokenRequestSpan(t *testing.T, recorder *tracetest.SpanRecorder, errorType string) {
	t.Helper()
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	span := spans[0]
	assert.Equal(t, "oauth2session.service_account_token_request", span.Name())
	assert.Equal(t, trace.SpanKindInternal, span.SpanKind())
	attributes := map[string]string{}
	for _, attribute := range span.Attributes() {
		attributes[string(attribute.Key)] = attribute.Value.String()
	}
	if errorType == "" {
		assert.Empty(t, attributes)
		assert.Equal(t, codes.Unset, span.Status().Code)
	} else {
		assert.Equal(t, map[string]string{"error.type": errorType}, attributes)
		assert.Equal(t, codes.Error, span.Status().Code)
	}
	assert.Empty(t, span.Events())
	assert.NotContains(t, span.Status().Description, "SENTINEL")
}

func TestServiceAccountTokenRequest_SuccessSpanCarriesNothing(t *testing.T) {
	recorder := recordTestSpans(t)
	server, _ := answering(t, http.StatusOK, `{"access_token":"`+providerTokenSentinel+`","token_type":"Bearer"}`)
	_, err := testTokenRequest(server.URL, "read").send(context.Background())
	require.NoError(t, err)
	assertTokenRequestSpan(t, recorder, "")
}

func TestServiceAccountTokenRequest_FollowsNoRedirect(t *testing.T) {
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	defer target.Close()
	for _, status := range []int{301, 302, 303, 307, 308} {
		server := httptest.NewServer(http.RedirectHandler(target.URL, status))
		_, err := testTokenRequest(server.URL, "read").send(context.Background())
		server.Close()
		var operationErr *OperationError
		require.ErrorAs(t, err, &operationErr)
		assert.Equal(t, DetailProviderResponseInvalid, operationErr.Metadata().Detail())
		assert.Equal(t, status, operationErr.Metadata().StatusCode())
	}
	assert.Zero(t, followed.Load())
}

func TestServiceAccountTokenRequest_ConnectionFailures(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	block := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer slow.Close()
	defer close(block)
	truncated := func(status int) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"invalid_client"`)
		}))
		t.Cleanup(server.Close)
		return server
	}
	for _, tc := range []struct {
		name, endpoint string
		detail         ErrorDetail
	}{
		{"unreachable", closed.URL + "?SENTINEL=1", DetailProviderUnavailable},
		{"timeout", slow.URL, DetailProviderUnavailable},
		{"connection lost in an error body", truncated(400).URL, DetailProviderUnavailable},
		{"connection lost in a success body", truncated(200).URL, DetailProviderUnavailable},
		{"unusable URL", "http://SENTINEL host/", DetailConfiguration},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := testTokenRequest(tc.endpoint, "read")
			request.client.Timeout = 200 * time.Millisecond
			_, err := request.send(context.Background())
			var operationErr *OperationError
			require.ErrorAs(t, err, &operationErr)
			assert.Equal(t, tc.detail, operationErr.Metadata().Detail())
			assert.NotContains(t, operationErr.Unwrap().Error(), "SENTINEL")
		})
	}
}
