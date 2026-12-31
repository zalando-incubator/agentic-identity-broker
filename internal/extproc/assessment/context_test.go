package assessment

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildContext_JourneyOne(t *testing.T) {
	organization := testConfig("").Authorization.Assessment.Organization
	definition := parseTools(t, shareFileTool).definitions[0]
	for range 3 {
		document, err := buildContext(organization, testServer, definition, shareArguments(), 16384)
		require.NoError(t, err)
		require.Equal(t, journeyContext, string(document))
	}
}

func TestBuildContext_KeepsTheCallAndTheDefinition(t *testing.T) {
	organization := testConfig("").Authorization.Assessment.Organization
	tests := map[string]struct {
		tool      string
		arguments map[string]any
		want      string
	}{
		"no arguments and no optional field": {`{"name":"plain"}`, nil, `"tool":{"name":"plain"},"call":{"name":"plain","arguments":{}}}`},
		"empty definition members":           {`{"name":"plain","description":"","inputSchema":{},"annotations":{}}`, nil, `"tool":{"name":"plain","description":"","inputSchema":{},"annotations":{}},"call"`},
		"argument that the schema does not list": {`{"name":"plain","inputSchema":{"type":"object","properties":{"a":{}}}}`,
			map[string]any{"z": json.Number("1.0"), "extra": []any{json.Number("12345678901234567890"), nil}},
			`"call":{"name":"plain","arguments":{"extra":[12345678901234567890,null],"z":1.0}}}`},
		"no HTML escapes": {`{"name":"plain","description":"a < b && c > d"}`, map[string]any{"html": "<b>&</b>"},
			`"description":"a < b && c > d"},"call":{"name":"plain","arguments":{"html":"<b>&</b>"}}}`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			document, err := buildContext(organization, testServer, parseTools(t, tt.tool).definitions[0], tt.arguments, 16384)
			require.NoError(t, err)
			assert.Contains(t, string(document), tt.want)
		})
	}
}

func TestBuildContext_Limit(t *testing.T) {
	organization := testConfig("").Authorization.Assessment.Organization
	definition := parseTools(t, shareFileTool).definitions[0]
	document, err := buildContext(organization, testServer, definition, shareArguments(), len(journeyContext))
	require.NoError(t, err)
	assert.Len(t, document, len(journeyContext))

	_, err = buildContext(organization, testServer, definition, shareArguments(), len(journeyContext)-1)
	assert.ErrorIs(t, err, errContextTooLarge)
}
