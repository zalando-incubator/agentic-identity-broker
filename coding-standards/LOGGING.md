# Structured Logging Standard

This standard applies to all Go code in `cmd/` and `internal/`. Read it before you add or change a log call.

Scope: log records only. OpenTelemetry traces and metrics follow `coding-standards/OPENTELEMETRY.md`.

Related binding sources: 011-opentelemetry-provider-pattern and 027-extproc-telemetry-shared-dependency (OpenTelemetry), 033-request-security-context-propagation (request security context), 20261118-125900-domain-events-as-typed-log-records (domain events),
`docs/reference/token-exchange.md#diagnostic-attributes`, and Constitution Principle I.

## 1. Logger Plumbing

| Rule | Reason |
|---|---|
| Use `log/slog` only. Do not use `log`, `fmt.Print*`, or a third-party logger. | One handler chain applies context and principal policy before the fan-out to operational sinks and the enabled ledger handler (`telemetry.NewLedgerHandler`). |
| Inject a `*slog.Logger` through the builder (`internal/app/builder.go`) or a constructor. | Constitution Principle XII. |
| Require a logger in each constructor. Do not fall back to `slog.Default()`. In tests, inject a discard or buffer logger. | A fallback hides wiring errors and skips the builder handler chain. |
| Send ledger-handler failure records through a context handler and principal policy to the operational sinks, never through the ledger handler. | Context metadata and principal policy remain central, without recursive ledger writes. |
| When a `ctx` is in scope, use `DebugContext`, `InfoContext`, `WarnContext`, `ErrorContext`, `LogAttrs`, or `Log`. | `telemetry.ContextHandler` adds `trace_id`, `actor`, and `calling_peer` only from the context (ADR 033, SR-004). |
| Do not add `trace_id`, `actor`, or `calling_peer` manually. | The context handler owns these attributes. |
| In ExtProc, get the logger with `loggerFromContext(ctx, s.logger)`. Log exchange outcomes with `logDiagnostic`. | ExtProc keeps log parity without importing broker domain packages (ADR 027). |
| Configure the logger only through `log.level` and `log.format` (`ports.LogConfig`). | Constitution Principle VII. |

## 2. Record Shape

```go
s.logger.InfoContext(ctx, "oauth2 session refreshed",
    "event", "session.oauth2.token_refreshed",
    "principal", session.Principal, // id.Principal, not .String()
    "session_id", session.ID,
    "service_id", session.ServiceID,
    "trigger", trigger,
)
```

### 2.1 Message

- Write a short lowercase phrase. Do not add a period. Examples: `"grant revoked"`, `"cimd document fetch failed"`.
- Use a constant string. Do not use `fmt.Sprintf`. Put all values in attributes.
- Do not use an event identifier (`TokenIssued`, `provider_created`) as the message. Put it in `event`.
- The `sloglint` linter (`.golangci.yml`) fails a message that is not a constant (`static-msg`) or that starts with a capital letter (`msg-style: lowercased`), and a key that is not `snake_case` (`key-naming-case: snake`). Dotted `token_exchange.*` and `grant_context.*` keys are excluded (section 2.3). A helper that forwards each caller's constant message (ExtProc `logDiagnostic`), or a library's message (the OPA SDK logger), carries a `//nolint:sloglint` comment that says why.

### 2.2 Event Identifier

Each audit, security, or lifecycle record must have an `event` attribute:

```text
<bounded_context>.<subject>.<past_tense_verb>

session.oauth2.token_refreshed
service.thirdparty.provider_created
consent.grant.revoked
oauth2_server.token.issued
```

- Use only the key `event`. Do not use `action` or other discriminator keys.
- An event identifier is a contract for dashboards and alerts. A rename is a breaking change. Record the rename under `Breaking changes` in the pull request description. That section is the changelog record. Generated release notes link to that description without copying its contents.
- A domain event is a fact of domain significance, such as a grant revocation or an approval decision. An audit record can report a domain event without making it eligible for the ledger. Refer to section 8.
- A diagnostic record that is not an audit, security, or lifecycle record can omit `event`.
- Exception: the ExtProc record `opa authorization decision` has no `event` attribute and keeps its `action` key, because dashboards already use it. `.golangci.yml` excludes its source file from the `action` key rule. Do not use the exception for another record.

### 2.3 Attribute Keys

- Use `snake_case`. A namespaced family uses dots between `snake_case` segments, for example `token_exchange.failure_stage`.
- Use typed constructors (`slog.String`, `slog.Int`) or `LogAttrs` on hot paths. Key-value pairs are permitted on other paths.
- Use the canonical keys in this table. Do not make synonyms.

| Concept | Key | Value |
|---|---|---|
| Error | `error` | The `error` value. Do not use `err` or `cause`. Refer to section 4. |
| Error classification | `error_kind` | Enumerated value |
| Entity ID | `<entity>_id` | Typed ID, for example `agent_id`, `service_id`, `grant_id`, `session_id`, `approval_id` |
| Related objects | `references` | List of Event References, each with `type`, `id`, and `display_name` |
| Omitted references | `references_truncated` | `true` when more than 64 distinct references remain before the 64-entry cap. Omit otherwise. |
| Key ID | `kid` | String |
| Resource owner | `principal` | `id.Principal`. Refer to section 5. |
| Operator | `operator_principal` | `id.Principal`. Refer to section 5. |
| OAuth client | `client_id` | Public identifier |
| Outcome | `outcome` | Enumerated value |
| Reason | `reason` | Enumerated `snake_case` value. Do not use a sentence. |
| Point in time | `<name>_at` | UTC RFC 3339 with nanoseconds |
| Duration | `duration_ms` | Integer milliseconds |
| Count | `<noun>_count` | Integer, for example `key_count`, `row_count` |
| Operation | `operation` | Enumerated value, for example `encrypt`, `decrypt` |

- An attribute that a dashboard groups by must have a closed value set. Use typed string constants.
- An Event Reference has a closed `type` (`agent`, `permission_set`, or `service`), a typed entity `id` as a string, and an operator-defined `display_name`. The name is limited to 255 bytes at a UTF-8 character boundary. `domainevent` sorts by `type` and `id`, removes duplicates, and keeps the first 64. See [20261202-115313-domain-event-references](../adrs/20261202-115313-domain-event-references.md).

## 3. Levels

| Level | Use | Examples |
|---|---|---|
| `Debug` | Per-request success detail, cache hits, internal decisions. Disabled in production. | Token exchange success in ExtProc, CIMD cache hit |
| `Info` | Committed state change, audit or security event, process lifecycle | Grant created or revoked, session established, token issued, server start and stop |
| `Warn` | Rejected or suspicious input (4xx), access denial, degraded dependency that the process survives | PKCE or state validation failure, SSRF block, invalid CIMD document, retry |
| `Error` | Server-side failure that needs operator action (5xx, broken invariant, configuration, infrastructure) | Encryption failure, repository unavailable, sweep aborted |

- Do not log a client error at `Error`. Log a fail-closed denial at `Warn`. If denial is the expected business outcome, log it at `Info`.
- Log a failure one time, at the layer that handles it. If a layer returns the error, that layer does not log it.

## 4. Errors

- Log an error as `"error", err`.
- A wrapped cause can contain sensitive data. For example, `*url.Error` contains the full URL and query. A provider error can contain a response body.
- At a credential boundary (token exchange, session refresh, provider call, CIMD fetch), log typed metadata, not the cause:

  ```go
  // oauth2session.ErrorMetadata implements slog.LogValuer.
  s.logger.WarnContext(ctx, "session refresh failed",
      "event", "session.oauth2.refresh_failed",
      "failure", opErr.Metadata())
  ```

- Log only allowlisted OAuth error codes (`IsSafeOAuthErrorCode`). Do not log a provider `error_description`.
- Do not put a principal or another section 6 value into an error string. Error strings bypass the principal policy and the redaction rules.

## 5. Principals

A principal identifies a person, for example by email or subject. It is personal data. All principal values in logs go through one central policy. Then a change to redaction or pseudonymisation is one change in one place.

### 5.1 Rules

1. Represent a principal as `id.Principal` (`internal/domain/id`). Do not use `string`.
2. Log the typed value: `"principal", p`. Do not log `p.String()`, `string(p)`, or `slog.String("principal", ...)`.
3. `id.Principal` implements `slog.LogValuer`. Do not log a principal through another type.
4. The principal policy handler in `internal/adapters/telemetry` renders each `id.Principal` attribute. It is the only component that renders a principal. It runs before the fan-out to stdout and OpenTelemetry, so all sinks get the same output.
5. The keys `principal`, `operator_principal`, and `actor` are reserved for principals. The policy handler also applies to a plain string value under a reserved key. This is a safety net, not a substitute for rule 2.
6. `SecurityContext.Actor` is an `id.Principal`. The context handler adds it to records through the same policy.
7. Do not put a principal in a message or an error string.
8. Add a principal attribute only to audit, security, and per-owner records. Do not add one to `Debug` records. This rule does not apply to the `actor` that the context handler adds; `actor` is permitted at all levels.
9. Do not log `principal.PrincipalProfile` or any of its fields (display name, email, picture URL).
10. ExtProc must not import `internal/domain/id`. ExtProc logs a principal only under a reserved key, so the shared telemetry handler applies the same policy.

### 5.2 Example

This example uses the consent package's `GrantRevoked` definition from `internal/domain/consent/events.go`.

```go
// Correct
s.logger.InfoContext(ctx, "grant revoked",
    "event", GrantRevoked,
    "principal", grant.Principal, // id.Principal
    "agent_id", grant.AgentID)

// Incorrect: a plain string bypasses the type-based policy
slog.String("principal", grant.Principal.String())

// Incorrect: a principal in an error string bypasses the policy
fmt.Errorf("grant for %s not found", grant.Principal)
```

## 6. Permitted Data

### 6.1 Never Log

These data classes are prohibited at all levels, including `Debug`.

| Class | Examples |
|---|---|
| Bearer credentials | Access, refresh, and ID tokens. ExtProc `subject_token`. Exchanged tokens. `client_assertion` JWTs. The `Authorization` header. |
| OAuth2 flow secrets | Authorization `code`, `code_verifier`, `state` value, `nonce` |
| Client credentials | `client_secret` as plaintext or ciphertext. Credential file contents. |
| Key material | Private JWK parameters, KEK, DEK, branch key material, `encryption.memory.raw_key` |
| Encrypted payloads | Ciphertext, JWE-sealed `AuthorizationSessionClaims`, encrypted session tokens |
| Session state | `Cookie` and `Set-Cookie` values |
| Raw payloads | Request and response bodies, upstream error bodies, OPA input documents, MCP tool `arguments` |
| URL query and fragment | Authorization redirects, callback URLs, URLs inside a `*url.Error` |
| Connection strings with credentials | Use `ConnectionParameters.Redacted()`. |
| Rejected ExtProc input | The rejected `resource_uri` (`internal/extproc/AGENTS.md`) |
| End-user profile data | Email, name, picture URL, and identity claims other than the principal |

### 6.2 Log Only in Derived Form

| Data | Permitted form |
|---|---|
| Principal | `id.Principal` through the principal policy (section 5) |
| URL (CIMD `client_id`, `redirect_uri`, resource URI) | Scheme, host, and path only, through `security.RedactURL`. If a registered ID exists, log the ID (`service_id`, `agent_id`), not the URL. |
| Error from an external system | Typed metadata (`slog.LogValuer`), an enumerated `error_kind` (for example `security.ClassifyOutboundError`), or an allowlisted code (section 4) |
| User-Agent | `SecurityContext.UserAgent` or `security.TruncateUserAgent` |
| Request method, path, client IP | `middleware.SanitizeLogValue` (`internal/adapters/http/middleware`). Take values from `SecurityContext`. |
| Caller-supplied header (for example `X-Request-ID`) | Validate the format and limit the length before you log it. If it is not valid, generate a new value. |
| JWT | Header and claim metadata only: `kid`, `alg`, `iss`, `aud`, `jti`, `exp`, validation failure reason |
| Credential fingerprint | `SHA256:` and the base64 SHA-256 digest of a stored service-account credential, only in `service.service_account.*` audit records. Never the credential, a fragment of it, or its ciphertext. |
| JWK Set | `kid` list or diff (`DiffKeyIDs()`), not the set |
| Scope, tool name | Only values that configuration bounds. Do not echo values that are not validated. Exception: the ExtProc record `opa authorization decision` has `tool_name` from the call and `target_server_name` from the gateway metadata, because the record must identify the call that the policy decided. No other record of the assessment has a tool name. |

### 6.3 Permitted

- Typed entity IDs, canonical IDs, `kid`, `client_id`, `grant_type`
- Enumerated outcomes, stages, details, reasons, error kinds
- Operator-defined labels, for example service `display_name` and permission set names
- Counts, durations, sizes, HTTP status codes, timestamps

### 6.4 Safe Types

- A value object that contains sensitive data must implement `slog.LogValuer`, `fmt.Stringer`, and `fmt.GoStringer`. Each method returns a redacted form. This applies to `model.Secret` and `model.ContinuationParameter`.
- Do not log a full entity or request struct with `slog.Any`. Log the necessary fields, or log a purpose-limited snapshot type.

## 7. Untrusted Input

- Put untrusted values only in attributes. Do not put them in the message.
- Escape line breaks with `middleware.SanitizeLogValue` (`internal/adapters/http/middleware`) and limit the length of raw header and path values.
- Log a classification, not the value. For example, log `reason=invalid_redirect_uri`, not the rejected URI. If an operator needs the value for diagnosis, log the derived form from section 6.2.
- The `log/slog` JSON and text handlers escape line breaks in the message and in every attribute value, so a record written through the injected logger cannot forge a log line. For this reason `.github/workflows/codeql.yml` excludes the CodeQL query `go/log-injection`, which does not model that escaping. The `forbidigo` linter (`.golangci.yml`) fails a call to `fmt.Print*`, a `log` package function, or a `*log.Logger` method outside `cmd/` and `tools/`, so log output cannot bypass slog.

## 8. Audit Records

Audit records are structured operational logs. An audit record is not a transactional ledger: the write of a record is not atomic with the mutation that it reports.

The [domain event ledger](../adrs/20261118-125900-domain-events-as-typed-log-records.md) stores selected audit records. To make a record eligible, declare one `domainevent.Definition` with a package-level `domainevent.MustDefine` call in the emitting service package. Log the record at `Info` or above with the definition as the top-level `event` value. Do not use its string identifier in place of the definition. Operational sinks render the definition as that identifier. A record with a string `event` does not enter the ledger. Do not add a second API that records the same fact.

If the ledger is enabled, the handler in the builder chain attempts to store each eligible record. The ledger is disabled by default. The handler counts and logs failed or timed-out writes. A confirmed insert failure leaves no row. The outcome of a timeout is unknown because the database can still commit the insert.

- If an audit record reports a state change, write it after the mutation commits. Do not write a success record for an operation that changed nothing.
- Do not write an audit record inside a storage transaction. The record can reach the sinks before commit. If the transaction rolls back, the record reports a change that did not happen.
- Each audit record contains `event`, the IDs of the affected resources, and `principal` or `operator_principal`.
- An audit record of a request whose subject is an agent identifies the subject with `agent_id` and `subject_category`. It has no `principal` key, because an agent UUID under a reserved principal key would be attributed to a person with the same text ([20261218-132438-agent-subject-token-exchange](../adrs/20261218-132438-agent-subject-token-exchange.md)).
- Use a `*Context` method. The context supplies `trace_id`, `actor`, and `calling_peer`.
- Use the prefix `previous_observed_` for state that the operation read before the write.
- Write an audit record for each security-critical operation (Constitution Principle I). These include create, update, and delete of credentials, grants, and keys; token issuance; and authentication and authorization failures.

## 9. Tests

- Inject a `slog.NewJSONHandler(&buf, ...)` logger through the production constructor. Do not add test-only APIs.
- For each path that handles a credential, assert that the buffer does not contain the credential under test. Examples: `internal/extproc/server/exchange_safety_test.go`, `internal/extproc/authorization/authorizer_safety_test.go`.
- For each path that logs a principal, assert that the attribute value is the policy output.
- Assert `event` and the key attributes. Do not assert message text.

## 10. Review Checklist

- [ ] The call uses a `*Context` method with the request `ctx`.
- [ ] The message is a constant lowercase phrase. Audit and security records have `event`.
- [ ] For a domain event selected for the ledger, the audit record uses one package-level `domainevent.Definition` only under `event`.
- [ ] Keys are `snake_case` and canonical (section 2.3). The error key is `error`.
- [ ] The level agrees with section 3. The failure is logged one time.
- [ ] Principals are logged as `id.Principal` under a reserved key and only where section 5 permits.
- [ ] The record contains no section 6.1 data. Section 6.2 data is in derived form. No full structs are logged.
- [ ] Each new sensitive type implements `slog.LogValuer`, `fmt.Stringer`, and `fmt.GoStringer`.
- [ ] A test asserts that credentials on this path are not in the logs.

## 11. Lint Enforcement

`just check` runs `golangci-lint` with `.golangci.yml` and the `telemetrylint` module plugin (`tools/telemetrylint`, built from `.custom-gcl.yml` by `scripts/golangci-lint-custom.sh`). `tools/lintrules/testdata` holds a deliberate violation of each rule, and `just lint` fails when a rule does not report its violation. The lint rules apply to all non-test, non-generated Go files in the repository, except where `.golangci.yml` excludes a path. Test code and `tests/` may use the default logger and capitalized messages.

The lint rules do not check a generated file, which has a `// Code generated ... DO NOT EDIT.` comment. If a generator writes a `log/slog` call, review the call in the generator template against this standard.

| Checklist item (section 10) | Lint | Still needs review |
|---|---|---|
| `*Context` method with the request `ctx` | `sloglint` `context: scope`. `sloglint` `no-global: all` and `forbidigo` reject the default and global loggers and `slog.Default()` (section 1). | — |
| Constant lowercase message. `event` on audit and security records | `sloglint` `static-msg` and `msg-style: lowercased` | Presence and name of `event` |
| A ledger domain event uses one package-level `domainevent.Definition` only under `event` | `telemetrylint` `event-key` rejects a `domainevent.Definition` that `log/slog` receives under a key other than the constant `event`, or in a group with a name (section 8). | One package-level definition for each event |
| `snake_case`, canonical keys. The error key is `error` | `sloglint` `key-naming-case: snake` and `forbidden-keys: [err, cause, action]` | Canonical keys (section 2.3) |
| Level. The failure is logged one time | — | All |
| Principals as `id.Principal` under a reserved key | `telemetrylint` `principal-log` rejects a value under a reserved key that is not an `id.Principal`, and a principal that a `log/slog` call receives as a string (section 5.1, rules 2 and 5). `telemetrylint` `principal-sink` rejects a principal in `fmt.Errorf` (section 4). In test files, `gocritic` ruleguard (`tools/lintrules/ruleguard/rules.go`) rejects `slog.String` under a reserved key and a principal rendered with `String()` or `string(p)`. | Where section 5 permits a principal |
| No section 6.1 data, section 6.2 data in derived form, no full structs | `telemetrylint` rejects a value of a `credential-types` type (`model.Secret`, `model.ContinuationParameter`), or a value derived from one, as a log attribute. | All other data classes |
| Sensitive types implement `slog.LogValuer`, `fmt.Stringer`, and `fmt.GoStringer` | — | All. Add the type to `credential-types` in `.golangci.yml`. |
| A test asserts that credentials are not in the logs | — | All |

`principal-log` checks these places in all non-test, non-generated Go files of the repository (except the ExtProc packages in `principal-log-exempt-packages`):

- The key-value arguments of each `log/slog` call, which include `slog.String` and `slog.Any`.
  A principal as a string includes the result of `Principal.LogValue()`. The rule also reads a variable as its first assigned value, if no later statement assigns the variable before the call. It follows such a value through other variables, and through a concatenation, a conversion, a string slice, or a `fmt.Sprint*` call. It does not follow a boolean or a number, such as the result of `Principal.IsZero()`. It treats a reassigned variable that a closure captures as unknown.
- The key-value pairs in a `[]any` literal and in an `append` call on a `[]any`. A call spreads these lists with `args...`.
  The rule checks each reserved key in all such lists. A reserved key can be the last element of a list, and its value the first argument of the `append` statement that directly follows.
  It rejects a principal as a string only in a list that a `log/slog` call in the same package spreads.
  It follows the spread argument to its variable, and an assignment to that variable to its value. It does not follow a function result, a struct field, or a parameter.
  When the call spreads a part of a list with constant bounds, such as `args[2:]`, the rule reads the pairs from the start of that part and ignores the elements outside it. When it does not know the length of the list before an `append` call, it can also report an appended element that is outside the part.
  It ignores an assignment after the last call that spreads the variable.
  It also ignores an assignment when a later statement assigns a new literal to the variable before the call. That statement must be in the block of the call, or in a block around it.
  It does not ignore an assignment when the assignment or the call is in a loop, a closure, or a function with a `goto` statement, or when the variable is a package-level variable.
- Each `slog.Attr` literal. Its value must be `slog.AnyValue` of an `id.Principal`.

`principal-log` does not check test files. The ruleguard rule `principalLogString` checks `slog.String` calls there, in ExtProc also. The tests of the principal policy handler are exempt, because they log a plain string under a reserved key on purpose.

`principal-log` does not check ExtProc, which logs the raw principal under a reserved key (section 5.1, rule 10). `principal-log-exempt-packages` in `.golangci.yml` lists the ExtProc packages, and `principal-log-keys` lists the reserved keys. `TestReservedPrincipalKeysMatchLintSettings` (`internal/adapters/telemetry`) fails when `principal-log-keys` and the keys of the principal policy handler are different.

`event-key` checks the same places across all non-test, non-generated Go files of the repository, including ExtProc (it has no package exemptions). It also finds the initial value of a `slog.Value` variable, and the `append` call that supplies the value of a key in a `[]any`. It treats a reassigned variable that a closure captures as unknown.
A definition in `slog.AnyValue` or in a conversion to `any` is a definition: the rule rejects it under a different key.
The rule also rejects a definition under `event` in a `slog.Group` or `slog.GroupAttrs` call with a constant name that is not empty, because the ledger reads `event` only at the top level of a record. A group with an empty name is permitted at the top level, but not in a group with a name. The rule also reads a variable in the arguments of the call as its first assigned value. It follows a slice that the call spreads as `principal-log` does, which includes each `append` call. It does not read a group that `slog.GroupValue` makes.

`forbidigo` also rejects `fmt.Print*`, the `log` package, and `*log.Logger` methods outside `cmd/` and `tools/` (section 7).

A finding that the code cannot avoid carries `//nolint:<linter> // <reason>` at the call. `.golangci.yml` excludes existing violations by path and names the issue that fixes them. Remove the exclusion in the change that fixes the violations, so the rule then holds for the whole repository.
