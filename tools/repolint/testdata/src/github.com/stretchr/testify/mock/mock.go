// Package mock is a stub of the testify package with the declarations that the fixtures use.
package mock

type TestingT interface {
	Errorf(format string, args ...any)
	FailNow()
}

type Mock struct{}

func (m *Mock) On(method string, arguments ...any) *Mock { return m }

func (m *Mock) AssertExpectations(t TestingT) bool { return true }

func (m *Mock) Test(t TestingT) {}
