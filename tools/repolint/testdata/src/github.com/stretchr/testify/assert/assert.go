// Package assert is a stub of the testify package with the declarations that the fixtures use.
package assert

type TestingT interface {
	Errorf(format string, args ...any)
}

type Assertions struct{ t TestingT }

func New(t TestingT) *Assertions { return &Assertions{t: t} }

func Equal(t TestingT, expected, actual any, msgAndArgs ...any) bool { return true }

func ObjectsAreEqual(expected, actual any) bool { return true }

func (a *Assertions) Equal(expected, actual any, msgAndArgs ...any) bool { return true }
