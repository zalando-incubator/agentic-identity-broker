// Package require is a stub of the testify package with the declarations that the fixtures use.
package require

type TestingT interface {
	Errorf(format string, args ...any)
	FailNow()
}

func NoError(t TestingT, err error, msgAndArgs ...any) {}
