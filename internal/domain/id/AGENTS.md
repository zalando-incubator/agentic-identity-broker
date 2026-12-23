# `internal/domain/id` — Strongly Typed Entity ID Package

Read `internal/domain/id/gen_ids.go` and `internal/domain/id/uuid_ids_gen.go` before changes to UUID-backed ID types.
Paths in this file are relative to the repository root. Run commands from the repository root.

Read `internal/domain/AGENTS.md` for domain-layer rules and canonical sources.

**ADR**: `adrs/013-strongly-typed-entity-ids.md` — binding decision for all typed ID usage.

## Purpose

This package defines ID types for each entity. The types prevent incompatible IDs at compile time.

## Type Catalogue

### UUID-backed types

`AgentID`, `ApprovalID`, `CapabilityGroupID`, `CapabilityID`, `DomainEventID`, `AuthorizationCodeID`, `CredentialID`, `GrantID`, `PermissionSetID`, `ServiceID`, `SessionID`, `SigningKeyID`, and `UserID` wrap `uuid.UUID`.

Read `internal/domain/id/uuid_ids_gen.go` for JSON, SQL, and text serialization methods.

### String-backed types

`ClientID`, `ExternalID`, `KeyID`, and `Principal` wrap `string`. They expose `String()`, `IsZero()`, and `New*()`.
Read `internal/domain/id/string_ids.go` for these types. Their constructors wrap strings without syntax validation.

### Owner namespace value object

`PrincipalKind` is a string-backed value object, not an entity ID. Its only values are
`PrincipalKindHuman` (`human`) and `PrincipalKindAgent` (`agent`); `Validate()` rejects
empty and unknown values. There is no default or inference from `Principal` text.
Persisted grant/session ownership is the pair `(PrincipalKind, Principal)`, so a
UUID-looking human principal remains human. Agent ownership uses canonical lowercase
Agent UUID text. This namespace is distinct from impersonation Subject Category and
Service Account Kind; request authentication still identifies the human/operator.

### Subject category value object

`SubjectCategory` is a string-backed value object, not an entity ID. Its only values are
`SubjectCategoryHuman` (`human`) and `SubjectCategoryAgent` (`agent`). It classifies the
subject of a token: in impersonation by the rule's subject classification, at token
exchange and in the delegation check by the `agent_subject_expression` detector.
`impersonation.SubjectCategory` is an alias of it. It is never persisted and never an
owner namespace; stored ownership uses `PrincipalKind`.

## Code Generation

Do not edit `internal/domain/id/uuid_ids_gen.go` by hand.
The directive in `internal/domain/id/gen.go` runs the generator:

```bash
go generate ./internal/domain/id/
```

`internal/domain/id/gen_ids.go` uses the build tag `ignore`.
Its `uuidTypes` list and template define the UUID-backed types.
Read `internal/domain/id/id_test.go` for parse, zero-value, and serialization tests.

## Rules

1. Use `ParseXxxID` in production. Do not use `MustParseXxxID` in production handlers, services, or adapters.
2. Use `MustParseXxxID` only for test fixtures with constant valid UUIDs.
3. Authenticate before UUID syntax validation at handler entry points. Unauthenticated requests return 401, not 400.
4. Use typed IDs for entity values. If an external API requires strings, convert the IDs at that boundary.
5. Keep UUID-backed `SigningKeyID` separate from string-backed `KeyID`, which identifies the JWT `kid`.
6. Use `ServiceID.String()` for `service_id` encryption contexts. Use `KeyID` for `kid` contexts, including CIMD keys.
7. Supply only one context subject. Read `internal/domain/encryption/subject.go` for the constructors.
8. Log a `Principal` as the typed value, not `String()`. The principal policy in `coding-standards/LOGGING.md` section 5 depends on the type.
9. Set a `Principal` on a span only with `Principal.SpanAttribute(key)` under a `.principal` key. Read `coding-standards/OPENTELEMETRY.md` section 4.3.

Lint enforces rule 1, part of rule 2, and the type separation of `adrs/013-strongly-typed-entity-ids.md` with `repolint` analyzers in `tools/repolint/typedid.go`:

- `mustparseid` rejects `MustParseXxxID` in `internal/` and `cmd/` outside test files. In other support files that are not `_test.go` files, such as `tests/e2e/fixtures`, it rejects a call whose argument is not a constant and any function-value reference. A fixture that receives an ID takes the typed ID as its parameter.
  Lint does not check that a constant argument is a valid UUID, and it does not check `_test.go` files. Tests and review cover those parts of rule 2.
- `idconversion` rejects a conversion from one typed ID to a different typed ID, also through `uuid.UUID` or `string`, such as `id.AgentID(uuid.UUID(serviceID))`. It checks test files too. Conversions from `uuid.UUID` or `string` to a typed ID stay permitted.
  To correct a finding, get the ID of the target entity or correct the type of the value. Do not parse the string form of the other ID: the parse succeeds with the same UUID.

## Adding a New Entity ID

If you introduce a domain entity with a UUID primary key:

1. Add an entry to `uuidTypes` in `internal/domain/id/gen_ids.go`:

   ```go
   {"FooID", "foo"},
   ```

2. Run `go generate ./internal/domain/id/`. Commit the regenerated `internal/domain/id/uuid_ids_gen.go` with the generator change.
3. Add the new type to this file, as required by ADR 013.
4. Add tests to `internal/domain/id/id_test.go` for the new type and its serialization behavior.
5. Update the domain model and glossary in `ARCHITECTURE.md` for the new entity.
