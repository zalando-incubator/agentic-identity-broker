package activity

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testAgentID            = "0f9d4c2e-1111-4222-8333-444455556666"
	testGrantID            = "7c1e8a90-2222-4333-8444-555566667777"
	testPermissionSetID    = "3b2a1c0d-3333-4444-8555-666677778888"
	testSecondPermissionID = "9e8d7c6b-4444-4555-8666-777788889999"
	testServiceID          = "5a4b3c2d-5555-4666-8777-88889999aaaa"
	testCapabilityID       = "1d2c3b4a-6666-4777-8888-9999aaaabbbb"
)

// storedDocument decodes a stored attributes document as the storage adapter does.
func storedDocument(t *testing.T, document string) map[string]any {
	t.Helper()
	var stored map[string]any
	require.NoError(t, json.Unmarshal([]byte(document), &stored))
	return stored
}

func storedGrantRevoked(t *testing.T) map[string]any {
	t.Helper()
	return storedDocument(t, `{
		"agent_id": "`+testAgentID+`",
		"grant_id": "`+testGrantID+`",
		"valid_until": "2027-01-01T00:00:00Z",
		"updated_at": "2026-12-01T09:00:00Z",
		"revoked_at": "2026-12-02T10:20:00.456Z",
		"refresh_cleanup": "failed",
		"granted_permission_sets": [
			{"permission_set_id": "`+testPermissionSetID+`", "granted_capability_ids": ["`+testCapabilityID+`"]},
			{"permission_set_id": "`+testSecondPermissionID+`", "granted_capability_ids": []}
		],
		"references": [
			{"type": "agent", "id": "`+testAgentID+`", "display_name": "Travel Assistant"},
			{"type": "permission_set", "id": "`+testPermissionSetID+`", "display_name": "Calendar read"},
			{"type": "service", "id": "`+testServiceID+`", "display_name": "Work Calendar"}
		],
		"references_truncated": true
	}`)
}

func projectedGrantRevoked() map[string]any {
	return map[string]any{
		"agent_id": testAgentID,
		"grant_id": testGrantID,
		"granted_permission_sets": []map[string]string{
			{"permission_set_id": testPermissionSetID},
			{"permission_set_id": testSecondPermissionID},
		},
		"references": []map[string]string{
			{"type": "agent", "id": testAgentID, "display_name": "Travel Assistant"},
			{"type": "permission_set", "id": testPermissionSetID, "display_name": "Calendar read"},
			{"type": "service", "id": testServiceID, "display_name": "Work Calendar"},
		},
	}
}

func TestSupportedEventsIsGrantRevokedOnly(t *testing.T) {
	require.Len(t, supportedEvents, 1)
	require.Contains(t, supportedEvents, "consent.grant.revoked")
	assert.Equal(t, projectedGrantRevoked(), supportedEvents["consent.grant.revoked"](storedGrantRevoked(t)))
}

func TestProjectGrantRevokedCopiesAllowedAttributesOnly(t *testing.T) {
	stored := storedGrantRevoked(t)
	for key, value := range map[string]any{
		"principal":  "alice@example.com",
		"actor":      "alice@example.com",
		"trace_id":   "0123456789abcdef0123456789abcdef",
		"event":      "consent.grant.revoked",
		"service_id": testServiceID,
		"agent":      map[string]any{"id": testAgentID, "client_secret": "secret-marker"},
		"Agent_ID":   testAgentID,
		"agent_id ":  testAgentID,
		"previous_observed_granted_permission_sets": []any{},
	} {
		stored[key] = value
	}

	projected := projectGrantRevoked(stored)

	assert.Equal(t, projectedGrantRevoked(), projected)
	for _, never := range []string{"valid_until", "updated_at", "revoked_at", "refresh_cleanup", "references_truncated"} {
		assert.NotContains(t, projected, never)
	}
}

func TestProjectGrantRevokedKeepsPermissionSetIDOnly(t *testing.T) {
	for name, element := range map[string]string{
		"capability model form": `{"permission_set_id": "` + testPermissionSetID + `", "granted_capability_ids": ["` + testCapabilityID + `"]}`,
		"older form":            `{"permission_set_id": "` + testPermissionSetID + `", "included_service_ids": ["` + testServiceID + `"]}`,
		"both forms":            `{"permission_set_id": "` + testPermissionSetID + `", "granted_capability_ids": [], "included_service_ids": []}`,
		"unknown members":       `{"permission_set_id": "` + testPermissionSetID + `", "name": "Calendar read", "scopes": ["calendar.read"], "nested": {"permission_set_id": "x"}}`,
		"identifier only":       `{"permission_set_id": "` + testPermissionSetID + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			projected := projectGrantRevoked(storedDocument(t, `{"granted_permission_sets": [`+element+`]}`))
			assert.Equal(t, map[string]any{
				"granted_permission_sets": []map[string]string{{"permission_set_id": testPermissionSetID}},
			}, projected)
		})
	}
}

func nonCanonicalUUIDs() map[string]string {
	return map[string]string{
		"uppercase":           `"` + strings.ToUpper(testAgentID) + `"`,
		"one uppercase digit": `"0F9d4c2e-1111-4222-8333-444455556666"`,
		"braced":              `"{` + testAgentID + `}"`,
		"URN":                 `"urn:uuid:` + testAgentID + `"`,
		"without hyphens":     `"0f9d4c2e111142228333444455556666"`,
		"hyphen moved":        `"0f9d4c2e1-111-4222-8333-444455556666"`,
		"too short":           `"0f9d4c2e-1111-4222-8333-44445555666"`,
		"too long":            `"0f9d4c2e-1111-4222-8333-4444555566667"`,
		"not hexadecimal":     `"0g9d4c2e-1111-4222-8333-444455556666"`,
		"leading space":       `" 0f9d4c2e-1111-4222-8333-444455556666"`,
		"trailing line break": `"0f9d4c2e-1111-4222-8333-444455556666\n"`,
		"full-width digit":    `"０f9d4c2e-1111-4222-8333-44445555666"`,
		"empty":               `""`,
		"number":              `42`,
		"boolean":             `true`,
		"null":                `null`,
		"list":                `["` + testAgentID + `"]`,
		"object":              `{"id": "` + testAgentID + `"}`,
	}
}

func TestProjectGrantRevokedOmitsAnInvalidIdentifier(t *testing.T) {
	for _, key := range []string{"agent_id", "grant_id"} {
		other := map[string]string{"agent_id": "grant_id", "grant_id": "agent_id"}[key]
		for name, value := range nonCanonicalUUIDs() {
			t.Run(key+" "+name, func(t *testing.T) {
				projected := projectGrantRevoked(storedDocument(t, `{"`+key+`": `+value+`, "`+other+`": "`+testGrantID+`"}`))
				assert.Equal(t, map[string]any{other: testGrantID}, projected)
			})
		}
		t.Run(key+" absent", func(t *testing.T) {
			projected := projectGrantRevoked(storedDocument(t, `{"`+other+`": "`+testGrantID+`"}`))
			assert.Equal(t, map[string]any{other: testGrantID}, projected)
		})
	}
}

func TestProjectGrantRevokedChecksPermissionSetsAsAWhole(t *testing.T) {
	valid := `{"permission_set_id": "` + testPermissionSetID + `"}`
	cases := map[string]string{
		"string":                       `"` + testPermissionSetID + `"`,
		"object keyed by ID":           `{"` + testPermissionSetID + `": ["` + testCapabilityID + `"]}`,
		"null":                         `null`,
		"number":                       `1`,
		"element is a string":          `[` + valid + `, "` + testPermissionSetID + `"]`,
		"element is null":              `[` + valid + `, null]`,
		"element is a list":            `[[` + valid + `]]`,
		"element without the ID":       `[` + valid + `, {"granted_capability_ids": []}]`,
		"element with another ID name": `[{"id": "` + testPermissionSetID + `"}]`,
		"last element is malformed":    `[` + valid + `, ` + valid + `, {"permission_set_id": "not-a-uuid"}]`,
	}
	for name, value := range nonCanonicalUUIDs() {
		cases["element ID "+name] = `[` + valid + `, {"permission_set_id": ` + value + `}]`
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			projected := projectGrantRevoked(storedDocument(t, `{"agent_id": "`+testAgentID+`", "granted_permission_sets": `+value+`}`))
			assert.Equal(t, map[string]any{"agent_id": testAgentID}, projected)
		})
	}

	t.Run("empty list", func(t *testing.T) {
		projected := projectGrantRevoked(storedDocument(t, `{"granted_permission_sets": []}`))
		assert.Equal(t, map[string]any{"granted_permission_sets": []map[string]string{}}, projected)
	})
}

func TestProjectGrantRevokedNeverReturnsNil(t *testing.T) {
	for name, stored := range map[string]map[string]any{
		"nil document":             nil,
		"empty document":           {},
		"no allowed attribute":     {"valid_until": nil, "revoked_at": "2026-12-02T10:20:00.456Z"},
		"every attribute is wrong": {"agent_id": 1, "grant_id": nil, "granted_permission_sets": "x", "references": "y"},
	} {
		t.Run(name, func(t *testing.T) {
			projected := projectGrantRevoked(stored)
			require.NotNil(t, projected)
			assert.Empty(t, projected)
		})
	}
}

func TestProjectGrantRevokedBuildsNewValues(t *testing.T) {
	stored := storedGrantRevoked(t)
	want, err := json.Marshal(stored)
	require.NoError(t, err)

	projected := projectGrantRevoked(stored)
	projected["agent_id"] = "changed"
	projected["granted_permission_sets"].([]map[string]string)[0]["permission_set_id"] = "changed"
	projected["references"].([]map[string]string)[0]["display_name"] = "changed"

	got, err := json.Marshal(stored)
	require.NoError(t, err)
	assert.JSONEq(t, string(want), string(got), "a change of the projection must not reach the stored document")
	assert.Equal(t, projectedGrantRevoked(), projectGrantRevoked(stored))
}
