# Specification Quality Checklist: Agent grants and service-account links

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-11
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [ ] No [NEEDS CLARIFICATION] markers remain
- [ ] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [ ] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [ ] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- Items marked incomplete require clarification before planning. There is one product question, FR-006; no answer or maintainer approval is assumed.
- FR-006: “When a mandatory permission set contains only optional effective capabilities and the administrator selects none, should the write require at least one explicit capability, store an empty granted set, or automatically select capabilities?” The existing granted-set model requires at least one capability, so choosing a behavior changes either the consent model or what access is granted. The empty-selection acceptance case must be added after this is settled; the other acceptance scenarios remain usable.
- The API, domain, and persistence sections are required by the repository's composed specification template. They capture requested product contracts and binding constraints, not handler structure, SQL schema, implementation algorithms, or library choices. New HTTP examples are expressly proposed contracts to be formalized and approved before implementation.
- No UI change or JWT output is in scope. Existing admin configuration is illustrated using real configuration keys; no Wireloom rendering is applicable.

## Clarification handoff

### Q1 — Mandatory set with no mandatory capabilities

**Context**: FR-003 automatically includes mandatory sets and only their mandatory capabilities. FR-006 identifies that a mandatory set can offer only optional capabilities, while existing stored entries cannot be empty.

**What we need to know**: What happens when no capability is selected from such a set?

| Option | Answer | Implications |
| --- | --- | --- |
| A | Require the administrator to select at least one effective capability explicitly. | Preserves nonempty granted-set entries and avoids implicit optional access; the write fails with a useful validation error until a selection is supplied. |
| B | Store the mandatory set with an empty capability list. | Grants no access from that set, but requires a deliberate change to the existing nonempty granted-entry contract and its consumers. |
| C | Automatically include every effective capability in that mandatory set. | Keeps nonempty entries, but grants optional capabilities that the administrator did not select. |
| Custom | State another rule. | Define both the stored representation and the grant-write outcome so a concrete acceptance scenario can be added. |

**Your choice**: To be supplied in the separate clarification phase. Option A is the least-privilege recommendation, not an adopted decision.
