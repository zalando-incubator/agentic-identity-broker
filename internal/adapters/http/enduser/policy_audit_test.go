package enduser

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"
)

func TestCallerPolicyAuditMetadata(t *testing.T) {
	for _, engine := range []string{"", "cel", "opa"} {
		for _, operation := range []string{"exchange", "evaluation"} {
			for _, outcome := range []string{"success", "denied", "invalid", "held failure"} {
				t.Run(engine+"/"+operation+"/"+outcome, func(t *testing.T) {
					record := tokenexchange.PolicyDecisionRecord{Engine: engine}
					if engine == "opa" {
						record.PolicyLabel, record.PolicyAdmissionID = "bundle=same-label", "deciding-admission"
					}
					var logs bytes.Buffer
					logger := slog.New(slog.NewJSONHandler(&logs, nil))
					diagnostic := tokenexchange.NewDiagnostic(tokenexchange.StageClientAuthorization, tokenexchange.DetailClientPolicyDenied)
					if outcome == "invalid" {
						diagnostic = tokenexchange.NewDiagnostic(tokenexchange.StageClientAuthorization, tokenexchange.DetailOPADecisionInvalid)
					}
					if outcome == "held failure" {
						diagnostic = tokenexchange.NewDiagnostic(tokenexchange.StageGrantAuthorization, tokenexchange.DetailGrantMissing)
					}
					service := tokenexchange.ServiceRef{ID: id.NewServiceID()}
					authorization := tokenexchange.AuthorizationRef{AgentID: id.NewAgentID(), GrantID: id.NewGrantID()}
					w := httptest.NewRecorder()
					if operation == "exchange" {
						h := &OAuth2TokenHandler{Logger: logger}
						if outcome == "success" {
							response := tokenexchange.NewTokenExchangeResponse("TOKEN-MARKER", "Bearer", tokenexchange.AccessTokenType)
							response.PolicyDecision = record
							response.Service, response.Authorization = service, authorization
							h.writeTokenExchangeSuccess(context.Background(), trace.SpanFromContext(context.Background()), w, response, tokenexchange.ExchangeThirdParty)
						} else {
							err := tokenexchange.NewAccessDeniedError("denied").WithObservation(diagnostic, service, authorization).WithPolicyDecision(record)
							h.writeTokenExchangeFailure(context.Background(), trace.SpanFromContext(context.Background()), w, err, diagnostic)
						}
					} else {
						decision := tokenexchange.GrantDecision{Kind: tokenexchange.DecisionPolicyDeny, Diagnostic: diagnostic, PolicyDecision: record, Service: service, Authorization: authorization}
						if outcome == "success" {
							decision.Kind = tokenexchange.DecisionPermit
						}
						if outcome == "invalid" {
							decision.Kind, decision.Status = tokenexchange.DecisionRequestFailure, 503
						}
						if outcome == "held failure" {
							decision.Kind = tokenexchange.DecisionDeny
						}
						h := &AuthZENEvaluationHandler{Logger: logger}
						h.observe(context.Background(), trace.SpanFromContext(context.Background()), decision)
					}
					var attrs map[string]any
					require.NoError(t, json.Unmarshal(logs.Bytes(), &attrs))
					assert.Equal(t, service.ID.String(), attrs["service_id"])
					assert.Equal(t, authorization.AgentID.String(), attrs["agent_id"])
					assert.Equal(t, authorization.GrantID.String(), attrs["grant_id"])
					if engine == "" {
						assert.NotContains(t, attrs, "authorization_engine")
					} else {
						assert.Equal(t, engine, attrs["authorization_engine"])
					}
					if engine == "opa" {
						assert.Equal(t, record.PolicyLabel, attrs["policy_label"])
						assert.Equal(t, record.PolicyAdmissionID, attrs["policy_admission_id"])
					} else {
						assert.NotContains(t, attrs, "policy_label")
						assert.NotContains(t, attrs, "policy_admission_id")
					}
					assert.NotContains(t, logs.String(), "TOKEN-MARKER")
					assert.NotContains(t, w.Body.String(), "deciding-admission")
					assert.NotContains(t, w.Body.String(), "bundle=same-label")
				})
			}
		}
	}
}

type auditCanonicalIDs struct{}

func (auditCanonicalIDs) CanonicalIDs(context.Context, []id.ServiceID) (map[id.ServiceID]string, error) {
	return map[id.ServiceID]string{}, nil
}

func TestCombinedPolicyAuditRecords(t *testing.T) {
	const expressionMarker = "EXPRESSION-MARKER"
	privateKey, keySet := generateOAuth2TokenExchangeKeySet(t)
	agentID := id.NewAgentID()
	for _, tc := range []struct {
		name, expression, query, engine string
		action                          ports.PolicyAction
		err                             error
		unregistered, unwired           bool
		revision                        bool
	}{
		{name: "CEL rejects", expression: "client_assertion.sub == '" + expressionMarker + "'", engine: "cel"},
		{name: "CEL fault", expression: "client_assertion.missing == '" + expressionMarker + "'", engine: "cel"},
		{name: "OPA not reached", expression: "true", unregistered: true, engine: "cel"},
		{name: "OPA denies", expression: "true", action: ports.PolicyDeny, engine: "opa", revision: true},
		{name: "OPA fault", expression: "true", err: ports.ErrPolicyEvaluationFailed, engine: "opa", revision: true},
		{name: "OPA without revision", expression: "true", unwired: true, engine: "opa"},
		{name: "malformed query", expression: "true", query: "?bad=%zz", action: ports.PolicyAllow, engine: "opa"},
		{name: "both allow", expression: "true", action: ports.PolicyAllow, engine: "opa", revision: true},
	} {
		for _, operation := range []string{"exchange", "evaluation"} {
			if tc.query != "" && operation == "evaluation" {
				continue
			}
			t.Run(tc.name+"/"+operation, func(t *testing.T) {
				evaluator, err := tokenexchange.NewCELEvaluator(tokenexchange.CELEvaluatorConfig{
					PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp",
					AuthorizationExpression: tc.expression, EvaluationTimeout: time.Second,
				})
				require.NoError(t, err)
				source := &tokenHTTPPolicySource{action: tc.action, err: tc.err}
				opaStage, err := tokenexchange.NewOPACallerPolicy(ports.TokenExchangeOPAConfig{Policy: ports.OPAPolicyLocation{Path: t.TempDir()}},
					func(ports.OPAEngineConfig, []ports.PolicyDecisionRef, ports.PolicyAdmission) (ports.PolicySource, error) {
						if tc.unwired {
							return revisionlessPolicySource{source}, nil
						}
						return source, nil
					}, "https://broker.example.com")
				require.NoError(t, err)
				policy, err := tokenexchange.NewCallerPolicy(ports.AuthorizationConfig{Type: ports.AuthorizationTypeCELOPA}, tokenexchange.NewCELCallerPolicy(evaluator), opaStage)
				require.NoError(t, err)
				repo := &tokenHTTPResourceRepo{oauth2TokenProviderRepo: &oauth2TokenProviderRepo{}, service: &model.ThirdpartyOAuth2ProviderEntity{ID: id.NewServiceID()}}
				if tc.unregistered {
					repo.service = nil
				}
				service := newTokenExchangeServiceForContextPropagationTest(t, keySet, repo, &stubAgentRepo{agent: &storage.Agent{ID: agentID}}).WithCallerPolicy(policy, auditCanonicalIDs{})
				claims := map[string]any{"iss": "https://auth.example.com", "aud": "agentic-identity-broker", "sub": "alice", "azp": agentID.String(), "private": "CLAIM-MARKER", "exp": time.Now().Add(time.Hour), "iat": time.Now()}
				token := signOAuth2TokenExchangeJWT(t, privateKey, claims)
				var logs bytes.Buffer
				logger := slog.New(slog.NewJSONHandler(&logs, nil))
				recorder := httptest.NewRecorder()
				event := "tokenexchange.access_evaluation."
				if operation == "exchange" {
					event = "token_exchange.token.exchange_failed"
					form := url.Values{
						"grant_type": {tokenexchange.TokenExchangeGrantType}, "subject_token": {token}, "subject_token_type": {tokenexchange.AccessTokenType},
						"client_assertion": {token}, "client_assertion_type": {tokenexchange.JWTBearerType}, "resource": {"https://api.example.com/data"},
					}
					request := httptest.NewRequest(http.MethodPost, "/oauth2/token"+tc.query, strings.NewReader(form.Encode()))
					request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
					(&OAuth2TokenHandler{TokenExchange: service, Logger: logger}).ServeHTTP(recorder, request)
				} else {
					evaluations, err := tokenexchange.NewAccessEvaluationService(service.GrantResolver(), auditCanonicalIDs{})
					require.NoError(t, err)
					decision := evaluations.Evaluate(t.Context(), tokenexchange.AccessEvaluationRequest{
						SubjectType: tokenexchange.AuthZENSubjectTypeJWT, SubjectID: token,
						ActionName: tokenexchange.AuthZENActionTokenExchange, ResourceType: tokenexchange.AuthZENResourceTypeProtected, ResourceID: "https://api.example.com/data",
					}, token)
					(&AuthZENEvaluationHandler{Logger: logger}).observe(t.Context(), trace.SpanFromContext(t.Context()), decision)
				}

				var audits []map[string]any
				for line := range strings.Lines(logs.String()) {
					var record map[string]any
					require.NoError(t, json.Unmarshal([]byte(line), &record))
					if name, _ := record["event"].(string); strings.HasPrefix(name, event) {
						audits = append(audits, record)
					}
				}
				require.Len(t, audits, 1, logs.String())
				audit := audits[0]
				assert.Equal(t, tc.engine, audit["authorization_engine"])
				switch {
				case tc.engine == "cel":
					assert.NotContains(t, audit, "policy_label")
					assert.NotContains(t, audit, "policy_admission_id")
				case tc.revision:
					assert.Equal(t, "http-test", audit["policy_label"])
					assert.Equal(t, "http-test-admission", audit["policy_admission_id"])
				default:
					assert.Empty(t, audit["policy_label"])
					assert.Empty(t, audit["policy_admission_id"])
				}
				for _, marker := range []string{expressionMarker, "CLAIM-MARKER", token} {
					assert.NotContains(t, logs.String(), marker)
					assert.NotContains(t, recorder.Body.String(), marker)
				}
				assert.NotContains(t, recorder.Body.String(), "http-test")
			})
		}
	}
}

// revisionlessPolicySource has no admitted revision.
type revisionlessPolicySource struct{ ports.PolicySource }

func (revisionlessPolicySource) Current() ports.PolicyRevision { return nil }
