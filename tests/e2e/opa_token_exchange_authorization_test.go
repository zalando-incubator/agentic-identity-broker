package e2e_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("OPA token-exchange authorization", func() {
	var j *OPATokenExchangeHarness
	BeforeEach(func() { j = NewOPATokenExchangeHarness() })

	Context("Story 1", func() {
		// Scenario 1.1 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("exchanges after exactly one allowing decision for an approved application", func(ctx SpecContext) {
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
		It("returns the policy denial, not a consent error, when no grant exists and the policy denies", func(ctx SpecContext) {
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
		It("returns the missing-grant error with consent link when the policy allows", func(ctx SpecContext) {
			Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
			j.bootGovernance(ctx, "approved", false)
			expectOPAMissingGrant(j.Exchange(ctx, j.ExchangeForm()))
			j.expectPolicyCalls(1)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.5 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 1)
		It("returns invalid_target before any policy decision for an unregistered resource", func(ctx SpecContext) {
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
		It("hides agent and grant failures behind deny and releases them on allow", func(ctx SpecContext) {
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
					j.subject, err = helpers.SignTestJWT(map[string]any{"iss": j.upstream.URL(), "sub": fixtures.OPATokenExchangePrincipal, "azp": "550e8400-e29b-41d4-a716-446655440099", "aud": fixtures.OPATokenExchangeAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix()}, j.upstream.GetPrivateKeyPEM())
					Expect(err).NotTo(HaveOccurred())
				}, func() { j.subject = originalSubject }},
				{"grant expired", "User authorization is insufficient. Please re-consent.", "grant_authorization", "grant_expired", 403, true, func() {
					expired := j.now.Add(-time.Hour)
					j.grant.ValidUntil = &expired
					Expect(j.storage.UserGrants().Update(ctx, j.grant)).To(Succeed())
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
					j.agent.PermissionSets = nil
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
		It("evaluates equal context once per path and permits with the Grant Context", func(ctx SpecContext) {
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
		It("returns client_policy_denied decisions without consent URL for present and missing grants", func(ctx SpecContext) {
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
		It("returns the grant denial and consent URL when the policy allows without a grant", func(ctx SpecContext) {
			Expect(j.storage.UserGrants().Delete(ctx, j.grant.ID)).To(Succeed())
			j.bootGovernance(ctx, "approved", false)
			response := j.Evaluate(ctx)
			Expect(response.StatusCode).To(Equal(http.StatusOK))
			Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
			Expect(response.Body).To(Equal(map[string]any{"decision": false, "context": map[string]any{"reason_admin": map[string]any{"code": "grant_missing"}, "reason_user": map[string]any{"consent_url": opaConsentURL()}}}))
			j.expectPolicyCalls(1)
			Expect(j.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 2.4 from specs/20261211-123753-opa-token-exchange/spec.md (User Story 2)
		It("denies evaluation for a policy keyed on the token endpoint path", func(ctx SpecContext) {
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
		It("authorizes approval create and sync with the approval input type", func(ctx SpecContext) {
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
					Expect(data["approval_url"]).To(Equal(fixtures.OPATokenExchangePublicURL + "/approvals/" + data["id"].(string)))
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
					Expect(pair["principal"]).To(Equal(fixtures.OPATokenExchangePrincipal))
					Expect(pair["agent_id"]).To(Equal(fixtures.OPATokenExchangeAgentID))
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

			By("consume authenticates only the human subject even when caller policy denies")
			approved := j.Request(ctx, http.MethodPost, "/api/approvals/"+approvalID+"/approve", "application/json", strings.NewReader(`{"persistence":"once"}`), map[string]string{"X-Remote-User": fixtures.OPATokenExchangePrincipal})
			Expect(approved.StatusCode).To(Equal(http.StatusOK))
			j.admitPolicy("consume-policy-denied", opaOperationPolicy(`false`), nil)
			path := "/api/approvals/" + approvalID + "/consume"
			unauthorized := j.Request(ctx, http.MethodPost, path, "application/json", nil, nil)
			Expect(unauthorized.StatusCode).To(Equal(http.StatusUnauthorized))
			otherSubject, err := helpers.SignTestJWT(map[string]any{"iss": j.upstream.URL(), "sub": "bob@example.com", "azp": fixtures.OPATokenExchangeAgentID, "aud": fixtures.OPATokenExchangeAudience, "iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix()}, j.upstream.GetPrivateKeyPEM())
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
})

func opaConsentURL() string {
	return fixtures.OPATokenExchangePublicURL + "/agents/" + fixtures.OPATokenExchangeAgentID
}

func expectOPAExchangeToken(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
	Expect(response.Body).To(HaveKeyWithValue("access_token", fixtures.OPATokenExchangeOpaqueToken))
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
	Expect(response.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": fixtures.OPATokenExchangeDeniedDescription}))
}

func expectOPAMissingGrant(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusForbidden))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
	Expect(response.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": "User authorization is insufficient. Please re-consent.", "error_uri": opaConsentURL()}))
}

func expectOPAEvaluationDenied(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusOK))
	Expect(response.Header.Get("Content-Type")).To(Equal("application/json"))
	Expect(response.Header.Get("X-Request-ID")).NotTo(BeEmpty())
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Body).To(Equal(map[string]any{"decision": false, "context": map[string]any{"reason_admin": map[string]any{"code": "client_policy_denied"}}}))
}

func opaOperationPolicy(predicate string) string {
	return `package aib.broker.token_exchange
import rego.v1
default result := {"action":"deny"}
result := {"action":"allow"} if { ` + predicate + ` }`
}

func opaApprovalPolicy() string {
	return opaOperationPolicy(`input.type == "approval"
 not input.operation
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
		return result
	}
	return fixtures.OPATokenExchangePolicyContext(claims(j.assertion), claims(j.subject), j.service, j.agent, j.grant, j.set)
}

func (j *OPATokenExchangeHarness) expectedPermitContext(policy map[string]any) map[string]any {
	return map[string]any{"subject": map[string]any{"id": fixtures.OPATokenExchangePrincipal}, "agent": map[string]any{"id": j.agent.ID.String(), "canonical_id": *j.agent.CanonicalID}, "resource": policy["resource"], "grant": policy["grant"], "permission_sets": policy["permission_sets"], "granted_capabilities": policy["granted_capabilities"]}
}
