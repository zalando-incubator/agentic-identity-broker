package require

type TestingT interface {
	Errorf(format string, args ...any)
}

func Equal(t TestingT, expected, actual any, msgAndArgs ...any) {}

func Len(t TestingT, object any, length int, msgAndArgs ...any) {}
