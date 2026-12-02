# Specification Quality Checklist: Invalidate Sessions After Service Client-ID Changes

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-11-04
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

- Validation pass 1: 11 of 16 items pass. The five incomplete items depend on the two product questions recorded in the specification; they are not technical execution failures.
- Q1 / FR-013: “Legacy sessions with no recorded establishing client identity require a defined rollout policy.” The current ADR 041 exception and alternative rollout treatments have materially different user impact. Legacy acceptance scenarios and the exact guarantee for those sessions remain incomplete until clarification and any required approved superseding decision.
- Q2 / FR-014: “In addition to FR-007's next-authorization behavior, automatic consent entry requires a product boundary.” The minimum browser-authorization flow has scenarios; live-page or proactive notification scope and additional acceptance scenarios remain undefined until clarification.
- Content-quality checks mean that no implementation strategy, new API, storage field, framework, or crypto mechanism is selected. Existing-contract HTTP examples, configuration excerpts, conceptual domain diagrams, and Wireloom sources are included because Constitution Principle XIV requires reviewable concrete journeys. API and ADR changes remain proposals for later maintainer approval, not approval granted by this checklist.
- Sixteen named acceptance scenarios (AS-1.1–AS-1.7, AS-2.1–AS-2.5, AS-3.1–AS-3.4) cover invalidation, recovery, isolation, refresh paths, overlapping work, and rollback. Every scenario must receive its own end-to-end acceptance test before implementation; this phase creates no test or production code.
- “Feature meets measurable outcomes” records that the proposed scenarios cover SC-001 through SC-005, not that implementation has been tested or delivered.
- Wireloom sources and four generated SVGs accompany the journeys. Render validation: `just --tempdir /tmp/gh-aw/agent render-wireframes specs/056-invalidate-client-sessions/spec.md` passed. The explicit temporary directory was necessary because the default Just runtime directory was not writable.
- Items marked incomplete require specification updates in the separate `/speckit-clarify` phase before planning readiness. Publish this draft for that handoff; do not resolve product choices or run planning in this session.
- Planning update 2026-11-05: The clarification answers resolved Q1 and Q2. The maintainer's planning direction added AS-1.7 (Admin API change) and AS-3.4 (Admin API secret rotation and same-identity updates), and made AS-1.1 and AS-3.2 explicit filesystem scenarios. The Admin API journey variant uses the existing contract. The four wireframes are unchanged.
- Planning reconciliation 2026-11-05 (after merging `main`): `main` then owned ADRs 045 and 046 and migration 046, so the draft decision was numbered ADR 047 and the migrations were 047/048 (historical numbering; superseded by the rebase reconciliation below). The Admin API baseline is 2.1.1, with an initially proposed description-only 2.1.2 (superseded by the analysis remediation below). No requirement changed in that planning reconciliation.
- Rebase reconciliation: `main` owns ADR 047 for unique Agent external IDs and migrations `047_unique_agent_external_id` and `048_widen_thirdparty_client_id`. The client identity decision is now ADR 048, and its expansion/validation migrations are `054_add_client_identity_revision` and `055_validate_client_identity_revision`, because `main` owns `053_create_domain_events`. Only numbering and references change; the decision and supplied approval remain unchanged.
- Analysis remediation: all five reported findings are addressed in the feature documents. API-002 now proposes Admin 3.0.0 for observable sweep classification changes; the persistence interface is defined in `internal/ports/storage.go`; Proposed DEC-005, revised by the maintainer's rolling-upgrade direction, specifies continuous mixed-version serving with identities fixed until old work drains and revision-aware-only post-activation rollback; ADR 048 explicitly narrows the consent/session no-file-read boundary; observation CAS fences source/configuration generation and requires fresh service/binding/file reads after a lost precondition. AS-1.4, AS-1.6 and AS-3.4 and their tasks include the regression matrices. These remain proposals, not sign-off or executed validation.
