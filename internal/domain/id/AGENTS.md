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

1. Authenticate before UUID syntax validation at handler entry points. Unauthenticated requests return 401, not 400.
2. Use typed IDs for entity values. If an external API requires strings, convert the IDs at that boundary.
3. Keep UUID-backed `SigningKeyID` separate from string-backed `KeyID`, which identifies the JWT `kid`.
4. Use `ServiceID.String()` for `service_id` encryption contexts. Use `KeyID` for `kid` contexts, including CIMD keys.
5. Supply only one context subject. Read `internal/domain/encryption/subject.go` for the constructors.
6. Use `MustParseXxxID` only for test fixtures with constant valid UUIDs. The `mustparseid` analyzer does not check `_test.go` files, and it does not check that a constant is a valid UUID.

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
