package policyenvelope

import (
	"encoding/json"
	"net/url"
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

func TestBuildExcludesEveryCredentialHeaderAndFormParameter(t *testing.T) {
	const marker = "SYNTHETIC-CREDENTIAL-ENVELOPE"
	headers := map[string][]string{
		"Authorization": {marker}, "pRoXy-AuThOrIzAtIoN": {marker}, "COOKIE": {marker},
		":authority": {marker}, ":method": {marker}, ":custom": {marker},
		"X-Tenant": {"one", "two"}, "Host": {"caller.example"}, "X-Forwarded-Host": {"forwarded.example"},
	}
	form := map[string][]string{"scope": {"write", "read"}, "resource": {"https://api.example.com"}}
	for _, key := range []string{"client_assertion", "subject_token", "actor_token", "client_secret", "refresh_token", "code", "code_verifier"} {
		form[key] = []string{marker}
	}
	publicURL, err := url.Parse("https://broker.example.com:8443/base")
	require.NoError(t, err)
	input, err := Build(RequestAttributes{Method: "POST", Path: "/oauth2/%74oken", RawQuery: "tenant=one&tenant=two", Protocol: "HTTP/2.0",
		ContentType: "application/x-www-form-urlencoded; charset=UTF-8", Headers: headers, Form: form}, publicURL)
	require.NoError(t, err)
	http := input["attributes"].(map[string]any)["request"].(map[string]any)["http"].(map[string]any)
	assert.Equal(t, "broker.example.com:8443", http["host"])
	assert.Equal(t, "https", http["scheme"])
	assert.Equal(t, "HTTP/2.0", http["protocol"])
	assert.Equal(t, "POST", http["method"])
	assert.Equal(t, "/oauth2/%74oken", http["path"])
	assert.Equal(t, map[string]any{"x-tenant": "one, two", "host": "caller.example", "x-forwarded-host": "forwarded.example"}, http["headers"])
	assert.Equal(t, map[string]any{"scope": []any{"write", "read"}, "resource": []any{"https://api.example.com"}}, input["parsed_body"])
	assert.Equal(t, map[string]any{"tenant": []any{"one", "two"}}, input["parsed_query"])
	assert.Equal(t, []any{"oauth2", "token"}, input["parsed_path"])
	assert.Equal(t, false, input["truncated_body"])
	raw, err := json.Marshal(input)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), marker)
	assert.Equal(t, []string{marker}, form["subject_token"], "exclusion never mutates transport facts")
}

func TestBuildOmitsEveryNonFormBody(t *testing.T) {
	for _, contentType := range []string{"", "application/json", "application/json; charset=utf-8", "multipart/form-data; boundary=a", "text/plain", "application/x-www-form-urlencoded; broken"} {
		t.Run(contentType, func(t *testing.T) {
			input, err := Build(RequestAttributes{ContentType: contentType, Form: map[string][]string{"not_a_form": {"SYNTHETIC-BODY"}}}, nil)
			require.NoError(t, err)
			value, present := input["parsed_body"]
			assert.True(t, present, "the envelope always carries parsed_body")
			assert.Nil(t, value)
		})
	}
}

func TestBuildRejectsMalformedQueriesWithoutPartialInputOrValues(t *testing.T) {
	for _, query := range []string{"safe=value&credential=SYNTHETIC-QUERY%zz", "credential=SYNTHETIC-QUERY;other=value", "credential=%"} {
		t.Run(query, func(t *testing.T) {
			input, err := Build(RequestAttributes{RawQuery: query}, nil)
			require.ErrorIs(t, err, ErrMalformedQuery)
			assert.Nil(t, input, "a partially parsed query cannot reach policy")
			assert.NotContains(t, err.Error(), "SYNTHETIC-QUERY")
			assert.NotContains(t, err.Error(), query)
		})
	}
}

func TestBuildOwnsEveryMutableEnvelopeMember(t *testing.T) {
	facts := RequestAttributes{Path: "/a/b", RawQuery: "tenant=one&tenant=two", ContentType: "application/x-www-form-urlencoded",
		Headers: map[string][]string{"X-Tenant": {"original"}}, Form: map[string][]string{"scope": {"read", "write"}}}
	first, err := Build(facts, nil)
	require.NoError(t, err)
	second, err := Build(facts, nil)
	require.NoError(t, err)
	want, err := json.Marshal(second)
	require.NoError(t, err)
	facts.Headers["X-Tenant"][0] = "transport-mutated"
	facts.Form["scope"][0] = "transport-mutated"
	unchanged, err := json.Marshal(first)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(unchanged))

	first["version"].(map[string]any)["encoding"] = "mutated"
	first["attributes"].(map[string]any)["request"].(map[string]any)["http"].(map[string]any)["headers"].(map[string]any)["x-tenant"] = "mutated"
	first["parsed_path"].([]any)[0] = "mutated"
	first["parsed_query"].(map[string]any)["tenant"].([]any)[0] = "mutated"
	first["parsed_body"].(map[string]any)["scope"].([]any)[0] = "mutated"
	independent, err := json.Marshal(second)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(independent), "separate decisions never share mutable nested envelope maps or arrays")
	assert.Equal(t, "transport-mutated", facts.Form["scope"][0], "policy mutation cannot write into the original request")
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
