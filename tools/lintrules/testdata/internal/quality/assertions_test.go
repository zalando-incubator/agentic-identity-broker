package quality

import (
	"errors"
	"os"
	"testing"

	"github.com/onsi/gomega"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestErrorAssertions(t *testing.T) {
	_, err := os.Stat("absent")
	assert.Error(t, err)                        // want testifylint `require-error: for error assertions use require`
	assert.True(t, errors.Is(err, os.ErrExist)) // want testifylint `error-is-as: use assert\.ErrorIs`
	assert.Equal(t, 0, len(err.Error()))        // want testifylint `empty: use assert\.Empty`
	assert.Equal(t, err.Error(), "absent")      // want testifylint `expected-actual: need to reverse actual and expected values`
	assert.Equal(t, err.Error(), err.Error())   // want testifylint `useless-assert: asserting of the same variable`
}

func TestRequireInGoroutine(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := os.Stat("absent")
		require.Error(t, err) // want testifylint `go-require: require must only be used in the goroutine running the test function`
	}()
	<-done
}

func TestLengthMatcher(t *testing.T) {
	g := gomega.NewWithT(t)
	g.Expect(len(os.Args)).To(gomega.Equal(1)) // want ginkgolinter `wrong length assertion`
}
