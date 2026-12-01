package storage

// PrincipalKind states whether the principal of a grant or session is a person or an agent.
// It is part of the record's identity, set by the operation that writes the record and never
// inferred from the principal's text. The zero value is not a valid stored kind.
type PrincipalKind string

const (
	// PrincipalKindHuman is a person authenticated by the pre-authentication source. Every record
	// from before migration 053 is human.
	PrincipalKindHuman PrincipalKind = "human"
	// PrincipalKindAgent is the agent itself; the principal text is the agent's UUID. Only
	// agent-grant writes produce it.
	PrincipalKindAgent PrincipalKind = "agent"
)

// Valid reports whether the kind is a stored kind.
func (k PrincipalKind) Valid() bool {
	return k == PrincipalKindHuman || k == PrincipalKindAgent
}
