# A Lower Layer's Limit Cuts Off the Configured Value

**Components**: HTTP server, gRPC server, approval long-poll, ExtProc request bodies, timeouts, size limits, E2E harness
**Original fixes**: [PR #309](https://github.com/zalando-incubator/agentic-identity-broker/pull/309) (timeout), [PR #282](https://github.com/zalando-incubator/agentic-identity-broker/pull/282) (size)

## Rule

A configured timeout or size works only if every layer below it allows at least as much. When you add or raise one, find the limits below it.
A passing E2E test does not prove that a timeout works in production, because the E2E harness does not set the production server timeouts.

## Scenario

ExtProc keeps its approval cache current with a long-poll to `GET /api/approvals`. The broker holds the request for up to 30 seconds by default.
When nothing changes in that time, the broker answers `304` and ExtProc polls again.

## Mistaken Assumption

The handler treated its poll timeout as the only limit on the wait. The HTTP server under it has its own [`WriteTimeout` of 15 seconds](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/internal/adapters/http/server.go#L76).

The E2E scenario for this case passed, so the behavior looked proven. But that test polls for only 1 second, against a server that has no `WriteTimeout`.

## What Went Wrong

1. The handler waited 30 seconds and wrote the `304`. The write deadline had passed 15 seconds earlier, so the response was lost.
2. ExtProc saw a closed connection instead of a `304` and logged `approval cache sync failed`.
3. ExtProc backed off for up to one minute instead of polling again. New approvals and revocations reached it late.

## Fix

Before it waits, the handler moves its write deadline to the poll timeout plus 15 seconds, with `http.ResponseController`.
The timeout of the server stays the same for all other requests.

## The Same Mistake With a Size Limit

`authorization.max_body_size` sets the largest request body that ExtProc accepts. The proxy sends such a body as one gRPC message, and grpc-go rejects messages above 4 MiB by default.
Larger bodies thus failed with `ResourceExhausted` before ExtProc compared them with `max_body_size`. PR #282 derives the gRPC receive limit from `max_body_size`.

## What Future Changes Must Preserve

- For a handler that waits or streams for longer than 15 seconds, extend the write deadline for that request. Do not remove the timeout of the whole server.
- When you add a limit, list the limits below and beside it: HTTP server, gRPC server, proxy, client, and the other side of the connection.
- Derive the lower limit from the configured value. Two independent constants drift apart.
- Test with a real server that has the lower limit set, and with a value above that limit. A response recorder or a short wait cannot show the fault.

In review, look for a new wait, timeout or size setting without a test that goes above the default of the layer below.

## Regression Tests

- [`TestSyncHandler_LongPollOutlivesServerWriteTimeout`](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/internal/adapters/http/handlers/approval/sync_handler_test.go#L359)
- [`TestGRPCServerOptions_AcceptsBufferedBodyUpToMaxBodySize`](https://github.com/zalando-incubator/agentic-identity-broker/blob/d5a7b031014af3e09dafea29357c72ad5224411c/cmd/extproc-token-exchange/root_test.go#L240)

The E2E scenario US4-S2 in `tests/e2e/approval_api_test.go` still passes when the fix from PR #309 is removed. Only the handler test fails.

```bash
go test ./internal/adapters/http/handlers/approval/ -run LongPollOutlivesServerWriteTimeout
go test ./cmd/extproc-token-exchange/ -run AcceptsBufferedBodyUpToMaxBodySize
```
