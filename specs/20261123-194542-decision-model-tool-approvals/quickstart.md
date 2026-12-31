# Tool Call Assessment: Validation Guide

This guide describes checks after implementation. It does not describe current capabilities. See
the [plan](plan.md), the [data model](data-model.md), and the [contracts](contracts/).

## Prerequisites

- The Go version of the manifest, `just`, and the existing test tools.
- Docker or Podman for the agentgateway cases. The agentgateway cases are in the ExtProc suite and use agentgateway `v1.7.0` (D-14).
- No account at a model provider. All automated checks use test doubles for the decision endpoint.

The feature changes no page and no database schema, thus the checks need no browser. The
`tests/e2e/` suites (`just test-e2e-backend` and `just test-e2e-docker`) prefetch and start an
embedded PostgreSQL server.

The verification of D-02, D-03, D-07, D-14, and D-15 is complete. The section "Verification record" in
[research.md](research.md) gives the results. The stakeholder approved the three contracts of
API-006 and re-confirmed the post-approval amendments on 2026-12-12 (T020). The pinned
agentgateway release is `v1.7.0` (T005). Phase 1 runs the
verification cases again.

## Commands

While you implement, run the related package tests. After each Go or test change, run
`just check` before the tests.

```sh
just check
just test
just test-e2e-backend
just test-e2e-extproc
just test-e2e-docker
```

Before the pull request, run `just verify`, as `CONTRIBUTING.md` requires. Record the real
results and each prerequisite that was not available. Do not record a result that you did not
see.

## Journeys

Each journey uses the values of the journeys in [spec.md](spec.md).

### Isolation

A pending approval stops the next model request for the same call (D-07). A restart of ExtProc
removes the learned definitions (D-02). Thus, the cases obey these rules:

- Each case starts with an empty approval snapshot at the broker double and with the request counters of the decision endpoint double, the broker double, and the tool double at zero. A case does not depend on the state of an earlier case.
- Each case starts ExtProc, or restarts it after a mode change, and then sends the `tools/list` exchange for `google-drive-mcp` before the first tool call.
- The listing and the calls of a case use the same subject token and the same resource. Steps 1 to 8 set `grant_context.enabled: false`. In that mode, a call has the definition partition of the listing only if it reuses the same exchange result, because each new exchange gives a new partition, also if the result is equal (D-02). Thus, the fresh window of the token cache covers the listing and the last call of the case, and the broker double sets an `expires_in` that is long enough. In each case where a call expects a definition, make sure that the broker double received one token exchange. With the grant context enabled, the partition comes from the permit and not from the exchange result: a new exchange keeps the partition while the grant ID, the grant update time, the granted capability IDs, and the effective scopes do not change. Step 9 tests both modes.
- Pending state is kept only inside the duplicate pair of step 4.

### Steps

1. **Guidance (Journey 1).** Start ExtProc in the `guidance` mode with the example configuration and the example policy. The configuration has the organization values, and it sets no questions. Send the listing. The example policy allows the session setup and the listing. Send the external editor share. Make sure that the decision endpoint double received one request with the four context sections and the five default questions. Make sure that the request does not contain an identity. Make sure that the `call` section of the request has the tool name and the four arguments as the agent sent them. Make sure that the create request at the broker double has the risk level `critical` and the description "Share a Drive file with a party outside the organization". Make sure that the create request has no field that the request of today does not have.
2. **No model request for other calls.** Start a clean case and send the listing. Send a call that the policy allows and a call that the policy denies in rules that do not read the assessment. Make sure that the double received no request. In a separate clean case, put a permanent denial for the external editor share into the broker snapshot, send the listing, and send that share. Make sure that the double received no request and that the call is denied.
3. **Failures (Journey 3).** Run one clean case for each failure of the double: a late answer, a refusal, a missing answer, an invalid probability, an omitted probability, a `null` probability, an HTTP error, and a closed connection. In each case, send the listing and the external editor share. Make sure that the double received exactly one request, that a pending approval exists, and that the create request has the description "Share a Drive file" and the risk level `medium`.
4. **Second identical call.** Start a clean case and send the listing. Send the external editor share. Make sure that the double received one request and the broker double one create request. Publish the pending record of that create request in the approval snapshot of the broker double. Send the same share again before the approval expires. Make sure that the double still has one request, that the second create request at the broker double carries the description "Share a Drive file" (status `not_required`) and the same arguments, and that the two responses contain the same approval URL. The D-07 case in `tests/e2e/approval_api_test.go` (`just test-e2e-backend`) proves broker idempotency and URL reuse.
5. **Automatic approval (Journey 2).** Start a clean case with ExtProc in the `auto_approve` mode, and send the listing after the start. Send the internal reader share. Make sure that the tool double received the call and the broker double received no create request. Make sure that the record "opa authorization decision" exists one time for the call, with the action `allow` and the answers. Make sure that it has no argument value.
6. **Stops of automatic approval.** Run one clean case for each change, each with the listing after the start of ExtProc and the internal reader share of step 5: the `guidance` mode; a refusal for one question; arguments that make the context larger than the limit; a grantee domain `example.com.attacker.test`; no grantee domain; and `transfer_ownership: true`. In each case, make sure that the tool double received no call and that the call waits for a person.
7. **Disabled and shadow.** Run two clean cases with the same listing and the same external editor share, with the same file ID. In the first, set `authorization.assessment.mode` to `disabled`. Make sure that the double received no request. In the second, set the mode to `shadow`. Make sure that the double received one request. Make sure that the create requests of the two cases are equal and are the same as before this feature. Make sure that the second record "opa authorization decision" of the `shadow` case has the answers.
8. **Gateway path.** In the ExtProc suite with agentgateway `v1.7.0`, send the `tools/list` exchange and the share through agentgateway. Make sure that ExtProc learned the definition and that the client received the bytes that ExtProc returned. Make sure that the Decisions request with two `input_text` parts gets to the OpenAI-format double and to the System One-format double.
9. **New exchange result.** Start a clean case in the `guidance` mode with `grant_context.enabled: false`. The broker double answers the first token exchange with a short `expires_in` and each later exchange with a long one. Send the listing. Wait until the fresh window of the token cache ends. Send the external editor share with the same subject token. Make sure that the broker double received a second token exchange, that the decision endpoint double received no request, and that the create request has the description "Share a Drive file" and the risk level `medium` (status `definition_missing`). Send the listing again. Send the external editor share with another file ID. Make sure that the broker double received no third token exchange, that the decision endpoint double received one request with the definition of the second listing, and that the create request has the risk level `critical` and the description "Share a Drive file with a party outside the organization". Then run two control cases with `grant_context.enabled: true` and the same token lifetimes. The permit cache of ExtProc is separate from the token cache and keys on the subject token and the resource (`048-authzen-delegation-pip` §3), thus an expired token alone does not cause a new AuthZEN evaluation. The broker double gives the permit of the listing a short positive `max-age` (for example `1`) and each later permit `max-age=60`. Before the share, wait until the fresh window of the token cache and the permit deadline both end. In the first case, the second permit has the same grant ID, grant update time, capability IDs, and effective scopes. Send the external editor share without a new listing. Make sure that the broker double received two token exchanges and, separately, two AuthZEN evaluations, and that the decision endpoint double received one request with the definition of the first listing. In the second case, the second permit has another grant ID and no other change. Make sure that the broker double received two token exchanges and two AuthZEN evaluations, that the decision endpoint double received no request, and that the status is `definition_missing` until a new listing under that permit (FR-013).
10. **Policy maintenance (SC-010).** Run `opa check --capabilities <file>` and `opa test --capabilities <file>` of the OPA release of the repository on the example policy and its unit tests, with the published capabilities file. Make sure that the two commands pass and that each unit test replaces the rule `assessment`. Add one rule that denies a share if `addresses_assessor` is indicated, and exclude that case from the other two share rules. In the `guidance` mode, send a share for which the double returns a high probability for that question. Make sure that the double received one request and that the call is denied without a pending approval. Make sure that the policy has no rule that only starts an assessment.

## Evidence and limits

- Map each of the 20 scenario identifiers to one `It`, as the table in [plan.md](plan.md) shows.
- The signal test is in its own file. It is not an acceptance scenario.
- The ADR refers to the verification record of [research.md](research.md) and does not copy it. The cases in `tests/e2e/extproc/assessment_gateway_verification_test.go`, `tests/e2e/extproc/assessment_decision_endpoint_verification_test.go`, and `tests/e2e/approval_api_test.go` stay in the suites.
- The automated checks prove the behavior of the system around the model. They do not measure a model, a question, or a policy. That measurement is out of scope (D-18). An operator can analyse the decision logs of the policy engine outside the product.
- The checks do not prove that a tool description from a server is true. This risk stays, and the documentation must state it (SR-010).
- The checks do not prove that a description agrees with the call. A wrong answer can give a wrong description. The approver must read the technical details (SR-010).

## Results

The steps ran on 2026-12-23 on Linux (amd64) with test doubles for the decision endpoint and the
broker, as the steps require. `cr.agentgateway.dev` was not reachable from that machine, thus no case that
needs the agentgateway image ran there. CI ran these cases on 2026-12-24 for commit `28ba7fec` of pull
request 679: 169 of 169 ExtProc E2E cases and the Docker E2E case passed.

| Step | Result | Proof |
|---|---|---|
| 1. Guidance | Passed | US1.1, US1.4, US2.1, and US2.2 in `tests/e2e/extproc/tool_assessment_test.go`. The first case of `tests/e2e/tool_assessment_journey_test.go` uses the real broker. |
| 2. No model request for other calls | Passed | US2.7 and US2.8 |
| 3. Failures | Passed | US3.1 to US3.3 and `TestAssessment_NoFailureLetsACallProceed` |
| 4. Second identical call | Passed | US3.4 |
| 5. Automatic approval | Passed | US4.1 |
| 6. Stops of automatic approval | Passed | US4.3 (mode), US3.2 (refusal), US2.3 (large context), and `TestExamplePolicy_ChecksTheFactsOfTheArguments` (domains and ownership) |
| 7. Disabled and shadow | Passed | US1.3 and US1.4 |
| 8. Gateway path | Passed in CI | `assessment_gateway_verification_test.go`: ExtProc receives the full listing through agentgateway, and the client receives the same bytes. `assessment_decision_endpoint_verification_test.go`: the request with two `input_text` parts gets to the two doubles. `assessment_gateway_path_test.go`: ExtProc learns the definition from a listing through agentgateway. An external share then waits for a person, and an internal reader share gets to the MCP server. |
| 9. New exchange result | Passed for the server only | `TestAssessment_ANewExchangeResult`, `TestAssessment_DefinitionsBelongToOnePermit`, and `TestNewPartition`. The tests replace the exchange result and the permit directly. No case waited until a token or a permit expired, and no case counted the token exchanges. |
| 10. Policy maintenance | Passed | `opa check` and `opa test` of release `v1.22.4` with the published capabilities file: 8 of 8 tests passed, and 9 of 9 with the added denial rule. Without the file, `opa check` rejects the policy. The case "guidance denial" of `TestAssessment_ModesUseTheResult` proves the denial after one model request without a pending approval. |

| Criterion | Result | Proof |
|---|---|---|
| SC-001 | Passed | US1.1, US1.2, and `TestAssessment_ModesUseTheResult` |
| SC-002 | Passed | `TestAssessment_NoFailureLetsACallProceed` |
| SC-004 | Passed | US2.7 |
| SC-005 | Passed | `TestAssessment_AddedDelay` |
| SC-008 | Passed | `extproc-tool-assessment.yaml` has no key for a server, a tool, or an argument, and the cases use the default question set |
| SC-009 | Passed | US2.1 and US2.2 |
| SC-010 | Passed | Step 10 and `TestExamplePolicy_UnitTestsPassWithTheCapabilitiesFile` |
