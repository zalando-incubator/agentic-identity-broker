package activity

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func storedReference(kind, referenceID, displayName string) map[string]any {
	return map[string]any{"type": kind, "id": referenceID, "display_name": displayName}
}

func projectedReferences(t *testing.T, references any) (list []map[string]string, present bool) {
	t.Helper()
	projected := projectGrantRevoked(map[string]any{"references": references, "references_truncated": true})
	require.NotContains(t, projected, "references_truncated")
	value, present := projected["references"]
	if !present {
		require.Empty(t, projected)
		return nil, false
	}
	list, ok := value.([]map[string]string)
	require.True(t, ok, "references must be a list of string maps, got %T", value)
	require.NotEmpty(t, list, "an empty reference list is left out")
	return list, true
}

func TestReferencesKeepSupportedTypesInStoredOrder(t *testing.T) {
	stored := []any{
		storedReference("service", testServiceID, "Work Calendar"),
		storedReference("agent", testAgentID, "Travel Assistant"),
		storedReference("permission_set", testSecondPermissionID, "Calendar write"),
		storedReference("permission_set", testPermissionSetID, "Calendar read"),
		storedReference("agent", testAgentID, "Travel Assistant"),
	}

	list, present := projectedReferences(t, stored)

	require.True(t, present)
	assert.Equal(t, []map[string]string{
		{"type": "service", "id": testServiceID, "display_name": "Work Calendar"},
		{"type": "agent", "id": testAgentID, "display_name": "Travel Assistant"},
		{"type": "permission_set", "id": testSecondPermissionID, "display_name": "Calendar write"},
		{"type": "permission_set", "id": testPermissionSetID, "display_name": "Calendar read"},
		{"type": "agent", "id": testAgentID, "display_name": "Travel Assistant"},
	}, list, "the reader does not sort or deduplicate")
}

func TestReferencesDropAMemberThatTheEntryDoesNotDefine(t *testing.T) {
	for name, stored := range map[string]map[string]any{
		"extra member":      {"type": "agent", "id": testAgentID, "display_name": "A", "logo_url": "https://example.com/a.svg"},
		"extra null member": {"type": "agent", "id": testAgentID, "display_name": "A", "icon": nil},
		"canonical_id":      {"type": "agent", "id": testAgentID, "display_name": "A", "canonical_id": "travel-assistant"},
	} {
		t.Run(name, func(t *testing.T) {
			list, present := projectedReferences(t, []any{stored})
			require.True(t, present, "the reference is kept")
			assert.Equal(t, []map[string]string{{"type": "agent", "id": testAgentID, "display_name": "A"}}, list)
		})
	}
}

func TestReferencesOmitAnInvalidElement(t *testing.T) {
	kept := storedReference("agent", testAgentID, "Travel Assistant")
	wantKept := []map[string]string{{"type": "agent", "id": testAgentID, "display_name": "Travel Assistant"}}
	cases := map[string]any{
		"without type":               map[string]any{"id": testAgentID, "display_name": "A"},
		"without id":                 map[string]any{"type": "agent", "display_name": "A"},
		"without display_name":       map[string]any{"type": "agent", "id": testAgentID},
		"name member instead":        map[string]any{"type": "agent", "id": testAgentID, "name": "A"},
		"empty object":               map[string]any{},
		"string":                     "agent:" + testAgentID,
		"null":                       nil,
		"list":                       []any{"agent", testAgentID, "A"},
		"unknown type":               storedReference("user", testAgentID, "A"),
		"capability type":            storedReference("capability", testCapabilityID, "A"),
		"type in another case":       storedReference("Agent", testAgentID, "A"),
		"type with a space":          storedReference("agent ", testAgentID, "A"),
		"empty type":                 storedReference("", testAgentID, "A"),
		"type is a number":           map[string]any{"type": float64(1), "id": testAgentID, "display_name": "A"},
		"id is a number":             map[string]any{"type": "agent", "id": float64(1), "display_name": "A"},
		"display_name is a number":   map[string]any{"type": "agent", "id": testAgentID, "display_name": float64(1)},
		"display_name is null":       map[string]any{"type": "agent", "id": testAgentID, "display_name": nil},
		"display_name is an object":  map[string]any{"type": "agent", "id": testAgentID, "display_name": map[string]any{"en": "A"}},
		"display_name of 256 bytes":  storedReference("agent", testAgentID, strings.Repeat("a", 256)),
		"display_name of 128 runes":  storedReference("agent", testAgentID, strings.Repeat("é", 128)),
		"display_name not UTF-8":     storedReference("agent", testAgentID, "Travel \xff Assistant"),
		"display_name cut in a rune": storedReference("agent", testAgentID, "Travel Assistant \xe2\x82"),
	}
	for name, value := range nonCanonicalUUIDs() {
		var decoded any
		require.NoError(t, json.Unmarshal([]byte(value), &decoded))
		cases["id "+name] = map[string]any{"type": "agent", "id": decoded, "display_name": "A"}
	}
	for name, invalid := range cases {
		t.Run(name, func(t *testing.T) {
			list, present := projectedReferences(t, []any{invalid, kept, invalid})
			require.True(t, present)
			assert.Equal(t, wantKept, list)

			_, present = projectedReferences(t, []any{invalid})
			assert.False(t, present, "the attribute is left out when no element remains")
		})
	}
}

func TestReferencesDisplayNameRule(t *testing.T) {
	for name, displayName := range map[string]string{
		"255 bytes of ASCII":        strings.Repeat("a", 255),
		"255 bytes in 85 runes":     strings.Repeat("€", 85),
		"254 bytes in 127 runes":    strings.Repeat("é", 127),
		"empty":                     "",
		"markup is kept unchanged":  `<img src=x onerror="alert(1)">`,
		"surrounding spaces":        "  Travel Assistant  ",
		"line break and tabulation": "Travel\n\tAssistant",
	} {
		t.Run(name, func(t *testing.T) {
			list, present := projectedReferences(t, []any{storedReference("service", testServiceID, displayName)})
			require.True(t, present)
			assert.Equal(t, []map[string]string{{"type": "service", "id": testServiceID, "display_name": displayName}}, list)
		})
	}
}

func TestReferencesReturnAtMost64Elements(t *testing.T) {
	referenceID := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012x", n) }
	var stored []any
	var want []map[string]string
	for n := range 100 {
		if n%10 == 3 {
			stored = append(stored, storedReference("unknown", referenceID(n), "left out"))
			continue
		}
		stored = append(stored, storedReference("service", referenceID(n), fmt.Sprintf("Service %d", n)))
		if len(want) < 64 {
			want = append(want, map[string]string{"type": "service", "id": referenceID(n), "display_name": fmt.Sprintf("Service %d", n)})
		}
	}

	list, present := projectedReferences(t, stored)

	require.True(t, present)
	require.Len(t, list, 64)
	assert.Equal(t, want, list, "the first 64 valid elements in stored order")

	exactly, present := projectedReferences(t, stored[:71])
	require.True(t, present)
	assert.Len(t, exactly, 64)
}

func TestReferencesOmitTheAttribute(t *testing.T) {
	for name, references := range map[string]any{
		"empty list":       []any{},
		"null":             nil,
		"string":           "agent",
		"object":           map[string]any{"type": "agent", "id": testAgentID, "display_name": "A"},
		"number":           float64(3),
		"only bad entries": []any{"a", nil, map[string]any{}},
	} {
		t.Run(name, func(t *testing.T) {
			_, present := projectedReferences(t, references)
			assert.False(t, present)
		})
	}

	projected := projectGrantRevoked(map[string]any{"agent_id": testAgentID})
	assert.NotContains(t, projected, "references")
}
