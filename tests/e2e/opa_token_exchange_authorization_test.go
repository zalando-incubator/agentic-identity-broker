package e2e_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("OPA token-exchange authorization", func() {
	var j *OPATokenExchangeHarness
	BeforeEach(func() { j = NewOPATokenExchangeHarness() })

	Context("Story 1", func() {
		// Scenario 1.1 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("exchanges after exactly one allowing decision for an approved application", example("token-exchange.opa.permit"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "approved", false)
			response := j.Exchange(ctx, j.ExchangeForm())
			expectOPAExchangeToken(response)
			j.expectPolicyCalls(1)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.2 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("returns client_policy_denied without consent link when governance data denies", func(ctx SpecContext) {
			j.bootGovernance(ctx, "blocked", false)
			expectOPAExchangeDenied(j.Exchange(ctx, j.ExchangeForm()))
			j.expectPolicyCalls(1)
			j.expectPolicyDiagnostic()
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.3 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("returns the policy denial, not a consent error, when no grant exists and the policy denies", example("token-exchange.opa.denied"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "blocked", false)
			present := j.Exchange(ctx, j.ExchangeForm())
			expectOPAExchangeDenied(present)
			Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
			missing := j.Exchange(ctx, j.ExchangeForm())
			expectOPAExchangeDenied(missing)
			Expect(missing.Body).To(Equal(present.Body))
			j.expectPolicyCalls(2)
			j.expectPolicyDiagnostic()
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.4 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("returns the missing-grant error with consent link when the policy allows", example("token-exchange.opa.allowed-without-grant"), func(ctx SpecContext) {
			Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
			j.bootGovernance(ctx, "approved", false)
			expectOPAMissingGrant(j.Exchange(ctx, j.ExchangeForm()))
			j.expectPolicyCalls(1)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.5 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("returns invalid_target before any policy decision for an unregistered resource", example("token-exchange.opa.unregistered-resource"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "blocked", false)
			form := j.ExchangeForm()
			form.Set("resource", "https://unregistered.example.com/")
			response := j.Exchange(ctx, form)
			Expect(response.StatusCode).To(Equal(http.StatusBadRequest))
			Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
			Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
			Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
			Expect(response.Body).To(Equal(map[string]any{"error": "invalid_target", "error_description": "token exchange target is invalid or unavailable"}))
			Expect(response.Body).NotTo(HaveKey("error_uri"))
			Expect(response.Body).NotTo(HaveKey("access_token"))
			j.expectPolicyCalls(0)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.6 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("hides agent and grant failures behind deny and releases them on allow", example("token-exchange.opa.held-failures"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "blocked", false)
			originalSubject := j.subject
			originalUntil := j.grant.ValidUntil
			originalEntries := j.grant.GrantedPermissionSets
			originalAgentSets := j.agent.PermissionSets
			variants := []struct {
				name, description, stage, detail string
				status                           int
				consent                          bool
				change, restore                  func()
			}{
				{"agent missing", "internal server error during token exchange", "identity_resolution", "agent_missing", 500, false, func() {
					var err error
					j.subject, err = helpers.SignTestJWT(map[string]any{"iss": j.upstream.URL(), "sub": fixtures.OPACallerPolicyPrincipal, "azp": "550e8400-e29b-41d4-a716-446655440099", "aud": fixtures.OPACallerPolicyAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix()}, j.upstream.GetPrivateKeyPEM())
					Expect(err).NotTo(HaveOccurred())
				}, func() { j.subject = originalSubject }},
				{"grant expired", "User authorization is insufficient. Please re-consent.", "grant_authorization", "grant_expired", 403, true, func() {
					expired := j.now.Add(-time.Hour)
					j.grant.ValidUntil = &expired
					Expect(bootstrap.SetGrantValidUntil(ctx, j.storage, j.grant.ID, expired)).To(Succeed())
				}, func() {
					j.grant.ValidUntil = originalUntil
					Expect(j.storage.UserGrants().Update(ctx, j.grant)).To(Succeed())
				}},
				{"grant coverage absent", "User authorization is insufficient. Please re-consent.", "grant_authorization", "grant_empty", 403, true, func() {
					j.grant.GrantedPermissionSets = nil
					Expect(j.storage.UserGrants().Update(ctx, j.grant)).To(Succeed())
				}, func() {
					j.grant.GrantedPermissionSets = originalEntries
					Expect(j.storage.UserGrants().Update(ctx, j.grant)).To(Succeed())
				}},
				{"permission set no longer declared", "User authorization is insufficient. Please re-consent.", "grant_authorization", "grant_permission_set_undeclared", 403, true, func() {
					replacement := fixtures.OPATokenExchangePermissionSet()
					replacement.ID = id.NewPermissionSetID()
					replacement.CanonicalID = nil
					replacement.Name = "Replacement platform reader"
					Expect(j.storage.PermissionSets().Create(ctx, replacement)).To(Succeed())
					j.agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: replacement.ID, RequirementType: storage.RequirementTypeOptional}}
					Expect(j.storage.Agents().Update(ctx, j.agent)).To(Succeed())
				}, func() {
					j.agent.PermissionSets = originalAgentSets
					Expect(j.storage.Agents().Update(ctx, j.agent)).To(Succeed())
				}},
			}
			for index, variant := range variants {
				By(variant.name)
				j.admitPolicy(fmt.Sprintf("deny-%d", index), `package aib.broker.token_exchange
import rego.v1
result := {"action":"deny"}`, nil)
				variant.change()
				expectOPAExchangeDenied(j.Exchange(ctx, j.ExchangeForm()))
				j.admitPolicy(fmt.Sprintf("allow-%d", index), `package aib.broker.token_exchange
import rego.v1
result := {"action":"allow"}`, nil)
				released := j.Exchange(ctx, j.ExchangeForm())
				Expect(released.StatusCode).To(Equal(variant.status))
				Expect(released.Body["error_description"]).To(Equal(variant.description))
				Expect(released.Body).NotTo(HaveKey("access_token"))
				if variant.consent {
					Expect(released.Body["error_uri"]).To(Equal(opaConsentURL()))
				} else {
					Expect(released.Body).NotTo(HaveKey("error_uri"))
				}
				j.expectDiagnostic(variant.stage, variant.detail)
				variant.restore()
			}
			j.expectPolicyCalls(2 * len(variants))
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})
	})

	Context("Story 2", func() {
		// Scenario 2.1 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("evaluates equal context once per path and permits with the Grant Context", example("token-exchange.opa.policy-input"), example("delegation-lookup.caller-policy.opa-permit"), func(ctx SpecContext) {
			expected := j.expectedPolicyContext()
			policy := `package aib.broker.token_exchange
import rego.v1
default result := {"action":"deny"}
result := {"action":"allow"} if { input.type == "token_exchange"; input.context == data.expected.context }
`
			j.bootPolicy(ctx, policy, map[string]any{"expected": map[string]any{"context": expected}})
			expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
			j.expectPolicyCalls(1)
			permit := j.Evaluate(ctx)
			Expect(permit.StatusCode).To(Equal(http.StatusOK))
			Expect(permit.Header.Get("Cache-Control")).To(Equal("private, max-age=60"))
			Expect(permit.Header.Get("X-Request-ID")).NotTo(BeEmpty())
			Expect(permit.Body).To(Equal(map[string]any{"decision": true, "context": j.expectedPermitContext(expected)}))
			Expect(permit.Raw).NotTo(ContainSubstring(j.subject))
			Expect(permit.Raw).NotTo(ContainSubstring(j.assertion))
			Expect(permit.Raw).NotTo(ContainSubstring("labels"))
			j.expectPolicyCalls(2)

			By("bounding freshness by an earlier grant expiry, not a new sixty-second lease")
			until := time.Now().UTC().Add(30 * time.Second)
			j.grant.ValidUntil = &until
			Expect(j.storage.UserGrants().Update(ctx, j.grant)).To(Succeed())
			expected = j.expectedPolicyContext()
			j.admitPolicy("short-grant", policy, map[string]any{"expected": map[string]any{"context": expected}})
			expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
			short := j.Evaluate(ctx)
			Expect(short.StatusCode).To(Equal(http.StatusOK))
			Expect(short.Body).To(Equal(map[string]any{"decision": true, "context": j.expectedPermitContext(expected)}))
			var maxAge int
			_, err := fmt.Sscanf(short.Header.Get("Cache-Control"), "private, max-age=%d", &maxAge)
			Expect(err).NotTo(HaveOccurred())
			Expect(maxAge).To(BeNumerically(">", 0))
			Expect(maxAge).To(BeNumerically("<=", 30))
			j.expectPolicyCalls(4)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 2.2 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("returns client_policy_denied decisions without consent URL for present and missing grants", example("delegation-lookup.caller-policy.opa-denied"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "blocked", false)
			for _, missing := range []bool{false, true} {
				if missing {
					Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
				}
				expectOPAExchangeDenied(j.Exchange(ctx, j.ExchangeForm()))
				expectOPAEvaluationDenied(j.Evaluate(ctx))
			}
			j.expectPolicyCalls(4)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 2.3 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("returns the grant denial and consent URL when the policy allows without a grant", example("delegation-lookup.caller-policy.opa-allowed-without-grant"), func(ctx SpecContext) {
			Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
			j.bootGovernance(ctx, "approved", false)
			response := j.Evaluate(ctx)
			Expect(response.StatusCode).To(Equal(http.StatusOK))
			Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
			Expect(response.Body).To(Equal(map[string]any{"decision": false, "context": map[string]any{"subject_category": "human", "reason_admin": map[string]any{"code": "grant_missing"}, "reason_user": map[string]any{"consent_url": opaConsentURL()}}}))
			j.expectPolicyCalls(1)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 2.4 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("denies evaluation for a policy keyed on the token endpoint path", example("delegation-lookup.caller-policy.operation"), func(ctx SpecContext) {
			j.bootPolicy(ctx, opaOperationPolicy(`input.parsed_path == ["oauth2", "token"]`), nil)
			predicates := []string{`input.parsed_path == ["oauth2", "token"]`, `input.operation == "exchange"`, `input.operation == "evaluation"`}
			for index, predicate := range predicates {
				j.admitPolicy(fmt.Sprintf("operation-%d", index), opaOperationPolicy(predicate), nil)
				exchange, evaluation := j.Exchange(ctx, j.ExchangeForm()), j.Evaluate(ctx)
				if index < 2 {
					expectOPAExchangeToken(exchange)
					expectOPAEvaluationDenied(evaluation)
				} else {
					expectOPAExchangeDenied(exchange)
					Expect(evaluation.StatusCode).To(Equal(http.StatusOK))
					Expect(evaluation.Body["decision"]).To(BeTrue())
				}
			}
			for index, operation := range []string{"exchange", "evaluation"} {
				policy := fmt.Sprintf(`package aib.broker.token_exchange
import rego.v1
result := {"action":"allow"} if { input.operation == %q }
result := {"action":"approval_required"} if { input.operation != %q }`, operation, operation)
				j.admitPolicy(fmt.Sprintf("fault-%d", index), policy, nil)
				exchange, evaluation := j.Exchange(ctx, j.ExchangeForm()), j.Evaluate(ctx)
				if operation == "exchange" {
					expectOPAExchangeToken(exchange)
					Expect(evaluation.StatusCode).To(Equal(http.StatusServiceUnavailable))
					Expect(evaluation.Header.Get("Cache-Control")).To(Equal("no-store"))
					Expect(evaluation.Body).To(Equal(map[string]any{"error": "server_error", "message": "access evaluation failed"}))
				} else {
					Expect(evaluation.Body["decision"]).To(BeTrue())
					Expect(exchange.StatusCode).To(Equal(http.StatusInternalServerError))
					Expect(exchange.Body["error"]).To(Equal("server_error"))
					Expect(exchange.Body).NotTo(HaveKey("access_token"))
				}
			}
			j.expectPolicyCalls(10)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 2.5 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("authorizes approval create and sync with the approval input type", example("tool-approvals.caller-policy.opa"), func(ctx SpecContext) {
			j.bootPolicy(ctx, opaApprovalPolicy(), nil)
			var approvalID, etag string
			var snapshot map[string]any
			for index, step := range j.ApprovalJourney() {
				By(step.Name)
				if index == 4 {
					j.admitPolicy("approval-denied", opaOperationPolicy(`input.type == "token_exchange"`), nil)
				}
				request, err := step.Request(ctx, j.enduser.BaseURL(), etag)
				Expect(err).NotTo(HaveOccurred())
				if request.Method == http.MethodPost {
					Expect(request.Header.Get("Authorization")).To(Equal("Bearer " + j.subject))
					Expect(request.Header.Get("X-Client-Assertion")).To(Equal(j.assertion))
				} else {
					Expect(request.Header.Get("Authorization")).To(Equal("Bearer " + j.assertion))
					Expect(request.Header.Get("X-Client-Assertion")).To(BeEmpty())
				}
				if index == 5 {
					request.Header.Set("X-Long-Poll-Timeout", "30")
				}
				deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
				response, err := j.Do(request.WithContext(deadline))
				cancel()
				Expect(err).NotTo(HaveOccurred(), "denied sync must not enter the 30-second long poll")
				Expect(response.StatusCode).To(Equal(step.StatusCode))
				switch index {
				case 0, 1:
					data := response.Body["data"].(map[string]any)
					Expect(data["status"]).To(Equal("pending"))
					Expect(data["created_at"]).NotTo(BeEmpty())
					Expect(data["approval_url"]).To(Equal(fixtures.OPACallerPolicyPublicURL + "/approvals/" + data["id"].(string)))
					if index == 0 {
						approvalID = data["id"].(string)
						Expect(approvalID).NotTo(BeEmpty())
					} else {
						Expect(data["id"]).To(Equal(approvalID))
					}
				case 2:
					etag = response.Header.Get("ETag")
					Expect(etag).To(MatchRegexp(`^"v[0-9]+"$`))
					snapshot = response.Body
					pairs := response.Body["data"].(map[string]any)["pairs"].([]any)
					Expect(pairs).To(HaveLen(1))
					pair := pairs[0].(map[string]any)
					Expect(pair["principal"]).To(Equal(fixtures.OPACallerPolicyPrincipal))
					Expect(pair["agent_id"]).To(Equal(fixtures.OPACallerPolicyAgentID))
					Expect(pair["granted_permission_sets"]).To(Equal(map[string]any{}))
					approvals := pair["approvals"].([]any)
					Expect(approvals).To(HaveLen(1))
					approval := approvals[0].(map[string]any)
					Expect(approval["id"]).To(Equal(approvalID))
					Expect(approval["tool_name"]).To(Equal("inventory.read"))
					Expect(approval["tool_pattern"]).To(Equal("inventory.read"))
					Expect(approval["params_pattern"]).To(Equal(map[string]any{}))
					Expect(approval["status"]).To(Equal("pending"))
					Expect(approval["consumed"]).To(BeFalse())
					Expect(approval["arguments_hash"]).NotTo(BeEmpty())
				case 3:
					Expect(response.Raw).To(BeEmpty())
					Expect(response.Header.Get("ETag")).To(BeEmpty())
				default:
					Expect(response.Body).To(Equal(map[string]any{"error": "unauthorized", "message": "client assertion not authorized"}))
					Expect(response.Body).NotTo(HaveKey("data"))
					Expect(response.Header.Get("ETag")).To(BeEmpty())
				}
				j.expectPolicyCalls(index + 1)
			}
			By("restoring authorization reveals exactly the prior state")
			j.admitPolicy("approval-restored", opaApprovalPolicy(), nil)
			unchanged := j.SyncApprovals(ctx, "")
			Expect(unchanged.StatusCode).To(Equal(http.StatusOK))
			Expect(unchanged.Body).To(Equal(snapshot))
			Expect(unchanged.Header.Get("ETag")).To(Equal(etag))
			j.expectPolicyCalls(7)

			By("a query the policy cannot be shown is a request error, not a denial")
			malformed := j.Request(ctx, http.MethodGet, "/api/approvals?principal="+url.QueryEscape(fixtures.OPACallerPolicyPrincipal)+"&x=%zz", "", nil, helpers.ApprovalSyncHeaders(j.assertion))
			Expect(malformed.StatusCode).To(Equal(http.StatusBadRequest))
			Expect(malformed.Body).To(Equal(map[string]any{"error": "invalid_request", "message": "malformed query string"}))
			Expect(malformed.Header.Get("ETag")).To(BeEmpty())
			j.expectPolicyCalls(7)

			By("consume authenticates only the human subject even when caller policy denies")
			approved := j.Request(ctx, http.MethodPost, "/api/approvals/"+approvalID+"/approve", "application/json", strings.NewReader(`{"persistence":"once"}`), map[string]string{"X-Remote-User": fixtures.OPACallerPolicyPrincipal})
			Expect(approved.StatusCode).To(Equal(http.StatusOK))
			j.admitPolicy("consume-policy-denied", opaOperationPolicy(`false`), nil)
			path := "/api/approvals/" + approvalID + "/consume"
			unauthorized := j.Request(ctx, http.MethodPost, path, "application/json", nil, nil)
			Expect(unauthorized.StatusCode).To(Equal(http.StatusUnauthorized))
			otherSubject, err := helpers.SignTestJWT(map[string]any{"iss": j.upstream.URL(), "sub": "bob@example.com", "azp": fixtures.OPACallerPolicyAgentID, "aud": fixtures.OPACallerPolicyAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix()}, j.upstream.GetPrivateKeyPEM())
			Expect(err).NotTo(HaveOccurred())
			foreign := j.Request(ctx, http.MethodPost, path, "application/json", nil, helpers.ApprovalSubjectTokenHeaders(otherSubject))
			Expect(foreign.StatusCode).To(Equal(http.StatusForbidden))
			consumed := j.Request(ctx, http.MethodPost, path, "application/json", nil, helpers.ApprovalSubjectTokenHeaders(j.subject))
			Expect(consumed.StatusCode).To(Equal(http.StatusOK))
			Expect(consumed.Body["data"]).To(HaveKeyWithValue("consumed", true))
			Expect(consumed.Body["data"].(map[string]any)["consumed_at"]).NotTo(BeEmpty())
			replayed := j.Request(ctx, http.MethodPost, path, "application/json", nil, helpers.ApprovalSubjectTokenHeaders(j.subject))
			Expect(replayed.StatusCode).To(Equal(http.StatusOK))
			Expect(replayed.Body).To(Equal(consumed.Body))
			j.expectPolicyCalls(7)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})
	})
	Context("Story 3", func() {
		// Scenario 3.1 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 3)
		It("fails with opa_decision_invalid and 503 for every invalid decision variant", example("token-exchange.opa.invalid-decision"), example("delegation-lookup.caller-policy.opa-fault"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "approved", false)
			variants := []struct{ name, rule string }{
				{"undefined", `result := {"action":"allow"} if { input.type == "never" }`},
				{"null", `result := null`}, {"boolean", `result := true`},
				{"number", `result := 1`}, {"string", `result := "allow"`},
				{"array", `result := [{"action":"allow"}]`},
				{"multiple values", `result contains {"action":"allow"}
result contains {"action":"deny"}`},
				{"missing action", `result := {}`},
				{"null action", `result := {"action":null}`},
				{"numeric action", `result := {"action":1}`},
				{"boolean action", `result := {"action":true}`},
				{"array action", `result := {"action":["allow"]}`},
				{"object action", `result := {"action":{"allow":true}}`},
				{"empty action", `result := {"action":""}`},
				{"unknown action", `result := {"action":"unknown"}`},
				{"wrong case", `result := {"action":"Allow"}`},
				{"whitespace action", `result := {"action":"allow "}`},
				{"approval unsupported", `result := {"action":"approval_required"}`},
			}
			for index, variant := range variants {
				By(variant.name)
				j.admitPolicy(fmt.Sprintf("invalid-%d", index), opaResultPolicy(variant.rule), nil)
				expectOPAPolicyFault(j.Exchange(ctx, j.ExchangeForm()), false)
				j.expectDiagnostic("client_authorization", "opa_decision_invalid")
				expectOPAPolicyFault(j.Evaluate(ctx), true)
				j.expectEvaluationDiagnostic("opa_decision_invalid")
				j.expectPolicyCalls(2 * (index + 1))
				j.expectEvaluationActions("invalid", "opa_decision_invalid")
				j.expectNoProviderWork()
			}
		})

		// Scenario 3.2 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 3)
		It("fails with opa_evaluation_failed and 503 for errors and timeouts without fallback", example("token-exchange.opa.evaluation-failed"), func(ctx SpecContext) {
			j.bootPolicyWithTimeout(ctx, opaResultPolicy(`result := {"action":"allow"}`), nil, 10*time.Millisecond)
			for index, variant := range []struct{ name, rule string }{
				{"strict builtin error", `result := {"action":"allow"} if { to_number(input.context.client_assertion.sub) > 0 }`},
				{"deadline", opaSlowRule},
			} {
				By(variant.name)
				j.admitPolicy(fmt.Sprintf("evaluation-failed-%d", index), opaResultPolicy(variant.rule), nil)
				started := time.Now()
				expectOPAPolicyFault(j.Exchange(ctx, j.ExchangeForm()), false)
				j.expectDiagnostic("client_authorization", "opa_evaluation_failed")
				expectOPAPolicyFault(j.Evaluate(ctx), true)
				j.expectEvaluationDiagnostic("opa_evaluation_failed")
				Expect(time.Since(started)).To(BeNumerically("<", 3*time.Second))
				j.expectPolicyCalls(2 * (index + 1))
				j.expectEvaluationActions("error", "opa_evaluation_failed")
				j.expectNoProviderWork()
			}
		})

		// Scenario 3.3 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 3)
		It("ends a canceled evaluation without token, permit or fallback", func(ctx SpecContext) {
			j.bootPolicyWithTimeout(ctx, opaResultPolicy(opaSlowRule), nil, 5*time.Second)
			for index, evaluation := range []bool{false, true} {
				signal := bootstrap.NewSpanStartSignal("tokenexchange.token_exchange.opa_evaluate")
				j.tracer.RegisterSpanProcessor(signal)
				requestContext, cancel := context.WithCancel(ctx)
				DeferCleanup(cancel)
				path, contentType, body := "/oauth2/token", "application/x-www-form-urlencoded", j.ExchangeForm().Encode()
				if evaluation {
					path, contentType = "/access/v1/evaluation", "application/json"
					body = string(helpers.AuthZENEvaluationBody(j.subject, fixtures.OPACallerPolicyResource, nil))
				}
				request, err := http.NewRequestWithContext(requestContext, http.MethodPost, j.enduser.BaseURL()+path, strings.NewReader(body))
				Expect(err).NotTo(HaveOccurred())
				request.Header.Set("Content-Type", contentType)
				request.Header.Set("Authorization", "Bearer "+j.assertion)
				traceID := fmt.Sprintf("4bf92f3577b34da6a3ce929d0e0e473%d", index)
				request.Header.Set("traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
				done := make(chan error, 1)
				go func() {
					response, requestErr := j.client.Do(request)
					if response != nil {
						_ = response.Body.Close()
					}
					done <- requestErr
				}()
				Eventually(signal.Started, 3*time.Second).Should(BeClosed())
				cancel()
				Eventually(done, 3*time.Second).Should(Receive(MatchError(context.Canceled)))
				Eventually(func() bool {
					for _, span := range j.telemetry.Spans.Ended() {
						if span.Name() == "tokenexchange.token_exchange.opa_evaluate" && span.SpanContext().TraceID().String() == traceID {
							Expect(spanAttribute(span, "token_exchange.authorization.action")).To(Equal("canceled"))
							Expect(span.Status().Code).NotTo(Equal(codes.Error))
							return true
						}
					}
					return false
				}, 3*time.Second).Should(BeTrue())
				Eventually(func() bool {
					for _, span := range j.telemetry.Spans.Ended() {
						if span.SpanKind() == trace.SpanKindServer && span.SpanContext().TraceID().String() == traceID {
							return true
						}
					}
					return false
				}, 3*time.Second).Should(BeTrue())
				j.expectPolicyCalls(index + 1)
				j.expectNoProviderWork()
			}
			Expect(j.policyEvents("token_exchange.token.exchanged")).To(BeEmpty())
			Expect(j.policyEvents("tokenexchange.access_evaluation.permitted")).To(BeEmpty())
		})

		// Scenario 3.4 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 3)
		It("ignores extra decision members and never exports them", example("token-exchange.opa.extra-members"), func(ctx SpecContext) {
			j.bootPolicy(ctx, opaResultPolicy(`result := {"action":"allow","reasons":["synthetic-private-value"],"nested":{"credential":"synthetic-private-value"}}`), nil)
			response := j.Exchange(ctx, j.ExchangeForm())
			expectOPAExchangeToken(response)
			Expect(response.Raw).NotTo(ContainSubstring("synthetic-private-value"))
			Expect(response.Body).NotTo(HaveKey("reasons"))
			permit := j.Evaluate(ctx)
			Expect(permit.StatusCode).To(Equal(http.StatusOK))
			Expect(permit.Body).To(Equal(map[string]any{"decision": true, "context": j.expectedPermitContext(j.expectedPolicyContext())}))
			Expect(permit.Raw).NotTo(ContainSubstring("synthetic-private-value"))
			Expect(j.telemetry.SentinelLeaks([]string{"synthetic-private-value", `"reasons"`})).To(BeEmpty())
			j.expectPolicyCalls(2)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})
	})

	Context("Story 4", func() {
		// Scenario 4.1 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("keeps token-exchange and impersonation engines independent", example("token-exchange.opa.own-engine"), example("configuration.policy.independent-engines"), func(ctx SpecContext) {
			impersonationBundles := helpers.NewOPABundleServer()
			DeferCleanup(impersonationBundles.Close)
			Expect(impersonationBundles.Publish("impersonation", helpers.OPABundle{Revision: "imp-1", Modules: map[string]string{"impersonation.rego": `package independent.impersonation
import rego.v1
result := {"action":"allow"} if { data.owner == "impersonation"; input.type == "impersonation" }`}, Data: map[string]any{"owner": "impersonation"}})).To(Succeed())
			Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: "tx-1", Modules: map[string]string{"policy.rego": opaOperationPolicy(`data.owner == "token-exchange"`)}, Data: map[string]any{"owner": "token-exchange"}})).To(Succeed())
			config, err := j.Config(j.ManagedAuthorization(10*time.Second, time.Second), "")
			Expect(err).NotTo(HaveOccurred())
			form := j.configureIndependentImpersonation(config, impersonationBundles)
			Expect(j.Start(config)).To(Succeed())
			Expect(j.AwaitStartup(ctx)).To(Succeed())
			Expect(helpers.ProvisionSigningKey(j.admin.BaseURL())).To(Succeed())
			Expect(j.probePolicyHealth("/ready")).To(Equal(http.StatusOK))
			j.subject = j.expectIndependentImpersonation(ctx, form)
			expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
			before := len(j.policyEvents(revisionAdmittedEvent))
			j.admitPolicy("tx-2", opaOperationPolicy(`data.owner == "impersonation"`), map[string]any{"owner": "token-exchange"})
			expectOPAExchangeDenied(j.Exchange(ctx, j.ExchangeForm()))
			j.expectIndependentImpersonation(ctx, form)
			Expect(j.policyEvents(revisionAdmittedEvent)).To(HaveLen(before))
			Expect(j.policyEvents("token_exchange.policy.revision_admitted")).To(ContainElement(HaveKeyWithValue("policy_label", "token-exchange=tx-2")))
			Expect(j.policyEvents(revisionAdmittedEvent)).To(ContainElement(HaveKeyWithValue("policy_label", "impersonation=imp-1")))
			Expect(impersonationBundles.Requests("impersonation")).To(BeNumerically(">", 0))
			Expect(impersonationBundles.Requests(opaTokenExchangeBundle)).To(BeZero())
			Expect(j.bundles.Requests("impersonation")).To(BeZero())
			j.expectPolicyCalls(2)
		})

		// Scenario 4.2 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("rejects a candidate without the exact decision rule and keeps the previous revision", example("token-exchange.opa.candidate-rejected"), func(ctx SpecContext) {
			j.bootGovernance(ctx, "approved", false)
			expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
			for index, candidate := range []struct {
				name, policy string
				data         map[string]any
			}{
				{"data only", `package other
import rego.v1
result := {"action":"deny"}`, map[string]any{"aib": map[string]any{"broker": map[string]any{"token_exchange": map[string]any{"result": map[string]any{"action": "deny"}}}}}},
				// Clear SDK data before activating a rule at the same path; broker admission retains the original revision.
				{"absent", `package other
import rego.v1
result := {"action":"deny"}`, nil},
				{"nested only", `package aib.broker.token_exchange.result
import rego.v1
action := "deny"`, nil},
			} {
				By(candidate.name)
				revision := fmt.Sprintf("missing-rule-%d", index)
				Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: revision, Modules: map[string]string{"policy.rego": candidate.policy}, Data: candidate.data})).To(Succeed())
				j.AwaitEvent("token_exchange.policy.revision_rejected", "token-exchange="+revision, 0, 15*time.Second)
				Expect(j.policyEvents("token_exchange.policy.revision_rejected")).To(ContainElement(And(HaveKeyWithValue("policy_label", "token-exchange="+revision), HaveKeyWithValue("reason", "decision_absent"))))
				expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
				permit := j.Evaluate(ctx)
				Expect(permit.StatusCode).To(Equal(http.StatusOK))
				Expect(permit.Body["decision"]).To(BeTrue())
				j.expectExchangeRevision("token-exchange=initial")
				Expect(j.probePolicyHealth("/ready")).To(Equal(http.StatusOK))
			}
			By("retaining the revision through a download failure as well")
			j.bundles.SetFailing(true)
			j.AwaitEvent("token_exchange.policy.bundle_download_failed", "", 0, 15*time.Second)
			expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
			j.expectExchangeRevision("token-exchange=initial")
			j.bundles.SetFailing(false)
			j.admitPolicy("valid-denial", opaOperationPolicy(`false`), nil)
			expectOPAExchangeDenied(j.Exchange(ctx, j.ExchangeForm()))
			j.expectPolicyCalls(9)
		})

		// Scenario 4.3 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("serves liveness and withholds readiness until admission, failing after startup_timeout", func(ctx SpecContext) {
			for _, stalledEngine := range []string{"token-exchange", "impersonation"} {
				By("waiting for " + stalledEngine + " independently")
				for _, releaseBeforeTimeout := range []bool{true, false} {
					candidate := NewOPATokenExchangeHarness()
					candidate.Publish("ready", "approved", false)
					impersonationBundles := helpers.NewOPABundleServer()
					DeferCleanup(impersonationBundles.Close)
					Expect(impersonationBundles.Publish("impersonation", helpers.OPABundle{Revision: "ready", Modules: map[string]string{"policy.rego": `package independent.impersonation
import rego.v1
result := {"action":"allow"}`}})).To(Succeed())
					gate := make(chan struct{})
					release := sync.OnceFunc(func() { close(gate) })
					DeferCleanup(release)
					stalled := candidate.bundles
					if stalledEngine == "impersonation" {
						stalled = impersonationBundles
					}
					stalled.SetGate(gate)
					config, err := candidate.Config(candidate.ManagedAuthorization(2*time.Second, time.Second), "")
					Expect(err).NotTo(HaveOccurred())
					form := candidate.configureIndependentImpersonation(config, impersonationBundles)
					config.OAuth2AuthServer.Impersonation.OPA.StartupTimeout = 2 * time.Second
					Expect(candidate.Start(config)).To(Succeed())
					startupDone := make(chan error, 1)
					go func() { startupDone <- candidate.AwaitStartup(ctx) }()
					Eventually(stalled.TotalRequests, time.Second).Should(BeNumerically(">", 0))
					Expect(candidate.probePolicyHealth("/health")).To(Equal(http.StatusOK))
					Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusServiceUnavailable))
					if releaseBeforeTimeout {
						release()
						Eventually(startupDone, 5*time.Second).Should(Receive(Succeed()))
						Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusOK))
						Expect(helpers.ProvisionSigningKey(candidate.admin.BaseURL())).To(Succeed())
						candidate.subject = candidate.expectIndependentImpersonation(ctx, form)
						expectOPAExchangeToken(candidate.Exchange(ctx, candidate.ExchangeForm()))
					} else {
						var startupErr error
						Eventually(startupDone, 5*time.Second).Should(Receive(&startupErr))
						Expect(startupErr).To(HaveOccurred())
						key := "token_exchange.authorization.opa.startup_timeout"
						if stalledEngine == "impersonation" {
							key = "oauth2_authorization_server.impersonation.opa.startup_timeout"
						}
						Expect(startupErr.Error()).To(ContainSubstring(key))
						Expect(candidate.probePolicyHealth("/health")).To(Equal(http.StatusOK))
						Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusServiceUnavailable))
						candidate.expectPolicyCalls(0)
						release()
					}
				}
			}
		})

		// Scenario 4.4 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("fails startup naming the key for invalid engine configuration", example("configuration.policy.engine-settings"), func(ctx SpecContext) {
			const marker = "SYNTHETIC-CONFIG-CONTENT"
			variants := []struct {
				name, key string
				change    func(map[string]any)
			}{
				{"no source", "opa.policy", func(a map[string]any) { a["opa"].(map[string]any)["policy"] = map[string]any{} }},
				{"both sources", "opa.policy", func(a map[string]any) { a["opa"].(map[string]any)["policy"].(map[string]any)["path"] = j.dir }},
				{"CEL expression with OPA", "cel", func(a map[string]any) { a["cel"] = map[string]any{"expression": `"` + marker + `" == ""`} }},
				{"CEL timeout with OPA", "cel", func(a map[string]any) { a["cel"] = map[string]any{"evaluation_timeout": "100ms"} }},
				{"OPA with CEL", "opa", func(a map[string]any) { a["type"] = "cel" }},
				{"OPA with default CEL", "opa", func(a map[string]any) { delete(a, "type") }},
				{"unknown engine", "type", func(a map[string]any) { a["type"] = marker }},
				{"relative managed path", "opa.policy.config_file", func(a map[string]any) { a["opa"].(map[string]any)["policy"] = map[string]any{"config_file": marker} }},
				{"relative local path", "opa.policy.path", func(a map[string]any) { a["opa"].(map[string]any)["policy"] = map[string]any{"path": marker} }},
				{"unknown OPA key", "opa.unknown", func(a map[string]any) { a["opa"].(map[string]any)["unknown"] = marker }},
				{"unknown policy key", "opa.policy.unknown", func(a map[string]any) { a["opa"].(map[string]any)["policy"].(map[string]any)["unknown"] = marker }},
			}
			for _, key := range []string{"policy_url", "policy_path"} {
				for _, value := range []string{"", marker} {
					variants = append(variants, struct {
						name, key string
						change    func(map[string]any)
					}{"legacy " + key, "opa." + key, func(a map[string]any) { a["opa"].(map[string]any)[key] = value }})
				}
			}
			for _, key := range []string{"package", "decision"} {
				values := []string{"data.aib.broker", "bad-name", "a..b", "1invalid"}
				if key == "decision" {
					values = []string{"result.nested", "bad-name", "1invalid"}
				}
				for _, value := range values {
					variants = append(variants, struct {
						name, key string
						change    func(map[string]any)
					}{key + " " + value, "opa." + key, func(a map[string]any) { a["opa"].(map[string]any)[key] = value }})
				}
			}
			for _, duration := range []struct {
				key    string
				values []string
			}{
				{"startup_timeout", []string{"-1ns", "999999999ns", "300000000001ns", "not-a-duration"}},
				{"evaluation_timeout", []string{"-1ns", "9999999ns", "5000000001ns", "not-a-duration"}},
			} {
				for _, value := range duration.values {
					variants = append(variants, struct {
						name, key string
						change    func(map[string]any)
					}{duration.key + " " + value, "opa." + duration.key, func(a map[string]any) { a["opa"].(map[string]any)[duration.key] = value }})
				}
			}
			for _, variant := range variants {
				By(variant.name)
				authorization := j.ManagedAuthorization(time.Second, time.Second)
				variant.change(authorization)
				config, err := j.Config(authorization, "")
				if err == nil {
					err = j.Start(config)
				}
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("token_exchange.authorization." + variant.key))
				Expect(err.Error()).NotTo(ContainSubstring(marker))
				Expect(j.telemetry.SentinelLeaks([]string{marker})).To(BeEmpty())
			}
			j.expectPolicyCalls(0)
			Expect(j.bundles.TotalRequests()).To(BeZero())
		})

		// Scenario 4.5 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("rejects restricted-bootstrap violations, escaping files and prohibited built-ins", func(ctx SpecContext) {
			const marker = "SYNTHETIC-BOOTSTRAP-CONTENT"
			outside, err := os.MkdirTemp("", "opa-containment-")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { Expect(os.RemoveAll(outside)).To(Succeed()) })
			Expect(os.WriteFile(filepath.Join(outside, "token"), []byte(marker), 0o600)).To(Succeed())
			Expect(os.Symlink(filepath.Join(outside, "token"), filepath.Join(j.dir, "escaping-token"))).To(Succeed())
			for _, variant := range []struct{ name, document, key string }{
				{"decision logs", "decision_logs:\n  console: true\n", "decision_logs"},
				{"discovery", "discovery:\n  resource: " + marker + "\n", "discovery"},
				{"status", "status:\n  console: true\n", "status"},
				{"unknown plugin", "plugins:\n  arbitrary:\n    value: " + marker + "\n", "plugins"},
				{"native token file", "services:\n  governance:\n    url: " + j.bundles.URL() + "\n    credentials:\n      bearer:\n        token_path: " + filepath.Join(outside, "token") + "\n", "token_path"},
				{"parent escape", "plugins:\n  aib_bearer_token_file:\n    path: ../" + filepath.Base(outside) + "/token\n", "plugins.aib_bearer_token_file.path: path_not_absolute"},
				{"symlink escape", "plugins:\n  aib_bearer_token_file:\n    path: " + filepath.Join(j.dir, "escaping-token") + "\n", "plugins.aib_bearer_token_file.path: escaping_link"},
			} {
				By(variant.name)
				authorization := j.ManagedAuthorization(time.Second, time.Second)
				document := "bundles:\n  token-exchange:\n    service: governance\n    resource: " + j.bundles.Resource(opaTokenExchangeBundle) + "\n"
				if !strings.HasPrefix(variant.document, "services:") {
					document += "services:\n  governance:\n    url: " + j.bundles.URL() + "\n"
					if strings.Contains(variant.document, "aib_bearer_token_file:") {
						document += "    credentials:\n      plugin: aib_bearer_token_file\n"
					}
				}
				document += variant.document
				authorization["opa"].(map[string]any)["policy"] = map[string]any{"config_file": j.WriteFile("restricted.yaml", document)}
				config, configErr := j.Config(authorization, "")
				if configErr == nil {
					configErr = j.Start(config)
				}
				Expect(configErr).To(HaveOccurred())
				Expect(configErr.Error()).To(ContainSubstring(variant.key))
				Expect(configErr.Error()).NotTo(ContainSubstring(marker))
				Expect(j.telemetry.SentinelLeaks([]string{marker})).To(BeEmpty())
			}
			recorder := helpers.NewRequestRecorder()
			DeferCleanup(recorder.Close)
			for index, expression := range []string{
				`http.send({"method":"GET","url":data.destination})`,
				`opa.runtime()`, `uuid.rfc4122("")`, `rand.intn("seed", 10)`, `net.lookup_ip_addr("localhost")`,
			} {
				By("rejecting " + expression + " initially and as an update")
				candidate := NewOPATokenExchangeHarness()
				policy := opaResultPolicy(`result := {"action":"allow"} if { value := ` + expression + `; value != null }`)
				data := map[string]any{"destination": recorder.URL()}
				Expect(candidate.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: "unsafe", Data: data, Modules: map[string]string{"policy.rego": policy}})).To(Succeed())
				config, configErr := candidate.Config(candidate.ManagedAuthorization(time.Second, time.Second), "")
				Expect(configErr).NotTo(HaveOccurred())
				startupErr := candidate.Start(config)
				if startupErr == nil {
					startupErr = candidate.AwaitStartup(ctx)
				}
				Expect(startupErr).To(HaveOccurred())
				Expect(startupErr.Error()).To(ContainSubstring("prohibited_builtin"))
				if candidate.enduser != nil {
					Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusServiceUnavailable))
				}
				if index == 0 {
					j.bootGovernance(ctx, "approved", false)
				}
				revision := fmt.Sprintf("unsafe-%d", index)
				Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: revision, Data: data, Modules: map[string]string{"policy.rego": policy}})).To(Succeed())
				j.AwaitEvent("token_exchange.policy.revision_rejected", "token-exchange="+revision, 0, 15*time.Second)
				Expect(j.policyEvents("token_exchange.policy.revision_rejected")).To(ContainElement(And(HaveKeyWithValue("policy_label", "token-exchange="+revision), HaveKeyWithValue("reason", "prohibited_builtin"))))
				expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
				j.expectExchangeRevision("token-exchange=initial")
				Expect(recorder.Count()).To(BeZero())
			}
		})

		// Scenario 4.6 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("admits a local bundle at startup and ignores later edits until restart", example("token-exchange.opa.local-bundle"), func(ctx SpecContext) {
			local := filepath.Join(j.dir, "local")
			j.WriteFile("local/policy.rego", opaOperationPolicy(`data.owner == "local"`))
			j.WriteFile("local/data.json", `{"owner":"local"}`)
			config, err := j.Config(j.LocalAuthorization(local, time.Second), "")
			Expect(err).NotTo(HaveOccurred())
			Expect(j.Start(config)).To(Succeed())
			Expect(j.AwaitStartup(ctx)).To(Succeed())
			expectOPAExchangeToken(j.Exchange(ctx, j.ExchangeForm()))
			Expect(j.probePolicyHealth("/ready")).To(Equal(http.StatusOK))
			j.WriteFile("local/data.json", `{"owner":"changed"}`)
			j.WriteFile("local/policy.rego", opaOperationPolicy(`false`))
			Consistently(func() int { return j.Exchange(ctx, j.ExchangeForm()).StatusCode }, 1200*time.Millisecond, 100*time.Millisecond).Should(Equal(http.StatusOK))
			By("a new broker build reads the new local revision")
			Expect(j.Start(config)).To(Succeed())
			Expect(j.AwaitStartup(ctx)).To(Succeed())
			expectOPAExchangeDenied(j.Exchange(ctx, j.ExchangeForm()))
			Expect(j.bundles.TotalRequests()).To(BeZero())
			for _, invalid := range []struct{ name, policy string }{
				{"missing decision", "package unrelated\nresult := true"},
				{"compile failure", "package aib.broker.token_exchange\nresult := undefined_function(input)"},
			} {
				By(invalid.name)
				j.WriteFile("local/policy.rego", invalid.policy)
				Expect(j.Start(config)).NotTo(Succeed())
			}
			By("rejecting a local symlink that escapes the bundle root")
			j.WriteFile("outside.rego", opaOperationPolicy(`true`))
			Expect(os.Remove(filepath.Join(local, "policy.rego"))).To(Succeed())
			Expect(os.Symlink(filepath.Join(j.dir, "outside.rego"), filepath.Join(local, "policy.rego"))).To(Succeed())
			Expect(j.Start(config)).NotTo(Succeed())
		})

		// Scenario 4.7 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("keeps CEL-only deployments unchanged with no OPA engine", example("token-exchange.policy.cel-default"), func(ctx SpecContext) {
			for _, explicit := range []bool{false, true} {
				authorization := map[string]any{"cel": map[string]any{"expression": `client_assertion.sub == "system:serviceaccount:gateway:agentgateway"`, "evaluation_timeout": "100ms"}}
				if explicit {
					authorization["type"] = "cel"
				}
				config, err := j.Config(authorization, "")
				Expect(err).NotTo(HaveOccurred())
				Expect(j.Start(config)).To(Succeed())
				Expect(j.AwaitStartup(ctx)).To(Succeed())
				Expect(j.probePolicyHealth("/ready")).To(Equal(http.StatusOK))
				response := j.Exchange(ctx, j.ExchangeForm())
				Expect(response.StatusCode).To(Equal(http.StatusOK), "exchange response: %s", response.Raw)
				expectOPAExchangeToken(response)
				permit := j.Evaluate(ctx)
				Expect(permit.StatusCode).To(Equal(http.StatusOK))
				Expect(permit.Body["decision"]).To(BeTrue())
				original := j.assertion
				j.assertion, err = j.issuer.SignJWT(map[string]any{"iss": fixtures.OPACallerPolicyAssertionIssuer, "sub": "unauthorized-gateway", "aud": fixtures.OPACallerPolicyAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix()})
				Expect(err).NotTo(HaveOccurred())
				denied := j.Exchange(ctx, j.ExchangeForm())
				Expect(denied.StatusCode).To(Equal(http.StatusForbidden))
				Expect(denied.Header.Get("Cache-Control")).To(Equal("no-store"))
				Expect(denied.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": "token exchange is not authorized"}))
				j.assertion = original
				j.expectPolicyCalls(0)
				Expect(j.policyEvents("token_exchange.policy.revision_admitted")).To(BeEmpty())
				Expect(j.bundles.TotalRequests()).To(BeZero())
			}
			Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
			missing := j.Exchange(ctx, j.ExchangeForm())
			Expect(missing.StatusCode).To(Equal(http.StatusForbidden))
			Expect(missing.Header.Get("Cache-Control")).To(Equal("no-store"))
			Expect(missing.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": "User authorization is insufficient. Please re-consent.", "error_uri": opaConsentURL(), "scope": fixtures.OPACallerPolicyPublicURL + "/sessions/company-platform"}))
		})

		// Scenario 4.8 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 4)
		It("excludes credentials and labels from envelope and signals and redacts the input", example("token-exchange.opa.input-envelope"), example("observability-and-audit.policy.input-not-recorded"), func(ctx SpecContext) {
			const agentLabel, serviceLabel, annotation, credential = "synthetic-agent-label", "synthetic-service-label", "SYNTHETIC-ANNOTATION", "SYNTHETIC-CREDENTIAL-MARKER"
			j.agent.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"agent-marker": agentLabel}, map[string]string{"private": annotation})
			j.service.ObjectMetadata = model.RestoreObjectMetadata(map[string]string{"service-marker": serviceLabel}, map[string]string{"private": annotation})
			Expect(j.storage.Agents().Update(ctx, j.agent)).To(Succeed())
			Expect(j.storage.Services().Update(ctx, j.service, nil)).To(Succeed())
			policy := opaOperationPolicy(`object.keys(input) == {"type","operation","version","attributes","parsed_path","parsed_query","parsed_body","truncated_body","context"}
 input.type == "token_exchange"
 input.operation == "exchange"
 input.context == data.expected.context
 input.version == {"ext_authz":"v3","encoding":"protojson"}
 input.truncated_body == false
 input.parsed_path == ["oauth2","token"]
 input.parsed_query == {"operation":["evaluation"]}
 http := input.attributes.request.http
 object.keys(input.attributes) == {"request"}
 object.keys(input.attributes.request) == {"http"}
 object.keys(http) == {"method","path","protocol","headers","host","scheme"}
 http.method == "POST"
 http.host == "broker.example.com"
 http.scheme == "https"
 not http.headers.authorization
 not http.headers["proxy-authorization"]
 not http.headers.cookie
 input.parsed_body == {"grant_type":["urn:ietf:params:oauth:grant-type:token-exchange"],"resource":["https://mcp.platform.example.com/"],"subject_token_type":["urn:ietf:params:oauth:token-type:access_token"],"client_assertion_type":["urn:ietf:params:oauth:client-assertion-type:jwt-bearer"]}`)
			policy += `
result := {"action":"allow"} if {
 object.keys(input) == {"type","operation","version","attributes","parsed_path","parsed_query","parsed_body","truncated_body","context"}
 input.type == "token_exchange"
 input.operation == "evaluation"
 input.context == data.expected.context
 input.parsed_body == null
 input.parsed_path == ["access","v1","evaluation"]
 input.parsed_query == {}
 input.truncated_body == false
 not input.attributes.request.http.headers.authorization
 not input.attributes.request.http.headers["proxy-authorization"]
 not input.attributes.request.http.headers.cookie
}`
			expected := j.expectedPolicyContext()
			expected["agent"].(map[string]any)["labels"] = map[string]any{"agent-marker": agentLabel}
			expected["service"].(map[string]any)["labels"] = map[string]any{"service-marker": serviceLabel}
			j.bootPolicyWithTimeout(ctx, policy, map[string]any{"expected": map[string]any{"context": expected}}, 100*time.Millisecond)
			form := j.ExchangeForm()
			for _, key := range []string{"client_secret", "refresh_token", "code", "code_verifier"} {
				form.Set(key, credential)
			}
			response := j.Request(ctx, http.MethodPost, "/oauth2/token?operation=evaluation", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), map[string]string{"Authorization": "Bearer " + credential, "Proxy-Authorization": "Bearer " + credential, "Cookie": "session=" + credential})
			expectOPAExchangeToken(response)
			permit := j.Request(ctx, http.MethodPost, "/access/v1/evaluation", "application/json", strings.NewReader(string(helpers.AuthZENEvaluationBody(j.subject, fixtures.OPACallerPolicyResource, nil))), map[string]string{"Authorization": "Bearer " + j.assertion, "Proxy-Authorization": "Bearer " + credential, "Cookie": "session=" + credential})
			Expect(permit.StatusCode).To(Equal(http.StatusOK))
			Expect(permit.Body).To(Equal(map[string]any{"decision": true, "context": j.expectedPermitContext(expected)}))
			markers := []string{agentLabel, serviceLabel, "agent-marker", "service-marker", annotation, credential, j.subject, j.assertion, "synthetic-platform-client-secret", "synthetic-private-value"}
			signalMarkers := append(append([]string{}, markers...), fixtures.OPACallerPolicySyntheticProviderValue, j.bundles.URL())
			for _, marker := range markers {
				Expect(response.Raw).NotTo(ContainSubstring(marker))
				Expect(permit.Raw).NotTo(ContainSubstring(marker))
			}
			input := ports.PolicyInput{"context": j.expectedPolicyContext(), "credential": credential}
			for _, value := range []ports.PolicyInput{nil, {}, input} {
				Expect(value.String()).To(Equal("[REDACTED]"))
				Expect(value.GoString()).To(Equal("[REDACTED]"))
				Expect(value.LogValue().String()).To(Equal("[REDACTED]"))
				for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
					Expect(fmt.Sprintf(format, value)).To(Equal("[REDACTED]"))
					Expect(fmt.Sprintf(format, &value)).To(Equal("[REDACTED]"))
				}
			}
			for index, rule := range []string{`result := {"action":"deny","reasons":["synthetic-private-value"]}`, `result := {"action":"approval_required","reasons":["synthetic-private-value"]}`, `result := {"action":"allow"} if { to_number(input.context.client_assertion.sub) > 0 }`, opaSlowRule} {
				j.admitPolicy(fmt.Sprintf("redaction-%d", index), opaResultPolicy(rule), nil)
				fault := j.Exchange(ctx, j.ExchangeForm())
				if index == 0 {
					expectOPAExchangeDenied(fault)
				} else {
					expectOPAPolicyFault(fault, false)
				}
				for _, marker := range markers {
					Expect(fault.Raw).NotTo(ContainSubstring(marker))
				}
			}
			By("not exporting candidate policy/data in rejection signals")
			Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: "redaction-rejected", Data: map[string]any{"private": credential}, Modules: map[string]string{"policy.rego": opaResultPolicy(`result := {"action":"allow"} if { http.send({"method":"GET","url":data.private}) }`)}})).To(Succeed())
			j.AwaitEvent("token_exchange.policy.revision_rejected", "token-exchange=redaction-rejected", 0, 15*time.Second)
			Expect(j.telemetry.SentinelLeaks(signalMarkers)).To(BeEmpty())
			By("not exporting local bundle contents on startup failure")
			failed := NewOPATokenExchangeHarness()
			failed.WriteFile("invalid/policy.rego", opaResultPolicy(`result := missing_function("`+credential+`")`))
			failedConfig, err := failed.Config(failed.LocalAuthorization(filepath.Join(failed.dir, "invalid"), time.Second), "")
			Expect(err).NotTo(HaveOccurred())
			err = failed.Start(failedConfig)
			Expect(err).To(HaveOccurred())
			for _, marker := range markers {
				Expect(err.Error()).NotTo(ContainSubstring(marker))
			}
			Expect(failed.telemetry.SentinelLeaks(markers)).To(BeEmpty())
			j.expectPolicyCalls(6)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})
	})

})

const opaSlowRule = `default result := {"action":"deny"}
result := {"action":"allow"} if {
 some i in numbers.range(1, 50000)
 some k in numbers.range(1, 50000)
 i + k < 0
}`

func opaResultPolicy(rule string) string {
	return "package aib.broker.token_exchange\nimport rego.v1\n" + rule
}

func expectOPAPolicyFault(response *helpers.AuthZENResponse, evaluation bool) {
	GinkgoHelper()
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	if evaluation {
		Expect(response.StatusCode).To(Equal(http.StatusServiceUnavailable))
		Expect(response.Body).To(Equal(map[string]any{"error": "server_error", "message": "access evaluation failed"}))
	} else {
		Expect(response.StatusCode).To(Equal(http.StatusInternalServerError))
		Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
		Expect(response.Body).To(Equal(map[string]any{"error": "server_error", "error_description": "internal server error during token exchange"}))
	}
	Expect(response.Body).NotTo(HaveKey("access_token"))
	Expect(response.Body).NotTo(HaveKey("decision"))
	Expect(response.Body).NotTo(HaveKey("context"))
	Expect(response.Body).NotTo(HaveKey("error_uri"))
}

func (j *OPATokenExchangeHarness) bootPolicyWithTimeout(ctx context.Context, policy string, data map[string]any, timeout time.Duration) {
	Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: "initial", Data: data, Modules: map[string]string{"policy.rego": policy}})).To(Succeed())
	config, err := j.Config(j.ManagedAuthorization(10*time.Second, timeout), "")
	Expect(err).NotTo(HaveOccurred())
	Expect(j.Start(config)).To(Succeed())
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	Expect(j.AwaitStartup(startup)).To(Succeed())
}

func (j *OPATokenExchangeHarness) expectEvaluationActions(action, errorType string) {
	GinkgoHelper()
	count := 0
	for _, span := range j.telemetry.Spans.Ended() {
		if span.Name() != "tokenexchange.token_exchange.opa_evaluate" {
			continue
		}
		count++
		Expect(spanAttribute(span, "token_exchange.authorization.action")).To(Equal(action))
		Expect(spanAttribute(span, "token_exchange.policy.input_type")).To(Equal("token_exchange"))
		Expect(spanAttribute(span, "error.type")).To(Equal(errorType))
		Expect(span.Status().Code).To(Equal(codes.Error))
	}
	Expect(count).To(BeNumerically(">", 0))
}

func (j *OPATokenExchangeHarness) expectEvaluationDiagnostic(detail string) {
	GinkgoHelper()
	records := j.policyEvents("tokenexchange.access_evaluation.failed")
	Expect(records).NotTo(BeEmpty())
	latest := records[len(records)-1]
	Expect(latest).To(HaveKeyWithValue("token_exchange.failure_stage", "client_authorization"))
	Expect(latest).To(HaveKeyWithValue("token_exchange.failure_detail", detail))
}

func (j *OPATokenExchangeHarness) expectNoProviderWork() {
	GinkgoHelper()
	Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
	for _, span := range j.telemetry.Spans.Ended() {
		Expect(span.Name()).NotTo(Equal("tokenexchange.get_valid_access_token"))
	}
}

func (j *OPATokenExchangeHarness) policyEvents(event string) []map[string]any {
	GinkgoHelper()
	records, err := j.telemetry.Logs.Records()
	Expect(err).NotTo(HaveOccurred())
	var matching []map[string]any
	for _, record := range records {
		if record["event"] == event {
			matching = append(matching, record)
		}
	}
	return matching
}

func (j *OPATokenExchangeHarness) expectExchangeRevision(label string) {
	GinkgoHelper()
	records := j.policyEvents("token_exchange.token.exchanged")
	Expect(records).NotTo(BeEmpty())
	Expect(records[len(records)-1]).To(HaveKeyWithValue("policy_label", label))
	Expect(records[len(records)-1]).To(HaveKeyWithValue("authorization_engine", "opa"))
	Expect(records[len(records)-1]["policy_admission_id"]).NotTo(BeEmpty())
}

func (j *OPATokenExchangeHarness) probePolicyHealth(path string) int {
	GinkgoHelper()
	response, err := j.client.Get(j.enduser.BaseURL() + path)
	Expect(err).NotTo(HaveOccurred())
	defer func() { Expect(response.Body.Close()).To(Succeed()) }()
	raw, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(BeElementOf(http.StatusOK, http.StatusServiceUnavailable), "health response: %s", raw)
	var health map[string]any
	Expect(json.Unmarshal(raw, &health)).To(Succeed())
	if response.StatusCode == http.StatusServiceUnavailable {
		Expect(health["status"]).To(Equal("starting"))
	} else {
		Expect(health["status"]).To(Equal("healthy"))
	}
	return response.StatusCode
}

func (j *OPATokenExchangeHarness) configureIndependentImpersonation(config *ports.Config, bundles *helpers.OPABundleServer) url.Values {
	local := fixtures.LocalConfig()
	config.OAuth2AuthServer.Mode = local.OAuth2AuthServer.Mode
	config.OAuth2AuthServer.Proxy = local.OAuth2AuthServer.Proxy
	config.OAuth2AuthServer.Local = local.OAuth2AuthServer.Local
	config.OAuth2AuthServer.Local.TokenClaimsExpression = fmt.Sprintf(`{"aud": %q}`, fixtures.OPACallerPolicyAudience)
	config.TokenExchange.ClaimExtraction.AgentIDExpression = "subject_token.agent_id"
	config.OAuth2AuthServer.Impersonation = &ports.ImpersonationConfig{
		AudiencePrefix: fixtures.ImpersonationAudience,
		OPA:            ports.OPAEngineConfig{Policy: ports.OPAPolicyLocation{ConfigFile: j.WriteYAML("independent-impersonation.yaml", helpers.OPAManagedBootstrap(bundles, "impersonation"))}, StartupTimeout: 10 * time.Second},
		Rules:          []ports.ImpersonationRuleConfig{(fixtures.ImpersonationRuleSpec{Name: "independent", IssuerURI: j.issuer.URL(), JWKSURI: j.issuer.JWKSURL()}).OPA("independent.impersonation", "result", time.Second)},
	}
	j.agent.AllowedScopes = []string{fixtures.OPACallerPolicyScope}
	Expect(j.storage.Agents().Update(context.Background(), j.agent)).To(Succeed())
	sign := func(subject string) string {
		token, err := j.issuer.SignJWT(map[string]any{"iss": j.issuer.URL(), "sub": subject, "aud": fixtures.ImpersonationAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix()})
		Expect(err).NotTo(HaveOccurred())
		return token
	}
	return url.Values{
		"grant_type": {imperGrant}, "audience": {fixtures.ImpersonationAudience + "/" + j.agent.ID.String()}, "scope": {fixtures.OPACallerPolicyScope},
		"client_assertion_type": {imperBearerTyp}, "client_assertion": {sign("gateway-prod")},
		"actor_token_type": {imperJWTType}, "actor_token": {sign("research-runner")},
		"subject_token_type": {imperJWTType}, "subject_token": {sign(fixtures.OPACallerPolicyPrincipal)},
	}
}

func (j *OPATokenExchangeHarness) expectIndependentImpersonation(ctx context.Context, form url.Values) string {
	GinkgoHelper()
	response := j.Exchange(ctx, form)
	Expect(response.StatusCode).To(Equal(http.StatusOK), "body: %v", response.Body)
	Expect(response.Body["token_type"]).To(Equal("Bearer"))
	claims := decodeJWTClaims(response.Body["access_token"].(string))
	Expect(claims["sub"]).To(Equal(fixtures.OPACallerPolicyPrincipal))
	Expect(claims["agent_id"]).To(Equal(j.agent.ID.String()))
	Expect(claims["scope"]).To(Equal(fixtures.OPACallerPolicyScope))
	return response.Body["access_token"].(string)
}

func opaConsentURL() string {
	return fixtures.OPACallerPolicyPublicURL + "/agents/" + fixtures.OPACallerPolicyAgentID
}

func expectOPAExchangeToken(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
	Expect(response.Body).To(HaveKeyWithValue("access_token", fixtures.OPACallerPolicySyntheticProviderValue))
	Expect(response.Body).To(HaveKeyWithValue("token_type", "Bearer"))
	Expect(response.Body).To(HaveKeyWithValue("issued_token_type", "urn:ietf:params:oauth:token-type:access_token"))
	Expect(response.Body["expires_in"]).To(BeNumerically(">", 0))
	Expect(response.Body).NotTo(HaveKey("error"))
}

func expectOPAExchangeDenied(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusForbidden))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
	Expect(response.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": fixtures.OPACallerPolicyDeniedDescription}))
}

func expectOPAMissingGrant(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusForbidden))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
	Expect(response.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": "User authorization is insufficient. Please re-consent.", "error_uri": opaConsentURL(), "scope": fixtures.OPACallerPolicyPublicURL + "/sessions/company-platform"}))
}

func expectOPAEvaluationDenied(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("X-Request-ID")).NotTo(BeEmpty())
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Body).To(Equal(map[string]any{"decision": false, "context": map[string]any{"subject_category": "human", "reason_admin": map[string]any{"code": "client_policy_denied"}}}))
}

func opaOperationPolicy(predicate string) string {
	return `package aib.broker.token_exchange
import rego.v1
default result := {"action":"deny"}
result := {"action":"allow"} if { ` + predicate + ` }`
}

func opaApprovalPolicy() string {
	return opaOperationPolicy(`input.type == "tool_approval"
 input.operation in {"create", "sync"}
 input.context.request.grant_type == concat("", ["approval_", input.operation])
 object.keys(input.context) == {"client_assertion", "subject_token", "request"}
 input.context.client_assertion.sub == "system:serviceaccount:gateway:agentgateway"
 not input.attributes.request.http.headers.authorization
 not input.attributes.request.http.headers["x-client-assertion"]
 input.parsed_body == null
 object.keys(input.context.request) == {"resource", "grant_type", "scope", "principal", "agent_id"}
 input.context.request.resource == ""
 input.context.request.scope == ""
 input.context.request.principal == "alice@example.com"
 approval_credentials`) + `
approval_credentials if {
 input.context.request.grant_type == "approval_create"
 input.context.request.agent_id == "550e8400-e29b-41d4-a716-446655440000"
 input.context.subject_token.sub == "alice@example.com"
}
approval_credentials if {
 input.context.request.grant_type == "approval_sync"
 input.context.request.agent_id == ""
 input.context.subject_token == {}
}`
}

func (j *OPATokenExchangeHarness) bootGovernance(ctx context.Context, status string, approvals bool) {
	j.bootPolicy(ctx, fixtures.OPATokenExchangePolicy(approvals), fixtures.OPATokenExchangeGovernance(status))
}

func (j *OPATokenExchangeHarness) bootPolicy(ctx context.Context, policy string, data map[string]any) {
	Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: "initial", Data: data, Modules: map[string]string{"policy.rego": policy}})).To(Succeed())
	config, err := j.Config(j.ManagedAuthorization(10*time.Second, time.Second), "")
	Expect(err).NotTo(HaveOccurred())
	Expect(j.Start(config)).To(Succeed())
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	Expect(j.AwaitStartup(startup)).To(Succeed())
}

func (j *OPATokenExchangeHarness) admitPolicy(revision, policy string, data map[string]any) {
	Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: revision, Data: data, Modules: map[string]string{"policy.rego": policy}})).To(Succeed())
	j.AwaitEvent("token_exchange.policy.revision_admitted", "token-exchange="+revision, 0, 15*time.Second)
}

func (j *OPATokenExchangeHarness) expectPolicyCalls(count int) {
	GinkgoHelper()
	actual := 0
	for _, span := range j.telemetry.Spans.Ended() {
		if span.Name() == "tokenexchange.token_exchange.opa_evaluate" {
			actual++
		}
	}
	Expect(actual).To(Equal(count), "exactly one OPA decision per admitted request")
}

func (j *OPATokenExchangeHarness) expectPolicyDiagnostic() {
	GinkgoHelper()
	j.expectDiagnostic("client_authorization", "client_policy_denied")
}

func (j *OPATokenExchangeHarness) expectDiagnostic(stage, detail string) {
	GinkgoHelper()
	records, err := j.telemetry.Logs.Records()
	Expect(err).NotTo(HaveOccurred())
	var latest map[string]any
	for _, record := range records {
		if record["event"] == "token_exchange.token.exchange_failed" {
			latest = record
		}
	}
	Expect(latest).To(HaveKeyWithValue("token_exchange.failure_stage", stage))
	Expect(latest).To(HaveKeyWithValue("token_exchange.failure_detail", detail))
}

func (j *OPATokenExchangeHarness) expectedPolicyContext() map[string]any {
	claims := func(token string) map[string]any {
		raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[1])
		Expect(err).NotTo(HaveOccurred())
		var result map[string]any
		Expect(json.Unmarshal(raw, &result)).To(Succeed())
		// The policy projection represents a singleton JWT audience as a string.
		if audience, ok := result["aud"].([]any); ok && len(audience) == 1 {
			result["aud"] = audience[0]
		}
		return result
	}
	expected := fixtures.OPATokenExchangePolicyContext(claims(j.assertion), claims(j.subject), j.service, j.agent, j.grant, j.set)
	expected["service"].(map[string]any)["resource_uri"] = j.service.ProtectedResources[0]
	expected["resource"].(map[string]any)["resource_uri"] = j.service.ProtectedResources[0]
	return expected
}

func (j *OPATokenExchangeHarness) expectedPermitContext(policy map[string]any) map[string]any {
	return map[string]any{"subject_category": "human", "subject": map[string]any{"id": fixtures.OPACallerPolicyPrincipal}, "agent": map[string]any{"id": j.agent.ID.String(), "canonical_id": *j.agent.CanonicalID}, "resource": policy["resource"], "grant": policy["grant"], "permission_sets": policy["permission_sets"], "granted_capabilities": policy["granted_capabilities"]}
}
