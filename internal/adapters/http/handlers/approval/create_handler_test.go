package approval

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/middleware"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval"
)

func TestCreateHandler_RequiresMetadataDescription(t *testing.T) {
	handler := NewCreateHandler(&approval.Service{})

	for _, body := range []string{
		`{"tool_name":"read_file","arguments":{}}`,
		`{"metadata":{},"tool_name":"read_file","arguments":{}}`,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/approvals", strings.NewReader(body))

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	}
}

type approvalIsolationJWKS struct{ keys jwk.Set }

func (p approvalIsolationJWKS) GetKeySet(context.Context) (jwk.Set, error) { return p.keys, nil }
func (p approvalIsolationJWKS) GetKey(_ context.Context, kid string) (jwk.Key, error) {
	key, ok := p.keys.LookupKeyID(kid)
	if !ok {
		return nil, tokenexchange.NewInvalidClientError("key not found")
	}
	return key, nil
}

func TestApprovalHandlersRejectAgentBeforeHumanState(t *testing.T) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	key, err := jwk.Import[jwk.Key](privateKey)
	require.NoError(t, err)
	require.NoError(t, key.Set(jwk.KeyIDKey, "isolation"))
	require.NoError(t, key.Set(jwk.AlgorithmKey, jwa.RS256()))
	publicKey, err := key.PublicKey()
	require.NoError(t, err)
	keys := jwk.NewSet()
	require.NoError(t, keys.AddKey(publicKey))
	validator, err := tokenexchange.NewJWTValidator(approvalIsolationJWKS{keys}, "https://issuer.example.com", "broker", 0)
	require.NoError(t, err)
	agentID := id.NewAgentID().String()
	sign := func(subject string) string {
		t.Helper()
		token, err := jwt.NewBuilder().Issuer("https://issuer.example.com").Audience([]string{"broker"}).
			Subject(subject).Claim("agent_id", agentID).Claim("azp", agentID).Expiration(time.Now().Add(time.Hour)).Build()
		require.NoError(t, err)
		signed, err := jwt.Sign(token, jwt.WithKey(jwa.RS256(), key))
		require.NoError(t, err)
		return string(signed)
	}
	for _, detector := range []struct {
		name, expression string
		status           int
	}{
		{"detected", "", http.StatusForbidden},
		{"detector failure", "subject_token.sub == subject_token.missing", http.StatusServiceUnavailable},
	} {
		for _, consume := range []bool{false, true} {
			name := "create"
			if consume {
				name = "consume"
			}
			t.Run(detector.name+"/"+name, func(t *testing.T) {
				evaluator, err := tokenexchange.NewCELEvaluator(tokenexchange.CELEvaluatorConfig{
					PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp",
					AgentSubjectExpression: detector.expression, AuthorizationExpression: "true",
				})
				require.NoError(t, err)
				callerPolicy, err := tokenexchange.NewCallerPolicy(ports.AuthorizationConfig{}, tokenexchange.NewCELCallerPolicy(evaluator), nil)
				require.NoError(t, err)
				auth := middleware.NewApprovalRequestAuthenticatorWithAuthorizer(tokenexchange.NewApprovalAuthorizationService(validator, evaluator, callerPolicy, slog.New(slog.DiscardHandler)))
				var endpoint http.Handler = NewCreateHandler(&approval.Service{})
				wrap := middleware.RequireApprovalSubjectTokenAndClientAssertion
				if consume {
					endpoint = NewConsumeHandler(&approval.Service{})
					wrap = middleware.RequireApprovalSubjectToken
				}
				called := false
				handler := wrap(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called = true
					endpoint.ServeHTTP(w, r)
				}))
				req := httptest.NewRequest(http.MethodPost, "/api/approvals", strings.NewReader(`{"tool_name":"read","arguments":{},"metadata":{"description":"read"}}`))
				req.Header.Set("Authorization", "Bearer "+sign(agentID))
				req.Header.Set(middleware.ApprovalClientAssertionHeaderName, sign("gateway"))
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				assert.Equal(t, detector.status, rec.Code)
				assert.False(t, called, "no approval, rate-limit, grant or provider dependency can run")
			})
		}
	}
}

func TestTraceparentFromRequest(t *testing.T) {
	valid := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	req := httptest.NewRequest(http.MethodPost, "/api/approvals", nil)
	req.Header.Set("Traceparent", valid)

	got := traceparentFromRequest(req)
	if got == nil || *got != valid {
		t.Fatalf("traceparentFromRequest() = %v, want %q", got, valid)
	}

	req.Header.Set("Traceparent", "not-a-traceparent")
	if got := traceparentFromRequest(req); got != nil {
		t.Fatalf("traceparentFromRequest() = %q, want nil", *got)
	}
}
