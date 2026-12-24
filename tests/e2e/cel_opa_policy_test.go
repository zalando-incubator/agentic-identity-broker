package e2e_test

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

const (
	combinedGatewayCEL  = `client_assertion.sub == "system:serviceaccount:gateway:agentgateway"`
	combinedOtherClient = "system:serviceaccount:sandbox:test-client"
	combinedRuleCEL     = `client_assertion.sub == "gateway-1" && actor_token.sub == "automation-worker"`
	combinedRuleName    = "governed-inventory"
	combinedRuleField   = "oauth2_authorization_server.impersonation.rules[0] (governed-inventory)"
	combinedMissingCEL  = `client_assertion.missing_claim == "value"`
	combinedAllowAll    = `default result := {"action": "allow"}`
)

// combinedSlowCEL needs far more iterations than any evaluation timeout permits.
var combinedSlowCEL = func() string {
	expression := "a0 >= 0"
	for _, variable := range []string{"a0", "a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8"} {
		expression = "[0,1,2,3,4,5,6,7,8,9].all(" + variable + ", " + expression + ")"
	}
	return expression
}()

// Acceptance tests for specs/20261223-080512-cel-opa-policy-type/spec.md.
var _ = Describe("Combined CEL and OPA policy", func() {
	var (
		exchange      *OPATokenExchangeHarness
		impersonation *opaImpersonation
	)

	BeforeEach(func() {
		exchange = NewOPATokenExchangeHarness()
		impersonation = newOPAImpersonation()
	})

	governed := func(expression string) ports.ImpersonationRuleConfig {
		return impersonation.rule(combinedRuleName).CELOPA(expression, opaPackage, "result", 0)
	}
	permissive := func() ports.ImpersonationRuleConfig {
		return impersonation.rule("permissive").CEL("true")
	}

	Context("when token exchange adds OPA to its CEL policy", func() {
		// Scenario 1.1 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 1)
		It("exchanges after both stages allow, with one OPA decision", example("token-exchange.cel-opa.permit"), func(ctx SpecContext) {
			exchange.bootCombinedGovernance(ctx, "approved")
			expectOPAExchangeToken(exchange.Exchange(ctx, exchange.ExchangeForm()))
			exchange.expectPolicyCalls(1)
			exchange.expectExchangeRevision("token-exchange=initial")
			Expect(exchange.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.2 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 1)
		It("returns the CEL denial without an OPA decision or lookups", example("token-exchange.cel-opa.cel-denies"), func(ctx SpecContext) {
			exchange.bootCombined(ctx, combinedGatewayCEL, combinedAllowAll)
			exchange.assertion = exchange.signAssertion(combinedOtherClient)
			registered := exchange.Exchange(ctx, exchange.ExchangeForm())
			expectCELExchangeDenied(registered)

			By("giving the same answer for an unregistered resource")
			form := exchange.ExchangeForm()
			form.Set("resource", "https://unregistered.example.com/")
			unregistered := exchange.Exchange(ctx, form)
			expectCELExchangeDenied(unregistered)
			Expect(unregistered.Raw).To(Equal(registered.Raw))
			exchange.expectPolicyCalls(0)
			Expect(exchange.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.3 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 1)
		It("returns the same OPA denial with and without a grant", example("token-exchange.cel-opa.opa-denies"), func(ctx SpecContext) {
			exchange.bootCombinedGovernance(ctx, "blocked")
			present := exchange.Exchange(ctx, exchange.ExchangeForm())
			expectOPAExchangeDenied(present)
			Expect(exchange.storage.UserGrants().Delete(ctx, exchange.grant.ID)).To(Succeed())
			missing := exchange.Exchange(ctx, exchange.ExchangeForm())
			expectOPAExchangeDenied(missing)
			Expect(missing.Raw).To(Equal(present.Raw))
			exchange.expectPolicyCalls(2)
			exchange.expectPolicyDiagnostic()
		})

		// Scenario 1.4 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 1)
		It("returns the missing-grant error when both stages allow", example("token-exchange.cel-opa.allowed-without-grant"), func(ctx SpecContext) {
			Expect(exchange.storage.UserGrants().Delete(ctx, exchange.grant.ID)).To(Succeed())
			exchange.bootCombinedGovernance(ctx, "approved")
			expectOPAMissingGrant(exchange.Exchange(ctx, exchange.ExchangeForm()))
			exchange.expectPolicyCalls(1)
			Expect(exchange.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 1.5 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 1)
		It("keeps CEL access outcomes with an OPA policy that always allows", example("token-exchange.cel-opa.migration"), func(ctx SpecContext) {
			gateway, other := exchange.assertion, exchange.signAssertion(combinedOtherClient)
			observe := func() []accessOutcome {
				var outcomes []accessOutcome
				for _, assertion := range []string{gateway, other} {
					exchange.assertion = assertion
					unregistered := exchange.ExchangeForm()
					unregistered.Set("resource", "https://unregistered.example.com/")
					outcomes = append(outcomes,
						newAccessOutcome(exchange.Exchange(ctx, exchange.ExchangeForm())),
						newAccessOutcome(exchange.Exchange(ctx, unregistered)),
						newAccessOutcome(exchange.Evaluate(ctx)),
						newAccessOutcome(exchange.SyncApprovals(ctx, "")))
				}
				exchange.assertion = gateway
				return outcomes
			}
			exchange.bootAuthorization(ctx, map[string]any{"type": "cel", "cel": map[string]any{"expression": combinedGatewayCEL}})
			before := observe()
			Expect(before[0].status).To(Equal(http.StatusOK))
			Expect(before[4].status).To(Equal(http.StatusForbidden))
			exchange.expectPolicyCalls(0)

			By("changing only the type and adding the OPA policy")
			exchange.bootCombined(ctx, combinedGatewayCEL, combinedAllowAll)
			Expect(observe()).To(Equal(before))
			exchange.expectPolicyCalls(3)
		})
	})

	Context("when the other caller-policy endpoints use both stages", func() {
		// Scenario 2.1 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 2)
		It("permits the delegation check when both stages allow", example("delegation-lookup.caller-policy.cel-opa-permit"), func(ctx SpecContext) {
			exchange.bootCombinedGovernance(ctx, "approved")
			permit := exchange.Evaluate(ctx)
			Expect(permit.StatusCode).To(Equal(http.StatusOK))
			Expect(permit.Header.Get("Cache-Control")).To(Equal("private, max-age=60"))
			Expect(permit.Body).To(Equal(map[string]any{"decision": true, "context": exchange.expectedPermitContext(exchange.expectedPolicyContext())}))
			exchange.expectPolicyCalls(1)
		})

		// Scenario 2.2 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 2)
		It("returns 403 forbidden for a CEL rejection of the delegation check", example("delegation-lookup.caller-policy.cel-opa-cel-rejects"), func(ctx SpecContext) {
			exchange.bootCombined(ctx, combinedGatewayCEL, combinedAllowAll)
			exchange.assertion = exchange.signAssertion(combinedOtherClient)
			rejected := exchange.Evaluate(ctx)
			Expect(rejected.StatusCode).To(Equal(http.StatusForbidden))
			Expect(rejected.Header.Get("Cache-Control")).To(Equal("no-store"))
			Expect(rejected.Body).To(Equal(map[string]any{"error": "forbidden", "message": "caller is not authorized for access evaluation"}))
			exchange.expectPolicyCalls(0)
		})

		// Scenario 2.3 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 2)
		It("returns the policy denial decision for an OPA denial", example("delegation-lookup.caller-policy.cel-opa-opa-denies"), func(ctx SpecContext) {
			exchange.bootCombinedGovernance(ctx, "blocked")
			expectOPAEvaluationDenied(exchange.Evaluate(ctx))
			Expect(exchange.storage.UserGrants().Delete(ctx, exchange.grant.ID)).To(Succeed())
			expectOPAEvaluationDenied(exchange.Evaluate(ctx))
			exchange.expectPolicyCalls(2)
		})

		// Scenario 2.4 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 2)
		It("applies both stages to approval create and sync", example("tool-approvals.caller-policy.both-stages"), func(ctx SpecContext) {
			gateway, other := exchange.assertion, exchange.signAssertion(combinedOtherClient)
			exchange.bootCombined(ctx, combinedGatewayCEL, `default result := {"action": "deny"}`)

			By("denying in the OPA stage")
			expectApprovalUnauthorized(exchange.CreateApproval(ctx, "denied-by-opa"))
			expectApprovalUnauthorized(exchange.SyncApprovals(ctx, ""))
			exchange.expectPolicyCalls(2)

			By("denying in the CEL stage")
			exchange.admitPolicy("approvals-allowed", opaApprovalPolicy(), nil)
			exchange.assertion = other
			expectApprovalUnauthorized(exchange.CreateApproval(ctx, "denied-by-cel"))
			expectApprovalUnauthorized(exchange.SyncApprovals(ctx, ""))
			exchange.expectPolicyCalls(2)

			By("allowing in both stages, without an approval from the denied requests")
			exchange.assertion = gateway
			empty := exchange.SyncApprovals(ctx, "")
			Expect(empty.StatusCode).To(Equal(http.StatusOK))
			Expect(syncedApprovalIDs(empty)).To(BeEmpty())
			created := exchange.CreateApproval(ctx, "inventory-call-1")
			Expect(created.StatusCode).To(Equal(http.StatusCreated))
			synced := exchange.SyncApprovals(ctx, "")
			Expect(synced.StatusCode).To(Equal(http.StatusOK))
			Expect(syncedApprovalIDs(synced)).To(ConsistOf(created.Body["data"].(map[string]any)["id"]))
			exchange.expectPolicyCalls(5)
		})
	})

	Context("when an impersonation rule uses both engines", func() {
		// Scenario 3.1 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 3)
		It("issues the impersonated token when both stages allow", example("impersonation.cel-opa.both-allow"), func() {
			impersonation.publish(opaBundleName, "r1", impersonation.governanceData(), "governance.rego")
			decisions := impersonation.bootObserved(impersonation.managed(impersonation.config(governed(combinedRuleCEL)), 10*time.Second))
			impersonation.expectHumanToken(impersonation.exchange(impersonation.request(impersonation.agent)))
			Expect(fact("rule_opa_decisions", decisions(combinedRuleName))).To(Equal(1))
			Expect(fact("audit_rule", impersonation.lastAudit()["rule"])).To(Equal(combinedRuleName))
		})

		// Scenario 3.2 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 3)
		It("tries the next rule without an OPA decision when CEL is false", example("impersonation.cel-opa.cel-false"), func() {
			impersonation.publish(opaBundleName, "r1", impersonation.governanceData(), "governance.rego")
			config := impersonation.config(governed(`actor_token.sub == "other-worker"`), permissive())
			decisions := impersonation.bootObserved(impersonation.managed(config, 10*time.Second))
			impersonation.expectHumanToken(impersonation.exchange(impersonation.request(impersonation.agent)))
			Expect(fact("opa_decisions", decisions(""))).To(BeZero())
			Expect(fact("audit_rule", impersonation.lastAudit()["rule"])).To(Equal("permissive"))
		})

		// Scenario 3.3 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 3)
		It("tries the next rule when OPA denies", example("impersonation.cel-opa.opa-deny"), func() {
			impersonation.publish(opaBundleName, "r1", opaFixtureData("data_revoked.json"), "governance.rego")
			decisions := impersonation.bootObserved(impersonation.managed(impersonation.config(governed(combinedRuleCEL), permissive()), 10*time.Second))
			impersonation.expectHumanToken(impersonation.exchange(impersonation.request(impersonation.agent)))
			Expect(fact("rule_opa_decisions", decisions(combinedRuleName))).To(Equal(1))
			Expect(fact("audit_rule", impersonation.lastAudit()["rule"])).To(Equal("permissive"))

			By("denying without another matching rule")
			impersonation.boot(impersonation.managed(impersonation.config(governed(combinedRuleCEL)), 10*time.Second))
			status, body := impersonation.exchange(impersonation.request(impersonation.agent))
			expectOAuthError(status, body, http.StatusForbidden, "access_denied", opaDeniedDescription)
			Expect(body).NotTo(HaveKey("error_uri"))
		})

		// Scenario 3.4 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 3)
		It("fails startup when the CEL predicate lacks a required token reference", example("impersonation.cel-opa.binding-checks"), func() {
			// The policy references every token, which does not satisfy the CEL startup checks.
			impersonation.publish(opaBundleName, "r1", map[string]any{}, "exceptional.rego")
			for _, variant := range []struct {
				name, expression, reference string
				unverified                  bool
				absent                      []string
			}{
				{"unsigned subject", `client_assertion.sub == "gateway-1"`, "subject_token", true, nil},
				{"client assertion without an audience", `actor_token.sub == "automation-worker"`, "client_assertion", false, []string{"client_assertion"}},
				{"actor without an audience", `client_assertion.sub == "gateway-1"`, "actor_token", false, []string{"actor"}},
				{"subject without an audience", `client_assertion.sub == "gateway-1"`, "subject_token", false, []string{"subject"}},
			} {
				By(variant.name)
				rule := impersonation.rule(combinedRuleName)
				rule.UnverifiedSubject, rule.AbsentAudience = variant.unverified, variant.absent
				config := impersonation.config(rule.CELOPA(variant.expression, opaExceptionalPackage, "audienceless", 0))
				err := impersonation.build(impersonation.managed(config, time.Second))
				Expect(err).To(MatchError(And(ContainSubstring(combinedRuleName), ContainSubstring("predicate to reference "+variant.reference))))
				Expect(impersonation.enduser).To(BeNil())
			}
		})

		// Scenario 3.5 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 3)
		It("omits an unverified email that CEL does not bind", example("impersonation.cel-opa.unbound-email"), func() {
			impersonation.publish(opaBundleName, "r1", map[string]any{}, "exceptional.rego")
			rule := impersonation.rule(combinedRuleName)
			rule.UnverifiedSubject = true
			form := impersonation.request(impersonation.agent)
			form.Set("subject_token", unsignedJWT(map[string]any{"sub": opaHuman, "email": "alice@example.com"}))
			for _, variant := range []struct {
				name, expression string
				email            bool
			}{
				{"subject bound without email", `subject_token.sub == "alice@example.com"`, false},
				{"email bound", `subject_token.email == "alice@example.com"`, true},
			} {
				By(variant.name)
				config := impersonation.config(rule.CELOPA(variant.expression, opaExceptionalPackage, "unsigned_subject", 0))
				impersonation.boot(impersonation.managed(config, 10*time.Second))
				claims := impersonation.expectHumanToken(impersonation.exchange(form))
				if variant.email {
					Expect(claims).To(HaveKeyWithValue("email", "alice@example.com"))
				} else {
					Expect(claims).NotTo(HaveKey("email"))
				}
			}
		})

		// Scenario 3.6 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 3)
		It("applies cel, cel+opa and opa rules with one shared engine", example("impersonation.cel-opa.mixed-rules"), func() {
			Expect(impersonation.bundles.Publish(opaBundleName, helpers.OPABundle{Revision: "r1", Data: map[string]any{}, Modules: map[string]string{
				"/policy.rego": "package company.impersonation\nimport rego.v1\ndefault result := {\"action\": \"deny\"}\nresult := {\"action\": \"allow\"} if input.context.client_assertion.sub in {\"combined-client\", \"opa-client\"}",
			}})).To(Succeed())
			config := impersonation.config(
				impersonation.rule("cel-rule").CEL(`client_assertion.sub == "cel-client"`),
				impersonation.rule("combined-rule").CELOPA(`client_assertion.sub == "combined-client"`, opaPackage, "result", 0),
				impersonation.rule("opa-rule").OPA(opaPackage, "result", 0))
			decisions := impersonation.bootObserved(impersonation.managed(config, 10*time.Second))
			var admissions []any
			for index, client := range []string{"cel", "combined", "opa"} {
				form := impersonation.request(impersonation.agent)
				form.Set("client_assertion", impersonation.signed(client+"-client", nil))
				impersonation.expectHumanToken(impersonation.exchange(form))
				audit := impersonation.lastAudit()
				Expect(audit).To(HaveKeyWithValue("rule", client+"-rule"))
				Expect(decisions("")).To(Equal(index))
				admissions = append(admissions, audit["policy_admission_id"])
			}
			Expect(admissions[0]).To(BeNil())
			Expect(admissions[1]).NotTo(BeEmpty())
			Expect(admissions[2]).To(Equal(admissions[1]))
			Expect(impersonation.events(revisionAdmittedEvent)).To(HaveLen(1))
		})
	})

	Context("when a stage cannot decide", func() {
		// Scenario 4.1 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 4)
		It("fails without an OPA decision on a CEL fault", example("delegation-lookup.caller-policy.cel-opa-cel-fault"), example("token-exchange.cel-opa.cel-fault"), example("impersonation.cel-opa.cel-fault"), func(ctx SpecContext) {
			impersonation.publish(opaBundleName, "r1", impersonation.governanceData(), "governance.rego")
			for _, variant := range []struct{ name, expression string }{
				{"runtime error", combinedMissingCEL}, {"timeout", combinedSlowCEL},
			} {
				By(variant.name + " at token exchange")
				authorization := exchange.CombinedAuthorization(variant.expression, time.Second)
				authorization["cel"].(map[string]any)["evaluation_timeout"] = "50ms"
				exchange.publishPolicy("initial", combinedAllowAll)
				exchange.bootAuthorization(ctx, authorization)
				expectOPAPolicyFault(exchange.Exchange(ctx, exchange.ExchangeForm()), false)
				Expect(exchange.latestEvent("token_exchange.token.exchange_failed")).To(HaveKeyWithValue("authorization_engine", "cel"))
				evaluation := exchange.Evaluate(ctx)
				Expect(evaluation.StatusCode).To(Equal(http.StatusInternalServerError))
				Expect(evaluation.Body).To(HaveKeyWithValue("error", "server_error"))
				Expect(evaluation.Body).NotTo(HaveKey("decision"))
				expectApprovalUnavailable(exchange.CreateApproval(ctx, "cel-fault"))
				expectApprovalUnavailable(exchange.SyncApprovals(ctx, ""))
				exchange.expectPolicyCalls(0)

				By(variant.name + " at impersonation, without trying the later rule")
				rule := governed(variant.expression)
				rule.Authorization.CEL.EvaluationTimeout = 50 * time.Millisecond
				decisions := impersonation.bootObserved(impersonation.managed(impersonation.config(rule, permissive()), 10*time.Second))
				status, body := impersonation.exchange(impersonation.request(impersonation.agent))
				expectOAuthError(status, body, http.StatusInternalServerError, "server_error", opaInternalError)
				Expect(decisions("")).To(BeZero())
				Expect(impersonation.lastAudit()).To(And(HaveKeyWithValue("rule", combinedRuleName), HaveKeyWithValue("authorization_engine", "cel"), Not(HaveKey("policy_label"))))
			}
		})

		// Scenario 4.2 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 4)
		It("fails without fallback or fallthrough on an OPA fault", example("delegation-lookup.caller-policy.cel-opa-opa-fault"), example("tool-approvals.caller-policy.fault"), example("token-exchange.cel-opa.opa-fault"), example("impersonation.cel-opa.opa-fault"), func(ctx SpecContext) {
			exchange.publishPolicy("initial", combinedAllowAll)
			exchange.bootAuthorization(ctx, exchange.CombinedAuthorization(combinedGatewayCEL, 100*time.Millisecond))
			for index, variant := range []struct{ name, rule, module string }{
				{"undefined", `result := {"action": "allow"} if input.type == "never"`, "undefined.rego"},
				{"malformed", `result := {"action": "approval_required"}`, "malformed.rego"},
				{"failing", `result := {"action": "allow"} if to_number(input.context.client_assertion.sub) > 0`, "strict_error.rego"},
				{"slow", opaSlowRule, "slow.rego"},
			} {
				By(variant.name + " at token exchange")
				exchange.admitPolicy(variant.name, opaResultPolicy(variant.rule), nil)
				expectOPAPolicyFault(exchange.Exchange(ctx, exchange.ExchangeForm()), false)
				expectOPAPolicyFault(exchange.Evaluate(ctx), true)
				expectApprovalUnavailable(exchange.CreateApproval(ctx, "opa-fault"))
				expectApprovalUnavailable(exchange.SyncApprovals(ctx, ""))
				exchange.expectPolicyCalls(4 * (index + 1))

				By(variant.name + " at impersonation, without trying the later rule")
				impersonation.publish(opaBundleName, variant.name, impersonation.governanceData(), variant.module)
				impersonation.boot(impersonation.managed(impersonation.config(governed(combinedRuleCEL), permissive()), 10*time.Second))
				status, body := impersonation.exchange(impersonation.request(impersonation.agent))
				expectOAuthError(status, body, http.StatusInternalServerError, "server_error", opaInternalError)
				Expect(impersonation.lastAudit()).To(HaveKeyWithValue("rule", combinedRuleName))
			}
			Expect(exchange.upstream.GetTokenRequests()).To(BeEmpty())
		})

		// Scenario 4.3 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 4)
		It("records the last evaluated engine and its revision", example("token-exchange.cel-opa.audit"), example("observability-and-audit.audit.policy-engine"), example("impersonation.cel-opa.audit-engine"), func(ctx SpecContext) {
			const failed, exchanged = "token_exchange.token.exchange_failed", "token_exchange.token.exchanged"
			celOnly := And(HaveKeyWithValue("authorization_engine", "cel"), Not(HaveKey("policy_label")), Not(HaveKey("policy_admission_id")))
			withRevision := func(label string) OmegaMatcher {
				return And(HaveKeyWithValue("authorization_engine", "opa"), HaveKeyWithValue("policy_label", label), HaveKeyWithValue("policy_admission_id", Not(BeEmpty())))
			}
			exchange.bootCombinedGovernance(ctx, "blocked")

			By("token exchange stopped by CEL")
			gateway := exchange.assertion
			exchange.assertion = exchange.signAssertion(combinedOtherClient)
			expectCELExchangeDenied(exchange.Exchange(ctx, exchange.ExchangeForm()))
			Expect(fact("stopped_by_cel", exchange.latestEvent(failed))).To(celOnly)
			exchange.assertion = gateway

			By("token exchange that CEL allowed and that ended before OPA")
			form := exchange.ExchangeForm()
			form.Set("resource", "https://unregistered.example.com/")
			Expect(exchange.Exchange(ctx, form).Body).To(HaveKeyWithValue("error", "invalid_target"))
			Expect(fact("ended_before_opa", exchange.latestEvent(failed))).To(celOnly)

			By("token exchange stopped by OPA")
			expectOPAExchangeDenied(exchange.Exchange(ctx, exchange.ExchangeForm()))
			Expect(fact("stopped_by_opa", exchange.latestEvent(failed))).To(withRevision("token-exchange=initial"))

			By("token exchange that passed both")
			exchange.admitPolicy("approved", combinedGovernancePolicy(), fixtures.OPATokenExchangeGovernance("approved"))
			expectOPAExchangeToken(exchange.Exchange(ctx, exchange.ExchangeForm()))
			Expect(fact("passed_both", exchange.latestEvent(exchanged))).To(withRevision("token-exchange=approved"))

			By("impersonation that passed both, and that each stage stopped")
			impersonation.publish(opaBundleName, "r1", impersonation.governanceData(), "governance.rego")
			impersonation.boot(impersonation.managed(impersonation.config(governed(`client_assertion.sub == "gateway-1"`)), 10*time.Second))
			impersonation.expectHumanToken(impersonation.exchange(impersonation.request(impersonation.agent)))
			Expect(fact("impersonation_passed_both", impersonation.lastAudit())).To(And(HaveKeyWithValue("outcome", "success"), withRevision("impersonation=r1")))
			form = impersonation.request(impersonation.agent)
			form.Set("actor_token", impersonation.signed("other-worker", nil))
			status, body := impersonation.exchange(form)
			expectOAuthError(status, body, http.StatusForbidden, "access_denied", opaDeniedDescription)
			Expect(fact("impersonation_stopped_by_opa", impersonation.lastAudit())).To(And(HaveKeyWithValue("outcome", "access_denied"), withRevision("impersonation=r1")))
			form = impersonation.request(impersonation.agent)
			form.Set("client_assertion", impersonation.signed("gateway-2", nil))
			status, body = impersonation.exchange(form)
			expectOAuthError(status, body, http.StatusForbidden, "access_denied", opaDeniedDescription)
			Expect(fact("impersonation_stopped_by_cel", impersonation.lastAudit())).To(And(HaveKeyWithValue("outcome", "access_denied"), celOnly))

			By("two impersonation rules without a match: CEL rejects the first and OPA denies the second")
			second := impersonation.rule("second").CELOPA(`client_assertion.sub == "gateway-2"`, opaPackage, "result", 0)
			decisions := impersonation.bootObserved(impersonation.managed(impersonation.config(governed(combinedRuleCEL), second), 10*time.Second))
			status, body = impersonation.exchange(form)
			expectOAuthError(status, body, http.StatusForbidden, "access_denied", opaDeniedDescription)
			Expect(fact("impersonation_second_rule_opa_decisions", decisions("second"))).To(Equal(1))
			Expect(fact("impersonation_no_rule_matched", impersonation.lastAudit())).To(And(HaveKeyWithValue("rule", combinedRuleName), celOnly))
		})
	})

	Context("when the broker starts", func() {
		// Each helper requires a startup failure before the broker serves requests.
		expectExchangeRejected := func(authorization map[string]any, matcher OmegaMatcher) {
			GinkgoHelper()
			config, err := exchange.Config(authorization, "")
			if err == nil {
				err = exchange.Start(config)
			}
			Expect(err).To(MatchError(matcher))
			Expect(exchange.enduser).To(BeNil())
		}
		expectRuleRejected := func(rule ports.ImpersonationRuleConfig, engine bool, matcher OmegaMatcher) {
			GinkgoHelper()
			config := impersonation.config(rule)
			if engine {
				config = impersonation.managed(config, time.Second)
			}
			Expect(impersonation.build(config)).To(MatchError(matcher))
			Expect(impersonation.enduser).To(BeNil())
		}

		// Scenario 5.1 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 5)
		It("fails startup for each missing stage setting", example("impersonation.cel-opa.config-incomplete"), example("configuration.policy.incomplete"), func() {
			for _, expression := range []string{"", " \t\n"} {
				authorization := exchange.CombinedAuthorization(expression, time.Second)
				expectExchangeRejected(authorization, ContainSubstring("token_exchange.authorization.cel.expression"))
				expectRuleRejected(governed(expression), true, ContainSubstring(combinedRuleField+": authorization.cel.expression"))
			}
			authorization := exchange.CombinedAuthorization(combinedGatewayCEL, time.Second)
			delete(authorization, "cel")
			expectExchangeRejected(authorization, ContainSubstring("token_exchange.authorization.cel.expression"))

			By("missing or ambiguous OPA policy")
			withoutValues := And(ContainSubstring("token_exchange.authorization.opa.policy"), Not(ContainSubstring("agentgateway")))
			authorization = exchange.CombinedAuthorization(combinedGatewayCEL, time.Second)
			authorization["opa"].(map[string]any)["policy"].(map[string]any)["path"] = exchange.dir
			expectExchangeRejected(authorization, withoutValues)
			delete(authorization, "opa")
			expectExchangeRejected(authorization, withoutValues)
			expectRuleRejected(governed(combinedRuleCEL), false, ContainSubstring("oauth2_authorization_server.impersonation.opa"))
		})

		// Scenario 5.2 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 5)
		It("rejects settings of the engine that is not selected", example("configuration.policy.unselected-engine"), func() {
			for _, engine := range []struct{ selected, unused string }{{"cel", "opa"}, {"opa", "cel"}} {
				By("type " + engine.selected)
				authorization := exchange.CombinedAuthorization(combinedGatewayCEL, time.Second)
				authorization["type"] = engine.selected
				expectExchangeRejected(authorization, ContainSubstring("token_exchange.authorization."+engine.unused))
				rule := governed(combinedRuleCEL)
				rule.Authorization.Type = engine.selected
				expectRuleRejected(rule, true, ContainSubstring(combinedRuleField+": authorization."+engine.unused))
			}
		})

		// Scenario 5.3 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 5)
		It("rejects unsupported type values and lists the supported ones", example("impersonation.cel-opa.config-type"), example("configuration.policy.unsupported-type"), func() {
			supported := ContainSubstring(`"cel", "opa" or "cel+opa"`)
			for _, value := range []string{"opa+cel", "CEL+OPA", "cel + opa", "cel,opa"} {
				By(value)
				authorization := exchange.CombinedAuthorization(combinedGatewayCEL, time.Second)
				authorization["type"] = value
				expectExchangeRejected(authorization, And(ContainSubstring("token_exchange.authorization.type"), supported))
				rule := governed(combinedRuleCEL)
				rule.Authorization.Type = value
				expectRuleRejected(rule, true, And(ContainSubstring(combinedRuleField+": authorization.type"), supported))
			}
		})

		// Scenario 5.4 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 5)
		It("withholds readiness until admission and fails after the timeout", example("configuration.policy.readiness"), func(ctx SpecContext) {
			for _, stalled := range []string{"token exchange", "impersonation"} {
				for _, admitted := range []bool{true, false} {
					By(stalled)
					candidate := newCombinedStartup(stalled)
					startup := make(chan error, 1)
					go func() { startup <- candidate.AwaitStartup(ctx) }()
					Expect(candidate.probePolicyHealth("/health")).To(Equal(http.StatusOK))
					Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusServiceUnavailable))
					if admitted {
						candidate.release()
						Eventually(startup, 5*time.Second).Should(Receive(Succeed()))
						Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusOK))
						Expect(helpers.ProvisionSigningKey(candidate.admin.BaseURL())).To(Succeed())
						candidate.subject = candidate.expectIndependentImpersonation(ctx, candidate.form)
						expectOPAExchangeToken(candidate.Exchange(ctx, candidate.ExchangeForm()))
						continue
					}
					Eventually(startup, 5*time.Second).Should(Receive(MatchError(ContainSubstring(candidate.timeoutKey))))
					Expect(candidate.probePolicyHealth("/ready")).To(Equal(http.StatusServiceUnavailable))
					candidate.expectPolicyCalls(0)
					candidate.release()
				}
			}
		})

		// Scenario 5.5 from specs/20261223-080512-cel-opa-policy-type/spec.md (User Story 5)
		It("keeps existing cel and opa configurations unchanged", example("configuration.policy.existing-unchanged"), func(ctx SpecContext) {
			for _, authorization := range []map[string]any{
				{"cel": map[string]any{"expression": combinedGatewayCEL}},
				{"type": "cel", "cel": map[string]any{"expression": combinedGatewayCEL}},
			} {
				exchange.bootAuthorization(ctx, authorization)
				expectOPAExchangeToken(exchange.Exchange(ctx, exchange.ExchangeForm()))
				Expect(exchange.latestEvent("token_exchange.token.exchanged")).To(HaveKeyWithValue("authorization_engine", "cel"))
			}
			exchange.expectPolicyCalls(0)
			exchange.bootGovernance(ctx, "approved", false)
			expectOPAExchangeToken(exchange.Exchange(ctx, exchange.ExchangeForm()))
			exchange.expectPolicyCalls(1)
			exchange.expectExchangeRevision("token-exchange=initial")

			By("impersonation")
			impersonation.boot(impersonation.config(impersonation.rule(combinedRuleName).CEL(combinedRuleCEL)))
			impersonation.expectHumanToken(impersonation.exchange(impersonation.request(impersonation.agent)))
			Expect(impersonation.lastAudit()).To(HaveKeyWithValue("authorization_engine", "cel"))
			impersonation.publish(opaBundleName, "r1", impersonation.governanceData(), "governance.rego")
			impersonation.boot(impersonation.managed(impersonation.config(impersonation.rule(combinedRuleName).OPA(opaPackage, "result", 0)), 10*time.Second))
			impersonation.expectHumanToken(impersonation.exchange(impersonation.request(impersonation.agent)))
			Expect(impersonation.lastAudit()).To(HaveKeyWithValue("authorization_engine", "opa"))
		})
	})
})

// accessOutcome is the part of a response that a policy migration must keep. It leaves out
// expires_in and other values that change with time.
type accessOutcome struct {
	status                   int
	err, description, reason any
}

func newAccessOutcome(response *helpers.AuthZENResponse) accessOutcome {
	return accessOutcome{response.StatusCode, response.Body["error"], response.Body["error_description"], response.Body["decision"]}
}

// combinedGovernancePolicy is the published example policy, which leaves the gateway check to CEL.
func combinedGovernancePolicy() string {
	GinkgoHelper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "config", "opa", "token-exchange-cel-opa", "local", "governance.rego"))
	Expect(err).NotTo(HaveOccurred())
	return string(raw)
}

func (j *OPATokenExchangeHarness) bootCombinedGovernance(ctx context.Context, status string) {
	GinkgoHelper()
	Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: "initial", Data: fixtures.OPATokenExchangeGovernance(status), Modules: map[string]string{"policy.rego": combinedGovernancePolicy()}})).To(Succeed())
	j.bootAuthorization(ctx, j.CombinedAuthorization(combinedGatewayCEL, time.Second))
}

func (j *OPATokenExchangeHarness) bootCombined(ctx context.Context, expression, rule string) {
	GinkgoHelper()
	j.publishPolicy("initial", rule)
	j.bootAuthorization(ctx, j.CombinedAuthorization(expression, time.Second))
}

func (j *OPATokenExchangeHarness) publishPolicy(revision, rule string) {
	GinkgoHelper()
	Expect(j.bundles.Publish(opaTokenExchangeBundle, helpers.OPABundle{Revision: revision, Modules: map[string]string{"policy.rego": opaResultPolicy(rule)}})).To(Succeed())
}

func (j *OPATokenExchangeHarness) bootAuthorization(ctx context.Context, authorization map[string]any) {
	GinkgoHelper()
	config, err := j.Config(authorization, "")
	Expect(err).NotTo(HaveOccurred())
	Expect(j.Start(config)).To(Succeed())
	startup, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	Expect(j.AwaitStartup(startup)).To(Succeed())
}

func (j *OPATokenExchangeHarness) signAssertion(subject string) string {
	GinkgoHelper()
	token, err := j.issuer.SignJWT(map[string]any{
		"iss": fixtures.OPACallerPolicyAssertionIssuer, "sub": subject, "aud": fixtures.OPACallerPolicyAudience,
		"iat": j.now.Unix(), "exp": j.now.Add(time.Hour).Unix(),
	})
	Expect(err).NotTo(HaveOccurred())
	return token
}

func (j *OPATokenExchangeHarness) latestEvent(event string) map[string]any {
	GinkgoHelper()
	records := j.policyEvents(event)
	Expect(records).NotTo(BeEmpty())
	return records[len(records)-1]
}

// combinedStartup is a broker with cel+opa at both policy points, one of whose bundle servers
// withholds its bundle until release.
type combinedStartup struct {
	*OPATokenExchangeHarness
	form       url.Values
	timeoutKey string
	release    func()
}

func newCombinedStartup(stalled string) *combinedStartup {
	GinkgoHelper()
	candidate := &combinedStartup{OPATokenExchangeHarness: NewOPATokenExchangeHarness(), timeoutKey: "token_exchange.authorization.opa.startup_timeout"}
	candidate.publishPolicy("ready", combinedAllowAll)
	bundles := helpers.NewOPABundleServer()
	DeferCleanup(bundles.Close)
	Expect(bundles.Publish("impersonation", helpers.OPABundle{Revision: "ready", Modules: map[string]string{
		"policy.rego": "package independent.impersonation\nimport rego.v1\n" + combinedAllowAll,
	}})).To(Succeed())
	withheld := candidate.bundles
	if stalled == "impersonation" {
		withheld, candidate.timeoutKey = bundles, "oauth2_authorization_server.impersonation.opa.startup_timeout"
	}
	gate := make(chan struct{})
	candidate.release = sync.OnceFunc(func() { close(gate) })
	DeferCleanup(candidate.release)
	withheld.SetGate(gate)

	authorization := candidate.CombinedAuthorization(combinedGatewayCEL, time.Second)
	authorization["opa"].(map[string]any)["startup_timeout"] = "2s"
	config, err := candidate.Config(authorization, "")
	Expect(err).NotTo(HaveOccurred())
	candidate.form = candidate.configureIndependentImpersonation(config, bundles)
	config.OAuth2AuthServer.Impersonation.OPA.StartupTimeout = 2 * time.Second
	rule := &config.OAuth2AuthServer.Impersonation.Rules[0]
	rule.Authorization.Type = "cel+opa"
	rule.Authorization.CEL = ports.CELAuthorizationConfig{Expression: `client_assertion.sub == "gateway-prod"`}
	Expect(candidate.Start(config)).To(Succeed())
	return candidate
}

func expectCELExchangeDenied(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusForbidden))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(response.Header.Get("Pragma")).To(Equal("no-cache"))
	Expect(response.Body).To(Equal(map[string]any{"error": "access_denied", "error_description": "token exchange is not authorized"}))
}

func expectApprovalUnauthorized(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusUnauthorized))
	Expect(response.Body).To(Equal(map[string]any{"error": "unauthorized", "message": "client assertion not authorized"}))
	Expect(response.Header.Get("ETag")).To(BeEmpty())
}

func expectApprovalUnavailable(response *helpers.AuthZENResponse) {
	GinkgoHelper()
	Expect(response.StatusCode).To(Equal(http.StatusServiceUnavailable))
	Expect(response.Body).To(HaveKeyWithValue("error", "service_unavailable"))
	Expect(response.Body).NotTo(HaveKey("data"))
}

func syncedApprovalIDs(response *helpers.AuthZENResponse) []any {
	GinkgoHelper()
	var ids []any
	for _, pair := range response.Body["data"].(map[string]any)["pairs"].([]any) {
		approvals, _ := pair.(map[string]any)["approvals"].([]any)
		for _, approval := range approvals {
			ids = append(ids, approval.(map[string]any)["id"])
		}
	}
	return ids
}
