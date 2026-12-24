package middleware

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/policy/opa"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	testApprovalIssuer   = "https://issuer.example.com"
	testApprovalAudience = "agentic-identity-broker"
	testApprovalKeyID    = "approval-auth-test-key"
)

type staticJWKSProvider struct {
	keySet jwk.Set
}

func (p *staticJWKSProvider) GetKeySet(_ context.Context) (jwk.Set, error) {
	return p.keySet, nil
}

func (p *staticJWKSProvider) GetKey(_ context.Context, kid string) (jwk.Key, error) {
	key, ok := p.keySet.LookupKeyID(kid)
	if !ok {
		return nil, tokenexchange.NewInvalidClientError("key not found")
	}
	return key, nil
}

func newApprovalJWTValidatorForTest(t *testing.T) (*tokenexchange.JWTValidator, *rsa.PrivateKey) {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	publicKey, err := jwk.Import[jwk.Key](&privateKey.PublicKey)
	require.NoError(t, err)
	require.NoError(t, publicKey.Set(jwk.KeyIDKey, testApprovalKeyID))
	require.NoError(t, publicKey.Set(jwk.AlgorithmKey, jwa.RS256()))

	keySet := jwk.NewSet()
	require.NoError(t, keySet.AddKey(publicKey))

	jwtValidator, err := tokenexchange.NewJWTValidatorWithPolicies(
		tokenexchange.JWTValidationPolicy{
			JWKSProvider:    &staticJWKSProvider{keySet: keySet},
			ExpectedIssuers: []string{testApprovalIssuer},
		},
		tokenexchange.JWTValidationPolicy{
			JWKSProvider:    &staticJWKSProvider{keySet: keySet},
			ExpectedIssuers: []string{testApprovalIssuer},
		},
		testApprovalAudience,
		tokenexchange.DefaultClockSkewTolerance,
	)
	require.NoError(t, err)

	return jwtValidator, privateKey
}

func newApprovalRequestAuthenticatorForTest(t *testing.T, authorizationExpression string, agentSubjectExpression ...string) (*ApprovalRequestAuthenticator, *rsa.PrivateKey) {
	t.Helper()
	jwtValidator, privateKey := newApprovalJWTValidatorForTest(t)
	var detector string
	if len(agentSubjectExpression) != 0 {
		detector = agentSubjectExpression[0]
	}
	celEvaluator, err := tokenexchange.NewCELEvaluator(tokenexchange.CELEvaluatorConfig{
		AgentSubjectExpression:  detector,
		PrincipalExpression:     "subject_token.sub",
		AgentIDExpression:       "subject_token.azp",
		AuthorizationExpression: authorizationExpression,
		EvaluationTimeout:       time.Second,
	})
	require.NoError(t, err)

	callerPolicy, err := tokenexchange.NewCallerPolicy(ports.AuthorizationConfig{}, tokenexchange.NewCELCallerPolicy(celEvaluator), nil)
	require.NoError(t, err)
	return NewApprovalRequestAuthenticatorWithAuthorizer(tokenexchange.NewApprovalAuthorizationService(jwtValidator, celEvaluator, callerPolicy, slog.New(slog.DiscardHandler))), privateKey
}

func signApprovalJWT(t *testing.T, privateKey *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()

	tok := jwt.New()
	for key, value := range claims {
		require.NoError(t, tok.Set(key, value))
	}

	jwkKey, err := jwk.Import[jwk.Key](privateKey)
	require.NoError(t, err)
	require.NoError(t, jwkKey.Set(jwk.KeyIDKey, testApprovalKeyID))

	signed, err := jwt.Sign(tok, jwt.WithKey(jwa.RS256(), jwkKey))
	require.NoError(t, err)
	return string(signed)
}

func validApprovalJWTClaims(subject string) map[string]any {
	now := time.Now()
	return map[string]any{
		"sub": subject,
		"iss": testApprovalIssuer,
		"aud": testApprovalAudience,
		"iat": now.Unix(),
		"exp": now.Add(time.Hour).Unix(),
	}
}

func decodeApprovalAuthError(t *testing.T, body *httptest.ResponseRecorder) map[string]string {
	t.Helper()

	var resp map[string]string
	require.NoError(t, json.NewDecoder(body.Body).Decode(&resp))
	return resp
}

type approvalAuthorizeFunc func(context.Context, tokenexchange.ApprovalAuthorizationRequest) (tokenexchange.ApprovalIdentity, error)

func (f approvalAuthorizeFunc) Authorize(ctx context.Context, req tokenexchange.ApprovalAuthorizationRequest) (tokenexchange.ApprovalIdentity, error) {
	return f(ctx, req)
}

var _ tokenexchange.ApprovalAuthorizer = approvalAuthorizeFunc(nil)

func TestApprovalMiddleware_AuthorizeOnlyBoundary(t *testing.T) {
	for _, tc := range []struct {
		operation, method, path, subject, assertion string
		middleware                                  func(*ApprovalRequestAuthenticator) func(http.Handler) http.Handler
	}{
		{"approval_create", "POST", "/api/approvals?tag=one&tag=two", "subject-marker", "assertion-marker", RequireApprovalSubjectTokenAndClientAssertion},
		{"approval_sync", "GET", "/api/approvals?principal=alice", "", "assertion-marker", RequireApprovalClientAssertion},
		{"approval_consume", "POST", "/api/approvals/approval-id/consume", "subject-marker", "", RequireApprovalSubjectToken},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			for _, outcome := range []struct {
				name          string
				status        int
				code, message string
			}{
				{"allow", 204, "", ""},
				{"authentication denied", 401, "unauthorized", "invalid subject token"},
				{"caller denied", 401, "unauthorized", "client assertion not authorized"},
				{"agent subject", 403, "forbidden", "agent-subject tokens cannot authenticate approval requests"},
				{"unavailable", 503, "service_unavailable", "client assertion authorization is unavailable"},
			} {
				t.Run(outcome.name, func(t *testing.T) {
					calls, nextCalls := 0, 0
					agentID := id.NewAgentID()
					expected := tokenexchange.ApprovalIdentity{Principal: "alice", AgentID: agentID, GatewayClientID: "gateway"}
					if tc.operation == "approval_sync" {
						expected.Principal = ""
						expected.AgentID = id.AgentID{}
					}
					if tc.operation == "approval_consume" {
						expected.GatewayClientID = ""
						expected.AgentID = id.AgentID{}
					}
					authorizer := approvalAuthorizeFunc(func(_ context.Context, input tokenexchange.ApprovalAuthorizationRequest) (tokenexchange.ApprovalIdentity, error) {
						calls++
						assert.Equal(t, tc.operation, input.Operation)
						assert.Equal(t, tc.subject, input.SubjectToken)
						assert.Equal(t, tc.assertion, input.ClientAssertion)
						assert.Equal(t, tc.method, input.HTTP.Method)
						assert.Equal(t, strings.Split(tc.path, "?")[0], input.HTTP.Path)
						assert.Equal(t, "HTTP/1.1", input.HTTP.Protocol)
						assert.Equal(t, "application/json", input.HTTP.ContentType)
						assert.Equal(t, []string{"kept"}, input.HTTP.Headers["X-Policy-Hint"])
						assert.Empty(t, input.HTTP.Form, "approval JSON must not be forwarded as policy form facts")
						if tc.operation == "approval_sync" {
							assert.Equal(t, id.Principal("alice"), input.PrincipalFilter)
							assert.Equal(t, "principal=alice", input.HTTP.RawQuery)
						}
						if outcome.status != 204 {
							return tokenexchange.ApprovalIdentity{}, &tokenexchange.ApprovalAuthorizationError{Status: outcome.status, Code: outcome.code, Message: outcome.message}
						}
						return expected, nil
					})
					auth := NewApprovalRequestAuthenticatorWithAuthorizer(authorizer)
					handler := tc.middleware(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						nextCalls++
						identity, ok := ApprovalAuthFromContext(r.Context())
						assert.True(t, ok)
						assert.Equal(t, expected.Principal, identity.Principal)
						assert.Equal(t, expected.AgentID, identity.AgentID)
						assert.Equal(t, expected.GatewayClientID, identity.GatewayClientID)
						if tc.subject != "" {
							p, ok := principal.FromContext(r.Context())
							assert.True(t, ok)
							assert.Equal(t, id.Principal("alice"), p)
						}
						w.WriteHeader(http.StatusNoContent)
					}))
					req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"subject_token":"json-marker","operation":"forged"}`))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("X-Policy-Hint", "kept")
					if tc.subject != "" {
						req.Header.Set("Authorization", "Bearer "+tc.subject)
					} else {
						req.Header.Set("Authorization", "Bearer "+tc.assertion)
					}
					if tc.operation == "approval_create" {
						req.Header.Set(ApprovalClientAssertionHeaderName, tc.assertion)
					}
					if tc.operation == "approval_consume" {
						req.Header.Set(ApprovalClientAssertionHeaderName, "must-not-authenticate-this")
					}
					rec := httptest.NewRecorder()
					handler.ServeHTTP(rec, req)
					assert.Equal(t, 1, calls, "all machine operations delegate exactly once through Authorize only")
					assert.Equal(t, outcome.status, rec.Code)
					if outcome.status == 204 {
						assert.Equal(t, 1, nextCalls)
					} else {
						assert.Zero(t, nextCalls)
						assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
						assert.JSONEq(t, `{"error":"`+outcome.code+`","message":"`+outcome.message+`"}`, rec.Body.String())
					}
					for _, marker := range []string{"subject-marker", "assertion-marker", "json-marker", "must-not-authenticate-this"} {
						assert.NotContains(t, rec.Body.String(), marker)
					}
				})
			}
		})
	}
}

type approvalFaultSource struct {
	ports.PolicySource
	cancel context.CancelFunc
	calls  int
}

func (s *approvalFaultSource) Current() ports.PolicyRevision {
	revision := s.PolicySource.Current()
	if revision == nil {
		return nil
	}
	return &approvalFaultRevision{PolicyRevision: revision, source: s}
}

type approvalFaultRevision struct {
	ports.PolicyRevision
	source *approvalFaultSource
}

func (r *approvalFaultRevision) Evaluate(ctx context.Context, name string, input ports.PolicyInput) (ports.PolicyAction, error) {
	r.source.calls++
	if r.source.cancel != nil {
		timer := time.AfterFunc(5*time.Millisecond, r.source.cancel)
		defer timer.Stop()
	}
	return r.PolicyRevision.Evaluate(ctx, name, input)
}

func TestApprovalMiddleware_OPAFaults(t *testing.T) {
	const marker = "synthetic-private-decision-value"
	validator, key := newApprovalJWTValidatorForTest(t)
	extractor, err := tokenexchange.NewCELEvaluator(tokenexchange.CELEvaluatorConfig{
		PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp",
		AuthorizationExpression: "true", EvaluationTimeout: time.Second,
	})
	require.NoError(t, err)
	subjectClaims := validApprovalJWTClaims("human")
	subjectClaims["azp"] = id.NewAgentID().String()
	subject := signApprovalJWT(t, key, subjectClaims)
	assertion := signApprovalJWT(t, key, validApprovalJWTClaims("gateway"))
	for _, tc := range []struct {
		name, rule string
		canceled   bool
	}{
		{"undefined", `result := {"action":"allow"} if input.never`, false},
		{"malformed", `result := {"action":7,"reasons":["` + marker + `"]}`, false},
		{"strict builtin", `result := {"action":"allow"} if to_number(input.context.client_assertion.sub) > 0`, false},
		{"timeout", `result := {"action":"allow"} if { some i in numbers.range(1, 50000); some j in numbers.range(1, 50000); i + j < 0 }`, false},
		{"canceled", `result := {"action":"allow"} if { some i in numbers.range(1, 50000); some j in numbers.range(1, 50000); i + j < 0 }`, true},
	} {
		for _, operation := range []string{"approval_create", "approval_sync"} {
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				recorder := tracetest.NewSpanRecorder()
				previous := otel.GetTracerProvider()
				provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
				otel.SetTracerProvider(provider)
				t.Cleanup(func() {
					otel.SetTracerProvider(previous)
					require.NoError(t, provider.Shutdown(context.Background()))
				})
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, "p.rego"), []byte("package aib.broker.token_exchange\nimport rego.v1\n"+tc.rule), 0600))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cfg := ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: dir}, EvaluationTimeout: 10 * time.Millisecond}
				if tc.canceled {
					cfg.EvaluationTimeout = time.Second
				}
				var source *approvalFaultSource
				policy, err := tokenexchange.NewOPACallerPolicy(cfg, func(engine ports.OPAEngineConfig, refs []ports.PolicyDecisionRef, admit ports.PolicyAdmission) (ports.PolicySource, error) {
					src, sourceErr := opa.NewPolicySource(engine, refs, admit, opa.TokenExchangeConsumer, slog.New(slog.DiscardHandler))
					if sourceErr != nil {
						return nil, sourceErr
					}
					source = &approvalFaultSource{PolicySource: src}
					if tc.canceled {
						source.cancel = cancel
					}
					return source, nil
				}, "https://broker.example.com")
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, policy.Close(context.Background())) })
				require.NoError(t, policy.AwaitReady(ctx))
				callerPolicy, err := tokenexchange.NewCallerPolicy(ports.AuthorizationConfig{Type: "opa"}, nil, policy)
				require.NoError(t, err)
				auth := NewApprovalRequestAuthenticatorWithAuthorizer(tokenexchange.NewApprovalAuthorizationService(validator, extractor, callerPolicy, slog.New(slog.DiscardHandler)))
				nextCalls := 0
				next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { nextCalls++ })
				handler := RequireApprovalSubjectTokenAndClientAssertion(auth)(next)
				req := httptest.NewRequest(http.MethodPost, "/api/approvals", nil)
				req.Header.Set("Authorization", "Bearer "+subject)
				req.Header.Set(ApprovalClientAssertionHeaderName, assertion)
				if operation == "approval_sync" {
					handler = RequireApprovalClientAssertion(auth)(next)
					req = httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
					req.Header.Set("Authorization", "Bearer "+assertion)
				}
				ctx, parent := otel.Tracer("tokenexchange").Start(ctx, "tokenexchange.test")
				rec := httptest.NewRecorder()

				handler.ServeHTTP(rec, req.WithContext(ctx))
				parent.End()

				assert.Zero(t, nextCalls, "no approval access or CEL fallback on policy faults")
				assert.Equal(t, 1, source.calls)
				if !tc.canceled {
					assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
					assert.JSONEq(t, `{"error":"service_unavailable","message":"client assertion authorization is unavailable"}`, rec.Body.String())
				} else {
					require.ErrorIs(t, ctx.Err(), context.Canceled)
				}
				var decisionSpan sdktrace.ReadOnlySpan
				for _, span := range recorder.Ended() {
					if span.Name() == "tokenexchange.token_exchange.opa_evaluate" {
						require.Nil(t, decisionSpan, "one pinned policy evaluation")
						decisionSpan = span
					}
					for _, attr := range span.Attributes() {
						assert.NotContains(t, attr.Value.AsString(), marker)
						assert.NotContains(t, attr.Value.AsString(), subject)
						assert.NotContains(t, attr.Value.AsString(), assertion)
					}
				}
				require.NotNil(t, decisionSpan)
				assert.Equal(t, parent.SpanContext().TraceID(), decisionSpan.SpanContext().TraceID())
				assert.Equal(t, parent.SpanContext().SpanID(), decisionSpan.Parent().SpanID())
				if tc.canceled {
					attrs := attribute.NewSet(decisionSpan.Attributes()...)
					action, ok := attrs.Value("token_exchange.authorization.action")
					require.True(t, ok)
					assert.Equal(t, "canceled", action.AsString())
					assert.Equal(t, codes.Unset, decisionSpan.Status().Code)
					assert.False(t, attrs.HasValue("error.type"))
				}
				assert.NotContains(t, rec.Body.String(), marker)
				assert.NotContains(t, rec.Body.String(), subject)
				assert.NotContains(t, rec.Body.String(), assertion)
			})
		}
	}
}

func TestRequireApprovalSubjectTokenAndClientAssertion(t *testing.T) {
	t.Run("rejects missing subject token", func(t *testing.T) {
		auth, _ := newApprovalRequestAuthenticatorForTest(t, "true")
		handler := RequireApprovalSubjectTokenAndClientAssertion(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/approvals", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		resp := decodeApprovalAuthError(t, rec)
		assert.Equal(t, "unauthorized", resp["error"])
		assert.Equal(t, "missing subject token", resp["message"])
	})

	t.Run("rejects invalid client assertion", func(t *testing.T) {
		auth, privateKey := newApprovalRequestAuthenticatorForTest(t, "true")
		agentID := id.NewAgentID()
		subjectClaims := validApprovalJWTClaims("alice@example.com")
		subjectClaims["azp"] = agentID.String()
		subjectToken := signApprovalJWT(t, privateKey, subjectClaims)

		handler := RequireApprovalSubjectTokenAndClientAssertion(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/approvals", nil)
		req.Header.Set("Authorization", "Bearer "+subjectToken)
		req.Header.Set(ApprovalClientAssertionHeaderName, "not-a-jwt")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		resp := decodeApprovalAuthError(t, rec)
		assert.Equal(t, "unauthorized", resp["error"])
		assert.Equal(t, "invalid client assertion", resp["message"])
	})

	t.Run("sets principal and approval auth context", func(t *testing.T) {
		auth, privateKey := newApprovalRequestAuthenticatorForTest(t, "request.grant_type == 'approval_create'")
		agentID := id.NewAgentID()
		subjectClaims := validApprovalJWTClaims("alice@example.com")
		subjectClaims["azp"] = agentID.String()
		subjectToken := signApprovalJWT(t, privateKey, subjectClaims)
		clientAssertion := signApprovalJWT(t, privateKey, validApprovalJWTClaims("gateway-client"))

		var capturedPrincipal id.Principal
		var capturedAuth ApprovalAuthContext
		var authContextOK bool
		handler := RequireApprovalSubjectTokenAndClientAssertion(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedPrincipal, _ = principal.FromContext(r.Context())
			capturedAuth, authContextOK = ApprovalAuthFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/approvals", nil)
		req.Header.Set("Authorization", "Bearer "+subjectToken)
		req.Header.Set(ApprovalClientAssertionHeaderName, clientAssertion)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusNoContent, rec.Code)
		assert.Equal(t, id.Principal("alice@example.com"), capturedPrincipal)
		assert.True(t, authContextOK)
		assert.Equal(t, id.Principal("alice@example.com"), capturedAuth.Principal)
		assert.Equal(t, agentID, capturedAuth.AgentID)
		assert.Equal(t, "gateway-client", capturedAuth.GatewayClientID)
	})

	t.Run("returns 503 when validation dependencies are unavailable", func(t *testing.T) {
		handler := RequireApprovalSubjectTokenAndClientAssertion(NewApprovalRequestAuthenticatorWithAuthorizer(nil))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/approvals", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		resp := decodeApprovalAuthError(t, rec)
		assert.Equal(t, "service_unavailable", resp["error"])
		assert.Equal(t, "approval subject token validation is not configured", resp["message"])
	})
}

func TestRequireApprovalClientAssertion(t *testing.T) {
	t.Run("rejects missing client assertion", func(t *testing.T) {
		auth, _ := newApprovalRequestAuthenticatorForTest(t, "true")
		handler := RequireApprovalClientAssertion(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		resp := decodeApprovalAuthError(t, rec)
		assert.Equal(t, "unauthorized", resp["error"])
		assert.Equal(t, "missing client assertion", resp["message"])
	})

	t.Run("rejects missing client assertion before reporting unconfigured validation", func(t *testing.T) {
		handler := RequireApprovalClientAssertion(NewApprovalRequestAuthenticatorWithAuthorizer(nil))(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("handler must not run")
		}))

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/approvals", nil))

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		assert.Equal(t, "missing client assertion", decodeApprovalAuthError(t, rec)["message"])

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("Authorization", "Bearer present")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Equal(t, "approval client assertion validation is not configured", decodeApprovalAuthError(t, rec)["message"])
	})

	t.Run("rejects invalid client assertion", func(t *testing.T) {
		auth, _ := newApprovalRequestAuthenticatorForTest(t, "true")
		handler := RequireApprovalClientAssertion(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("Authorization", "Bearer not-a-jwt")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		resp := decodeApprovalAuthError(t, rec)
		assert.Equal(t, "unauthorized", resp["error"])
		assert.Equal(t, "invalid client assertion", resp["message"])
	})

	t.Run("sets gateway client id and preserves principal-free context", func(t *testing.T) {
		auth, privateKey := newApprovalRequestAuthenticatorForTest(t, "request.grant_type == 'approval_sync' && request.principal == 'alice@example.com'")
		clientAssertion := signApprovalJWT(t, privateKey, validApprovalJWTClaims("gateway-client"))

		var capturedAuth ApprovalAuthContext
		var authContextOK bool
		var principalOK bool
		handler := RequireApprovalClientAssertion(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, principalOK = principal.FromContext(r.Context())
			capturedAuth, authContextOK = ApprovalAuthFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals?principal=alice@example.com", nil)
		req.Header.Set("Authorization", "Bearer "+clientAssertion)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusNoContent, rec.Code)
		assert.False(t, principalOK)
		assert.True(t, authContextOK)
		assert.Equal(t, "gateway-client", capturedAuth.GatewayClientID)
	})
}

func TestRequireApprovalSubjectToken(t *testing.T) {
	t.Run("rejects missing subject token", func(t *testing.T) {
		auth, _ := newApprovalRequestAuthenticatorForTest(t, "true")
		handler := RequireApprovalSubjectToken(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/approvals/id/consume", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.Equal(t, http.StatusUnauthorized, rec.Code)
		resp := decodeApprovalAuthError(t, rec)
		assert.Equal(t, "unauthorized", resp["error"])
		assert.Equal(t, "missing subject token", resp["message"])
	})

	t.Run("sets principal context from subject token", func(t *testing.T) {
		auth, privateKey := newApprovalRequestAuthenticatorForTest(t, "true")
		agentID := id.NewAgentID()
		subjectClaims := validApprovalJWTClaims("alice@example.com")
		subjectClaims["azp"] = agentID.String()
		subjectToken := signApprovalJWT(t, privateKey, subjectClaims)

		var capturedPrincipal id.Principal
		var capturedAuth ApprovalAuthContext
		var authContextOK bool
		handler := RequireApprovalSubjectToken(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedPrincipal, _ = principal.FromContext(r.Context())
			capturedAuth, authContextOK = ApprovalAuthFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodPost, "/api/approvals/id/consume", nil)
		req.Header.Set("Authorization", "Bearer "+subjectToken)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		require.Equal(t, http.StatusNoContent, rec.Code)
		assert.Equal(t, id.Principal("alice@example.com"), capturedPrincipal)
		assert.True(t, authContextOK)
		assert.Equal(t, id.Principal("alice@example.com"), capturedAuth.Principal)
		assert.True(t, capturedAuth.AgentID.IsZero())
		assert.Empty(t, capturedAuth.GatewayClientID)
	})
}

// ADR 045 decision 6a: agent-subject tokens never authenticate as a human approval principal.
func TestApprovalAuthRejectsAgentSubjectTokens(t *testing.T) {
	agentID := id.NewAgentID()
	agentClaims := validApprovalJWTClaims(agentID.String())
	agentClaims["agent_id"] = agentID.String()
	agentClaims["azp"] = agentID.String()

	for _, tc := range []struct {
		name       string
		middleware func(*ApprovalRequestAuthenticator) func(http.Handler) http.Handler
		path       string
		withAssert bool
	}{
		{"create", RequireApprovalSubjectTokenAndClientAssertion, "/api/approvals", true},
		{"consume", RequireApprovalSubjectToken, "/api/approvals/id/consume", false},
	} {
		t.Run(tc.name+" rejects detected agent-subject token", func(t *testing.T) {
			auth, privateKey := newApprovalRequestAuthenticatorForTest(t, "true")
			called := false
			handler := tc.middleware(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(http.MethodPost, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+signApprovalJWT(t, privateKey, agentClaims))
			if tc.withAssert {
				req.Header.Set(ApprovalClientAssertionHeaderName, signApprovalJWT(t, privateKey, validApprovalJWTClaims("gateway")))
			}
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.False(t, called)
			assert.Equal(t, http.StatusForbidden, rec.Code)
			resp := decodeApprovalAuthError(t, rec)
			assert.Equal(t, "forbidden", resp["error"])
			assert.Equal(t, "agent-subject tokens cannot authenticate approval requests", resp["message"])
		})
	}

	t.Run("detector failure fails closed", func(t *testing.T) {
		auth, privateKey := newApprovalRequestAuthenticatorForTest(t, "true", "subject_token.sub == subject_token.missing")
		called := false
		handler := RequireApprovalSubjectToken(auth)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
		}))
		claims := validApprovalJWTClaims("alice@example.com")
		claims["azp"] = agentID.String()
		req := httptest.NewRequest(http.MethodPost, "/api/approvals/id/consume", nil)
		req.Header.Set("Authorization", "Bearer "+signApprovalJWT(t, privateKey, claims))
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		assert.False(t, called)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Equal(t, "service_unavailable", decodeApprovalAuthError(t, rec)["error"])
	})
}
