package authorization

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInputBuilderBuild_RejectsBaseWithoutRequestObjects(t *testing.T) {
	bases := map[string]OPAInput{
		"no attributes": {},
		"no request":    {"attributes": map[string]any{}},
		"no http":       {"attributes": map[string]any{"request": map[string]any{"http": "GET"}}},
	}
	for name, base := range bases {
		t.Run(name, func(t *testing.T) {
			_, err := (&InputBuilder{base: base}).Build(nil, nil)
			require.Error(t, err)
		})
	}
}
