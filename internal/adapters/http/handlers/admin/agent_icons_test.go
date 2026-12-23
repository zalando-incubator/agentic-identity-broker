package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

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
		for _, invalid := range []string{"1", "true", "false", "[]", "{}", `["ICON_SENTINEL"]`, `{"source":"ICON_SENTINEL"}`} {
			t.Run(path+"/"+invalid, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, _ := agentIconTarget(t, f, path)
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				f.logs.Reset()
				response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "must-not-change", ""), `"IcOn_SvG":`+invalid))
				assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				assert.Equal(t, "invalid request body", f.decode(response)["error"])
				assert.NotContains(t, response.Body.String(), "ICON_SENTINEL")
				assert.NotContains(t, f.logs.String(), "ICON_SENTINEL")
				after, err := f.agents.List(context.Background())
				require.NoError(t, err)
				assert.Equal(t, before, after, "no creation or mutation on decode errors")
			})
		}
	}
}

func TestAgentWriteDecodeErrorsNamePublicMembersOnly(t *testing.T) {
	cases := []struct{ name, members, message string }{
		{"top-level member", `"display_name":5`, "display_name has an invalid JSON type"},
		{"nested member", `"permission_sets":[{"permission_set_id":5}]`, "permission_set_id has an invalid JSON type"},
		{"icon", `"icon_svg":5`, "icon_svg has an invalid JSON type"},
	}
	for _, path := range []string{"POST", "ID PUT"} {
		for _, tc := range cases {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, _ := agentIconTarget(t, f, path)
				f.logs.Reset()
				response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "decode-error", ""), tc.members))
				require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				body := f.decode(response)
				assert.Equal(t, "invalid request body", body["error"])
				assert.Equal(t, tc.message, body["message"])
				for _, internal := range []string{"requestFields", "plain", "Go struct", "AgentRequest", "PermissionSetRequest"} {
					assert.NotContains(t, response.Body.String(), internal)
					assert.NotContains(t, f.logs.String(), internal)
				}
			})
		}
		t.Run(path+"/non-object body", func(t *testing.T) {
			f := newAgentMetadataFixture(t)
			method, target, _ := agentIconTarget(t, f, path)
			response := f.do(method, target, `["display_name"]`)
			require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			assert.Equal(t, "request body must be a JSON object", f.decode(response)["message"])
			assert.NotContains(t, response.Body.String(), "struct")
		})
		t.Run(path+"/null body", func(t *testing.T) {
			f := newAgentMetadataFixture(t)
			method, target, _ := agentIconTarget(t, f, path)
			response := f.do(method, target, `null`)
			require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
			assert.Equal(t, "validation failed", f.decode(response)["error"])
			assert.Equal(t, "at least one permission set entry is required", f.decode(response)["message"])
		})
	}
}

func TestAgentIconWireUTF8AndSurrogates(t *testing.T) {
	const (
		svgPrefix = `<svg xmlns=\"http://www.w3.org/2000/svg\"><text>ICON_SENTINEL `
		svgSuffix = `</text></svg>`
	)
	rejected := []struct{ name, members string }{
		{"unpaired high surrogate", `"icon_svg":"` + svgPrefix + `\ud800` + svgSuffix + `"`},
		{"unpaired low surrogate", `"icon_svg":"` + svgPrefix + `\udc00` + svgSuffix + `"`},
		{"case variant unpaired surrogate", `"ICON_SVG":"` + svgPrefix + `\ud800` + svgSuffix + `"`},
		{"raw invalid UTF-8 byte", "\"icon_svg\":\"" + svgPrefix + "\xff" + svgSuffix + "\""},
		{"duplicate valid then invalid", `"icon_svg":` + agentIconJSON(t, agentIconReplacement) + `,"ICON_SVG":"` + svgPrefix + `\ud800` + svgSuffix + `"`},
	}
	for _, path := range []string{"POST", "ID PUT", "reconcile create", "reconcile update"} {
		for _, tc := range rejected {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, _ := agentIconTarget(t, f, path)
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				f.logs.Reset()
				response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "must-not-change", ""), tc.members))
				require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				body := f.decode(response)
				assert.Equal(t, "validation failed", body["error"])
				assert.Equal(t, "icon_svg must contain 1 to 65536 UTF-8 bytes", body["message"])
				assert.NotContains(t, response.Body.String(), "ICON_SENTINEL")
				assert.NotContains(t, f.logs.String(), "ICON_SENTINEL")
				after, err := f.agents.List(context.Background())
				require.NoError(t, err)
				assert.Equal(t, before, after, "malformed wire UTF-8 must not create or mutate an Agent")
			})
		}
		t.Run(path+"/valid surrogate pair accepted", func(t *testing.T) {
			f := newAgentMetadataFixture(t)
			method, target, status := agentIconTarget(t, f, path)
			want := `<svg xmlns="http://www.w3.org/2000/svg"><text>😀</text></svg>`
			response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "", ""), `"icon_svg":"<svg xmlns=\"http://www.w3.org/2000/svg\"><text>\ud83d\ude00</text></svg>"`))
			require.Equal(t, status, response.Code, response.Body.String())
			assertAgentIcon(t, f.decode(response), want)
		})
		t.Run(path+"/duplicate invalid then valid accepted", func(t *testing.T) {
			f := newAgentMetadataFixture(t)
			method, target, status := agentIconTarget(t, f, path)
			members := `"icon_svg":"` + svgPrefix + `\ud800` + svgSuffix + `","ICON_SVG":` + agentIconJSON(t, agentIconReplacement)
			response := f.do(method, target, agentIconMembers(agentBody(f.permissionSetID, "", ""), members))
			require.Equal(t, status, response.Code, response.Body.String())
			assertAgentIcon(t, f.decode(response), agentIconReplacement)
		})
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

func invalidAgentIcons() []struct{ name, source, message string } {
	const root = `<svg xmlns="http://www.w3.org/2000/svg"`
	const size = "icon_svg must contain 1 to 65536 UTF-8 bytes"
	const document = "icon_svg must be a well-formed SVG document"
	const content = "icon_svg contains prohibited content"
	return []struct{ name, source, message string }{
		{"empty", "", size}, {"whitespace", " \n\t", document},
		{"oversized ASCII", root + ">" + strings.Repeat("x", 65536) + "</svg>", size},
		{"oversized multibyte", root + ">" + strings.Repeat("星", 22000) + "</svg>", size},
		{"URL", "https://example.invalid/ICON_SENTINEL.svg", document},
		{"path", "/icons/ICON_SENTINEL.svg", document},
		{"data URI", "data:image/svg+xml,ICON_SENTINEL", document},
		{"missing namespace", "<svg/>", document},
		{"wrong namespace", `<svg xmlns="urn:wrong"/>`, document},
		{"wrong root", `<g xmlns="http://www.w3.org/2000/svg"/>`, document},
		{"malformed XML", root + "><g></svg>", document},
		{"two roots", root + "/>" + root + "/>", document},
		{"trailing text", root + "/>ICON_SENTINEL", document},
		{"unknown entity", root + "><text>&unknown;</text></svg>", document},
		{"NUL comment", root + "><!--\x00--></svg>", document},
		{"duplicate attributes", root + ` width="8" width="9"/>`, document},
		{"undeclared prefix", root + "><missing:g/></svg>", document},
		{"script", root + "><script>ICON_SENTINEL</script></svg>", content},
		{"foreign script", root + ` xmlns:x="urn:foreign"><x:ScRiPt/></svg>`, content},
		{"hyperlink", root + `><a href="#ICON_SENTINEL"/></svg>`, content},
		{"foreign object", root + "><FOREIGNobject/></svg>", content},
		{"event", root + ` onload="ICON_SENTINEL"/>`, content},
		{"namespaced event", root + ` xmlns:x="urn:foreign"><g x:ONLOAD="ICON_SENTINEL"/></svg>`, content},
		{"script URL", root + `><image href="javascript:ICON_SENTINEL"/></svg>`, content},
		{"encoded script URL", root + `><image href="&#x6a;AvA&#x09;sCrIpT&#x3a;ICON_SENTINEL"/></svg>`, content},
		{"vbscript", root + `><image href=" &#x0a;VbScRiPt :ICON_SENTINEL"/></svg>`, content},
		{"internal subset", "<!DOCTYPE svg []>" + root + "/>", content},
		{"entity declaration", `<!DOCTYPE svg [<!ENTITY art "ICON_SENTINEL">]>` + root + "/>", content},
		{"external entity", `<!DOCTYPE svg [<!ENTITY art SYSTEM "https://example.invalid/ICON_SENTINEL">]>` + root + "/>", content},
		{"duplicate doctype", "<!DOCTYPE svg><!DOCTYPE svg>" + root + "/>", content},
		{"doctype inside", root + "><!DOCTYPE svg></svg>", content},
		{"doctype after", root + "/><!DOCTYPE svg>", content},
		{"wrong doctype", "<!DOCTYPE html>" + root + "/>", content},
		{"invalid doctype tail", "<!DOCTYPE svg garbage>" + root + "/>", content},
		{"invalid system doctype", "<!DOCTYPE svg SYSTEM>" + root + "/>", content},
		{"invalid public doctype", `<!DOCTYPE svg PUBLIC "identifier">` + root + "/>", content},
		{"processing instruction", `<?xml-stylesheet href="ICON_SENTINEL"?>` + root + "/>", content},
		{"nonUTF8 declaration", `<?xml version="1.0" encoding="ISO-8859-1"?>` + root + "/>", document},
	}
}

func TestAgentIconInvalidStringsLeaveEntireStateUnchanged(t *testing.T) {
	for _, path := range []string{"POST", "ID PUT", "reconcile create", "reconcile update"} {
		for _, tc := range invalidAgentIcons() {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, _ := agentIconTarget(t, f, path)
				before, err := f.agents.List(context.Background())
				require.NoError(t, err)
				f.logs.Reset()
				body := agentIconMembers(agentBody(f.permissionSetID, "must-not-change", `{"labels":{"changed":"yes"},"annotations":{"changed":"yes"}}`), `"icon_svg":`+agentIconJSON(t, tc.source))
				response := f.do(method, target, body)
				require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
				assert.Equal(t, map[string]any{"error": "validation failed", "message": tc.message}, f.decode(response))
				assert.NotContains(t, response.Body.String(), "ICON_SENTINEL")
				assert.NotContains(t, f.logs.String(), "ICON_SENTINEL")
				assert.NotContains(t, f.logs.String(), "agents.agent.created")
				assert.NotContains(t, f.logs.String(), "agents.agent.updated")
				after, err := f.agents.List(context.Background())
				require.NoError(t, err)
				assert.Equal(t, before, after, "no new Agent or change to any persisted field")
			})
		}
	}
}

func TestAgentIconAdminWriteSignalsExcludeSource(t *testing.T) {
	ctx := context.Background()
	spans := tracetest.NewSpanRecorder()
	traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	oldTraces, oldMeters := otel.GetTracerProvider(), otel.GetMeterProvider()
	otel.SetTracerProvider(traces)
	otel.SetMeterProvider(meters)
	t.Cleanup(func() {
		otel.SetTracerProvider(oldTraces)
		otel.SetMeterProvider(oldMeters)
		require.NoError(t, traces.Shutdown(ctx))
		require.NoError(t, meters.Shutdown(ctx))
	})
	ctx, parent := traces.Tracer("agent-icon-safety-test").Start(ctx, "admin_agent_icon_write_test")
	for _, path := range []string{"POST", "ID PUT", "reconcile create", "reconcile update"} {
		for _, invalid := range []bool{false, true} {
			t.Run(path+map[bool]string{false: "/accepted", true: "/rejected"}[invalid], func(t *testing.T) {
				f := newAgentMetadataFixture(t)
				method, target, status := agentIconTarget(t, f, path)
				f.logs.Reset()
				source := agentIconOriginal + "\n"
				if invalid {
					source = `<svg xmlns="http://www.w3.org/2000/svg"><script>ICON_SENTINEL</script></svg>`
					status = http.StatusBadRequest
				}
				body := agentIconMembers(agentBody(f.permissionSetID, "", ""), `"icon_svg":`+agentIconJSON(t, source))
				write := func() *httptest.ResponseRecorder {
					response := httptest.NewRecorder()
					request := httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(ctx)
					f.router.ServeHTTP(response, request)
					return response
				}
				response := write()
				require.Equal(t, status, response.Code, response.Body.String())
				assert.NotContains(t, f.logs.String(), "ICON_SENTINEL")
				if invalid {
					assert.NotContains(t, response.Body.String(), "ICON_SENTINEL")
					assert.NotContains(t, f.logs.String(), "agents.agent.created")
					assert.NotContains(t, f.logs.String(), "agents.agent.updated")
				} else {
					assert.Contains(t, f.logs.String(), `"event":"agents.agent.`)
					if path == "reconcile create" || path == "reconcile update" {
						f.logs.Reset()
						replay := write()
						require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
						assert.Empty(t, f.logs.String(), "no-op reconciliation must not log artwork or a mutation")
					}
				}
			})
		}
	}
	parent.End()
	spanData, err := json.Marshal(tracetest.SpanStubsFromReadOnlySpans(spans.Ended()))
	require.NoError(t, err)
	assert.NotContains(t, string(spanData), "ICON_SENTINEL", "span names, attributes, events and status cannot contain source")
	var metrics metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(ctx, &metrics))
	metricData, err := json.Marshal(metrics)
	require.NoError(t, err)
	assert.NotContains(t, string(metricData), "ICON_SENTINEL", "metric attributes cannot contain source")
}
