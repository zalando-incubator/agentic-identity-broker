// Package suite is a stub of the testify package with the declarations that the fixtures use.
package suite

import "testing"

type TestingSuite interface {
	T() *testing.T
	SetT(t *testing.T)
}

type Suite struct {
	t *testing.T
}

func (s *Suite) T() *testing.T { return s.t }

func (s *Suite) SetT(t *testing.T) { s.t = t }

func Run(t *testing.T, suite TestingSuite) {}
