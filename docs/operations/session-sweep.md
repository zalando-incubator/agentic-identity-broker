# Refresh third-party sessions

## How refresh works

If the access token is still valid, the broker returns it without waiting for a provider response, unless the provider has already rejected the session's refresh token. A recorded rejection refuses the exchange with `invalid_grant` even before the access token expires. If the access token expires within `token_refresh.lookahead_duration`, the exchange refreshes it and waits up to `token_refresh.exchange_wait` for the new token. When the wait runs out, it returns the current token and the refresh finishes in the background.

If the access token has expired, the exchange waits for an on-demand refresh before responding. If the refresh succeeds, the broker updates the existing session and returns the new token. An absent refresh token, or one the provider has already rejected, requires the user to reconnect. A provider response with 4xx `invalid_grant` (other than `429`) also requires reconnection, and the broker records it as a rejection. Other provider errors, including `429` and `5xx`, return `server_error` without requiring user reconnection. The broker does not return the expired access token as a fallback.

A sweep selects all sessions due within the lookahead window, including sessions with active exchanges. It also reaches inactive sessions that do not trigger background refresh. Sessions without a recorded access-token expiry are not included. Sessions that stopped working after a client-ID change are not included either. They appear in no count, and the broker does not contact the provider until the user reconnects.

A session whose access token lived shorter than the lookahead, from when the session was last connected or refreshed to its expiry, would be due again on every run, whether or not a refresh keeps it valid until the next one. The sweep refreshes such a session only when that was at least its share of `token_refresh.sweep.keep_alive_interval` (default `24h`) ago. Each session's share lies between half and the full interval and is fixed by its ID, so sessions refreshed in one run come due in different runs. This keeps the refresh token in use; exchanges refresh the access token when they need it. The broker itself does not schedule sweeps. Run them on demand, enable the [chart-managed schedule](#use-the-chart-managed-schedule), or schedule them with another external job.

## Before you run a sweep

CAUTION: Send manual requests through your authenticated admin proxy. A sweep can refresh sessions for all users. Do not expose the admin server directly or send identity headers from a client. The proxy must authenticate and authorize the operator. For the chart-managed schedule, see the [trust requirements](#use-the-chart-managed-schedule) of each target.

Use the proxy URL that matches the broker's configured admin public URL. The proxy must preserve its Host header. Send `Content-Type: application/json` with every request, including an empty JSON object.

Set the caller and proxy timeouts to allow for provider responses and the number of sessions due. A sweep waits for each refresh before it proceeds to the next session. If a request times out, earlier refreshes remain saved. Examine the audit event and session state before you start another sweep.

Provider outages consume database capacity as well as HTTP time. Each refresh keeps its row lock and connection across up to three attempts and two `Retry-After` waits of up to ten seconds. PostgreSQL admits at most 20 locked-session operations across background refreshes, on-demand refreshes, sweeps, and reconnects. Excess operations wait before acquiring a connection and can fail within `storage.timeouts.write` (default `10s`). Five of the 25 pool connections remain outside locked-session work. A sequential sweep does not prevent other sweeps or on-demand sessions from competing for this capacity.

## Run a sweep

Run a dry run before you schedule the first sweep. The examples use an operator certificate and key for authentication at the proxy. If your proxy uses a different method, use its approved authentication method instead. Keep credentials in restricted files from your credential manager. Set `OPERATOR_CERT_FILE` and `OPERATOR_KEY_FILE` to those file paths.

CAUTION: If you omit `dry_run`, the broker starts a real sweep. Set `"dry_run":true` to preview without changing sessions.

```sh
ADMIN_PROXY_URL=https://broker-admin.internal.example.com
curl --cert "$OPERATOR_CERT_FILE" --key "$OPERATOR_KEY_FILE" \
  --fail-with-body --silent --show-error --max-time 900 \
  -H 'Content-Type: application/json' \
  -d '{"lookahead_duration":"PT10M","dry_run":true,"page_size":100}' \
  "$ADMIN_PROXY_URL/api/sessions/sweep"
```

If the dry-run counts match the sessions you expect, run a real sweep:

```sh
curl --cert "$OPERATOR_CERT_FILE" --key "$OPERATOR_KEY_FILE" \
  --fail-with-body --silent --show-error --max-time 900 \
  -H 'Content-Type: application/json' \
  -d '{"lookahead_duration":"PT10M","dry_run":false,"page_size":100}' \
  "$ADMIN_PROXY_URL/api/sessions/sweep"
```

CAUTION: Sending `{}` starts a real sweep with the configured lookahead and page size. Omitted `dry_run` defaults to `false`. `lookahead_duration` accepts a positive ISO 8601 duration, such as `PT10M` or `P1D`. It does not accept `10m`, weeks, months, or years. `page_size` accepts `1` through `1000`. The broker rejects invalid or unknown request fields with `400`.

The lookahead also decides which sessions count as short-lived (see [Schedule sweeps](#schedule-sweeps)). A manual sweep with a wider lookahead than the schedule's, such as `P1D`, skips every session whose access token lived shorter than that until its keep-alive interval has passed, so it can refresh fewer sessions than a scheduled run.

A completed sweep returns a count-only response:

```json
{"refreshed":42,"skipped":3,"failed":1,"total_evaluated":46,"service_account_sessions_removed":0,"dry_run":false}
```

- `refreshed`: Sessions with a saved refresh. In a dry run, sessions eligible for refresh, with no provider call or saved change.
- `skipped`: Candidates that no longer require a refresh at evaluation time. This includes a candidate whose session stopped working after a client-ID change while the sweep ran.
- `failed`: Candidates with no usable refresh token, or a provider error during a real sweep. A dry run cannot detect provider errors.

For a candidate of a filesystem service, a real sweep first reads the client-ID file. If the file contains a different client ID than the one that obtained the session's tokens, the sweep counts the candidate as `failed` and sends no provider request. This applies with or without a refresh token. The session stops working, later sweeps exclude it, and the user must reconnect the service. A dry run reads no client-ID file. It classifies candidates by their recorded state, so it does not report a file change that no request has detected yet.
- `total_evaluated`: Sum of `refreshed`, `skipped`, and `failed`. Sessions outside the window do not contribute.
- `service_account_sessions_removed`: Service-account tokens the broker obtained for agents and removed because the agent has no grant, its grant has expired, or it no longer links the account the token came from. In a dry run, the tokens that would be removed. These sessions are never refresh candidates and do not count in `total_evaluated`. This pass uses `page_size` and ignores `lookahead_duration`. A changed credential or ceiling removes nothing here; the next exchange obtains the current state.

If every refresh fails but the sweep finishes, the endpoint still returns `200`. Alert on `failed`, not only on HTTP status. If the sweep stops with a server error or a timeout, earlier successful refreshes remain saved. Do not retry without reviewing the audit event and session state.

If you get `403`, check the proxy URL, Host header, and browser origin. If you get `415`, send a JSON content type. If you get `500 server_misconfiguration`, ask the proxy administrator to check operator identity delivery. The broker does not start a sweep without an operator identity.

## Schedule sweeps

Choose the schedule and lookahead together:

- The lookahead must cover the schedule interval plus a margin for one missed or late run. Otherwise, inactive sessions can expire between runs and wait for an on-demand refresh.
- Access tokens that live shorter than the lookahead are refreshed once per keep-alive interval instead of on every run. Set `token_refresh.sweep.keep_alive_interval`, plus one schedule interval and a margin for missed or late runs, below the shortest time after which your providers expire an unused refresh token.

For example, an hourly schedule with a two-hour lookahead (`PT2H`) keeps access tokens valid for more than two hours fresh between runs. Sessions with tokens shorter than two hours, such as one-hour tokens, are refreshed by the exchanges that use them and otherwise about every 12 to 24 hours. Allow for provider latency and the number of sessions due when you set timeouts, and keep the Job deadline above the request timeout.

### Use the chart-managed schedule

The broker Helm chart renders an optional CronJob that calls the sweep. Set `sessionSweep.enabled: true`; the [chart README](https://github.com/zalando-incubator/agentic-identity-broker/blob/main/charts/agentic-identity-broker/README.md#scheduled-session-sweep) lists every value. The defaults run hourly with a `PT2H` lookahead, a 1800-second request timeout, a 2100-second Job deadline, and a one-hour late-start window. The CronJob never overlaps a running sweep and, by default, never retries a failed Job.

A run succeeds on any `2xx` response, even when `failed` is greater than zero. A failed candidate needs either the user to reconnect or the provider to recover, and an immediate retry would fail the same way. The next run tries it again, and the health metrics below show how many sessions are affected. Any other status, a timeout, or an unreachable target fails the Job.

A rolling update of the broker can stop the replica that serves a sweep. The Job then fails and that run is lost. Sessions it already refreshed stay refreshed. To retry such a run, set `sessionSweep.backoffLimit: 1`. The retry evaluates only the sessions that are still due. `activeDeadlineSeconds` covers all attempts.

The chart has no identity model. Supply the credential that your admin path accepts as literal headers, headers read from mounted files, or a TLS client certificate; rendering fails without one. `curl` reads each header file itself at run time, so its value never appears in the manifest, a process argument list, the environment, or the log. A missing header file fails the run before any request is sent. `curl` trims the value and escapes any quote, backslash, or line break in it, so a malformed file cannot alter the request and fails with the target's status. Literal headers are rendered into the manifest, so never put secrets in them. Give the job a dedicated operator principal, so the sweep audit event distinguishes scheduled sweeps from manual ones.

Send the request through your authenticating proxy. With a projected ServiceAccount token:

```yaml
sessionSweep:
  enabled: true
  url: https://broker-admin.internal.example.com
  headersFromFile:
    Authorization:
      path: /var/run/secrets/session-sweep/token
      prefix: "Bearer "
  volumes:
    - name: proxy-token
      projected:
        sources:
          - serviceAccountToken:
              path: token
              audience: broker-admin-proxy
              expirationSeconds: 3600
  volumeMounts:
    - name: proxy-token
      mountPath: /var/run/secrets/session-sweep
      readOnly: true
```

Configure the proxy to validate the token issuer, signature, audience, expiry, and the `<fullname>-session-sweep` ServiceAccount, then forward the operator principal. With a TLS client certificate, set `sessionSweep.tls.certFile`, `keyFile`, and `caFile` to files from a mounted Secret instead.

The admin server authenticates the identity it receives but does not decide who is an operator; the proxy normally makes that decision. When `sessionSweep.url` is empty, the job calls this release's admin Service directly, which is trusted only as far as the admin server's own authentication goes. If you use that target, allow only the proxy and the sweep job to reach the admin port. For example:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: broker-admin-port
  namespace: identity-broker
spec:
  podSelector:
    matchLabels:
      app.kubernetes.io/name: agentic-identity-broker
      app.kubernetes.io/instance: broker
  policyTypes: ["Ingress"]
  ingress:
    - ports:
        - port: 8000                              # end-user API
    - from:
        - podSelector:
            matchLabels:
              app.kubernetes.io/component: session-sweep
              app.kubernetes.io/instance: broker
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: admin-proxy   # your authenticating proxy
          podSelector:
            matchLabels:
              app.kubernetes.io/name: admin-proxy        # your proxy's pod labels
      ports:
        - port: 14000                             # admin API
```

Replace the namespace, release, and proxy selectors with your values. Keep `namespaceSelector` and `podSelector` in the same peer so that only the proxy pods in that namespace are admitted, not every pod there. A policy that selects the broker pods denies every ingress it does not list, so keep the end-user rule.

### Render the CronJob as plain manifests

Deployments that apply plain manifests can render the same resources with `helm template`:

```bash
helm template broker ./charts/agentic-identity-broker -n identity-broker -f values.yaml \
  --show-only templates/cronjob-session-sweep.yaml \
  --show-only templates/serviceaccount-session-sweep.yaml
```

Any other scheduler can send the same request. Apply the same lookahead, timeout, overlap, and credential guidance.

## Monitor and resolve failures

If metrics are enabled, use the exported OpenTelemetry instruments. The broker does not expose them on `/metrics` or `/health`.

| Instrument | Kind | Meaning |
|---|---|---|
| `oauth2session.sessions{service_id, expiry, refreshable}` | Gauge | Stored sessions per service, access-token expiry class (`valid`, `expiring`, `expired`, or `unknown`), and whether a usable refresh token exists (`true` or `false`). Every combination is reported for a service with sessions, with zero when empty. |
| `oauth2session.sweep.duration{outcome, dry_run}` | Histogram | Duration of each sweep request with an operator principal. `outcome` is `completed`, `rejected`, `aborted`, or `canceled`. Its count series counts runs. |
| `oauth2session.sweep.refreshed{service_id}` | Counter | Sessions refreshed by real sweeps. |
| `oauth2session.sweep.skipped` | Counter | Candidates a real sweep skipped because another refresh renewed them or they were deleted. |
| `oauth2session.sweep.failed{service_id, failure_detail}` | Counter | Candidates that failed during real sweeps. `failure_detail` is the detail code that `session.oauth2.refresh_failed` logs, for example `refresh_rejected`, `access_token_expired`, or `client_id_invalidated`. |
| `oauth2session.proactive_refresh.triggered{service_id}` | Counter | Background refresh attempts accepted during token exchange. |
| `oauth2session.proactive_refresh.dropped` | Counter | Background refresh attempts dropped under load. |
| `oauth2session.proactive_refresh.failed{service_id, failure_detail}` | Counter | Accepted background refresh attempts that failed, with the same `failure_detail` codes. |
| `oauth2session.proactive_refresh.wait_expired{service_id}` | Counter | Token exchanges that returned the current token because `token_refresh.exchange_wait` ran out before the refresh finished. |

Earlier releases export these instruments under Prometheus-style names: `oauth2_sessions`, `session_sweep_duration_seconds`, `session_sweep_refreshed_total`, `session_sweep_skipped_total`, `session_sweep_failed_total`, `proactive_refresh_triggered_total`, `proactive_refresh_dropped_total`, and `proactive_refresh_failed_total`, in the order of the table. `oauth2session.proactive_refresh.wait_expired` has no earlier name. A broker exports one name or the other, never both.

`service_id` is the service's canonical ID when one is set, otherwise its UUID. Canonical IDs are unique and never look like UUIDs, so each value names one service. Earlier releases reported the UUID for every service. Setting or changing a canonical ID starts new series for that service, so a query whose window spans the change sees both values. The counters look the canonical ID up when they record, and the gauge once per export; both use the UUID if that read fails. Logs keep the UUID in `service_id`.

`expiry` is `valid` when the access token expires after now plus `token_refresh.lookahead_duration`, `expiring` when it expires within that window, `expired` when it has already expired, and `unknown` when no expiry is recorded. `refreshable` is `true` when a refresh token is present and not expired. `expiry="expired",refreshable="true"` counts sessions that a refresh could renew. It includes inactive sessions whose access tokens live shorter than the sweep lookahead: the sweep refreshes these once per keep-alive interval, so they spend most of it in this class, and the series does not drop to zero after a run. Chart it, and alert on completed sweeps to find a sweep that does not run. `expiry="expired",refreshable="false"` counts users who must reconnect. The sweep never reaches `unknown` sessions.

Each replica runs one grouped count query for the gauge per metric export cycle, bounded by `token_refresh.health_metrics.query_timeout` alone; `storage.timeouts.read` does not apply to it. If the query fails or times out, that cycle exports no `oauth2session.sessions` points and the broker logs `session health query failed` at WARN with `error_kind`. Set `token_refresh.health_metrics.enabled: false` to stop the query.

Every replica reports the same `oauth2session.sessions` totals, so aggregate the gauge with `max`. Only the replica that served a sweep records its counters and duration, so aggregate those with `sum`. Backends that translate OTLP metric names, for example to Prometheus naming, change them; look up the translated names in your backend.

Dry runs do not increment the refreshed, skipped, or failed counters. The duration histogram records them with `dry_run="true"`, so alert on completed runs with `dry_run="false"`. The sweep audit event records the operator, counts, duration, and outcome without token values. The response also contains no tokens or user identities.

Example queries, in PromQL. They use the names that the Prometheus OTLP receiver produces by default: dots become underscores, counters end in `_total`, and the duration histogram ends in `_seconds`. They cover every broker that reports to the backend. If more than one installation does, add a label selector for one installation to each query, such as its namespace, and alert per installation. Otherwise the sweeps of one installation hide a stopped sweep in another.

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

A replica creates each counter series, and the histogram's count series, on its first event for those attributes. The first exported value already includes that event. Backends that ignore the OTLP start time use it as the baseline, so `increase()` and `rate()` miss it. A service that starts failing can then show no failures until a sweep runs on the same replica again. After a rollout, the completed-sweep alert can fire although sweeps complete, when each run lands on a replica that has not completed one before. In such a backend, subtract the value from the start of the window and count a series that did not exist then from zero:

```promql
# Sweep failures per service and reason over the last hour, including new series
sum by (service_id, failure_detail) (
  max_over_time(oauth2session_sweep_failed_total[1h])
    - (oauth2session_sweep_failed_total offset 1h or max_over_time(oauth2session_sweep_failed_total[1h]) * 0)
)

# No completed real sweep in three hours, including new series
(sum(
  max_over_time(oauth2session_sweep_duration_seconds_count{outcome="completed",dry_run="false"}[3h])
    - (oauth2session_sweep_duration_seconds_count{outcome="completed",dry_run="false"} offset 3h
       or max_over_time(oauth2session_sweep_duration_seconds_count{outcome="completed",dry_run="false"}[3h]) * 0)
) or vector(0)) == 0
```

The completed-sweep alert counts manual sweeps too, so it cannot tell whether the schedule itself still runs. Alert on the scheduler as well. If your cluster runs kube-state-metrics, the CronJob status gives a second signal that does not depend on the broker:

```promql
time() - kube_cronjob_status_last_successful_time{cronjob=~".*-session-sweep"} > 3 * 3600
kube_job_status_failed{job_name=~".*-session-sweep-.*"} > 0
```

With another scheduler, alert on its missed or failed runs.

If `failed` persists across sweeps, examine the refresh failure logs and provider health. A session without a refresh token cannot recover through another sweep. A 4xx provider `invalid_grant` response (other than `429`) also requires user reconnection; the broker records the rejection, and later sweeps skip that session instead of counting it again. Provider rate limits and outages can cause failures without requiring reconnection. Resolve those provider errors before you ask users to reconnect.

Users can reconnect through `GET /api/third-party/{serviceId}/oauth2/authorize`. They can end their own session through `DELETE /api/third-party/{serviceId}/session`. Ending a session removes the stored tokens and can interrupt agents. It does not revoke the tokens at the provider.

The sweep response contains counts, not the identities of affected users. Use your approved support process to contact users. Do not delete another user's session to clear a failed count.
