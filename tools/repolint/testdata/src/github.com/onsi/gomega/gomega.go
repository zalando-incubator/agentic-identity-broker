// Package gomega is a stub of the Gomega package with the declarations that the fixtures use.
package gomega

import "github.com/onsi/gomega/types"

func RegisterFailHandler(fail func(message string, callerSkip ...int)) {}

func Expect(actual any, extra ...any) types.Assertion { return nil }

func Eventually(actualOrCtx any, args ...any) types.AsyncAssertion { return nil }

func Equal(expected any) any { return nil }

func Succeed() any { return nil }
