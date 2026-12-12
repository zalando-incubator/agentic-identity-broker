package ports

import "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"

// PrincipalPolicy describes how the broker renders principals into log records and the ledger.
type PrincipalPolicy interface {
	// Render returns the value that every log sink and the ledger hold for principal.
	Render(principal id.Principal) string
	// OwnerMatchable reports whether Render is declared deterministic and one-to-one, so that a
	// stored value identifies exactly one principal.
	OwnerMatchable() bool
}
