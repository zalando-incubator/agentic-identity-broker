# Data Model: Per-agent service requirements sub-resource

**Feature**: `specs/20261222-090335-agent-service-requirements` | **Spec**: [spec.md](spec.md) | **Research**: [research.md](research.md)

No entity, typed ID, table, column, or index is added. The names below are the planned Go names.

## Existing aggregate

| Element | Location | Change |
|---|---|---|
| `storage.Agent` | `internal/domain/storage/agent.go` | None. Aggregate root that owns the ordered requirement set |
| `storage.ServiceRequirement` | `internal/domain/storage/service_requirement.go` | Gains `Equal`; fields do not change |
| `agents.service_requirements` | JSONB, nullable, GIN index (migration `005`) | None |

### ServiceRequirement

| Field | Rule |
|---|---|
| `ServiceID` | Existing service. Unique in one agent; it identifies the requirement |
| `RequirementType` | `mandatory` or `optional` |
| `RequiredScopes` | Ordered. No empty name. Each one is defined by the service at the time of writing |
| `RequireAllScopes` | When true, `RequiredScopes` is empty |

`Equal` compares the service, the type, `RequireAllScopes`, and the ordered scope list. A nil list equals an empty one (FR-007). `sameDefinition` in `reconcile.go` uses the same comparison today and calls `Equal` afterwards.

## Operations

New file `internal/domain/agents/service_requirements.go`:

| Method of `agents.Service` | Result | Errors, in addition to storage failures |
|---|---|---|
| `ListServiceRequirements(ctx, agentRef)` | The stored set in order | Agent not found |
| `GetServiceRequirement(ctx, agentRef, serviceRef)` | One requirement | Agent not found, `ports.ErrRequiredServiceNotFound`, `ErrServiceRequirementNotFound` |
| `AddServiceRequirement(ctx, agentRef, serviceRef, requirement)` | Change | Agent not found, `ErrServiceRequirementExists`, `ports.ErrRequiredServiceNotFound`, validation |
| `SetServiceRequirement(ctx, agentRef, serviceRef, bodyServiceRef, requirement)` | Change | Agent not found, `ports.ErrRequiredServiceNotFound`, `ErrServiceReferenceMismatch`, validation |
| `RemoveServiceRequirement(ctx, agentRef, serviceRef)` | Change | Agent not found, `ports.ErrRequiredServiceNotFound`, `ErrServiceRequirementNotFound`, validation |

`agents.Service` owns target reference resolution and error precedence (FR-011): each method resolves `agentRef` and verifies the agent exists before resolving any service reference, for UUIDs and canonical IDs alike. Writes re-check the agent under the row lock. On `SetServiceRequirement`, `ports.ErrRequiredServiceNotFound` applies only to the path `serviceRef` (or a service deleted before the lock); an unknown or non-matching `bodyServiceRef` returns `ErrServiceReferenceMismatch` (storage failures still propagate). After the agent is resolved, write rejections are wrapped in `ServiceRequirementError` carrying `AgentID` (matching `consent.AgentGrantWriteError`), so the handler includes `agent_id` in rejection logs without probing target existence itself.

`ServiceRequirementChange` holds:

- `AgentID`: the resolved UUID of the agent (used for `201 Location`).
- `Requirement`: the requirement as stored, or the removed one.
- `Requirements`: the complete resulting set, never nil.
- `Outcome`: `ServiceRequirementAdded`, `ServiceRequirementReplaced`, `ServiceRequirementUnchanged`, or `ServiceRequirementRemoved`.

Each sentinel is the cause of a `storage.StorageError` with a fitting kind (`conflict` or `not_found`). Callers decide with `errors.Is`, and storage spans record the result as an outcome, not as a failure.

### State transitions of one requirement

| Current state | Add | Set, different | Set, equal | Remove |
|---|---|---|---|---|
| Absent | Added, last position | Added, last position | — | Not found |
| Present | Conflict | Replaced, same position | Unchanged, nothing stored | Removed, others keep their order |

A transition that stores something first passes the checks of [research.md](research.md) R4 and then sets `updated_at` to the current UTC time. A rejected or unchanged transition leaves the row untouched.

## Ports

In `internal/ports/storage.go`, marked `//repolint:drivenport`:

```go
// AgentServiceRequirementRepository reads and changes the service requirements of one Agent. It
// writes no other Agent column except updated_at.
type AgentServiceRequirementRepository interface {
	// GetWithStoredRequirements is Get of the Agent repository, except that it keeps the difference
	// between an empty and a null scope list. A missing Agent is a not_found StorageError.
	GetWithStoredRequirements(ctx context.Context, agentID id.AgentID) (*storage.Agent, error)
	// WithLockedServiceRequirements locks the Agent row against other writers, reads the committed
	// definition with its account links and without client URIs, and runs change with the caller's
	// context. A nil write stores nothing. An error from change is returned and stores nothing.
	// A missing Agent is a not_found StorageError. If the written service no longer exists, the
	// error wraps ErrRequiredServiceNotFound.
	WithLockedServiceRequirements(ctx context.Context, agentID id.AgentID,
		change func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error)) error
}
```

`GetWithStoredRequirements` exists because `Agent.Copy` turns an empty scope list into `null`. A full replacement and `AgentRepository.Get` copy the agent, and FR-021 keeps both unchanged. The reads of the sub-resource and `GET /api/agents/{agent-id}` use the stored values. A read after a change then shows the same requirement as the response of the change, and as the full agent representation (FR-009). For `GET /api/agents/{agent-id}` this is a small visible change: a stored empty list was shown as `null` and is now `[]`, as `GET /api/agents` already shows it.

`storage.ServiceRequirementsWrite` holds `Requirements` (the complete new set), `Written` (the ID of the added or replaced service, nil for a removal), and `UpdatedAt`.

| Item | Change |
|---|---|
| `ports.ErrRequiredServiceNotFound` | New sentinel |
| `agents.ServiceRequirementValidator` | Gains `ValidateServiceRequirement(ctx, requirement) error` and `ResolveExistingServiceID(ctx, reference) (id.ServiceID, error)` |
| `thirdparty.ThirdpartyOAuth2ProviderService` | Gains `ValidateServiceRequirement`, `ResolveExistingServiceID`, and `GetByIDsWithoutSecrets` |
| `agents.Service` | Gains `WithServiceRequirements(repository)`; wired in `internal/app/builder.go` |

## Transaction of one change

1. Take the capability-model write lock.
2. `BEGIN`; `SELECT id FROM agents WHERE id = $1 FOR NO KEY UPDATE`. No row means "agent not found".
3. In the same transaction, read the definition and the account links with the existing one-statement query.
4. Run the callback. It reads the written service, the permission sets, and the capabilities on other connections.
5. When there is something to store:
   1. For an added or replaced requirement, lock the service row with `FOR SHARE`.
   2. `UPDATE agents SET service_requirements = $2, updated_at = $3 WHERE id = $1`.
6. `COMMIT`, or `ROLLBACK` when nothing is stored.
7. When something was stored, write the audit record.
8. Release the write lock.

The configured storage timeouts limit each step. The write timeout applies to the wait for a connection and the row lock (step 2), and to steps 5 and 6. The read timeout applies to step 3. The callback in step 4 uses the caller's context, and its reads have their own timeouts. Any timeout returns a `StorageError` of kind `timeout`. A timeout before `COMMIT` (steps 2 to 5) stores nothing. A timeout during `COMMIT` (step 6) leaves the outcome unknown: PostgreSQL can still commit the transaction, while step 7 does not run, so both the stored state and the audit record are unknown.

## Interaction with other writers

| Concurrent operation | Serialized by | Result |
|---|---|---|
| Targeted change, same agent | Write lock and row lock | Each one uses the result of the previous one |
| Full replacement or reconciliation | Write lock | One after the other. A later full replacement overwrites the set, as today |
| Permission-set update | Write lock | The later one is checked against the earlier one |
| Capability-group update | Write lock | One after the other. It cannot uncover a requirement (research R12) |
| Agent deletion | Row lock | The change commits first, or it reports "not found" |
| Deletion of the written service | `FOR SHARE` on the service | The deletion is refused, or the change reports the service as missing |
| Scope removed from the written service | Not serialized | The requirement can become outdated, as with a full replacement (spec, Edge Cases) |
| Grant writes, refresh-token rotation, authorization codes | Grant writes: write lock. Others: none | Not blocked by the row lock (R2) |
