# Labels and Annotations on Capability Groups and Capabilities

**Status**: Accepted
**Date**: 2026-12-11
**Feature**: `20261127-140720-capability-model`, User Story 4 (issue #730)
**Supersedes in part**: `20261127-190555-capability-model` Decision § 9, only the clause "capability groups carry none". Every other decision of `20261127-190555-capability-model` stays in force.
**Extends**: `20261127-130441-object-labels-annotations`, whose value object, rules, decoding, persistence pattern and exclusions now also cover Capability Groups and Capabilities

## Context

Operators keep capability catalogues in GitOps repositories and internal catalogues, as they do Agents, Services, Permission Sets and Service Accounts. `20261127-130441-object-labels-annotations` gives those four resources Object Metadata. `20261127-190555-capability-model` decided that capability groups carry none, so operators categorize capabilities through naming conventions in `name` or `description`.

A capability group is the operator's catalogue unit, and a capability is the unit that policies key on. Operators want to label both: a group by domain or source system, a capability by owner or risk. Capabilities have no resource of their own. They are written only inside a capability group `POST` or full-replacement `PUT`.

## Decision

1. **Scope.** A Capability Group and each Capability carry one Object Metadata value each (`model.ObjectMetadata`), with every rule of `20261127-130441-object-labels-annotations`: the key, value, count and size rules, the reserved `agenticidentitybroker.dev` prefix, the zero value as empty, and `Validate` in the entity validators. The annotation size limit applies per object.
2. **Decoding.** The group's `metadata` member is read with the existing top-level scan and strict `encoding/json/v2` decoding. Each capability's `metadata` member is read with the same scan, applied to that capability's JSON object. The handler locates the capability objects with the same `encoding/json` rules that decode the rest of the request, so the objects pair with the decoded capabilities by position. A repeated or case-variant member, `"metadata": null`, a `null` value inside a map and every other rejection of the base decision apply to each object.
3. **Messages and order.** Rejections use the fixed messages of the base decision. A capability's message starts with `capabilities[<index>]: `, so the operator can find the failing entry; the index is the only added text. The group's metadata is checked first, then each capability in request order, before any other request validation, service lookup or write. As for Permission Set `PUT`, a `PUT` first resolves a canonical ID in the path, so an unknown canonical ID is `404` whatever the body holds. A UUID in the path is not looked up first: an invalid body with an unknown UUID is `400`. Every rejection is `400 validation failed` and changes nothing.
4. **Write semantics.** A group `POST` or `PUT` replaces the group's metadata and every capability's metadata in full. An omitted member means empty, also for a capability that a `PUT` keeps by `id`, as a capability's name and scopes are replaced. This matches the Permission Set row of the base decision's write matrix. Keys are never merged.
5. **Body size.** A capability-group request body keeps the 512 KiB cap that it already shares with Agent writes and that Service Account writes use. It holds the largest valid annotation map of one object, sent as six-byte escapes. A group whose combined metadata does not fit must be split, or carry less metadata per capability.
6. **Persistence.** Atomic migration `058_capability_metadata` adds `labels` and `annotations` as `JSONB NOT NULL DEFAULT '{}'` to `capability_groups` and `capabilities`, each with a named `CHECK (jsonb_typeof(...) = 'object')` constraint. Both directions take `ACCESS EXCLUSIVE` locks on the two tables with `NOWAIT` under a one-second `statement_timeout`, as `051_object_metadata` does. Rollback loses only capability metadata. Every explicit column list that reads or writes these tables includes both columns, including the capability resolver behind token exchange; reads rebuild the value with `RestoreObjectMetadata` and apply no write rule.
7. **No runtime effect.** Capability group and capability metadata plays no part in authorization, consent, token issuance or claims, CEL, ExtProc or OPA input, approval matching, or the AuthZEN Grant Context. Permission-set capability entries, `Prefer: reference-id=canonical` references and End-User API responses do not carry it. The capability-group audit records keep their fields and carry no metadata key or value. The feature adds no span, attribute, metric or log event.

## Consequences

- Admin API 4.1.0 adds `metadata` to `CapabilityGroupRequest`, `CapabilityGroupResponse`, `CapabilityRequest` and `CapabilityResponse`. The change is additive. End-User API is unchanged.
- An operator who sends a group back without a capability's `metadata` clears it. Clients that read a group and send it back unchanged keep every value.
- A capability resolved for token exchange now carries its metadata in memory. The resolver cache holds it for at most its 60-second lifetime; nothing reads it there.
- A future decision that exposes capability labels to policy must supersede point 7 and decide scope, freshness and write controls, as `20261208-173703-agent-label-opa-impersonation` did for Agent labels.

## Alternatives considered

- **Keep stored capability metadata when a `PUT` omits it.** This would match Service `PUT`, but a group `PUT` replaces every other capability field, and a client could not clear one capability's metadata without sending `{}`. Full replacement keeps one rule for the whole request.
- **A separate capability resource.** Capabilities have no endpoint of their own, and adding one only for metadata would split the aggregate's writes across two resources and two locks.
- **A larger cap for capability groups.** A group carries one metadata value per capability, so a larger cap would admit more annotated capabilities in one request. It would also make capability groups the only metadata write with its own limit. Operators who need more metadata than fits split the group.
- **Labels on groups only.** Policies key on capabilities, so operators want to label the unit they reason about. Labelling only groups would force one group per label value.
