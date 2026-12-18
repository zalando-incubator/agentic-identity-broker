package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// createNamedService creates a service with a canonical ID ("" for none) and the given client ID.
func (h *metadataHarness) createNamedService(canonicalID, clientID string) string {
	h.t.Helper()
	body := strings.Replace(serviceBody(""), `"atlas-client"`, `"`+clientID+`"`, 1)
	if canonicalID != "" {
		body = strings.Replace(body, `{"display_name"`, `{"canonical_id":"`+canonicalID+`","display_name"`, 1)
	}
	created := h.do(http.MethodPost, "/api/services", body)
	require.Equal(h.t, http.StatusCreated, created.Code, created.Body.String())
	return h.decode(created)["id"].(string)
}

func (h *metadataHarness) decodeGroup(recorder *httptest.ResponseRecorder) CapabilityGroupResponse {
	h.t.Helper()
	var group CapabilityGroupResponse
	require.NoError(h.t, json.Unmarshal(recorder.Body.Bytes(), &group), recorder.Body.String())
	return group
}

func (h *metadataHarness) createGroup(body string) CapabilityGroupResponse {
	h.t.Helper()
	created := h.do(http.MethodPost, "/api/capability-groups", body)
	require.Equal(h.t, http.StatusCreated, created.Code, created.Body.String())
	return h.decodeGroup(created)
}

func errorMessage(t *testing.T, recorder *httptest.ResponseRecorder) ErrorResponse {
	t.Helper()
	var resp ErrorResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &resp), recorder.Body.String())
	return resp
}

func TestCapabilityGroupsHandler_CreateGetList(t *testing.T) {
	h := newMetadataHarness(t)
	github := h.createNamedService("github", "github-client")
	jira := h.createNamedService("", "jira-client")

	created := h.do(http.MethodPost, "/api/capability-groups", `{"canonical_id":"repositories","name":"Repositories","description":"Repository access","capabilities":[`+
		`{"canonical_id":"repo-read","name":"Read","description":"Read repositories","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]},`+
		`{"canonical_id":"repo-write","name":"Write","description":"Write repositories","read_only":false,"service_scopes":[{"service_id":"`+github+`","scopes":["read"]},{"service_id":"`+jira+`","scopes":["read"]}]}]}`)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	group := h.decodeGroup(created)
	assert.Equal(t, "/api/capability-groups/"+group.ID, created.Header().Get("Location"))
	require.NotNil(t, group.CanonicalID)
	assert.Equal(t, "repositories", *group.CanonicalID)
	require.Len(t, group.Capabilities, 2)
	read, write := group.Capabilities[0], group.Capabilities[1]
	_, err := id.ParseCapabilityID(read.ID)
	require.NoError(t, err, "capability IDs are generated")
	assert.Equal(t, "repo-read", read.CanonicalID)
	assert.True(t, read.ReadOnly)
	assert.False(t, write.ReadOnly)
	assert.Equal(t, []CapabilityServiceScopeRequest{{ServiceID: github, Scopes: []string{"read"}}}, read.ServiceScopes, "a canonical service reference is stored as the service UUID")
	assert.Equal(t, []CapabilityServiceScopeRequest{{ServiceID: github, Scopes: []string{"read"}}, {ServiceID: jira, Scopes: []string{"read"}}}, write.ServiceScopes)
	assert.Contains(t, h.logs.String(), `"event":"capability.capability_group.created"`)

	for _, ref := range []string{group.ID, "repositories"} {
		t.Run("get by "+ref, func(t *testing.T) {
			got := h.do(http.MethodGet, "/api/capability-groups/"+ref, "")
			require.Equal(t, http.StatusOK, got.Code, got.Body.String())
			assert.Equal(t, group, h.decodeGroup(got))
			assert.Empty(t, got.Header().Get("Preference-Applied"))
			assert.Contains(t, got.Header().Values("Vary"), "Prefer")
		})
	}

	t.Run("Prefer reference-id=canonical renders service canonical IDs with UUID fallback", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/capability-groups/"+group.ID, nil)
		req.Header.Set("Prefer", "reference-id=canonical")
		got := httptest.NewRecorder()
		h.router.ServeHTTP(got, req)
		require.Equal(t, http.StatusOK, got.Code, got.Body.String())
		canonical := h.decodeGroup(got)
		assert.Equal(t, "github", canonical.Capabilities[0].ServiceScopes[0].ServiceID)
		assert.Equal(t, "github", canonical.Capabilities[1].ServiceScopes[0].ServiceID)
		assert.Equal(t, jira, canonical.Capabilities[1].ServiceScopes[1].ServiceID)
		assert.Equal(t, read.ID, canonical.Capabilities[0].ID, "capability IDs stay UUIDs")
		assert.Equal(t, "reference-id=canonical", got.Header().Get("Preference-Applied"))
	})

	t.Run("list", func(t *testing.T) {
		other := h.createGroup(`{"name":"Issues","description":"Issue access","capabilities":[{"canonical_id":"issues-read","name":"Read","description":"Read issues","read_only":true,"service_scopes":[{"service_id":"` + jira + `","scopes":["read"]}]}]}`)
		assert.Nil(t, other.CanonicalID)

		req := httptest.NewRequest(http.MethodGet, "/api/capability-groups", nil)
		req.Header.Set("Prefer", "reference-id=canonical")
		listed := httptest.NewRecorder()
		h.router.ServeHTTP(listed, req)
		require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
		var list CapabilityGroupListResponse
		require.NoError(t, json.Unmarshal(listed.Body.Bytes(), &list))
		ids := map[string]CapabilityGroupResponse{}
		for _, item := range list.Items {
			ids[item.ID] = item
		}
		require.Contains(t, ids, group.ID)
		require.Contains(t, ids, other.ID)
		assert.Equal(t, "github", ids[group.ID].Capabilities[0].ServiceScopes[0].ServiceID)
		assert.Equal(t, "reference-id=canonical", listed.Header().Get("Preference-Applied"))
		assert.Contains(t, listed.Header().Values("Vary"), "Prefer")
	})

	t.Run("unknown group is 404", func(t *testing.T) {
		for _, ref := range []string{id.NewCapabilityGroupID().String(), "missing-group"} {
			assert.Equal(t, http.StatusNotFound, h.do(http.MethodGet, "/api/capability-groups/"+ref, "").Code)
		}
	})
}

func TestCapabilityGroupsHandler_WriteBodyLimit(t *testing.T) {
	const limit = 512 << 10
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		for _, extra := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/extra=%d", method, extra), func(t *testing.T) {
				h := newMetadataHarness(t)
				h.createNamedService("github", "github-client")
				target := "/api/capability-groups"
				definition := `{"name":"Group","description":"Group","capabilities":[{"canonical_id":"repo-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`
				status := http.StatusCreated
				if method == http.MethodPut {
					group := h.createGroup(definition)
					target += "/" + group.ID
					definition = strings.Replace(definition, `"canonical_id":"repo-read"`, `"id":"`+group.Capabilities[0].ID+`","canonical_id":"repo-read"`, 1)
					definition = strings.Replace(definition, `"name":"Group"`, `"name":"Updated"`, 1)
					status = http.StatusOK
				}
				body := definition + strings.Repeat(" ", limit+extra-len(definition))
				require.Len(t, body, limit+extra)
				before := h.do(http.MethodGet, "/api/capability-groups", "")
				require.Equal(t, http.StatusOK, before.Code)

				response := h.do(method, target, body)

				if extra == 0 {
					require.Equal(t, status, response.Code, response.Body.String())
					group := h.decodeGroup(response)
					if method == http.MethodPut {
						assert.Equal(t, "Updated", group.Name)
					} else {
						assert.Equal(t, "Group", group.Name)
					}
					require.Len(t, group.Capabilities, 1)
					assert.Equal(t, "repo-read", group.Capabilities[0].CanonicalID)
				} else {
					assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
					assert.Equal(t, ErrorResponse{Error: "invalid request body", Message: "request body exceeds limit or cannot be read"}, errorMessage(t, response))
					after := h.do(http.MethodGet, "/api/capability-groups", "")
					require.Equal(t, http.StatusOK, after.Code)
					assert.JSONEq(t, before.Body.String(), after.Body.String(), "rejected writes change nothing")
				}
			})
		}
	}
}

func TestCapabilityGroupsHandler_CreateRejectsInvalidRequests(t *testing.T) {
	h := newMetadataHarness(t)
	service := h.createNamedService("svc", "svc-client")
	scopeLess := h.decode(func() *httptest.ResponseRecorder {
		body := strings.Replace(serviceBody(""), `"atlas-client"`, `"scope-less-client"`, 1)
		body = strings.Replace(body, `"scopes":[{"scope_value":"read","description":"Read"}]`, `"scopes":[]`, 1)
		recorder := h.do(http.MethodPost, "/api/services", body)
		require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
		return recorder
	}())["id"].(string)
	h.createGroup(`{"canonical_id":"taken-group","name":"Taken","description":"Taken","capabilities":[{"canonical_id":"taken-capability","name":"Taken","description":"Taken","read_only":true,"service_scopes":[{"service_id":"svc","scopes":["read"]}]}]}`)

	capability := func(fields string) string {
		return `{"name":"Group","description":"Group","capabilities":[{` + fields + `}]}`
	}
	valid := `"canonical_id":"new-capability","name":"New","description":"New","read_only":true`
	scopes := `"service_scopes":[{"service_id":"svc","scopes":["read"]}]`

	for _, tc := range []struct {
		name    string
		body    string
		message string
	}{
		{name: "missing read_only", body: capability(`"canonical_id":"new-capability","name":"New","description":"New",` + scopes), message: "read_only is required"},
		{name: "null read_only", body: capability(`"canonical_id":"new-capability","name":"New","description":"New","read_only":null,` + scopes), message: "read_only is required"},
		{name: "non-boolean read_only", body: capability(`"canonical_id":"new-capability","name":"New","description":"New","read_only":"yes",` + scopes)},
		{name: "empty capabilities", body: `{"name":"Group","description":"Group","capabilities":[]}`, message: "at least one"},
		{name: "missing capabilities", body: `{"name":"Group","description":"Group"}`, message: "at least one"},
		{name: "capability id on create", body: capability(`"id":"` + id.NewCapabilityID().String() + `",` + valid + `,` + scopes), message: "id must not be set"},
		{name: "unknown service canonical ID", body: capability(valid + `,"service_scopes":[{"service_id":"missing-service","scopes":["read"]}]`), message: "missing-service"},
		{name: "unknown service UUID", body: capability(valid + `,"service_scopes":[{"service_id":"` + id.NewServiceID().String() + `","scopes":["read"]}]`), message: "service does not exist"},
		{name: "missing service_id", body: capability(valid + `,"service_scopes":[{"scopes":["read"]}]`), message: "service_id is required"},
		{name: "empty service_scopes", body: capability(valid + `,"service_scopes":[]`), message: "service scope"},
		{name: "duplicate service", body: capability(valid + `,"service_scopes":[{"service_id":"svc","scopes":["read"]},{"service_id":"` + service + `","scopes":["read"]}]`), message: "duplicate service_id"},
		{name: "blank scope", body: capability(valid + `,"service_scopes":[{"service_id":"svc","scopes":[""]}]`), message: "scope cannot be empty"},
		{name: "scoped service without scopes", body: capability(valid + `,"service_scopes":[{"service_id":"svc","scopes":[]}]`), message: "scopes are required"},
		{name: "missing capability canonical_id", body: capability(`"name":"New","description":"New","read_only":true,` + scopes), message: "canonical_id is required"},
		{name: "UUID-shaped capability canonical_id", body: capability(`"canonical_id":"` + id.NewCapabilityID().String() + `","name":"New","description":"New","read_only":true,` + scopes)},
		{name: "duplicate capability canonical_id in request", body: `{"name":"Group","description":"Group","capabilities":[{` + valid + `,` + scopes + `},{` + valid + `,` + scopes + `}]}`, message: "duplicate capability canonical_id"},
		{name: "taken capability canonical_id", body: capability(`"canonical_id":"taken-capability","name":"New","description":"New","read_only":true,` + scopes), message: "canonical_id already exists"},
		{name: "taken group canonical_id", body: `{"canonical_id":"taken-group","name":"Group","description":"Group","capabilities":[{` + valid + `,` + scopes + `}]}`, message: "canonical_id already exists"},
		{name: "missing group name", body: `{"description":"Group","capabilities":[{` + valid + `,` + scopes + `}]}`, message: "name is required"},
		{name: "malformed JSON", body: `{"name":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := h.do(http.MethodGet, "/api/capability-groups", "").Body.String()

			recorder := h.do(http.MethodPost, "/api/capability-groups", tc.body)

			require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			assert.Contains(t, errorMessage(t, recorder).Message, tc.message)
			assert.Equal(t, before, h.do(http.MethodGet, "/api/capability-groups", "").Body.String(), "nothing is created")
		})
	}

	t.Run("a scope-less service accepts an empty scope list", func(t *testing.T) {
		h.createGroup(capability(`"canonical_id":"scope-less","name":"Session","description":"Session only","read_only":true,"service_scopes":[{"service_id":"` + scopeLess + `","scopes":[]}]`))
	})
}

func TestCapabilityGroupsHandler_Update(t *testing.T) {
	h := newMetadataHarness(t)
	h.createNamedService("github", "github-client")
	jira := h.createNamedService("jira", "jira-client")
	readBody := func(capabilityID string) string {
		idField := ""
		if capabilityID != "" {
			idField = `"id":"` + capabilityID + `",`
		}
		return `{` + idField + `"canonical_id":"repo-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]}`
	}
	newGroup := func(t *testing.T, canonicalID string) CapabilityGroupResponse {
		t.Helper()
		return h.createGroup(`{"canonical_id":"` + canonicalID + `","name":"Repositories","description":"Repositories","capabilities":[` + strings.Replace(readBody(""), "repo-read", canonicalID+"-read", 1) + `,` +
			`{"canonical_id":"` + canonicalID + `-write","name":"Write","description":"Write","read_only":false,"service_scopes":[{"service_id":"github","scopes":["read"]},{"service_id":"jira","scopes":["read"]}]}]}`)
	}
	put := func(ref, body string) *httptest.ResponseRecorder {
		return h.do(http.MethodPut, "/api/capability-groups/"+ref, body)
	}

	t.Run("matches capabilities by id, creates new ones and deletes omitted ones", func(t *testing.T) {
		group := newGroup(t, "match")
		read, write := group.Capabilities[0], group.Capabilities[1]
		updated := put("match", `{"name":"Renamed","description":"Renamed","capabilities":[`+
			`{"id":"`+write.ID+`","canonical_id":"match-write","name":"Write","description":"Write","read_only":true,"service_scopes":[{"service_id":"`+jira+`","scopes":["read"]},{"service_id":"github","scopes":["read"]}]},`+
			`{"canonical_id":"match-admin","name":"Admin","description":"Admin","read_only":false,"service_scopes":[{"service_id":"jira","scopes":["read"]}]}]}`)
		require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
		response := h.decodeGroup(updated)
		assert.Equal(t, group.ID, response.ID)
		assert.Nil(t, response.CanonicalID, "an omitted canonical_id clears it")
		assert.Equal(t, "Renamed", response.Name)
		require.Len(t, response.Capabilities, 2)
		assert.Equal(t, write.ID, response.Capabilities[0].ID)
		assert.Equal(t, "match-write", response.Capabilities[0].CanonicalID)
		assert.True(t, response.Capabilities[0].ReadOnly)
		assert.NotEqual(t, read.ID, response.Capabilities[1].ID)

		stored := h.do(http.MethodGet, "/api/capability-groups/"+group.ID, "")
		require.Equal(t, http.StatusOK, stored.Code)
		assert.Equal(t, response.Capabilities, h.decodeGroup(stored).Capabilities)
		readID, err := id.ParseCapabilityID(read.ID)
		require.NoError(t, err)
		gone, err := h.groups.GetByIDs(context.Background(), []id.CapabilityID{readID})
		require.NoError(t, err)
		assert.Empty(t, gone)
		assert.Contains(t, h.logs.String(), `"event":"capability.capability_group.updated"`)
	})

	for _, tc := range []struct {
		name    string
		body    func(group CapabilityGroupResponse) string
		message string
	}{
		{
			name: "adding a service to an existing capability",
			body: func(group CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[{"id":"` + group.Capabilities[0].ID + `","canonical_id":"x-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]},{"service_id":"jira","scopes":["read"]}]}]}`
			},
			message: "cannot be changed",
		},
		{
			name: "removing a service from an existing capability",
			body: func(group CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[{"id":"` + group.Capabilities[1].ID + `","canonical_id":"x-write","name":"Write","description":"Write","read_only":false,"service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`
			},
			message: "cannot be changed",
		},
		{
			name: "renaming the canonical_id of an existing capability",
			body: func(group CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[{"id":"` + group.Capabilities[0].ID + `","canonical_id":"` + group.Capabilities[0].CanonicalID + `-renamed","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`
			},
			message: "canonical_id of an existing capability cannot be changed",
		},
		{
			name: "an id that is not a UUID",
			body: func(CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[` + readBody("not-a-uuid") + `]}`
			},
			message: "id must be a UUID",
		},
		{
			name: "the zero UUID as id",
			body: func(CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[` + readBody("00000000-0000-0000-0000-000000000000") + `]}`
			},
			message: "does not belong",
		},
		{
			name: "an unknown id",
			body: func(CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[` + readBody(id.NewCapabilityID().String()) + `]}`
			},
			message: "does not belong",
		},
		{
			name: "a capability without read_only",
			body: func(group CapabilityGroupResponse) string {
				return `{"name":"G","description":"G","capabilities":[{"id":"` + group.Capabilities[0].ID + `","canonical_id":"x-read","name":"Read","description":"Read","service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`
			},
			message: "read_only is required",
		},
	} {
		t.Run(tc.name+" returns 400 and changes nothing", func(t *testing.T) {
			group := newGroup(t, "invalid-"+strings.ReplaceAll(strings.ReplaceAll(tc.name, " ", "-"), "_", "-"))
			recorder := put(group.ID, tc.body(group))
			require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
			assert.Contains(t, errorMessage(t, recorder).Message, tc.message)
			stored := h.do(http.MethodGet, "/api/capability-groups/"+group.ID, "")
			assert.Equal(t, group, h.decodeGroup(stored))
		})
	}

	t.Run("a capability of another group returns 400", func(t *testing.T) {
		group := newGroup(t, "owner")
		other := newGroup(t, "foreign")
		recorder := put(group.ID, `{"name":"G","description":"G","capabilities":[{"id":"`+other.Capabilities[0].ID+`","canonical_id":"foreign-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`)
		require.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Equal(t, other, h.decodeGroup(h.do(http.MethodGet, "/api/capability-groups/"+other.ID, "")))
	})

	t.Run("removing a capability that a permission set includes returns 409", func(t *testing.T) {
		group := newGroup(t, "set-referenced")
		set := h.do(http.MethodPost, "/api/permission-sets", `{"name":"Referencing","description":"Referencing","capabilities":[{"capability_id":"set-referenced-write","requirement_type":"optional"}]}`)
		require.Equal(t, http.StatusCreated, set.Code, set.Body.String())

		recorder := put(group.ID, `{"name":"G","description":"G","capabilities":[`+strings.Replace(readBody(group.Capabilities[0].ID), "repo-read", "set-referenced-read", 1)+`]}`)
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		assert.Contains(t, errorMessage(t, recorder).Message, "permission set")
		assert.Equal(t, group, h.decodeGroup(h.do(http.MethodGet, "/api/capability-groups/"+group.ID, "")))
	})

	t.Run("removing a capability that an active grant holds returns 409", func(t *testing.T) {
		group := newGroup(t, "grant-held")
		writeID, err := id.ParseCapabilityID(group.Capabilities[1].ID)
		require.NoError(t, err)
		require.NoError(t, h.grants.Create(context.Background(), &storage.UserGrant{
			PrincipalKind: id.PrincipalKindHuman,
			Principal:     "user@example.com", AgentID: id.NewAgentID(),
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{writeID}}},
		}))

		recorder := put(group.ID, `{"name":"G","description":"G","capabilities":[`+strings.Replace(readBody(group.Capabilities[0].ID), "repo-read", "grant-held-read", 1)+`]}`)
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		assert.Contains(t, errorMessage(t, recorder).Message, "grant")
	})

	t.Run("an unknown group returns 404", func(t *testing.T) {
		for _, ref := range []string{id.NewCapabilityGroupID().String(), "missing-group"} {
			recorder := put(ref, `{"name":"G","description":"G","capabilities":[`+readBody("")+`]}`)
			assert.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
		}
	})
}

func TestCapabilityGroupsHandler_Delete(t *testing.T) {
	h := newMetadataHarness(t)
	h.createNamedService("github", "github-client")
	newGroup := func(t *testing.T, canonicalID string) CapabilityGroupResponse {
		t.Helper()
		return h.createGroup(`{"canonical_id":"` + canonicalID + `","name":"G","description":"G","capabilities":[{"canonical_id":"` + canonicalID + `-read","name":"Read","description":"Read","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`)
	}

	t.Run("deletes by canonical ID", func(t *testing.T) {
		group := newGroup(t, "deletable")
		recorder := h.do(http.MethodDelete, "/api/capability-groups/deletable", "")
		require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
		assert.Empty(t, recorder.Body.String())
		assert.Equal(t, http.StatusNotFound, h.do(http.MethodGet, "/api/capability-groups/"+group.ID, "").Code)
		assert.Contains(t, h.logs.String(), `"event":"capability.capability_group.deleted"`)
	})

	t.Run("a capability included by a permission set returns 409", func(t *testing.T) {
		group := newGroup(t, "included")
		set := h.do(http.MethodPost, "/api/permission-sets", `{"name":"Including","description":"Including","capabilities":[{"capability_id":"included-read","requirement_type":"mandatory"}]}`)
		require.Equal(t, http.StatusCreated, set.Code, set.Body.String())

		recorder := h.do(http.MethodDelete, "/api/capability-groups/"+group.ID, "")
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
		assert.Equal(t, http.StatusOK, h.do(http.MethodGet, "/api/capability-groups/"+group.ID, "").Code)
	})

	t.Run("a capability held by an active grant returns 409 and an expired grant does not block", func(t *testing.T) {
		group := newGroup(t, "granted")
		capabilityID, err := id.ParseCapabilityID(group.Capabilities[0].ID)
		require.NoError(t, err)
		grant := &storage.UserGrant{
			PrincipalKind: id.PrincipalKindHuman,
			Principal:     "user@example.com", AgentID: id.NewAgentID(),
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID(), GrantedCapabilityIDs: []id.CapabilityID{capabilityID}}},
		}
		require.NoError(t, h.grants.Create(context.Background(), grant))

		recorder := h.do(http.MethodDelete, "/api/capability-groups/"+group.ID, "")
		require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())

		grant.ValidUntil = ptr.To(time.Now().Add(-time.Hour))
		require.NoError(t, h.grants.Update(context.Background(), grant))
		recorder = h.do(http.MethodDelete, "/api/capability-groups/"+group.ID, "")
		require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
	})

	t.Run("an unknown group returns 404", func(t *testing.T) {
		for _, ref := range []string{id.NewCapabilityGroupID().String(), "missing-group"} {
			assert.Equal(t, http.StatusNotFound, h.do(http.MethodDelete, "/api/capability-groups/"+ref, "").Code)
		}
	})
}

// failingCapabilityGroups fails every group repository call with err.
type failingCapabilityGroups struct {
	*adminCapabilityRepository
	err error
}

func (f failingCapabilityGroups) List(context.Context) ([]*storage.CapabilityGroup, error) {
	return nil, f.err
}

func (f failingCapabilityGroups) Get(context.Context, id.CapabilityGroupID) (*storage.CapabilityGroup, error) {
	return nil, f.err
}

func TestCapabilityGroupsHandler_StorageErrorMapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{name: "timeout", err: storage.NewStorageError("List", storage.ErrorKindTimeout, nil, "timed out"), status: http.StatusGatewayTimeout},
		{name: "connection", err: storage.NewStorageError("List", storage.ErrorKindConnection, nil, "connection refused"), status: http.StatusInternalServerError},
		{name: "non-storage error", err: errors.New("boom"), status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &adminCapabilityRepository{}
			groups := failingCapabilityGroups{adminCapabilityRepository: repo, err: tc.err}
			services := providerScopeValidatorFunc(func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
				return &model.ThirdpartyOAuth2ProviderEntity{}, nil
			})
			svc := capability.NewService(groups, repo, &nopGrantRepo{}, services, slog.New(slog.DiscardHandler))
			handler := NewCapabilityGroupsHandler(svc, canonicalServiceReferences{}, slog.New(slog.DiscardHandler))

			list := httptest.NewRecorder()
			handler.List(list, httptest.NewRequest(http.MethodGet, "/api/capability-groups", nil))
			assert.Equal(t, tc.status, list.Code, list.Body.String())

			groupID := id.NewCapabilityGroupID().String()
			get := httptest.NewRecorder()
			handler.Get(get, withURLParam(httptest.NewRequest(http.MethodGet, "/api/capability-groups/"+groupID, nil), "capability-group-id", groupID))
			assert.Equal(t, tc.status, get.Code, get.Body.String())
			if tc.status == http.StatusInternalServerError {
				assert.NotContains(t, get.Body.String(), "boom")
				assert.NotContains(t, get.Body.String(), "connection refused")
			}
		})
	}
}

type canonicalServiceReferences struct{}

func (canonicalServiceReferences) ResolveID(_ context.Context, value string) (id.ServiceID, error) {
	return id.ParseServiceID(value)
}

func (canonicalServiceReferences) CanonicalIDs(context.Context, []id.ServiceID) (map[id.ServiceID]string, error) {
	return map[id.ServiceID]string{}, nil
}

// failingServiceReferences resolves UUIDs and fails canonical service references with err.
type failingServiceReferences struct {
	canonicalServiceReferences
	err error
}

func (f failingServiceReferences) ResolveID(ctx context.Context, value string) (id.ServiceID, error) {
	if parsed, err := id.ParseServiceID(value); err == nil {
		return parsed, nil
	}
	return id.ServiceID{}, f.err
}

func TestCapabilityGroupsHandler_ServiceResolutionFailureIsNotAClientError(t *testing.T) {
	body := `{"name":"Group","description":"Group","capabilities":[{"canonical_id":"new-capability","name":"New","description":"New","read_only":true,"service_scopes":[{"service_id":"github","scopes":["read"]}]}]}`
	for _, tc := range []struct {
		name   string
		err    error
		status int
	}{
		{name: "unknown reference", err: storage.NewStorageError("GetByCanonicalID", storage.ErrorKindNotFound, nil, "provider not found"), status: http.StatusBadRequest},
		{name: "storage outage", err: storage.NewStorageError("GetByCanonicalID", storage.ErrorKindConnection, nil, "connection refused"), status: http.StatusInternalServerError},
		{name: "storage timeout", err: storage.NewStorageError("GetByCanonicalID", storage.ErrorKindTimeout, nil, "timed out"), status: http.StatusGatewayTimeout},
		{name: "non-storage error", err: errors.New("connection refused"), status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &adminCapabilityRepository{}
			services := providerScopeValidatorFunc(func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
				return &model.ThirdpartyOAuth2ProviderEntity{}, nil
			})
			svc := capability.NewService(repo, repo, &nopGrantRepo{}, services, slog.New(slog.DiscardHandler))
			handler := NewCapabilityGroupsHandler(svc, failingServiceReferences{err: tc.err}, slog.New(slog.DiscardHandler))

			create := httptest.NewRecorder()
			handler.Create(create, httptest.NewRequest(http.MethodPost, "/api/capability-groups", strings.NewReader(body)))
			assert.Equal(t, tc.status, create.Code, create.Body.String())

			groupID := id.NewCapabilityGroupID().String()
			update := httptest.NewRecorder()
			handler.Update(update, withURLParam(httptest.NewRequest(http.MethodPut, "/api/capability-groups/"+groupID, strings.NewReader(body)), "capability-group-id", groupID))
			assert.Equal(t, tc.status, update.Code, update.Body.String())
			if tc.status == http.StatusInternalServerError {
				assert.NotContains(t, create.Body.String(), "connection refused")
			}
		})
	}
}

func TestNewCapabilityGroupsHandler_RequiresDependencies(t *testing.T) {
	repo := &adminCapabilityRepository{}
	svc := capability.NewService(repo, repo, &nopGrantRepo{}, providerScopeValidatorFunc(func(context.Context, id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
		return nil, nil
	}), slog.New(slog.DiscardHandler))
	logger := slog.New(slog.DiscardHandler)
	assert.Panics(t, func() { NewCapabilityGroupsHandler(nil, canonicalServiceReferences{}, logger) })
	assert.Panics(t, func() { NewCapabilityGroupsHandler(svc, nil, logger) })
	assert.Panics(t, func() { NewCapabilityGroupsHandler(svc, canonicalServiceReferences{}, nil) })
	assert.NotPanics(t, func() { NewCapabilityGroupsHandler(svc, canonicalServiceReferences{}, logger) })
}
