# Contract: Observability (logs, metrics, traces)

**Feature**: `029-proactive-token-refresh` | NFR-001..NFR-004 | Research R7, R11

Operators build alerts on these names. Once released, they are a compatibility surface.

## Metrics (OpenTelemetry, NFR-004)

The counters are emitted through the existing global `MeterProvider` (ADR 011; `internal/adapters/telemetry/provider.go:124-135`).
There is no Prometheus registry, no `/metrics` endpoint, and no `/health` counter surface. When
`telemetry.metrics.enabled=false`, the global no-op provider makes every `Add` free.

| Instrument | Kind | Meter | Attributes | Incremented when |
|---|---|---|---|---|
| `oauth2session.proactive_refresh.triggered` | `Int64Counter` | `oauth2session` | `triggered_by="background"` | A background refresh is accepted into the pool (slot acquired). |
| `oauth2session.proactive_refresh.dropped` | `Int64Counter` | `oauth2session` | `triggered_by="background"` | A background refresh is rejected because every slot is busy. |
| `oauth2session.proactive_refresh.failed` | `Int64Counter` | `oauth2session` | `triggered_by="background"` | An accepted background refresh ends in an error, excluding "session deleted" (a no-op) and "not due" (already refreshed). |
| `oauth2session.proactive_refresh.wait_expired` | `Int64Counter` | `oauth2session` | `triggered_by="background"`, `service_id` | An exchange returns the current token because `token_refresh.exchange_wait` ran out before the admitted refresh finished (amendment 2026-12-09). The refresh continues and is counted as usual. |
| `oauth2session.sweep.refreshed` | `Int64Counter` | `oauth2session` | `triggered_by="sweep"` | A non-dry-run sweep commits a refreshed session. |
| `oauth2session.sweep.failed` | `Int64Counter` | `oauth2session` | `triggered_by="sweep"` | A non-dry-run sweep classifies a candidate as `failed`. |

- Unit `"{refresh}"`. Each instrument has a description string.
- *Renamed to the OpenTelemetry naming scheme (`coding-standards/OPENTELEMETRY.md` section 5.2). Earlier
  releases export `proactive_refresh_triggered_total`, `proactive_refresh_dropped_total`,
  `proactive_refresh_failed_total`, `session_sweep_refreshed_total`, and `session_sweep_failed_total`.*
- Exactly one attribute per instrument, so cardinality is constant. `service_id`, `session_id`, and
  principal are **never** metric attributes.
  *Superseded by [053 User Story 4](../../053-session-auto-refresh/spec.md): the triggered,
  refreshed, and failed counters also carry `service_id`, and the failed counters carry
  `failure_detail`. `session_id` and principal remain excluded.* The wait-expired counter (amendment
  2026-12-09) carries `service_id` too, from the service that the exchange has already read.
- Not counted: deduplicated submissions (key already in flight), submissions after `Close`, and any
  dry-run outcome.
- Instruments are created once per constructor. They are not created per request.

**Useful derived signals**:
- `dropped / (triggered + dropped)`: pool saturation. Raise `background_workers` within its cap, or
  investigate upstream latency.
- `failed / triggered`: provider health for proactive refresh.
- A rate of `oauth2session.sweep.failed` that persists across sweeps: sessions that need
  re-authentication (dead refresh tokens).

## Structured log events

Per-session refresh and saturation events identify the session owner as `principal`. Existing flow, validation, lookup, creation, and termination records retain their principal fields. No event exposes token material or provider secrets.
The shared context handler adds request `actor` and optional `calling_peer` when present. On a sweep, `actor` identifies the operator, not a session owner. The aggregate audit records `operator_principal` without an owner.

| `event` / message | Level | Emitted by | Attributes | Requirement |
|---|---|---|---|---|
| `session.oauth2.token_refreshed` | INFO | `OAuth2SessionService` after the locked `UPDATE` commits | `principal` (session owner), `session_id`, `service_id`, `triggered_by`, `public_client`, `reason=token_refresh_succeeded`, `timestamp` | NFR-001, `SessionTokensRefreshed` |
| `session.oauth2.proactive_refresh_dropped` | WARN | `backgroundRefresher.submit` | `principal` (session owner), `session_id`, `service_id`, `triggered_by=background`, `workers` | NFR-002 |
| `session.oauth2.refresh_failed` | WARN or ERROR per research R11 | trigger-aware caller of `refreshDueSession` | `principal` (session owner), `session_id`, `service_id`, `triggered_by`, `oauth2_session` (bounded `ErrorMetadata`: operation, detail, kind, dependency, provider status); `public_client` only when already known | NFR-003 |
| `session.oauth2.sweep_aborted` | ERROR | `SessionSweepService` | `triggered_by=sweep`, `oauth2_session` metadata, partial `refreshed`/`skipped`/`failed`/`total_evaluated` | NFR-003 (infrastructure) |
| `session sweep` (audit) | INFO | `SessionSweepHandler` | `operator_principal`, `dry_run`, `lookahead`, `page_size`, `refreshed`, `skipped`, `failed`, `total_evaluated`, `duration_ms`, `outcome` ∈ {`completed`, `rejected`, `aborted`, `canceled`} | Principle I (auditable security operations) |

`operator_principal` is the **administrator** identity from the admin proxy. It follows the CIMD key
lifecycle audit precedent (`cimd_client_keys_handler.go:161-163`), and it is not an end-user
principal.

The on-demand path keeps its current failure log level (ERROR) and gains `session_id` and
`triggered_by=on-demand`.

## Traces

| Span | Kind | Parent / link | Attributes |
|---|---|---|---|
| `oauth2session.background_refresh` | internal | **new root**, with a link to the triggering request span | `oauth2.refresh.triggered_by=background`, `oauth2.refresh.outcome` ∈ {`refreshed`, `not_due`, `failed`} |
| (existing) upstream token POST | client | child of the refresh span through the instrumented upstream transport (`builder.go:607-610`) | unchanged; no URL, header, or body recording |

The sweep needs no new span. The request's server span (otelchi) covers it, and per-session upstream
calls appear as its children.
