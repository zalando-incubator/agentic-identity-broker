// Package types is a stub of the Gomega package with the declarations that the fixtures use.
package types

type Assertion interface {
	To(matcher any, optionalDescription ...any) bool
	Error() Assertion
}

type AsyncAssertion interface {
	Should(matcher any, optionalDescription ...any) bool
}

type GomegaMatcher interface {
	Match(actual any) (success bool, err error)
	FailureMessage(actual any) (message string)
	NegatedFailureMessage(actual any) (message string)
}
