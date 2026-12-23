package admin

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func capabilityGroupMetadataBody(groupMetadata string, capabilities ...string) string {
	members := ""
	if groupMetadata != "" {
		members = `,"metadata":` + groupMetadata
	}
	return `{"name":"Calendar","description":"Calendar access"` + members + `,"capabilities":[` + strings.Join(capabilities, ",") + `]}`
}

func capabilityMetadataEntry(service, idField, canonicalID, metadata string) string {
	member := ""
	if metadata != "" {
		member = `,"metadata":` + metadata
	}
	return `{` + idField + `"canonical_id":"` + canonicalID + `","name":"` + canonicalID + `","description":"` + canonicalID +
		`","read_only":true,"service_scopes":[{"service_id":"` + service + `","scopes":["read"]}]` + member + `}`
}

func TestCapabilityGroupsHandler_ObjectMetadata(t *testing.T) {
	h := newMetadataHarness(t)
	service := h.createNamedService("calendar", "calendar-client")

	created := h.createGroup(capabilityGroupMetadataBody(`{"labels":{"domain":"calendar"},"annotations":{"gitops.example.com/source":"calendar.yaml"}}`,
		capabilityMetadataEntry(service, "", "calendar-view", `{"labels":{"team.example.com/owner":"calendar","risk":""}}`),
		capabilityMetadataEntry(service, "", "calendar-edit", "")))

	require.NotNil(t, created.Metadata)
	assert.Equal(t, map[string]string{"domain": "calendar"}, created.Metadata.Labels)
	assert.Equal(t, map[string]string{"gitops.example.com/source": "calendar.yaml"}, created.Metadata.Annotations)
	require.NotNil(t, created.Capabilities[0].Metadata)
	assert.Equal(t, map[string]string{"team.example.com/owner": "calendar", "risk": ""}, created.Capabilities[0].Metadata.Labels)
	assert.Nil(t, created.Capabilities[0].Metadata.Annotations, "an empty map is omitted")
	assert.Nil(t, created.Capabilities[1].Metadata, "empty metadata is omitted")

	got := h.do(http.MethodGet, "/api/capability-groups/"+created.ID, "")
	require.Equal(t, http.StatusOK, got.Code, got.Body.String())
	assert.Equal(t, created, h.decodeGroup(got))
	assert.Contains(t, got.Body.String(), `"metadata":{"labels":{"risk":"","team.example.com/owner":"calendar"}}`, "map members appear in ascending key order")
	assert.NotContains(t, h.logs.String(), "calendar.yaml", "audit records carry no metadata values")
	assert.NotContains(t, h.logs.String(), "team.example.com/owner", "audit records carry no metadata keys")

	t.Run("PUT replaces every map and an omitted metadata member means empty", func(t *testing.T) {
		view, edit := created.Capabilities[0], created.Capabilities[1]
		updated := h.do(http.MethodPut, "/api/capability-groups/"+created.ID, capabilityGroupMetadataBody("",
			capabilityMetadataEntry(service, `"id":"`+view.ID+`",`, "calendar-view", ""),
			capabilityMetadataEntry(service, `"id":"`+edit.ID+`",`, "calendar-edit", `{"annotations":{"note":"writes events"}}`)))
		require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
		group := h.decodeGroup(updated)
		assert.Nil(t, group.Metadata)
		assert.Nil(t, group.Capabilities[0].Metadata)
		require.NotNil(t, group.Capabilities[1].Metadata)
		assert.Equal(t, map[string]string{"note": "writes events"}, group.Capabilities[1].Metadata.Annotations)
		assert.Nil(t, group.Capabilities[1].Metadata.Labels, "keys are never merged")
		assert.Equal(t, group, h.decodeGroup(h.do(http.MethodGet, "/api/capability-groups/"+created.ID, "")))
	})
}

func TestCapabilityGroupsHandler_ObjectMetadataRejections(t *testing.T) {
	h := newMetadataHarness(t)
	service := h.createNamedService("calendar", "calendar-client")
	stored := h.createGroup(capabilityGroupMetadataBody(`{"labels":{"domain":"calendar"}}`,
		capabilityMetadataEntry(service, "", "calendar-view", `{"labels":{"risk":"low"}}`)))
	storedID := stored.Capabilities[0].ID

	for _, tc := range []struct {
		name          string
		groupMetadata string
		first         string
		second        string
		message       string
	}{
		{name: "null group metadata", groupMetadata: "null", message: "metadata must not be null"},
		{name: "invalid group label key", groupMetadata: `{"labels":{"bad key":"v"}}`, message: "metadata.labels contains an invalid key"},
		{name: "reserved group annotation", groupMetadata: `{"annotations":{"agenticidentitybroker.dev/x":"v"}}`, message: "metadata.annotations contains a reserved key"},
		{name: "unknown group metadata member", groupMetadata: `{"tags":{}}`, message: "metadata contains an unknown or repeated member"},
		{name: "null capability metadata", first: "null", message: "capabilities[0]: metadata must not be null"},
		{name: "second capability invalid label value", second: `{"labels":{"risk":"not valid!"}}`, message: "capabilities[1]: metadata.labels contains an invalid value"},
		{name: "capability null annotation value", first: `{"annotations":{"note":null}}`, message: "capabilities[0]: metadata.annotations contains an invalid value"},
		{name: "capability duplicate label key", first: `{"labels":{"risk":"low","risk":"high"}}`, message: "capabilities[0]: metadata.labels contains a duplicate key"},
		{name: "capability too many labels", first: tooManyLabels(), message: "capabilities[0]: metadata.labels contains more than 64 entries"},
		{name: "group checked before capabilities", groupMetadata: `{"labels":{"bad key":"v"}}`, first: "null", message: "metadata.labels contains an invalid key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, write := range []struct {
				method, path, idField string
			}{
				{http.MethodPost, "/api/capability-groups", ""},
				{http.MethodPut, "/api/capability-groups/" + stored.ID, `"id":"` + storedID + `",`},
			} {
				before := h.do(http.MethodGet, "/api/capability-groups", "").Body.String()
				body := capabilityGroupMetadataBody(tc.groupMetadata,
					capabilityMetadataEntry(service, write.idField, "calendar-view", tc.first),
					capabilityMetadataEntry(service, "", "calendar-edit", tc.second))

				recorder := h.do(write.method, write.path, body)

				require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
				response := errorMessage(t, recorder)
				assert.Equal(t, "validation failed", response.Error)
				assert.Equal(t, tc.message, response.Message, "%s %s", write.method, write.path)
				assert.Equal(t, before, h.do(http.MethodGet, "/api/capability-groups", "").Body.String(), "nothing changes")
			}
		})
	}

	t.Run("case variant or repeated capability metadata member", func(t *testing.T) {
		for _, member := range []string{`"Metadata":{}`, `"metadata":{},"metadata":{}`} {
			entry := strings.Replace(capabilityMetadataEntry(service, "", "calendar-other", ""), `"read_only":true`, `"read_only":true,`+member, 1)
			recorder := h.do(http.MethodPost, "/api/capability-groups", capabilityGroupMetadataBody("", entry))
			require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			assert.Equal(t, "capabilities[0]: request body must contain at most one metadata member spelled exactly metadata", errorMessage(t, recorder).Message)
		}
	})

	t.Run("a group body with the largest valid escaped annotations is accepted", func(t *testing.T) {
		escaped := `{"annotations":{"note":"` + strings.Repeat(`\u0061`, 65536-len("note")) + `"}}`
		body := capabilityGroupMetadataBody("", capabilityMetadataEntry(service, "", "escaped", escaped))
		require.Greater(t, len(body), 384*1024)

		created := h.do(http.MethodPost, "/api/capability-groups", body)

		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	})

	t.Run("a group body above the 512 KiB limit shared with the other metadata writes is rejected", func(t *testing.T) {
		large := `{"annotations":{"note":"` + strings.Repeat("a", 60000) + `"}}`
		entries := make([]string, 10)
		for i := range entries {
			entries[i] = capabilityMetadataEntry(service, "", fmt.Sprintf("large-%d", i), large)
		}
		body := capabilityGroupMetadataBody(large, entries...)
		require.Greater(t, len(body), maxCapabilityGroupWriteBody)

		recorder := h.do(http.MethodPost, "/api/capability-groups", body)

		require.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.Equal(t, "invalid request body", errorMessage(t, recorder).Error)
	})
}

func tooManyLabels() string {
	labels := make([]string, 65)
	for i := range labels {
		labels[i] = fmt.Sprintf(`"l%d":"v"`, i)
	}
	return `{"labels":{` + strings.Join(labels, ",") + `}}`
}
