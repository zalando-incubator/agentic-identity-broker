//go:build integration

package integration

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaggedFile(t *testing.T) {
	file, err := os.Open(".")
	require.NoError(t, err)
	defer file.Close() // want errcheck `Error return value of .file\.Close. is not checked`

	_, err = os.Stat("absent")
	assert.True(t, errors.Is(err, os.ErrNotExist)) // want testifylint `error-is-as: use assert\.ErrorIs`
}
