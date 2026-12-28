# Hardening Removed Items With Consumers Outside the Code

**Components**: ExtProc OPA audit log, telemetry, Dockerfiles, release pipeline, refactors, hardening changes
**Mistakes and fixes**: [PR #186](https://github.com/zalando-incubator/agentic-identity-broker/pull/186), fixed by [PR #219](https://github.com/zalando-incubator/agentic-identity-broker/pull/219). [PR #52](https://github.com/zalando-incubator/agentic-identity-broker/pull/52), fixed by [PR #91](https://github.com/zalando-incubator/agentic-identity-broker/pull/91).

## Rule

"No code reads this" does not mean "unused". Audit fields, metrics, configuration keys and build arguments are contracts with people, dashboards and pipelines.
If a hardening or cleanup change must edit a requirement in a spec, it changes a contract. State what the consumers lose, and get an explicit decision.

## Scenario

ExtProc writes an audit record for each decision of the OPA policy. The record names the tool, the target server and the reasons that the policy gave.
Operators need these fields to find out why a tool call was denied. No Go code reads them.

## Mistaken Assumption

PR #186 made telemetry safer. It removed `reasons`, `tool_name` and `target_server_name` from the audit log, and the tool and server names from the trace spans.
Two assumptions supported this:

- The PR description listed "unused audit fields" and "rejection reasons" under removed code.
- The changed specs treated every value that comes from a request as a possible credential.

The second concern is valid for headers and bodies. But tool and server names are identifiers that operators define, and the specs had required them so that a denial can be explained.
The PR description did not say that operators lose this information.

## What Went Wrong

PR #186 changed the code, the specs and the tests together. The specs then said that the fields must be omitted, and new assertions made sure that the names were absent.
All three agreed with each other, so no check could show the loss.
Until PR #219, an audit record showed that a call was denied, but not which tool, which server or why.

## Fix

PR #219 restored the fields and the requirements. It kept the useful part of PR #186: raw errors, headers and bodies stay out of the audit log.
The policy author controls `reasons`, so a policy must not put credentials in them.

## The Same Mistake in the Release Pipeline

PR #52 pinned the base images in the Dockerfiles to a digest and removed `ARG BASE_IMAGE`. No other file in the build seemed to need it.
But `delivery.yaml` exports `BASE_IMAGE` to select an approved internal image. The export had no effect after the change, and it gave no error.
Each release image then used the public base image, and internal promotion rejected it. PR #91 restored the argument with the pinned digest as its default.

## What Future Changes Must Preserve

- Before you remove or rename an output or an input, search the whole repository: `specs/`, `docs/`, `charts/`, `delivery.yaml`, `justfile` and `.github/workflows/`.
- If a requirement names the item, stop. Name the contract change in the PR description and ask for a decision.
- To keep a secret out of telemetry, remove or redact that value. Do not remove the fields that explain a decision.
- Keep `ARG BASE_IMAGE` in each Dockerfile, with the pinned digest as the default.

In review, look for a refactor or hardening change that edits a `MUST` in a spec or reverses a test assertion. Passing tests are not evidence there, because the change rewrote them.

## Regression Tests

- [`TestOPAAuthorizer_RealPolicyExportsOnlyAuditFields`](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/internal/extproc/authorization/authorizer_safety_test.go#L20) covers the audit fields.
- No test covers `BASE_IMAGE`. Only comments in the Dockerfiles and the `justfile` protect it.

```bash
go test ./internal/extproc/authorization/ -run RealPolicyExportsOnlyAuditFields
```
