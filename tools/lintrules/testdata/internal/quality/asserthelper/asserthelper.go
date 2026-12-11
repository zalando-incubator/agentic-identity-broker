// Package asserthelper asserts for the tests of package quality. It proves that testcanfail
// follows a helper into another package.
package asserthelper

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func RequireNoError(t *testing.T, err error) {
	t.Helper()
	require.NoError(t, err)
}
