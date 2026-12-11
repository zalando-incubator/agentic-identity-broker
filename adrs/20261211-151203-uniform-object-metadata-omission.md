# One Omitted-Metadata Rule for Every Admin Resource

**Status**: Accepted
**Date**: 2026-12-11
**Issue**: #581
**Supersedes in part**: `20261127-130441-object-labels-annotations` § Write semantics, only the "Omitted" row of the write matrix and the paragraph on how Agents treat an omitted `metadata`. Every other decision of `20261127-130441-object-labels-annotations` stays in force.
**Supersedes in part**: `047-unique-agent-external-id-reconcile` Decision § 2, only as far as its update-branch field policy covers Object Metadata. Every other decision of `047-unique-agent-external-id-reconcile` stays in force.
**Related**: `20261211-142229-capability-object-metadata`, which gives Capability Groups and Capabilities Object Metadata under this rule

## Context

`20261127-130441-object-labels-annotations` gave Agents, Services, Permission Sets and Service Accounts Object Metadata with two rules for an omitted `metadata` member. Agent `PUT`, Agent collection `PUT` and Permission Set `PUT` cleared the stored metadata. Service `PUT` and Service Account `PUT` kept it. Issue #581 asks for one rule.

A client written before metadata existed sends no `metadata` member. Under the clearing rule, every Agent or Permission Set `PUT` from such a client strips the operator's labels. Today metadata has no authorization effect, but Agent labels already reach local token-claims CEL under `20261204-153127-agent-label-token-claims` and OPA impersonation input under `20261208-173703-agent-label-opa-impersonation`. Losing a label silently changes claims and policy input. Clients must also learn two rules for one member.

## Decision

1. **One rule.** On every Admin write, a sent `metadata` replaces both maps, and a missing `labels` or `annotations` member means an empty map. `{}` clears both. `"metadata": null` and invalid metadata return `400` and change nothing. An omitted `metadata` means empty when the write creates an object, and keeps the stored value when it updates an existing object. Keys are never merged.
2. **Updates covered.** The keep rule applies to Agent `PUT /api/agents/{agent-id}`, the update branch of Agent collection `PUT /api/agents?external_id=`, Permission Set `PUT`, Service `PUT`, Service Account `PUT`, and Capability Group `PUT`. In a Capability Group `PUT` it applies to the group and to each capability kept by `id`. A capability without `id` is created, so an omitted member means empty.
3. **Domain ownership.** Handlers report whether the request sent `metadata`, and domain services decide. Agents use `UpdateInput.MetadataPresent` and `ReconcileInput.MetadataPresent`, like `CanonicalIDPresent`. Permission Sets, Capability Groups and Capabilities use a transient `ObjectMetadataProvided` flag, as Services already do. Service Accounts keep their nil `ServiceAccountUpdate.Metadata`. Each service copies the stored value before it validates, compares, or writes.
4. **Reconcile no-op.** A collection `PUT` that omits `metadata` and changes nothing else is a no-op under `047-unique-agent-external-id-reconcile`: no write and no audit record, and stored timestamps are kept. `metadata` joins `client_id` and `canonical_id` as update-branch fields that are preserved when omitted.
5. **Version.** The rule ships in Admin API 4.1.0 with capability metadata. The response shapes do not change.

## Consequences

- A client that relied on omission to clear Agent or Permission Set metadata now sends `"metadata": {}`. A client that never sends `metadata` keeps the operator's labels.
- An Agent or Permission Set `PUT` that omits `metadata` still writes, advances `updated_at` and emits the update audit record when it is an ID-addressed update. Only the collection `PUT` has a no-op branch.
- A Capability Group `PUT` that omits a capability's `metadata` keeps it, so a client that reads a group, edits one capability and sends the rest back unchanged or without metadata loses nothing.
- Audit records are unchanged and carry no metadata key or value.

## Alternatives considered

- **Clear on omission everywhere.** A `PUT` replaces every other field, so this matches HTTP full-replacement semantics and Kubernetes `PUT`. It would make Service and Service Account `PUT` strip metadata for clients that predate it, and it fails open once labels feed policy.
- **Keep the two rules.** Clients would need per-resource knowledge for one member, which issue #581 reports as the defect.
- **`PATCH` endpoints for metadata.** This would add routes and a merge format without removing the need to decide what an omitted member means on `PUT`.
