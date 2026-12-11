// Package ginkgo is a stub of the Ginkgo package with the declarations that the fixtures use.
package ginkgo

type GinkgoTestingT interface {
	Fail()
}

type FullGinkgoTInterface interface {
	Fatalf(format string, args ...any)
	Logf(format string, args ...any)
}

type Labels []string

func Label(labels ...string) Labels { return labels }

func RunSpecs(t GinkgoTestingT, description string, args ...any) bool { return true }

func Describe(text string, args ...any) bool { return true }

func It(text string, args ...any) bool { return true }

func FIt(text string, args ...any) bool { return true }

func PIt(text string, args ...any) bool { return true }

var Specify, FSpecify, PSpecify = It, FIt, PIt

type pendingType bool

const Pending = pendingType(true)

func DeferCleanup(args ...any) {}

func Fail(message string, callerSkip ...int) {}

func AbortSuite(message string, callerSkip ...int) {}

func GinkgoT(optionalOffset ...int) FullGinkgoTInterface { return nil }
