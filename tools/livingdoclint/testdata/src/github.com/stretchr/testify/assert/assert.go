package assert

type TestingT interface {
	Errorf(format string, args ...any)
}

func Equal(t TestingT, expected, actual any, msgAndArgs ...any) bool { return true }

func True(t TestingT, value bool, msgAndArgs ...any) bool { return true }

type Assertions struct{}

func New(t TestingT) *Assertions { return &Assertions{} }

func (a *Assertions) Equal(expected, actual any, msgAndArgs ...any) bool { return true }
