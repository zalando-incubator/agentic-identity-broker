package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUTCTimePtr(t *testing.T) {
	assert.Nil(t, utcTimePtr(nil))

	plusTwo := time.FixedZone("UTC+2", 2*3600)
	input := time.Date(2030, 6, 15, 14, 30, 0, 0, plusTwo)
	got := utcTimePtr(&input)

	require.NotNil(t, got)
	assert.Equal(t, time.UTC, got.Location())
	assert.True(t, got.Equal(input))
	assert.Equal(t, 12, got.Hour())
	assert.Equal(t, plusTwo, input.Location(), "utcTimePtr must not mutate caller timestamp")
}
