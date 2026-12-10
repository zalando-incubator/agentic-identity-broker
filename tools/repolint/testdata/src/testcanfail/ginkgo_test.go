package testcanfail

import (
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

	It("is pending")

	PIt("is pending", func() {})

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
	It("is empty second slice element", slicedArgs[1:]...) // want `It body has no reachable failure call`
	allSliced := slicedArgs[:]
	It("checks first resliced element", allSliced[:1]...)
	It("is empty second resliced element", allSliced[1:]...) // want `It body has no reachable failure call`

	var overwritten [1]any
	overwritten[0] = func() { Fail("failure") }
	It("fails before overwrite", overwritten[:]...)
	overwritten[0] = func() {}
	It("is empty after overwrite", overwritten[:]...) // want `It body has no reachable failure call`

	var overwrittenRev [1]any
	overwrittenRev[0] = func() {}
	It("is empty before overwrite", overwrittenRev[:]...) // want `It body has no reachable failure call`
	overwrittenRev[0] = func() { Fail("failure") }
	It("fails after overwrite", overwrittenRev[:]...)

	var overwrittenPending [1]any
	overwrittenPending[0] = func() {}
	It("is empty before pending overwrite", overwrittenPending[:]...) // want `It body has no reachable failure call`
	overwrittenPending[0] = Label("slow")
	It("is pending after overwrite", overwrittenPending[:]...)

	var conditionalArgs [1]any
	if specCond {
		conditionalArgs[0] = func() { Fail("failure") }
	} else {
		conditionalArgs[0] = func() {}
	}
	It("has conditional body", conditionalArgs[:]...)

	var deferredOverwritten [1]any
	deferredOverwritten[0] = func() {}
	defer It("fails after deferred overwrite", deferredOverwritten[:]...)
	deferredOverwritten[0] = func() { Fail("failure") }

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

var specCond bool
