# Contract: Observability

**Feature**: `053-session-auto-refresh` | FR-017 to FR-024, FR-027 to FR-030, SR-007 | Research R10 to R13

These names become a compatibility surface once released. All instruments use the global MeterProvider (ADR 011) on meter `oauth2session`. Nothing is exposed on `/metrics` or `/health`.

## New instruments

| Instrument | Kind | Unit | Attributes | Recorded when |
|---|---|---|---|---|
| `oauth2session.sessions` | `Int64ObservableGauge` | `{session}` | `service_id`, `expiry` (`valid`, `expiring`, `expired`, `unknown`), `refreshable` (`true`, `false`) | Each export cycle with a successful health query: one point per service with sessions and per `(expiry, refreshable)` combination, zero-filled |
| `oauth2session.sweep.duration` | `Float64Histogram`, buckets `1, 5, 10, 30, 60, 120, 300, 600, 1200, 1800, 3600` | `s` | `outcome` (`completed`, `rejected`, `aborted`, `canceled`), `dry_run` (`true`, `false`) | Each sweep request with an operator principal, at the same time as the `session sweep` audit record |
| `oauth2session.sweep.skipped` | `Int64Counter` | `{refresh}` | `triggered_by="sweep"` | Each skipped candidate in a real sweep |

## Changed instruments (User Story 4)

| Instrument | Attributes | Recorded when |
|---|---|---|
| `oauth2session.sweep.refreshed` | `triggered_by="sweep"`, `service_id` | Unchanged |
| `oauth2session.sweep.failed` | `triggered_by="sweep"`, `service_id`, `failure_detail` | Unchanged |
| `oauth2session.proactive_refresh.triggered` | `triggered_by="background"`, `service_id` | Unchanged |
| `oauth2session.proactive_refresh.failed` | `triggered_by="background"`, `service_id`, `failure_detail` | Unchanged |

`service_id` on these counters and on `oauth2session.sessions` is the service's canonical ID when one is set, otherwise its UUID (FR-030). Releases before FR-030 export the UUID for every service, so queries that match the UUID of a service with a canonical ID must switch to the canonical ID. The counters look the canonical ID up when they record, and the gauge once per export cycle; both use the UUID when the lookup fails. The background triggered counter is recorded by the worker that runs the refresh, so the lookup stays off the token exchange.

`failure_detail` is the `ErrorDetail` of the failure's error metadata, the value that `session.oauth2.refresh_failed` logs as `failure_detail`. `oauth2session.sweep.skipped` and `oauth2session.proactive_refresh.dropped` keep `triggered_by` only. This supersedes the single-attribute rule in the [029 observability contract](../../029-proactive-token-refresh/contracts/observability.md).

Cardinality: `oauth2session.sessions` has 8 × services series per replica. The histogram has 8 attribute combinations. The refreshed and triggered counters have one series per service, and the failed counters at most one per service and `failure_detail` value. No instrument carries a principal, session ID, or token (FR-022).

## Renamed instruments

Releases before the OpenTelemetry naming scheme (`coding-standards/OPENTELEMETRY.md` section 5.2) export these instruments under earlier names. A broker exports one name or the other, never both, so dashboards and alerts that span the upgrade query both.

| Instrument | Earlier name |
|---|---|
| `oauth2session.sessions` | `oauth2_sessions` |
| `oauth2session.sweep.duration` | `session_sweep_duration_seconds` |
| `oauth2session.sweep.refreshed` | `session_sweep_refreshed_total` |
| `oauth2session.sweep.skipped` | `session_sweep_skipped_total` |
| `oauth2session.sweep.failed` | `session_sweep_failed_total` |
| `oauth2session.proactive_refresh.triggered` | `proactive_refresh_triggered_total` |
| `oauth2session.proactive_refresh.dropped` | `proactive_refresh_dropped_total` |
| `oauth2session.proactive_refresh.failed` | `proactive_refresh_failed_total` |

## New log record

| Message | Level | Attributes | Emitted when |
|---|---|---|---|
| `session health query failed` | WARN | `error_kind` (storage error kind, e.g. `timeout`, `unknown`) | The health query fails, times out, or returns an invalid group. At most once per export cycle per replica. |

The message contains no SQL text, principal, or session ID.

## Aggregation guidance (operations guide)

| Signal | Aggregate across replicas with | Why |
|---|---|---|
| `oauth2session.sessions` | `max` | Every replica reports the same totals |
| `oauth2session.sweep.*` | `sum` | Only the replica that served the request records it |

Backends that translate OTLP names (for example to Prometheus naming) change them. The guide tells operators to look up the translated name in their backend. The example queries use the names that the Prometheus OTLP receiver produces by default: dots become underscores, counters end in `_total`, and the duration histogram ends in `_seconds`.

## Example queries (operations guide, PromQL as an example language)

```promql
# Sessions per service, expiry class, and refreshability
max by (service_id, expiry, refreshable) (oauth2session_sessions)

# Expired sessions that a refresh could renew. Inactive sessions with access tokens
# shorter than the sweep lookahead stay here between keep-alive refreshes, so chart
# this series and alert on completed sweeps instead.
max by (service_id) (oauth2session_sessions{expiry="expired",refreshable="true"})

# Users who must reconnect, rising over a day
max by (service_id) (oauth2session_sessions{expiry="expired",refreshable="false"})
  - max by (service_id) (oauth2session_sessions{expiry="expired",refreshable="false"} offset 1d) > 0

# No completed real sweep in three hours (hourly schedule). `or vector(0)` also fires
# when no completed run was ever recorded.
(sum(increase(oauth2session_sweep_duration_seconds_count{outcome="completed",dry_run="false"}[3h])) or vector(0)) == 0

# Health gauge missing for fifteen minutes although it reported sessions before
absent_over_time(oauth2session_sessions[15m])
  and on() (max(max_over_time(oauth2session_sessions[1h] offset 15m)) > 0)

# Sweep failures over a day
sum(increase(oauth2session_sweep_failed_total[1d])) > 0

# Refresh failures per service and reason over the last hour
sum by (service_id, failure_detail) (
  increase(oauth2session_sweep_failed_total[1h]) or increase(oauth2session_proactive_refresh_failed_total[1h])
)
```

For clusters that run kube-state-metrics (optional):

```promql
time() - kube_cronjob_status_last_successful_time{cronjob=~".*-session-sweep"} > 3 * 3600
kube_job_status_failed{job_name=~".*-session-sweep-.*"} > 0
```
