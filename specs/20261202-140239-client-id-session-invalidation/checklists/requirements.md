# Specification Quality Checklist: Invalidate Sessions After a Service Client-ID Change

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-02
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- Session 2026-12-02 resolved all four clarifications: an invalidated session stays unusable when
  the client ID returns to its value (US1.8, FR-010); ExtProc tokens cached before a change run out
  within `cache.max_ttl` with no ExtProc change (FR-016); a filesystem session without a recorded
  client ID is treated as a mismatch and invalidated at next use (FR-005, US2.5); and existing
  audit logging is sufficient with no dedicated audit record or count (FR-015). All items pass.
- HTTP exchanges, configuration keys, and API field names appear on purpose. Constitution
  Principle XIV requires them in the Concrete Example Journeys, and they match the existing
  OpenAPI contracts. The "Current behavior" paragraph cites source paths only as evidence.
- Domain-model column names are marked illustrative. The plan selects the persistence design.
- The feature supersedes the affected parts of `adrs/041-oauth2-client-secret-file-overrides.md`
  and `adrs/046-observed-refresh-token-rejection.md` without amending either ADR in place. A new
  ADR must be accepted in the same PR (Assumptions, Dependency — ADR).
