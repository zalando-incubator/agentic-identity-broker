# Contract: outcomes of a `cel+opa` policy

Every response in this file exists today. The tables state which one applies.

## Decision table

| CEL stage | OPA stage | Policy | OPA evaluations | `authorization_engine` |
| --- | --- | --- | --- | --- |
| rejects | not run | denied | 0 | `cel` |
| fault | not run | fault | 0 | `cel` |
| allows | not reached, because an earlier step failed | that failure | 0 | `cel` |
| allows | denies | denied | 1 | `opa` |
| allows | fault | fault | 1, or 0 without an admitted revision | `opa` |
| allows | malformed query (impersonation) | `400 invalid_request` | 0 | `opa`, with revision |
| allows | malformed query (token exchange) | `400 invalid_request` | 0 | `opa`, no revision |
| allows | malformed query (approval create, sync) | `400 invalid_request` | 0 | no caller-policy record |
| allows | allows | allowed | 1 | `opa` |

`policy_label` and `policy_admission_id` identify a revision only if the OPA stage read one.
With engine `cel` the records omit both attributes. If the OPA stage has no revision, the exchange and
delegation-check records contain empty values, and the approval and impersonation records omit the
attributes, as today.

An impersonation request writes one audit record. If no rule matches, the record describes the first
rule whose failure has the returned error code, as today. The engine and revision are those of that
rule, even if a later rule reached the OPA stage.

## Token-exchange caller policy

| Result | `POST /oauth2/token` | `POST /access/v1/evaluation` | Approval create and sync |
| --- | --- | --- | --- |
| CEL rejects | `403 access_denied`, "token exchange is not authorized" | `403 forbidden` | `401 unauthorized` |
| CEL fault | `500 server_error` | `500 server_error` | `503 service_unavailable` |
| Unregistered resource, CEL allows | `400 invalid_target` | `400 invalid_request` | not applicable |
| OPA denies | `403 access_denied`, "privileged client authorization failed", no `error_uri` | `200`, `decision: false`, `client_policy_denied`, no `reason_user` | `401 unauthorized` |
| OPA fault | `500 server_error` | `503 server_error` | `503 service_unavailable` |
| Both allow, resolution failed | the held failure, unchanged | the held failure, unchanged | not applicable |

For agent subjects, a CEL rejection follows `20261218-132438-agent-subject-token-exchange` and an OPA
denial follows `20261211-131810-opa-token-exchange-authorization`. ExtProc with grant context keeps
its handling of both evaluation responses: `503` for the `403`, and a terminal `403` for the policy
denial.

## Impersonation rule

| Result | Rule | Request |
| --- | --- | --- |
| CEL false | no match | continues with the next rule; without a match `403 access_denied` |
| CEL fault | terminal | `500 server_error` |
| OPA denies | no match | continues with the next rule; without a match `403 access_denied` |
| OPA fault | terminal | `500 server_error` |
| Malformed query string, found when the OPA input is built | terminal | `400 invalid_request`, as with `opa` |
| Both allow | match | delegation, scope and issuance checks continue |

If the shared engine has no admitted revision, every request fails with `500 server_error` before the
first rule, as today when any rule uses OPA.

## Binding controls of impersonation rules

| Control | `cel` | `cel+opa` | `opa` |
| --- | --- | --- | --- |
| Unsigned subject: predicate references `subject_token` | startup check | startup check on the CEL predicate | none |
| Role without audience: predicate references its token | startup check | startup check on the CEL predicate | none |
| Unverified email issued | only if CEL binds `subject_token.email` | only if CEL binds `subject_token.email` | if OPA allows |
| Unverified `sub` classified as agent | only if CEL binds `subject_token.sub` | only if CEL binds `subject_token.sub` | exact match |

## OPA input

Unchanged. `input.context` contains no CEL result and no policy type.
