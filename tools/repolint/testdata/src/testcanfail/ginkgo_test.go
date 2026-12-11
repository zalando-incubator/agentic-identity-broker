package testcanfail

import (
	"errors"
	"os"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"testcanfail/helper"
)

func TestSuite(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Suite")
}

func TestRunSpecsOnly(t *testing.T) {
	RunSpecs(t, "Suite")
}

func TestAbortSuite(t *testing.T) {
	AbortSuite("abort")
}

var _ = Describe("specs", func() {
	It("asserts", func() {
		Expect(1).To(Equal(1))
	})

	It("is empty", func() {}) // want `^It body has no reachable failure call; assert the expected behaviour or delete the spec \(constitution Principle VIII, tools/repolint/testcanfail\.go\)$`

	Specify("is empty too", func() {}) // want `Specify body has no reachable failure call`

	FIt("is focused and empty", func() {}) // want `FIt body has no reachable failure call`

	FSpecify("is focused and empty too", func() {}) // want `FSpecify body has no reachable failure call`

	It("has a decorator", Label("slow"), func() {}) // want `It body has no reachable failure call`

	It("has a named body", emptySpec) // want `It body has no reachable failure call`

	It("is pending", Pending)

	PIt("is pending", func() {})

	It("defers a cleanup that returns an error", func() {
		DeferCleanup(func() error { return errors.New("cleanup") })
	})

	It("defers a function that returns an error", func() {
		DeferCleanup(os.Remove, "file")
	})

	It("defers an unresolved cleanup", func() {
		DeferCleanup(packageCleanup)
	})

	It("forwards an error-returning cleanup through a helper", func() {
		registerCleanup(func() error { return errors.New("cleanup") })
	})

	It("defers expanded cleanup arguments", func() {
		args := []any{packageCleanup}
		DeferCleanup(args...)
	})

	It("defers a cleanup that returns a concrete error", func() {
		DeferCleanup(func() *os.PathError { return &os.PathError{Err: os.ErrPermission} })
	})

	It("defers an empty cleanup", func() { // want `It body has no reachable failure call`
		DeferCleanup(func() {})
	})

	It("fails", func() {
		Fail("failure")
	})

	It("aborts the suite", func() {
		AbortSuite("abort")
	})

	It("asserts eventually", func() {
		Eventually(func() int { return 1 }).Should(Equal(1))
	})

	It("uses GinkgoT", func() {
		GinkgoT().Fatalf("failure")
	})

	It("asserts through a helper", func() {
		helper.ExpectOK(nil)
	})

	It("only logs", func() { // want `It body has no reachable failure call`
		GinkgoT().Logf("nothing to check")
	})

	defer It("is deferred and empty", func() {}) // want `It body has no reachable failure call`

	It("uses a bound interface method", newSpecRunner().Check)

	var slicedArgs [2]any
	slicedArgs[0] = func() { Fail("failure") }
	slicedArgs[1] = func() {}
	It("checks first slice element", slicedArgs[:1]...)
	It("has an unresolved second slice element", slicedArgs[1:]...)

	var cyclicArgs [1]any
	cyclicArgs[0] = cyclicArgs[:]
	It("has cyclic slice args", cyclicArgs[:]...)
})

func emptySpec() {}

type specRunner interface {
	Check()
}

type noopRunner struct{}

func (noopRunner) Check() {}

func newSpecRunner() specRunner { return noopRunner{} }

// The two specs share one declared array, so their bodies are not resolved.
var _ = Describe("reused arguments", func() {
	var args [1]any
	args[0] = func() { Fail("failure") }
	It("asserts", args[:]...)
	args[0] = func() {}
	It("has an unresolved body", args[:]...)
})

var packageCleanup = func() { Fail("cleanup") }

func registerCleanup(f any) { DeferCleanup(f) }
