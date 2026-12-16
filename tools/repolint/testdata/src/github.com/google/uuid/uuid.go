// Package uuid is a stub of github.com/google/uuid for the repolint fixtures.
package uuid

type UUID [16]byte

var Nil UUID

func New() UUID { return UUID{} }

func Parse(s string) (UUID, error) { return UUID{}, nil }

func MustParse(s string) UUID { return UUID{} }

func (u UUID) String() string { return "" }
