package testcanfail

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/onsi/gomega"
	gomegatypes "github.com/onsi/gomega/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	req "github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	"testcanfail/helper"
	"testcanfail/production"
)

func TestEmpty(t *testing.T) {} // want `^TestEmpty has no reachable failure call; assert the expected behaviour or delete the test \(constitution Principle VIII, tools/repolint/testcanfail\.go\)$`

type T = testing.T

func TestTypeAlias(t *T) {} // want `TestTypeAlias has no reachable failure call`

func TestOnlyComments(t *testing.T) { // want `TestOnlyComments has no reachable failure call`
	// Will be implemented along with the handler.
}

func TestParallelAndSkip(t *testing.T) { // want `TestParallelAndSkip has no reachable failure call`
	t.Parallel()
	t.Skip("not implemented")
}

func TestInterfaceCheckInBody(t *testing.T) { // want `TestInterfaceCheckInBody has no reachable failure call`
	var _ Servant = Server{}
}

func TestLogOnly(t *testing.T) { // want `TestLogOnly has no reachable failure call`
	t.Logf("args: %d", len(os.Args))
}

// Direct failure calls.

func TestFatal(t *testing.T) {
	if len(os.Args) == 0 {
		t.Fatal("no arguments")
	}
}

func TestErrorf(t *testing.T) {
	if err := errors.New("failure"); err == nil {
		t.Errorf("err = %v", err)
	}
}

func TestFailThroughTB(t *testing.T) {
	failTB(t)
}

func failTB(tb testing.TB) {
	tb.Helper()
	tb.FailNow()
}

func TestAssert(t *testing.T) {
	assert.Equal(t, 1, len(os.Args))
}

func TestRequireThroughAlias(t *testing.T) {
	req.NoError(t, errors.New("failure"))
}

func TestAssertions(t *testing.T) {
	a := assert.New(t)
	a.Equal(1, len(os.Args))
}

func TestAssertionsConstructorOnly(t *testing.T) { // want `TestAssertionsConstructorOnly has no reachable failure call`
	_ = assert.New(t)
}

func TestAssertWithoutTestingT(t *testing.T) { // want `TestAssertWithoutTestingT has no reachable failure call`
	_ = assert.ObjectsAreEqual(1, len(os.Args))
}

func TestMock(t *testing.T) {
	m := &mock.Mock{}
	m.On("Serve")
	m.AssertExpectations(t)
}

func TestMockRegistrationOnly(t *testing.T) { // want `TestMockRegistrationOnly has no reachable failure call`
	m := &mock.Mock{}
	m.Test(t)
}

func TestMockMethodCalled(t *testing.T) {
	m := &mock.Mock{}
	m.Test(t)
	m.MethodCalled("Read")
}

func TestMockCalled(t *testing.T) {
	m := &mock.Mock{}
	m.Test(t)
	m.Called()
}

func TestTestifySuite(t *testing.T) {
	suite.Run(t, new(readSuite))
}

type readSuite struct {
	suite.Suite
}

func (s *readSuite) TestRead() { // want TestRead:"asserter"
	s.T().Error("read")
}

type failingMatcher struct {
	t *testing.T
}

func (m failingMatcher) Match(actual any) (bool, error) { // want Match:"asserter"
	m.t.Error("mismatch")
	return false, nil
}

func (failingMatcher) FailureMessage(actual any) string { return "" }

func (failingMatcher) NegatedFailureMessage(actual any) string { return "" }

func matchWith(m gomegatypes.GomegaMatcher, actual any) {
	_, _ = m.Match(actual)
}

func TestMatcherThroughHelper(t *testing.T) {
	matchWith(failingMatcher{t: t}, 1)
}

func TestGomega(t *testing.T) {
	gomega.Expect(len(os.Args)).To(gomega.Equal(1))
}

// Callbacks.

func TestSubtest(t *testing.T) {
	t.Run("fails", func(t *testing.T) {
		t.Error("failure")
	})
}

func TestEmptySubtest(t *testing.T) { // want `TestEmptySubtest has no reachable failure call`
	t.Run("empty", func(t *testing.T) {})
}

func TestCleanup(t *testing.T) {
	t.Cleanup(func() {
		if len(os.Args) == 0 {
			t.Error("no arguments")
		}
	})
}

func TestNamedSubtest(t *testing.T) {
	t.Run("named", failingSubtest)
}

func failingSubtest(t *testing.T) {
	t.FailNow()
}

type fixture struct{}

func (fixture) check(t *testing.T) {
	t.Fatal("failure")
}

func TestMethodValueSubtest(t *testing.T) {
	var f fixture
	t.Run("method", f.check)
}

func TestFailureMethodValue(t *testing.T) {
	fail := t.Fail
	defer fail()
}

func TestGoroutine(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		t.Error("failure")
	}()
	<-done
}

func TestCalledLiteral(t *testing.T) {
	fail := func() { t.Fatal("failure") }
	fail()
}

func TestDeclaredLiteral(t *testing.T) { // want `TestDeclaredLiteral has no reachable failure call`
	fail := func() { t.Fatal("never called") }
	_ = fail
}

func TestUnreachable(t *testing.T) { // want `TestUnreachable has no reachable failure call`
	return
	t.Fatal("unreachable")
}

// Helpers in the same package.

func TestRecursiveHelperWithoutAssertion(t *testing.T) { // want `TestRecursiveHelperWithoutAssertion has no reachable failure call`
	_ = even(len(os.Args))
}

func even(n int) bool {
	if n == 0 {
		return true
	}
	return odd(n - 1)
}

func odd(n int) bool {
	if n == 0 {
		return false
	}
	return even(n - 1)
}

func TestRecursiveHelperWithAssertion(t *testing.T) {
	descend(t, len(os.Args))
}

func descend(t *testing.T, n int) {
	if n < 0 {
		t.Fatal("negative depth")
	}
	if n > 0 {
		descend(t, n-1)
	}
}

func TestGenericHelper(t *testing.T) {
	equal(t, 1, len(os.Args))
}

func equal[T comparable](t *testing.T, want, got T) {
	if want != got {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Helpers in another package.

func TestHelperInOtherPackage(t *testing.T) {
	helper.RequireOK(t, nil)
}

func TestGenericHelperInOtherPackage(t *testing.T) {
	helper.Equal(t, 1, len(os.Args))
}

func TestNonAsserterInOtherPackage(t *testing.T) { // want `TestNonAsserterInOtherPackage has no reachable failure call`
	helper.Log(t)
}

func TestUncertainHelperInOtherPackage(t *testing.T) {
	helper.Each(t, nil)
}

// Unresolved calls.

var checks = []func(*testing.T){failingSubtest}

func TestFunctionValue(t *testing.T) {
	for _, check := range checks {
		check(t)
	}
}

func TestLoadedSubtest(t *testing.T) {
	for _, check := range checks {
		t.Run("sub", check)
	}
}

var cleanupFn = func() {}

func TestLoadedCleanup(t *testing.T) {
	t.Cleanup(cleanupFn)
}

func TestLoadedTBCleanup(t *testing.T) {
	var tb testing.TB = t
	tb.Cleanup(cleanupFn)
}

func TestNilSubtest(t *testing.T) { // want `TestNilSubtest has no reachable failure call`
	t.Run("nil", nil)
}

func TestLoadedEventually(t *testing.T) {
	_ = gomega.Eventually(cleanupFn)
}

func TestEmptyEventually(t *testing.T) { // want `TestEmptyEventually has no reachable failure call`
	_ = gomega.Eventually(func() {})
}

type namedCallback func()

func (namedCallback) Name() string { return "fixed" }

var loadedNamedCallback namedCallback = func() {}

func TestLoadedFuncReceiverMethod(t *testing.T) { // want `TestLoadedFuncReceiverMethod has no reachable failure call`
	_ = loadedNamedCallback.Name()
}

func TestRangeOverFuncUnresolved(t *testing.T) {
	var r io.Reader = strings.NewReader("")
	for range func(func(int) bool) {} {
		_, _ = r.Read(nil)
	}
}

func TestRangeOverFuncEmpty(t *testing.T) { // want `TestRangeOverFuncEmpty has no reachable failure call`
	for range func(func(int) bool) {} {
	}
}

func TestInterfaceMethod(t *testing.T) {
	var r io.Reader = strings.NewReader("")
	_, _ = r.Read(nil)
}

// A reader that the test passes in could fail it, so the result is unknown.
func TestInterfaceMethodInProductionCode(t *testing.T) {
	production.Drain(strings.NewReader(""))
}

func TestBoundInterfaceMethod(t *testing.T) {
	var r io.Reader = strings.NewReader("")
	read := r.Read
	_, _ = read(nil)
}

func TestInterfaceMethodExpr(t *testing.T) {
	var r io.Reader = strings.NewReader("")
	read := io.Reader.Read
	_, _ = read(r, nil)
}

func TestBoundInterfaceMethodInProductionCode(t *testing.T) {
	production.DrainBound(strings.NewReader(""))
}

// Functions that go test does not run as tests.

func Testify(t *testing.T) {}

func TestMain(m *testing.M) {}

func BenchmarkEmpty(b *testing.B) {}
