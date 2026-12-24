package opa

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInputRedactionPreservesTheFullOPADocument(t *testing.T) {
	for _, consumer := range []Consumer{ImpersonationConsumer, TokenExchangeConsumer} {
		t.Run(consumer.LogSubject, func(t *testing.T) {
			input := ports.PolicyInput{
				"type": "token_exchange", "operation": "evaluation",
				"context": map[string]any{
					"client_assertion":     map[string]any{"sub": telemetryMarker, "aud": []string{"broker"}, "exp": int64(2000000000)},
					"subject_token":        map[string]any{"sub": telemetryMarker, "enabled": true, "number": json.Number("42")},
					"service":              map[string]any{"id": "service", "labels": map[string]string{"team": telemetryMarker}},
					"agent":                map[string]any{"id": "agent", "labels": map[string]string{"team": telemetryMarker}},
					"request":              map[string]any{"resource": "https://api.example.com", "scope": ""},
					"granted_capabilities": []any{},
				},
				"version":      map[string]any{"ext_authz": "v3", "encoding": "protojson"},
				"attributes":   map[string]any{"request": map[string]any{"http": map[string]any{"method": "POST", "headers": map[string]any{"x-tenant": telemetryMarker}}}},
				"parsed_path":  []any{"access", "v1", "evaluation"},
				"parsed_query": map[string]any{"tenant": []any{telemetryMarker}},
				"parsed_body":  nil, "truncated_body": false,
			}
			encoded, err := json.Marshal(input)
			require.NoError(t, err)
			assert.JSONEq(t, `"[REDACTED]"`, string(encoded))
			assert.Equal(t, "[REDACTED]", fmt.Sprintf("%#v", input))
			s := &source{decisions: []ports.PolicyDecisionRef{decision("full", "company.policy", "result")}, admit: admitAll,
				telemetry: newConsumerTelemetry(consumer, discardLogger()), instance: "test", admitted: make(chan struct{})}
			t.Cleanup(s.telemetry.close)
			require.True(t, s.consider(t.Context(), candidateInput{
				modules: map[string]string{"/p.rego": "package company.policy\nimport rego.v1\ndefault result := {\"action\": \"deny\"}\nresult := {\"action\": \"allow\"} if input == data.expected\n"},
				data:    map[string]any{"expected": map[string]any(input)},
			}))
			action, err := s.Current().Evaluate(t.Context(), "full", input)
			require.NoError(t, err)
			assert.Equal(t, ports.PolicyAllow, action, "formatting redaction must never change input sent to OPA")
		})
	}
}
