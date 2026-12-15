package id

import "errors"

// PrincipalKind identifies the persisted namespace of a grant or session owner.
type PrincipalKind string

const (
	PrincipalKindHuman PrincipalKind = "human"
	PrincipalKindAgent PrincipalKind = "agent"
)

// Validate rejects missing or unsupported owner namespaces without inferring a kind.
func (k PrincipalKind) Validate() error {
	switch k {
	case PrincipalKindHuman, PrincipalKindAgent:
		return nil
	default:
		return errors.New("principal kind must be human or agent")
	}
}
