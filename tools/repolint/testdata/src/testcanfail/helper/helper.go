// Package helper holds test helpers in another package than the tests that call them.
package helper

import (
	"testing"

	"github.com/onsi/gomega"
	"github.com/stretchr/testify/require"
)

func RequireOK(t *testing.T, err error) { // want RequireOK:"^asserter$"
	t.Helper()
	require.NoError(t, err)
}

func ExpectOK(err error) { // want ExpectOK:"^asserter$"
	gomega.Expect(err).To(gomega.Succeed())
}

func Equal[T comparable](t *testing.T, want, got T) { // want Equal:"^asserter$"
	if want != got {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Each calls function values, so testcanfail cannot tell if it fails.
func Each(t *testing.T, checks []func(*testing.T)) { // want Each:"^asserter\\(unknown\\)$"
	for _, check := range checks {
		check(t)
	}
}

func Log(t *testing.T) {
	t.Log("nothing to check")
}

// Stop fails through the TestingT interface of testify.
func Stop(t require.TestingT) { // want Stop:"^asserter$"
	t.FailNow()
}
