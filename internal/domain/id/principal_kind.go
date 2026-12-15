package id

import "errors"

// PrincipalKind identifies the persisted namespace of a grant or session owner.
type PrincipalKind string

const (
	PrincipalKindHuman PrincipalKind = "human"
	PrincipalKindAgent PrincipalKind = "agent"
)

// Validate is unimplemented in the entity scaffold.
func (PrincipalKind) Validate() error {
	return errors.New("principal kind validation is not implemented")
}
