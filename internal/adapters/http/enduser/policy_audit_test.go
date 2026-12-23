package enduser

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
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
