package tokenexchange

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/lestrrat-go/jwx/v4/jwt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/policyenvelope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
)

type approvalValidationDouble struct {
	subject func(context.Context, string) (jwt.Token, error)
	client  func(context.Context, string) (jwt.Token, error)
}

func (v approvalValidationDouble) ValidateSubjectToken(ctx context.Context, raw string) (jwt.Token, error) {
	return v.subject(ctx, raw)
}
func (v approvalValidationDouble) ValidateClientAssertion(ctx context.Context, raw string) (jwt.Token, error) {
	return v.client(ctx, raw)
}

type approvalExtractionDouble struct {
	principal func(map[string]any) (id.Principal, error)
	human     func(map[string]any) (bool, error)
	agent     func(map[string]any) (string, error)
}

func (v approvalExtractionDouble) ExtractPrincipal(claims map[string]any) (id.Principal, error) {
	return v.principal(claims)
}
func (v approvalExtractionDouble) IsAgentSubject(claims map[string]any) (bool, error) {
	return v.human(claims)
}
func (v approvalExtractionDouble) ExtractAgentID(claims map[string]any) (string, error) {
	return v.agent(claims)
}

type approvalPolicyDouble struct {
	engine    string
	authorize func(context.Context, CallerPolicyInput) (PolicyDecisionRecord, error)
}

func (p approvalPolicyDouble) policy() *CallerPolicy {
	if p.engine == "opa" {
		return &CallerPolicy{afterResolution: p}
	}
	return &CallerPolicy{beforeResolution: p}
}

func (p approvalPolicyDouble) Authorize(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
	return p.authorize(ctx, in)
}

var _ ApprovalAuthorizer = (*ApprovalAuthorizationService)(nil)

type approvalAuthorizerFixture struct {
	validator   approvalValidationDouble
	extraction  approvalExtractionDouble
	policy      approvalPolicyDouble
	req         ApprovalAuthorizationRequest
	ctx         context.Context
	holder      *security.CaptureHolder
	events      []string
	policyCalls int
	input       CallerPolicyInput
	agentID     id.AgentID
	logs        *bytes.Buffer
}

func newApprovalAuthorizerFixture(t *testing.T, engine, operation string) *approvalAuthorizerFixture {
	t.Helper()
	f := &approvalAuthorizerFixture{agentID: id.NewAgentID(), logs: &bytes.Buffer{}}
	f.holder = security.NewCaptureHolder(security.TransportCapture{TraceID: "approval-trace"})
	f.ctx = security.WithCaptureHolder(t.Context(), f.holder)
	f.req = ApprovalAuthorizationRequest{Operation: operation, SubjectToken: "raw-subject-credential", ClientAssertion: "raw-client-credential", HTTP: policyenvelope.RequestAttributes{Method: "POST", Path: "/api/approvals", ContentType: "application/json", Headers: map[string][]string{"Authorization": {"Bearer raw-subject-credential"}, "X-Client-Assertion": {"raw-client-credential"}, "X-Policy-Hint": {"keep"}}}}
	subject := jwt.New()
	require.NoError(t, subject.Set("sub", "alice"))
	require.NoError(t, subject.Set("azp", f.agentID.String()))
	require.NoError(t, subject.Set("groups", []string{"staff", "operators"}))
	client := jwt.New()
	require.NoError(t, client.Set("sub", "gateway"))
	require.NoError(t, client.Set("trusted", true))
	f.validator.subject = func(_ context.Context, raw string) (jwt.Token, error) {
		f.events = append(f.events, "validate subject")
		assert.Equal(t, f.req.SubjectToken, raw)
		_, finalized := f.holder.Finalized()
		assert.False(t, finalized, "unvalidated credentials cannot finalize identity")
		return subject, nil
	}
	f.validator.client = func(_ context.Context, raw string) (jwt.Token, error) {
		f.events = append(f.events, "validate client")
		assert.Equal(t, f.req.ClientAssertion, raw)
		_, finalized := f.holder.Finalized()
		assert.False(t, finalized, "both create credentials must validate before identity finalization")
		return client, nil
	}
	f.extraction.principal = func(claims map[string]any) (id.Principal, error) {
		f.events = append(f.events, "principal")
		assert.Equal(t, "alice", claims["sub"])
		return "alice", nil
	}
	f.extraction.human = func(claims map[string]any) (bool, error) {
		f.events = append(f.events, "human boundary")
		assert.Equal(t, "alice", claims["sub"])
		sc, ok := f.holder.Finalized()
		assert.True(t, ok, "verified security identity must be finalized before subject classification")
		assert.Equal(t, id.Principal("alice"), sc.Actor)
		peer := "gateway"
		if operation == "approval_consume" {
			peer = ""
		}
		assert.Equal(t, peer, sc.CallingPeer)
		return false, nil
	}
	f.extraction.agent = func(claims map[string]any) (string, error) {
		f.events = append(f.events, "agent")
		assert.Equal(t, f.agentID.String(), claims["azp"])
		return f.agentID.String(), nil
	}
	f.policy = approvalPolicyDouble{engine: engine, authorize: func(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
		f.events = append(f.events, "policy")
		f.policyCalls++
		f.input = in
		sc, ok := security.FromContext(ctx)
		assert.True(t, ok)
		assert.Equal(t, "gateway", sc.CallingPeer)
		assert.Nil(t, in.Service)
		assert.Nil(t, in.Agent)
		assert.Nil(t, in.GrantContext)
		return PolicyDecisionRecord{Engine: engine}, nil
	}}
	return f
}

func (f *approvalAuthorizerFixture) service() *ApprovalAuthorizationService {
	return NewApprovalAuthorizationService(f.validator, f.extraction, f.policy.policy(), slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
}

func (f *approvalAuthorizerFixture) records(t *testing.T) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range strings.Lines(f.logs.String()) {
		record := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

func TestApprovalAuthorizer_CreateAndSyncSelectedPolicy(t *testing.T) {
	for _, engine := range []string{"cel", "opa"} {
		for _, operation := range []string{"approval_create", "approval_sync"} {
			t.Run(engine+"/"+operation, func(t *testing.T) {
				f := newApprovalAuthorizerFixture(t, engine, operation)
				expected := []string{"validate subject", "validate client", "human boundary", "principal", "agent", "policy"}
				if operation == "approval_sync" {
					f.req.SubjectToken = ""
					f.req.PrincipalFilter = "filtered-user"
					expected = []string{"validate client", "policy"}
				}
				identity, err := f.service().Authorize(f.ctx, f.req)
				require.NoError(t, err)
				assert.Equal(t, expected, f.events)
				assert.Equal(t, 1, f.policyCalls)
				assert.Equal(t, "gateway", identity.GatewayClientID)
				assert.Equal(t, "tool_approval", f.input.Type)
				assert.Equal(t, strings.TrimPrefix(operation, "approval_"), f.input.Operation)
				assert.Equal(t, operation, f.input.Request.GrantType)
				assert.Empty(t, f.input.Request.Resource)
				assert.Empty(t, f.input.Request.Scope)
				assert.Equal(t, map[string]any{"sub": "gateway", "trusted": true}, f.input.ClientClaims)
				if operation == "approval_sync" {
					assert.Equal(t, map[string]any{}, f.input.SubjectClaims)
					assert.Equal(t, id.Principal("filtered-user"), f.input.Request.Principal)
					assert.Empty(t, identity.Principal)
					assert.True(t, identity.AgentID.IsZero())
				} else {
					assert.Equal(t, id.Principal("alice"), identity.Principal)
					assert.Equal(t, f.agentID, identity.AgentID)
					assert.Equal(t, "alice", f.input.SubjectClaims["sub"])
					assert.Equal(t, []string{"staff", "operators"}, f.input.SubjectClaims["groups"])
					assert.Equal(t, f.agentID.String(), f.input.Request.AgentID)
					assert.Equal(t, id.Principal("alice"), f.input.Request.Principal)
				}
			})
		}
	}
}

func TestApprovalAuthorizer_EarlyFailuresPreventPolicy(t *testing.T) {
	for _, engine := range []string{"cel", "opa"} {
		for _, operation := range []string{"approval_create", "approval_consume", "approval_sync"} {
			for _, failure := range []string{"invalid subject", "subject unavailable", "invalid client", "client unavailable", "missing client subject", "principal extraction", "agent subject", "detector unavailable", "agent extraction", "malformed agent"} {
				if operation == "approval_sync" && failure != "invalid client" && failure != "client unavailable" && failure != "missing client subject" {
					continue
				}
				if operation == "approval_consume" && (failure == "invalid client" || failure == "client unavailable" || failure == "missing client subject") {
					continue
				}
				t.Run(engine+"/"+operation+"/"+failure, func(t *testing.T) {
					f := newApprovalAuthorizerFixture(t, engine, operation)
					status := 401
					events := []string{"validate subject"}
					if operation == "approval_sync" {
						events = nil
						f.req.SubjectToken = ""
					}
					validated := append(append([]string{}, events...), "validate client")
					if operation == "approval_consume" {
						validated = events
					}
					switch failure {
					case "invalid subject", "subject unavailable":
						validationErr := error(NewInvalidGrantError("invalid subject token"))
						if failure == "subject unavailable" {
							status = 503
							validationErr = NewServerError("subject unavailable")
						}
						f.validator.subject = func(context.Context, string) (jwt.Token, error) {
							f.events = append(f.events, "validate subject")
							return nil, validationErr
						}
					case "invalid client", "client unavailable", "missing client subject":
						events = validated
						f.validator.client = func(context.Context, string) (jwt.Token, error) {
							f.events = append(f.events, "validate client")
							if failure == "missing client subject" {
								return jwt.New(), nil
							}
							if failure == "client unavailable" {
								return nil, NewServerError("client unavailable")
							}
							return nil, NewInvalidClientError("invalid client")
						}
						if failure == "client unavailable" {
							status = 503
						}
					case "principal extraction":
						events = append(validated, "human boundary", "principal")
						f.extraction.principal = func(map[string]any) (id.Principal, error) {
							f.events = append(f.events, "principal")
							return "", errors.New("principal missing")
						}
					case "agent subject", "detector unavailable":
						events = append(validated, "human boundary")
						status = 403
						f.extraction.human = func(map[string]any) (bool, error) {
							f.events = append(f.events, "human boundary")
							if failure == "detector unavailable" {
								return false, errors.New("detector failed")
							}
							return true, nil
						}
						if failure == "detector unavailable" {
							status = 503
						}
					case "agent extraction", "malformed agent":
						events = append(validated, "human boundary", "principal", "agent")
						f.extraction.agent = func(map[string]any) (string, error) {
							f.events = append(f.events, "agent")
							if failure == "malformed agent" {
								return "not-a-uuid", nil
							}
							return "", errors.New("agent missing")
						}
					}
					identity, err := f.service().Authorize(f.ctx, f.req)
					var authErr *ApprovalAuthorizationError
					require.ErrorAs(t, err, &authErr)
					assert.Equal(t, status, authErr.Status)
					assert.Equal(t, events, f.events)
					assert.Zero(t, f.policyCalls)
					assert.Equal(t, ApprovalIdentity{}, identity)
				})
			}
		}
	}
}

func TestApprovalAuthorizer_MissingCredentialsPreventPolicy(t *testing.T) {
	for _, engine := range []string{"cel", "opa"} {
		for _, operation := range []string{"approval_create", "approval_sync", "approval_consume"} {
			for _, credential := range []string{"subject", "client"} {
				if operation == "approval_sync" && credential == "subject" || operation == "approval_consume" && credential == "client" {
					continue
				}
				t.Run(engine+"/"+operation+"/"+credential, func(t *testing.T) {
					f := newApprovalAuthorizerFixture(t, engine, operation)
					if operation == "approval_sync" {
						f.req.SubjectToken = ""
					}
					if credential == "subject" {
						f.req.SubjectToken = ""
						f.validator.subject = func(context.Context, string) (jwt.Token, error) {
							return nil, NewInvalidRequestError("subject token is required")
						}
					} else {
						f.req.ClientAssertion = ""
						f.validator.client = func(context.Context, string) (jwt.Token, error) {
							return nil, NewInvalidClientError("client assertion is required")
						}
					}
					identity, err := f.service().Authorize(f.ctx, f.req)
					var authErr *ApprovalAuthorizationError
					require.ErrorAs(t, err, &authErr)
					assert.Equal(t, 401, authErr.Status)
					assert.Equal(t, "unauthorized", authErr.Code)
					assert.Equal(t, ApprovalIdentity{}, identity)
					assert.Zero(t, f.policyCalls)
					assert.NotContains(t, f.events, "human boundary")
					assert.NotContains(t, f.events, "principal")
					assert.NotContains(t, f.events, "agent")
				})
			}
		}
	}
}

func TestApprovalAuthorizer_ConsumeSubjectOnlyAndUnknownOperation(t *testing.T) {
	for _, engine := range []string{"cel", "opa"} {
		t.Run(engine, func(t *testing.T) {
			f := newApprovalAuthorizerFixture(t, engine, "approval_consume")
			f.req.ClientAssertion = ""
			identity, err := f.service().Authorize(f.ctx, f.req)
			require.NoError(t, err)
			assert.Equal(t, []string{"validate subject", "human boundary", "principal", "agent"}, f.events)
			assert.Equal(t, id.Principal("alice"), identity.Principal)
			assert.Empty(t, identity.GatewayClientID)
			assert.Zero(t, f.policyCalls)
		})
		t.Run(engine+"/unknown operation", func(t *testing.T) {
			f := newApprovalAuthorizerFixture(t, engine, "approval_typo")
			identity, err := f.service().Authorize(f.ctx, f.req)
			var authErr *ApprovalAuthorizationError
			require.ErrorAs(t, err, &authErr)
			assert.Contains(t, []int{401, 403, 503}, authErr.Status)
			assert.Equal(t, ApprovalIdentity{}, identity)
			assert.Empty(t, f.events)
			assert.Zero(t, f.policyCalls)
		})
	}
}

func TestApprovalAuthorizer_AllowWritesNoPolicyAuditRecord(t *testing.T) {
	for _, operation := range []string{"approval_create", "approval_sync"} {
		t.Run(operation, func(t *testing.T) {
			f := newApprovalAuthorizerFixture(t, "opa", operation)
			_, err := f.service().Authorize(f.ctx, f.req)
			require.NoError(t, err)
			assert.Empty(t, f.records(t))
		})
	}
}

func TestApprovalAuthorizer_MalformedQueryIsARequestError(t *testing.T) {
	for _, operation := range []string{"approval_create", "approval_sync"} {
		t.Run(operation, func(t *testing.T) {
			f := newApprovalAuthorizerFixture(t, "opa", operation)
			if operation == "approval_sync" {
				f.req.SubjectToken = ""
				f.req.HTTP.Method, f.req.PrincipalFilter = "GET", "review"
			}
			f.req.HTTP.RawQuery = "principal=review&x=%zz"
			source := &callerSource{}
			service := NewApprovalAuthorizationService(f.validator, f.extraction, opaOnlyPolicy(t, &opaCallerPolicy{source: source}), slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))

			identity, err := service.Authorize(f.ctx, f.req)
			var authErr *ApprovalAuthorizationError
			require.ErrorAs(t, err, &authErr)
			assert.Equal(t, ApprovalIdentity{}, identity)
			assert.Equal(t, 400, authErr.Status)
			assert.Equal(t, "invalid_request", authErr.Code)
			assert.Equal(t, "malformed query string", authErr.Message)
			assert.Zero(t, source.currents, "the policy is never evaluated")
			assert.Empty(t, f.records(t), "a request error is not a caller-policy denial")
		})
	}
}

func TestApprovalAuthorizer_RequiresLogger(t *testing.T) {
	f := newApprovalAuthorizerFixture(t, "opa", "approval_create")
	_, err := NewApprovalAuthorizationService(f.validator, f.extraction, f.policy.policy(), nil).Authorize(f.ctx, f.req)
	var authErr *ApprovalAuthorizationError
	require.ErrorAs(t, err, &authErr)
	assert.Equal(t, 503, authErr.Status)
	assert.Zero(t, f.policyCalls)
}

func TestApprovalAuthorizer_PolicyOutcomes(t *testing.T) {
	for _, engine := range []string{"cel", "opa"} {
		for _, operation := range []string{"approval_create", "approval_sync"} {
			for _, outcome := range []string{"deny", "invalid decision", "evaluation failure"} {
				t.Run(fmt.Sprintf("%s/%s/%s", engine, operation, outcome), func(t *testing.T) {
					f := newApprovalAuthorizerFixture(t, engine, operation)
					if operation == "approval_sync" {
						f.req.SubjectToken = ""
					}
					f.policy.authorize = func(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
						f.policyCalls++
						_, ok := security.FromContext(ctx)
						assert.True(t, ok)
						assert.Equal(t, "tool_approval", in.Type)
						if outcome != "deny" {
							detail := DetailOPAEvaluationFailed
							if outcome == "invalid decision" {
								detail = DetailOPADecisionInvalid
							}
							return PolicyDecisionRecord{}, NewServerError("policy unavailable").WithDiagnostic(NewDiagnostic(StageClientAuthorization, detail))
						}
						return PolicyDecisionRecord{}, NewAccessDeniedError("privileged client authorization failed").WithDiagnostic(NewDiagnostic(StageClientAuthorization, DetailClientPolicyDenied))
					}
					inner := f.policy.authorize
					f.policy.authorize = func(ctx context.Context, in CallerPolicyInput) (PolicyDecisionRecord, error) {
						_, err := inner(ctx, in)
						record := PolicyDecisionRecord{Engine: engine}
						if engine == "opa" {
							record.PolicyLabel, record.PolicyAdmissionID = "release-7", "admission-42"
						}
						return record, err
					}
					identity, err := f.service().Authorize(f.ctx, f.req)
					var authErr *ApprovalAuthorizationError
					require.ErrorAs(t, err, &authErr)
					assert.Equal(t, ApprovalIdentity{}, identity)
					assert.Equal(t, 1, f.policyCalls)
					if outcome != "deny" {
						assert.Equal(t, 503, authErr.Status)
						assert.Equal(t, "service_unavailable", authErr.Code)
					} else {
						assert.Equal(t, 401, authErr.Status)
						assert.Equal(t, "unauthorized", authErr.Code)
						assert.Equal(t, "client assertion not authorized", authErr.Message)
					}

					records := f.records(t)
					require.Len(t, records, 1, "one audit record per policy denial or fault")
					record := records[0]
					event, level, reason := "approval.caller_policy.denied", "WARN", "client_policy_denied"
					switch outcome {
					case "invalid decision":
						event, level, reason = "approval.caller_policy.failed", "ERROR", "opa_decision_invalid"
					case "evaluation failure":
						event, level, reason = "approval.caller_policy.failed", "ERROR", "opa_evaluation_failed"
					}
					assert.Equal(t, event, record["event"])
					assert.Equal(t, level, record["level"])
					assert.Equal(t, reason, record["reason"])
					assert.Equal(t, strings.TrimPrefix(operation, "approval_"), record["operation"])
					assert.Equal(t, engine, record["authorization_engine"])
					if engine == "opa" {
						assert.Equal(t, "release-7", record["policy_label"])
						assert.Equal(t, "admission-42", record["policy_admission_id"])
					} else {
						assert.NotContains(t, record, "policy_label")
						assert.NotContains(t, record, "policy_admission_id")
					}
					if operation == "approval_create" {
						assert.Equal(t, "alice", record["principal"])
						assert.Equal(t, f.agentID.String(), record["agent_id"])
					} else {
						assert.NotContains(t, record, "principal")
						assert.NotContains(t, record, "agent_id")
					}
					assert.NotContains(t, f.logs.String(), "raw-subject-credential")
					assert.NotContains(t, f.logs.String(), "raw-client-credential")
				})
			}
		}
	}
}

func TestApprovalAuthorizer_CombinedPolicyMalformedQuery(t *testing.T) {
	for _, operation := range []string{"approval_create", "approval_sync"} {
		for _, tc := range []struct {
			name, expression, code string
			status, records        int
		}{
			{"CEL allows", "true", "invalid_request", 400, 0},
			{"CEL rejects", "false", "unauthorized", 401, 1},
		} {
			t.Run(operation+"/"+tc.name, func(t *testing.T) {
				f := newApprovalAuthorizerFixture(t, "", operation)
				if operation == "approval_sync" {
					f.req.SubjectToken = ""
				}
				f.req.HTTP.RawQuery = "x=%zz"
				cfg := validTokenExchangeConfig(t)
				cfg.AuthorizationExpression = tc.expression
				evaluator, err := NewCELEvaluator(cfg)
				require.NoError(t, err)
				rev := policyStageOutcomes[0].revision()
				policy, _ := combinedPolicy(t, evaluator, rev)
				service := NewApprovalAuthorizationService(f.validator, f.extraction, policy, slog.New(slog.NewJSONHandler(f.logs, nil)))

				_, err = service.Authorize(f.ctx, f.req)
				var authErr *ApprovalAuthorizationError
				require.ErrorAs(t, err, &authErr)
				assert.Equal(t, tc.status, authErr.Status)
				assert.Equal(t, tc.code, authErr.Code)
				assert.Zero(t, rev.calls)
				assert.Len(t, f.records(t), tc.records)
			})
		}
	}
}

func TestApprovalAuthorizer_CombinedPolicyMatrix(t *testing.T) {
	for _, operation := range []string{"approval_create", "approval_sync", "approval_consume"} {
		for _, cel := range policyStageOutcomes {
			for _, opa := range policyStageOutcomes {
				t.Run(operation+"/cel "+cel.name+"/opa "+opa.name, func(t *testing.T) {
					f := newApprovalAuthorizerFixture(t, "", operation)
					if operation == "approval_sync" {
						f.req.SubjectToken = ""
					}
					cfg := validTokenExchangeConfig(t)
					cfg.AuthorizationExpression = cel.expression
					evaluator, err := NewCELEvaluator(cfg)
					require.NoError(t, err)
					rev := opa.revision()
					policy, _ := combinedPolicy(t, evaluator, rev)
					service := NewApprovalAuthorizationService(f.validator, f.extraction, policy, slog.New(slog.NewJSONHandler(f.logs, nil)))

					identity, err := service.Authorize(f.ctx, f.req)

					if operation == "approval_consume" {
						require.NoError(t, err, "consume runs no caller-policy stage")
						assert.Zero(t, rev.calls)
						assert.Empty(t, f.records(t))
						return
					}
					decided, engine, faultReason, evaluations := cel.name, "cel", "cel_evaluation_failed", 0
					if cel.name == "allow" {
						decided, engine, faultReason, evaluations = opa.name, "opa", "opa_evaluation_failed", 1
					}
					assert.Equal(t, evaluations, rev.calls)
					if evaluations == 1 {
						assert.Equal(t, "tool_approval", rev.inputs[0]["type"])
						assert.Equal(t, strings.TrimPrefix(operation, "approval_"), rev.inputs[0]["operation"])
					}
					if decided == "allow" {
						require.NoError(t, err)
						assert.Equal(t, "gateway", identity.GatewayClientID)
						assert.Empty(t, f.records(t))
						return
					}
					var authErr *ApprovalAuthorizationError
					require.ErrorAs(t, err, &authErr)
					assert.Equal(t, ApprovalIdentity{}, identity)
					status, code, reason := 401, "unauthorized", "client_policy_denied"
					if decided == "fault" {
						status, code, reason = 503, "service_unavailable", faultReason
					}
					assert.Equal(t, status, authErr.Status)
					assert.Equal(t, code, authErr.Code)
					records := f.records(t)
					require.Len(t, records, 1)
					assert.Equal(t, engine, records[0]["authorization_engine"])
					assert.Equal(t, reason, records[0]["reason"])
					if engine == "opa" {
						assert.Equal(t, "revision-1", records[0]["policy_admission_id"])
					} else {
						assert.NotContains(t, records[0], "policy_admission_id")
					}
				})
			}
		}
	}
}

func TestApprovalPolicyInput_CredentialExclusions(t *testing.T) {
	base, err := url.Parse("https://broker.example.com")
	require.NoError(t, err)
	authorizationNames := []string{"Authorization", "authorization", "AUTHORIZATION", "aUtHoRiZaTiOn"}
	for i, name := range []string{"X-Client-Assertion", "x-client-assertion", "X-CLIENT-ASSERTION", "x-ClIeNt-AsSeRtIoN"} {
		t.Run(name, func(t *testing.T) {
			in := CallerPolicyInput{Type: "tool_approval", Operation: "create", ClientClaims: map[string]any{"sub": "gateway", "trusted": true}, SubjectClaims: map[string]any{"sub": "alice", "groups": []string{"staff"}}, Request: CELRequestContext{GrantType: "approval_create", Principal: "alice", AgentID: id.NewAgentID().String()}, HTTP: policyenvelope.RequestAttributes{Method: "POST", Path: "/api/approvals", Protocol: "HTTP/2.0", ContentType: "application/json", Headers: map[string][]string{name: {"client-assertion-marker"}, authorizationNames[i]: {"Bearer subject-token-marker"}, "X-Policy-Hint": {"retain"}}, Form: map[string][]string{"subject_token": {"json-credential-marker"}, "tool": {"must-not-project-json"}}}}
			out, err := buildPolicyInput(in, base)
			require.NoError(t, err)
			httpFacts := out["attributes"].(map[string]any)["request"].(map[string]any)["http"].(map[string]any)
			assert.Equal(t, map[string]any{"x-policy-hint": "retain"}, httpFacts["headers"])
			assert.Nil(t, out["parsed_body"])
			assert.Equal(t, "tool_approval", out["type"])
			assert.Equal(t, "create", out["operation"])
			projected := out["context"].(map[string]any)
			assert.Equal(t, map[string]any{"client_assertion": in.ClientClaims, "subject_token": in.SubjectClaims, "request": in.Request.ToMap()}, projected)
			raw, err := json.Marshal(map[string]any(out))
			require.NoError(t, err)
			for _, marker := range []string{"client-assertion-marker", "subject-token-marker", "json-credential-marker", "must-not-project-json"} {
				assert.NotContains(t, string(raw), marker)
			}
			assert.Equal(t, []string{"client-assertion-marker"}, in.HTTP.Headers[name], "projection must not mutate transport facts")
		})
	}
}

func TestApprovalAuthorizationRequest_RedactedFormatting(t *testing.T) {
	req := ApprovalAuthorizationRequest{Operation: "approval_create", SubjectToken: "subject-secret-marker", ClientAssertion: "client-secret-marker", HTTP: policyenvelope.RequestAttributes{Headers: map[string][]string{"Authorization": {"header-secret-marker"}}}}
	serialized, err := json.Marshal(req)
	require.NoError(t, err)
	var logs strings.Builder
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("request formatting", "request", req)
	slog.New(slog.NewTextHandler(&logs, nil)).Info("request formatting", "request", &req)
	for _, output := range []string{fmt.Sprint(req), fmt.Sprintf("%+v", req), fmt.Sprintf("%#v", req), string(serialized), logs.String()} {
		for _, marker := range []string{"subject-secret-marker", "client-secret-marker", "header-secret-marker"} {
			assert.NotContains(t, output, marker)
		}
	}
}
