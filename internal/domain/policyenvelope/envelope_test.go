package policyenvelope

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// envoyVector is a shared broker/ExtProc input vector in tests/testdata/opa-envoy-input.
type envoyVector struct {
	Name    string `json:"name"`
	Request struct {
		Method   string            `json:"method"`
		Path     string            `json:"path"`
		RawQuery string            `json:"raw_query"`
		Headers  map[string]string `json:"headers"`
	} `json:"request"`
	Expected              map[string]any    `json:"expected"`
	ExpectedPath          map[string]string `json:"expected_path"`
	BrokerExcludedHeaders []string          `json:"broker_excluded_headers"`
}

func TestBuildPolicyInputMatchesSharedEnvoyVectors(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "..", "tests", "testdata", "opa-envoy-input", "*.json"))
	require.NoError(t, err)
	require.Len(t, paths, 4)
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		var vector envoyVector
		require.NoError(t, json.Unmarshal(raw, &vector))
		t.Run(vector.Name, func(t *testing.T) {
			headers := map[string][]string{}
			for name, value := range vector.Request.Headers {
				headers[name] = strings.Split(value, ", ")
			}
			in := RequestAttributes{Method: vector.Request.Method, Path: vector.Request.Path, RawQuery: vector.Request.RawQuery, Headers: headers}
			input, err := Build(in, nil)
			require.NoError(t, err)
			http := input["attributes"].(map[string]any)["request"].(map[string]any)["http"].(map[string]any)

			want := vector.Expected["attributes.request.http"].(map[string]any)
			wantHeaders := want["headers"].(map[string]any)
			for _, excluded := range vector.BrokerExcludedHeaders {
				delete(wantHeaders, excluded)
			}
			assert.Equal(t, want["method"], http["method"])
			assert.Equal(t, wantHeaders, http["headers"])
			assert.Equal(t, vector.ExpectedPath["broker"], http["path"])
			assert.Equal(t, vector.Expected["parsed_path"], input["parsed_path"])
			assert.Equal(t, vector.Expected["parsed_query"], input["parsed_query"])
		})
	}
}
