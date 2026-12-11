package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const agentIconOriginal = `<svg xmlns="http://www.w3.org/2000/svg"><text>ICON_SENTINEL 星 &amp; ☀</text></svg>`
const agentIconReplacement = "<svg xmlns=\"http://www.w3.org/2000/svg\">\n <circle r=\"8\"/>\n</svg>"

func agentIconJSON(t *testing.T, value any) string {
	t.Helper()
	wire, err := json.Marshal(value)
	require.NoError(t, err)
	return string(wire)
}

func agentIconMembers(definition, members string) string {
	if members == "" {
		return definition
	}
	return strings.TrimSuffix(definition, "}") + "," + members + "}"
}

func agentIconTarget(t *testing.T, f agentMetadataFixture, path string) (string, string, int) {
	t.Helper()
	switch path {
	case "POST":
		return http.MethodPost, "/api/agents", http.StatusCreated
	case "reconcile create":
		return http.MethodPut, "/api/agents?external_id=icon-registry", http.StatusCreated
	case "ID PUT":
		created := f.do(http.MethodPost, "/api/agents", agentIconMembers(agentBody(f.permissionSetID, "", ""), `"icon_svg":`+agentIconJSON(t, agentIconOriginal)))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		return http.MethodPut, "/api/agents/" + f.decode(created)["id"].(string), http.StatusOK
	default:
		target := "/api/agents?external_id=icon-registry"
		created := f.do(http.MethodPut, target, agentIconMembers(agentBody(f.permissionSetID, "", ""), `"icon_svg":`+agentIconJSON(t, agentIconOriginal)))
		require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
		return http.MethodPut, target, http.StatusOK
	}
}

func assertAgentIcon(t *testing.T, value map[string]any, want any) {
	t.Helper()
	if want == nil {
		assert.NotContains(t, value, "icon_svg", "absent icons must be omitted, not null")
	} else {
		assert.Equal(t, want, value["icon_svg"])
	}
}

func assertAgentIconReads(t *testing.T, f agentMetadataFixture, value map[string]any, want any) {
	t.Helper()
	read := f.do(http.MethodGet, "/api/agents/"+value["id"].(string), "")
	require.Equal(t, http.StatusOK, read.Code, read.Body.String())
	assertAgentIcon(t, f.decode(read), want)
	listed := f.do(http.MethodGet, "/api/agents", "")
	require.Equal(t, http.StatusOK, listed.Code, listed.Body.String())
	var values []map[string]any
	require.NoError(t, json.Unmarshal(listed.Body.Bytes(), &values))
	require.Len(t, values, 1)
	assert.Equal(t, value["id"], values[0]["id"])
	assertAgentIcon(t, values[0], want)
}

func TestAgentIconWritePaths(t *testing.T) {
	original := agentIconJSON(t, agentIconOriginal)
	replacement := agentIconJSON(t, agentIconReplacement)
	for _, path := range []string{"POST", "ID PUT", "reconcile create", "reconcile update"} {
		for _, tc := range []struct {
			name, members string
			want          any
		}{
			{name: "omitted"},
			{name: "null", members: `"icon_svg":null`},
			{name: "exact source", members: `"icon_svg":` + replacement, want: agentIconReplacement},
			{name: "mixed case", members: `"IcOn_SvG":` + replacement, want: agentIconReplacement},
			{name: "duplicate value then null", members: `"icon_svg":` + original + `,"icon_svg":null`},
			{name: "duplicate null then value", members: `"icon_svg":null,"icon_svg":` + replacement, want: agentIconReplacement},
			{name: "case variant value then null", members: `"icon_svg":` + original + `,"ICON_SVG":null`},
			{name: "case variant null then value", members: `"icon_svg":null,"ICON_SVG":` + replacement, want: agentIconReplacement},
			{name: "case variant later value", members: `"ICON_SVG":` + original + `,"icon_svg":` + replacement, want: agentIconReplacement},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, status := agentIconTarget(t, f, path)
				want := tc.want
				if tc.name == "omitted" && status == http.StatusOK {
					want = agentIconOriginal
				}
				response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "", ""), tc.members))
				require.Equal(t, status, response.Code, response.Body.String())
				value := f.decode(response)
				assertAgentIcon(t, value, want)
				assertAgentIconReads(t, f, value, want)
			})
		}
	}
}

func TestAgentIconReconcileReplay(t *testing.T) {
	f := newAgentMetadataFixture(t)
	target := "/api/agents?external_id=icon-registry"
	definition := agentBody(f.permissionSetID, "", "")
	withIcon := agentIconMembers(definition, `"icon_svg":`+agentIconJSON(t, agentIconOriginal))
	created := f.do(http.MethodPut, target, withIcon)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	assertAgentIcon(t, f.decode(created), agentIconOriginal)
	for _, body := range []string{withIcon, definition} {
		before, err := f.agents.List(context.Background())
		require.NoError(t, err)
		f.logs.Reset()
		response := f.do(http.MethodPut, target, body)
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assertAgentIcon(t, f.decode(response), agentIconOriginal)
		assert.Equal(t, f.decode(created)["updated_at"], f.decode(response)["updated_at"])
		after, err := f.agents.List(context.Background())
		require.NoError(t, err)
		assert.Equal(t, before, after, "replay preserves stored timestamps and definition")
		assert.NotContains(t, f.logs.String(), `"event":"agents.agent.updated"`)
	}
	clearBody := agentIconMembers(definition, `"icon_svg":null`)
	cleared := f.do(http.MethodPut, target, clearBody)
	require.Equal(t, http.StatusOK, cleared.Code, cleared.Body.String())
	assertAgentIcon(t, f.decode(cleared), nil)
	before, err := f.agents.List(context.Background())
	require.NoError(t, err)
	f.logs.Reset()
	repeated := f.do(http.MethodPut, target, clearBody)
	require.Equal(t, http.StatusOK, repeated.Code, repeated.Body.String())
	assert.Equal(t, f.decode(cleared)["updated_at"], f.decode(repeated)["updated_at"])
	after, err := f.agents.List(context.Background())
	require.NoError(t, err)
	assert.Equal(t, before, after)
	assert.NotContains(t, f.logs.String(), `"event":"agents.agent.updated"`)
}

func TestAgentIconInvalidJSONTypes(t *testing.T) {
	for _, path := range []string{"POST", "ID PUT", "reconcile create", "reconcile update"} {
		for _, invalid := range []string{"1", "true", "[]", "{}"} {
			t.Run(path+"/"+invalid, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, _ := agentIconTarget(t, f, path)
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "must-not-change", ""), `"IcOn_SvG":`+invalid))
				assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				assert.Equal(t, "invalid request body", f.decode(response)["error"])
				after, err := f.agents.List(context.Background())
				require.NoError(t, err)
				assert.Equal(t, before, after, "no creation or mutation on decode errors")
			})
		}
	}
}

func TestAgentIconKeepsStrictMetadata(t *testing.T) {
	for _, path := range []string{"POST", "ID PUT", "reconcile create", "reconcile update"} {
		for _, tc := range metadataRejections() {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, _ := agentIconTarget(t, f, path)
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				definition := agentIconMembers(agentBody(f.permissionSetID, "must-not-change", ""), `"ICON_SVG":null,"icon_svg":`+agentIconJSON(t, agentIconReplacement))
				response := f.do(method, target, tc.body(definition))
				assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				assert.Equal(t, "validation failed", f.decode(response)["error"])
				assert.Equal(t, tc.message, f.decode(response)["message"])
				after, err := f.agents.List(context.Background())
				require.NoError(t, err)
				assert.Equal(t, before, after)
			})
		}
	}
}

func TestAgentIconKeepsLegacyIdentityPresence(t *testing.T) {
	for _, path := range []string{"ID PUT", "reconcile update"} {
		for _, tc := range []struct {
			name, members string
			status        int
			canonical     any
			client        any
		}{
			{name: "uppercase null remains absent", members: `"CANONICAL_ID":null,"CLIENT_ID":null,"EXTERNAL_ID":null`, status: http.StatusOK, canonical: "icon-agent", client: "icon-client"},
			{name: "lowercase canonical null clears", members: `"canonical_id":null`, status: http.StatusOK, client: "icon-client"},
			{name: "lowercase client null", members: `"client_id":null`, status: http.StatusOK, canonical: "icon-agent"},
			{name: "lowercase external null", members: `"external_id":null`, status: http.StatusOK, canonical: "icon-agent", client: "icon-client"},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				definition := agentBody(f.permissionSetID, "", "")
				created := f.do(http.MethodPut, "/api/agents?external_id=icon-registry", agentIconMembers(definition, `"canonical_id":"icon-agent","client_id":"icon-client"`))
				require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
				target := "/api/agents/" + f.decode(created)["id"].(string)
				status := tc.status
				if path == "reconcile update" {
					target = "/api/agents?external_id=icon-registry"
					if tc.name == "lowercase client null" || tc.name == "lowercase external null" {
						status = http.StatusBadRequest
					}
				}
				body := agentIconMembers(definition, tc.members+`,"ICON_SVG":`+agentIconJSON(t, agentIconReplacement))
				response := f.do(http.MethodPut, target, body)
				require.Equal(t, status, response.Code, response.Body.String())
				if status == http.StatusOK {
					value := f.decode(response)
					assert.Equal(t, tc.canonical, value["canonical_id"])
					assert.Equal(t, tc.client, value["client_id"])
					if path == "reconcile update" {
						assert.Equal(t, "icon-registry", value["external_id"])
					}
				}
			})
		}
	}
}

func TestAgentIconPutBodyLimit(t *testing.T) {
	const limit = 1 << 20
	for _, path := range []string{"ID PUT", "reconcile create", "reconcile update"} {
		for _, extra := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/extra=%d", path, extra), func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, status := agentIconTarget(t, f, path)
				definition := agentIconMembers(agentBody(f.permissionSetID, "", ""), `"icon_svg":`+agentIconJSON(t, agentIconReplacement))
				body := definition + strings.Repeat(" ", limit+extra-len(definition))
				require.Len(t, body, limit+extra)
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				response := f.do(method, target, body)
				if extra == 0 {
					require.Equal(t, status, response.Code, response.Body.String())
					assertAgentIcon(t, f.decode(response), agentIconReplacement)
				} else {
					assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
					assert.Equal(t, "invalid request body", f.decode(response)["error"])
					assert.Equal(t, "request body exceeds limit or cannot be read", f.decode(response)["message"])
					after, err := f.agents.List(context.Background())
					require.NoError(t, err)
					assert.Equal(t, before, after)
				}
			})
		}
	}
}

func TestAgentIconMaxEscapedAnnotationsAndIcon(t *testing.T) {
	const prefix = `<svg xmlns="http://www.w3.org/2000/svg">`
	const suffix = `</svg>`
	source := prefix + strings.Repeat(" ", 65536-len(prefix)-len(suffix)) + suffix
	annotation := strings.Repeat("a", 65535)
	escape := func(value string) string {
		var wire strings.Builder
		wire.WriteByte('"')
		for _, char := range value {
			fmt.Fprintf(&wire, `\u%04x`, char)
		}
		wire.WriteByte('"')
		return wire.String()
	}
	require.Len(t, source, 65536)
	for _, path := range []string{"ID PUT", "reconcile create", "reconcile update"} {
		t.Run(path, func(t *testing.T) {
			f := newAgentMetadataFixture(t)
			method, target, status := agentIconTarget(t, f, path)
			definition := agentBody(f.permissionSetID, "", "")
			body := agentIconMembers(definition, `"metadata":{"annotations":{`+escape("k")+`:`+escape(annotation)+`}},"icon_svg":`+escape(source))
			require.Greater(t, len(body), 512*1024)
			require.Less(t, len(body), 1<<20)
			response := f.do(method, target, body)
			require.Equal(t, status, response.Code, response.Body.String())
			assertAgentIcon(t, f.decode(response), source)
			assert.Equal(t, map[string]any{"annotations": map[string]any{"k": annotation}}, f.decode(response)["metadata"])
		})
	}
}
