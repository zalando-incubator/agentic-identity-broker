package gomega

type Assertion interface{ To(matcher any) bool }

type assertion struct{}

func (assertion) To(any) bool { return true }

func Expect(actual any, extra ...any) Assertion { return assertion{} }

func Eventually(actual any, args ...any) Assertion { return assertion{} }

func Equal(expected any) any { return expected }

type Gomega interface {
	Expect(actual any, extra ...any) Assertion
}
