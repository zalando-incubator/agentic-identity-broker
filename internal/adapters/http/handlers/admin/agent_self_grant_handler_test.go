package admin

import (
	"bytes"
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

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// The double exposes only lifecycle operations, never storage or credential readers.
type selfGrantLifecycleStub struct {
	view             *consent.AgentGrantView
	err              error
	created          bool
	calls            int
	ref              string
	entries          []storage.GrantedPermissionSetEntry
	expiry           *time.Time
	receivedRevision *storage.GrantRevision
}

func (s *selfGrantLifecycleStub) Get(_ context.Context, ref string) (*consent.AgentGrantView, error) {
	s.calls++
	s.ref = ref
	return s.view, s.err
}

func (s *selfGrantLifecycleStub) Replace(_ context.Context, ref string, entries []storage.GrantedPermissionSetEntry, expiry *time.Time, expected *storage.GrantRevision) (*consent.AgentGrantView, bool, error) {
	s.calls++
	s.ref, s.entries, s.expiry, s.receivedRevision = ref, entries, expiry, expected
	return s.view, s.created, s.err
}

func (s *selfGrantLifecycleStub) Delete(_ context.Context, ref string, expected *storage.GrantRevision) error {
	s.calls++
	s.ref, s.receivedRevision = ref, expected
	return s.err
}

var _ agentGrantLifecycle = (*selfGrantLifecycleStub)(nil)
var _ agentGrantLifecycle = (*consent.AgentGrantService)(nil)

type selfGrantSetReferences struct {
	ids   map[string]id.PermissionSetID
	calls int
	err   error
}

func (s *selfGrantSetReferences) ResolveID(_ context.Context, ref string) (id.PermissionSetID, error) {
	s.calls++
	if s.err != nil {
		return id.PermissionSetID{}, s.err
	}
	if value, ok := s.ids[ref]; ok {
		return value, nil
	}
	return id.ParsePermissionSetID(ref)
}

type selfGrantCapabilityReferences struct {
	ids   map[string]id.CapabilityID
	calls int
	err   error
}

func (s *selfGrantCapabilityReferences) ResolveCapabilityID(_ context.Context, ref string) (id.CapabilityID, error) {
	s.calls++
	if s.err != nil {
		return id.CapabilityID{}, s.err
	}
	if value, ok := s.ids[ref]; ok {
		return value, nil
	}
	return id.ParseCapabilityID(ref)
}

type selfGrantHTTPFixture struct {
	service    *selfGrantLifecycleStub
	sets       *selfGrantSetReferences
	caps       *selfGrantCapabilityReferences
	router     chi.Router
	logs       bytes.Buffer
	agent      id.AgentID
	set        id.PermissionSetID
	capability id.CapabilityID
}

func newSelfGrantHTTPFixture() *selfGrantHTTPFixture {
	f := &selfGrantHTTPFixture{agent: id.NewAgentID(), set: id.NewPermissionSetID(), capability: id.NewCapabilityID()}
	grantID := id.NewGrantID()
	f.service = &selfGrantLifecycleStub{view: &consent.AgentGrantView{
		Grant: &storage.UserGrant{ID: grantID, Version: 7, AgentID: f.agent,
			PrincipalKind: id.PrincipalKindAgent, Principal: id.NewPrincipal(f.agent.String()),
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set, GrantedCapabilityIDs: []id.CapabilityID{f.capability}}}},
		Revision: storage.GrantRevision{GrantID: grantID, Version: 7},
	}}
	f.sets = &selfGrantSetReferences{ids: map[string]id.PermissionSetID{"work": f.set}}
	f.caps = &selfGrantCapabilityReferences{ids: map[string]id.CapabilityID{"read": f.capability}}
	h := NewAgentSelfGrantHandler(f.service, slog.New(slog.NewJSONHandler(&f.logs, nil))).WithReferences(f.sets, f.caps)
	f.router = chi.NewRouter()
	f.router.Route("/api/agents/{agent-id}/self-grant", func(r chi.Router) {
		r.Get("/", h.Get)
		r.Put("/", h.Replace)
		r.Delete("/", h.Delete)
	})
	return f
}

func (f *selfGrantHTTPFixture) request(method, ref, body string, headers http.Header, authenticated bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/agents/"+ref+"/self-grant", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for name, values := range headers {
		r.Header[name] = values
	}
	if authenticated {
		r = r.WithContext(principal.WithPrincipal(r.Context(), id.NewPrincipal("operator@example.test")))
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func (f *selfGrantHTTPFixture) put(body string, headers http.Header) *httptest.ResponseRecorder {
	return f.request(http.MethodPut, f.agent.String(), body, headers, true)
}

func TestAgentSelfGrantHandlerStrictBody(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "null": "null", "array": "[]", "string": `"object"`, "number": "1", "boolean": "true",
		"truncated": `{"valid_until":`, "trailing object": `{} {}`, "trailing scalar": `{} true`,
		"unknown member":        `{"credential":"do-not-echo-credential"}`,
		"case variant":          `{"Granted_permission_sets":[]}`,
		"repeated member":       `{"valid_until":null,"valid_until":null}`,
		"repeated nested":       `{"granted_permission_sets":[{"permission_set_id":"work","permission_set_id":"work"}]}`,
		"unknown nested member": `{"granted_permission_sets":[{"permission_set_id":"work","extra":true}]}`,
		"wrong sets type":       `{"granted_permission_sets":{}}`, "null sets": `{"granted_permission_sets":null}`,
		"null entry": `{"granted_permission_sets":[null]}`, "scalar entry": `{"granted_permission_sets":[4]}`,
		"missing set ID": `{"granted_permission_sets":[{}]}`, "null set ID": `{"granted_permission_sets":[{"permission_set_id":null}]}`,
		"wrong set ID type":       `{"granted_permission_sets":[{"permission_set_id":42}]}`,
		"wrong capabilities type": `{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":"read"}]}`,
		"null capabilities":       `{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":null}]}`,
		"null capability":         `{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":[null]}]}`,
		"wrong capability type":   `{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":[5]}]}`,
		"wrong expiry type":       `{"valid_until":17}`, "date only": `{"valid_until":"2027-01-11"}`,
		"invalid expiry": `{"valid_until":"tomorrow"}`, "expiry without zone": `{"valid_until":"2027-01-11T09:00:00"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			w := f.put(body, nil)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
			object := decodeObject(t, w)
			assert.Equal(t, "invalid request body", object["error"])
			assert.NotEmpty(t, object["message"])
			assert.Zero(t, f.service.calls)
			assert.NotContains(t, f.logs.String(), "do-not-echo-credential")
			assert.NotContains(t, w.Body.String(), "do-not-echo-credential")
		})
	}
}

func TestAgentSelfGrantHandlerBodySizeBoundary(t *testing.T) {
	for _, size := range []int{64 << 10, (64 << 10) + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			body := "{" + strings.Repeat(" ", size-2) + "}"
			w := f.put(body, nil)
			if size == 64<<10 {
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Equal(t, 1, f.service.calls)
			} else {
				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				assert.Equal(t, "invalid request body", decodeObject(t, w)["error"])
				assert.Zero(t, f.service.calls)
			}
		})
	}
}

func TestAgentSelfGrantHandlerExpirySyntaxNotClockPolicy(t *testing.T) {
	for _, raw := range []string{"", `,"valid_until":null`, `,"valid_until":"2000-01-01T01:02:03Z"`, `,"valid_until":"2099-01-01T02:02:03.123+01:00"`} {
		t.Run(raw, func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			w := f.put(`{"granted_permission_sets":[]`+raw+`}`, nil)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, 1, f.service.calls, "even a past instant must reach lifecycle validation")
			if raw == "" || strings.Contains(raw, "null") {
				assert.Nil(t, f.service.expiry)
			} else {
				value := strings.TrimSuffix(strings.TrimPrefix(raw, `,"valid_until":"`), `"`)
				expected, err := time.Parse(time.RFC3339Nano, value)
				require.NoError(t, err)
				require.NotNil(t, f.service.expiry)
				assert.True(t, expected.Equal(*f.service.expiry))
			}
		})
	}
}

func TestAgentSelfGrantHandlerResolvesReferencesWithoutDeduplicating(t *testing.T) {
	for _, duplicateSet := range []bool{false, true} {
		t.Run(fmt.Sprint(duplicateSet), func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			entry := storage.GrantedPermissionSetEntry{PermissionSetID: f.set, GrantedCapabilityIDs: []id.CapabilityID{f.capability, f.capability}}
			body := fmt.Sprintf(`{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":["read",%q]}]}`, f.capability)
			want := []storage.GrantedPermissionSetEntry{entry}
			if duplicateSet {
				body = fmt.Sprintf(`{"granted_permission_sets":[{"permission_set_id":"work"},{"permission_set_id":%q}]}`, f.set)
				want = []storage.GrantedPermissionSetEntry{{PermissionSetID: f.set}, {PermissionSetID: f.set}}
			}
			f.service.err = &consent.AgentGrantValidationError{Reason: consent.AgentGrantDuplicateReference, Message: "duplicate grant reference"}
			w := f.put(body, nil)
			assert.Equal(t, 1, f.service.calls, "duplicate rejection belongs to the lifecycle")
			assert.Equal(t, want, f.service.entries)
			assertErrorBody(t, w, http.StatusBadRequest, "validation failed", "duplicate grant reference")
		})
	}
}

func TestAgentSelfGrantHandlerMalformedReferences(t *testing.T) {
	for body, message := range map[string]string{
		`{"granted_permission_sets":[{"permission_set_id":"550e8400-e29b-41d4-a716-Z46655440000"}]}`:                                   "unknown or invalid permission set reference 550e8400-e29b-41d4-a716-Z46655440000",
		`{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":["660e8400-e29b-41d4-a716-Z46655440000"]}]}`: "unknown or invalid capability reference 660e8400-e29b-41d4-a716-Z46655440000",
	} {
		t.Run(body, func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			w := f.put(body, nil)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			assert.Zero(t, f.service.calls)
			assert.Equal(t, message, decodeObject(t, w)["message"])
		})
	}
}

func TestAgentSelfGrantHandlerRequiresOperator(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			w := f.request(method, "malformed-agent", `not JSON`, http.Header{"If-Match": {"bad"}}, false)
			assertErrorBody(t, w, http.StatusUnauthorized, "unauthorized", "authentication required")
			assert.Zero(t, f.service.calls)
			assert.Zero(t, f.sets.calls)
			assert.Zero(t, f.caps.calls)
		})
	}
}

func TestAgentSelfGrantHandlerETagFormat(t *testing.T) {
	grantID, err := id.ParseGrantID("770e8400-e29b-41d4-a716-446655440001")
	require.NoError(t, err)
	f := newSelfGrantHTTPFixture()
	f.service.view.Grant.ID = grantID
	f.service.view.Revision = storage.GrantRevision{GrantID: grantID, Version: 7}
	response := f.request(http.MethodGet, "agent-canonical", "", nil, true)
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, `"770e8400-e29b-41d4-a716-446655440001:7"`, response.Header().Get("ETag"))
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		w := f.request(method, "agent-canonical", `{}`, http.Header{"If-Match": {response.Header().Get("ETag")}}, true)
		assert.Less(t, w.Code, http.StatusBadRequest)
		require.NotNil(t, f.service.receivedRevision)
		assert.Equal(t, f.service.view.Revision, *f.service.receivedRevision)
	}
}

func TestAgentSelfGrantHandlerIfMatchSyntax(t *testing.T) {
	f := newSelfGrantHTTPFixture()
	tag := agentGrantETag(f.service.view.Revision)
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, values := range [][]string{{"W/" + tag}, {"*"}, {"7"}, {`"7"`}, {`"not-a-uuid:1"`}, {`"` + id.NewGrantID().String() + `:0"`}, {`"` + id.NewGrantID().String() + `:-1"`}, {`"` + id.NewGrantID().String() + `:9223372036854775808"`}, {tag + ", " + tag}, {tag, tag}} {
			t.Run(method+strings.Join(values, "/"), func(t *testing.T) {
				f := newSelfGrantHTTPFixture()
				w := f.request(method, f.agent.String(), `{}`, http.Header{"If-Match": values}, true)
				assertErrorBody(t, w, http.StatusBadRequest, "invalid If-Match", "If-Match must be one strong ETag")
				assert.Zero(t, f.service.calls)
			})
		}
	}
}

func TestAgentSelfGrantHandlerStrongAndStaleIfMatchDelegated(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, state := range []string{"absent", "current", "stale version", "old incarnation", "no saved grant"} {
			t.Run(method+"/"+state, func(t *testing.T) {
				f := newSelfGrantHTTPFixture()
				wantRevision := &storage.GrantRevision{GrantID: f.service.view.Grant.ID, Version: 7}
				headers := http.Header{}
				switch state {
				case "absent":
					wantRevision = nil
				case "stale version":
					wantRevision.Version--
				case "old incarnation":
					wantRevision.GrantID = id.NewGrantID()
				case "no saved grant":
					f.service.view = nil
				}
				if wantRevision != nil {
					headers.Set("If-Match", fmt.Sprintf(`"%s:%d"`, wantRevision.GrantID, wantRevision.Version))
				}
				stale := state != "absent" && state != "current"
				if stale {
					f.service.err = fmt.Errorf("wrapped: %w", ports.ErrAgentGrantVersionMismatch)
				}
				w := f.request(method, f.agent.String(), `{}`, headers, true)
				assert.Equal(t, 1, f.service.calls)
				assert.Equal(t, wantRevision, f.service.receivedRevision)
				if stale {
					assertErrorBody(t, w, http.StatusPreconditionFailed, "precondition failed", "self-grant version does not match")
				} else if method == http.MethodDelete {
					assert.Equal(t, http.StatusNoContent, w.Code)
					assert.Empty(t, w.Body.String())
				} else {
					assert.Equal(t, http.StatusOK, w.Code, w.Body.String())
				}
			})
		}
	}
}

func TestAgentSelfGrantHandlerServiceErrorEnvelopes(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		for _, tc := range []struct {
			name          string
			err           error
			status        int
			code, message string
		}{
			{"unknown agent", consent.ErrAgentNotFound, 404, "not found", "agent not found"},
			{"no grant", consent.ErrGrantNotFound, 404, "not found", "agent has no self-grant"},
			{"dependency", errors.New("dependency credential=do-not-disclose credential_summary=private-summary"), 500, "internal server error", ""},
			{"storage timeout", storage.NewStorageError("read", storage.ErrorKindTimeout, errors.New("credential=do-not-disclose"), "private dependency detail"), 500, "internal server error", ""},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				f := newSelfGrantHTTPFixture()
				f.service.err = fmt.Errorf("private dependency detail: %w", tc.err)
				w := f.request(method, "unknown-agent", `{}`, nil, true)
				assert.Equal(t, 1, f.service.calls, "unknown-agent decisions belong to lifecycle")
				assert.Equal(t, "unknown-agent", f.service.ref)
				assertErrorBody(t, w, tc.status, tc.code, tc.message)
				for _, forbidden := range []string{"do-not-disclose", "private dependency detail", "credential_summary"} {
					assert.NotContains(t, w.Body.String(), forbidden)
					assert.NotContains(t, f.logs.String(), forbidden)
				}
				if tc.status != http.StatusInternalServerError {
					assert.Empty(t, f.logs.String())
					return
				}
				lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
				require.Len(t, lines, 1, "one failure diagnostic and no mutation audit")
				var record map[string]any
				require.NoError(t, json.Unmarshal([]byte(lines[0]), &record))
				keys := make([]string, 0, len(record))
				for key := range record {
					keys = append(keys, key)
				}
				assert.ElementsMatch(t, []string{"time", "level", "msg", "error_kind"}, keys)
				assert.Equal(t, "ERROR", record["level"])
				kind := storage.ErrorKindUnknown
				if tc.name == "storage timeout" {
					kind = storage.ErrorKindTimeout
				}
				assert.Equal(t, string(kind), record["error_kind"])
			})
		}
	}
}

func TestAgentSelfGrantHandlerTypedValidationDiagnostics(t *testing.T) {
	serviceID := id.NewServiceID().String()
	for _, tc := range []struct {
		reason  consent.AgentGrantRejectionReason
		message string
	}{
		{consent.AgentGrantUndeclaredPermissionSet, "permission set 770e8400-e29b-41d4-a716-446655440003 is not declared by the agent"},
		{consent.AgentGrantIneligibleCapability, "capability 660e8400-e29b-41d4-a716-446655440009 is not effective for the agent in permission set 770e8400-e29b-41d4-a716-446655440002"},
		{consent.AgentGrantDuplicateReference, "duplicate grant reference"},
		{consent.AgentGrantUnknownReference, "unknown grant reference"},
		{consent.AgentGrantEmptyPermissionSet, "select at least one capability for permission set 770e8400-e29b-41d4-a716-446655440001"},
		{consent.AgentGrantMissingAccountLink, "mandatory capability requires an account link for service " + serviceID},
		{consent.AgentGrantUnsupportedAccountKind, "linked service account for service " + serviceID + " has an unsupported kind"},
		{consent.AgentGrantCeilingExceeded, "granted scopes exceed account ceiling for service " + serviceID},
		{consent.AgentGrantInvalidExpiry, "valid_until must be in the future"},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			before := f.service.view.Grant.Copy()
			f.service.err = &consent.AgentGrantWriteError{AgentID: f.agent, Err: fmt.Errorf("unknown-kind-secret raw dependency credential=do-not-disclose: %w", &consent.AgentGrantValidationError{Reason: tc.reason, Message: tc.message})}
			w := f.request(http.MethodPut, "agent-canonical", `{"valid_until":"2000-01-01T00:00:00Z"}`, http.Header{"If-Match": {fmt.Sprintf(`"%s:1"`, id.NewGrantID())}}, true)
			assert.Equal(t, 1, f.service.calls, "expiry, selection and precondition precedence are lifecycle decisions")
			assertErrorBody(t, w, http.StatusBadRequest, "validation failed", tc.message)
			assert.Equal(t, before, f.service.view.Grant)
			lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
			require.Len(t, lines, 1, "one closed diagnostic, no mutation audit")
			var record map[string]any
			require.NoError(t, json.Unmarshal([]byte(lines[0]), &record))
			keys := make([]string, 0, len(record))
			for key := range record {
				keys = append(keys, key)
			}
			assert.ElementsMatch(t, []string{"time", "level", "msg", "agent_id", "reason"}, keys)
			assert.Equal(t, "WARN", record["level"])
			assert.Equal(t, "agent grant write rejected", record["msg"])
			assert.Equal(t, f.agent.String(), record["agent_id"])
			assert.Equal(t, string(tc.reason), record["reason"])
			for _, forbidden := range []string{"unknown-kind-secret", "raw dependency", "do-not-disclose", "credential_summary"} {
				assert.NotContains(t, w.Body.String(), forbidden)
				assert.NotContains(t, f.logs.String(), forbidden)
			}
		})
	}
}

func TestAgentSelfGrantHandlerSavedUUIDRepresentationAndReplay(t *testing.T) {
	f := newSelfGrantHTTPFixture()
	secondSet, secondCapability := id.NewPermissionSetID(), id.NewCapabilityID()
	f.service.view.Grant.GrantedPermissionSets[0].GrantedCapabilityIDs = []id.CapabilityID{secondCapability, f.capability}
	f.service.view.Grant.GrantedPermissionSets = append(f.service.view.Grant.GrantedPermissionSets,
		storage.GrantedPermissionSetEntry{PermissionSetID: secondSet, GrantedCapabilityIDs: []id.CapabilityID{f.capability}})
	saved := f.service.view.Grant.Copy()
	baseline := f.request(http.MethodGet, "agent-canonical", "", nil, true)
	require.Equal(t, http.StatusOK, baseline.Code, baseline.Body.String())
	expectedBody, err := json.Marshal(struct {
		Entries []storage.GrantedPermissionSetEntry `json:"granted_permission_sets"`
	}{saved.GrantedPermissionSets})
	require.NoError(t, err)
	assert.JSONEq(t, string(expectedBody), baseline.Body.String())
	for _, phase := range []string{"initial", "permission set renamed", "declarations and capability entries reordered"} {
		t.Run(phase, func(t *testing.T) {
			if phase == "permission set renamed" {
				delete(f.sets.ids, "work")
				f.sets.ids["renamed"] = f.set
			}
			// Current-definition readers must not be used to present saved selections.
			if phase == "declarations and capability entries reordered" {
				f.sets.ids["renamed"] = secondSet
				f.caps.ids["read"] = secondCapability
			}
			for _, prefer := range []string{"", "reference-id=canonical"} {
				headers := http.Header{"Prefer": {prefer}}
				for _, method := range []string{http.MethodGet, http.MethodPut} {
					before := f.service.calls
					w := f.request(method, "agent-canonical", baseline.Body.String(), headers, true)
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					assert.Equal(t, before+1, f.service.calls)
					assert.Equal(t, baseline.Body.Bytes(), w.Body.Bytes())
					assert.Equal(t, agentGrantETag(f.service.view.Revision), w.Header().Get("ETag"))
					assert.Empty(t, w.Header().Get("Preference-Applied"))
					assert.NotContains(t, strings.ToLower(w.Header().Get("Vary")), "prefer")
					assert.Empty(t, w.Header().Get("Location"))
					if method == http.MethodPut {
						assert.Equal(t, saved.GrantedPermissionSets, f.service.entries)
					}
				}
			}
		})
	}
}

func TestAgentSelfGrantHandlerReferenceResolutionFailures(t *testing.T) {
	for _, target := range []string{"permission set", "capability"} {
		for _, missing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/missing=%t", target, missing), func(t *testing.T) {
				f := newSelfGrantHTTPFixture()
				failure := errors.New("private dependency credential=do-not-disclose")
				if missing {
					failure = storage.NewStorageError("resolve reference", storage.ErrorKindNotFound, nil, "not found")
				}
				if target == "permission set" {
					f.sets.err = failure
				} else {
					f.caps.err = failure
				}
				w := f.put(`{"granted_permission_sets":[{"permission_set_id":"work","granted_capability_ids":["read"]}]}`, nil)
				status := http.StatusInternalServerError
				if missing {
					status = http.StatusBadRequest
				}
				require.Equal(t, status, w.Code, w.Body.String())
				assert.Zero(t, f.service.calls)
				object := decodeObject(t, w)
				assert.NotEmpty(t, object["error"])
				if missing {
					reference := "work"
					if target == "capability" {
						reference = "read"
					}
					assert.Equal(t, "unknown or invalid "+target+" reference "+reference, object["message"])
				}
				assert.NotContains(t, w.Body.String(), "do-not-disclose")
			})
		}
	}
}

func TestAgentSelfGrantHandlerEmptyCapabilitySelectionDelegated(t *testing.T) {
	for _, suffix := range []string{"", `,"granted_capability_ids":[]`} {
		t.Run(suffix, func(t *testing.T) {
			f := newSelfGrantHTTPFixture()
			w := f.put(`{"granted_permission_sets":[{"permission_set_id":"work"`+suffix+`}]}`, nil)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			require.Equal(t, 1, f.service.calls)
			require.Len(t, f.service.entries, 1)
			assert.Equal(t, f.set, f.service.entries[0].PermissionSetID)
			assert.Empty(t, f.service.entries[0].GrantedCapabilityIDs, "only the lifecycle adds mandatory capabilities")
		})
	}
}

func TestAgentSelfGrantHandlerVersionMismatchDiagnostic(t *testing.T) {
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, spelling := range []string{"canonical", "uppercase UUID"} {
			t.Run(method+"/"+spelling, func(t *testing.T) {
				f := newSelfGrantHTTPFixture()
				f.service.err = &consent.AgentGrantWriteError{AgentID: f.agent, Err: ports.ErrAgentGrantVersionMismatch}
				ref := "agent-canonical"
				if spelling == "uppercase UUID" {
					ref = strings.ToUpper(f.agent.String())
				}
				w := f.request(method, ref, `{}`, nil, true)
				assertErrorBody(t, w, http.StatusPreconditionFailed, "precondition failed", "self-grant version does not match")
				lines := strings.Split(strings.TrimSpace(f.logs.String()), "\n")
				require.Len(t, lines, 1)
				var record map[string]any
				require.NoError(t, json.Unmarshal([]byte(lines[0]), &record))
				delete(record, "time")
				assert.Equal(t, map[string]any{"level": "WARN", "msg": "agent grant write rejected", "agent_id": f.agent.String(), "reason": "version_mismatch"}, record)
			})
		}
	}
}

func TestAgentSelfGrantHandlerUnresolvedReferenceDiagnostic(t *testing.T) {
	f := newSelfGrantHTTPFixture()
	f.sets.err = ports.ErrNotFound
	w := f.request(http.MethodPut, "unresolved-agent", `{"granted_permission_sets":[{"permission_set_id":"unknown-set"}]}`, nil, true)
	assertErrorBody(t, w, http.StatusBadRequest, "validation failed", "unknown or invalid permission set reference unknown-set")
	assert.Zero(t, f.service.calls)
	var record map[string]any
	require.NoError(t, json.Unmarshal(f.logs.Bytes(), &record))
	assert.NotContains(t, record, "agent_id", "no target has been resolved by the lifecycle service")
	assert.NotContains(t, f.logs.String(), "unresolved-agent")
	assert.Equal(t, string(consent.AgentGrantUnknownReference), record["reason"])
}

func TestAgentSelfGrantHandlerUUIDResolutionOutage(t *testing.T) {
	f := newSelfGrantHTTPFixture()
	f.sets.err = errors.New("private dependency detail")
	w := f.put(fmt.Sprintf(`{"granted_permission_sets":[{"permission_set_id":%q}]}`, f.set), nil)
	assertErrorBody(t, w, http.StatusInternalServerError, "internal server error", "")
	assert.Zero(t, f.service.calls)
	assert.NotContains(t, f.logs.String(), "private dependency detail")
}

func TestAgentSelfGrantHandlerExpiryRepresentationIsStable(t *testing.T) {
	f := newSelfGrantHTTPFixture()
	expiry := time.Date(2099, 1, 11, 10, 1, 0, 123, time.FixedZone("offset", 3600))
	f.service.view.Grant.ValidUntil = &expiry
	first := f.request(http.MethodGet, f.agent.String(), "", nil, true)
	expiry = expiry.UTC()
	second := f.request(http.MethodGet, f.agent.String(), "", nil, true)
	require.Equal(t, http.StatusOK, first.Code)
	require.Equal(t, http.StatusOK, second.Code)
	assert.Equal(t, first.Header().Get("ETag"), second.Header().Get("ETag"))
	assert.Equal(t, first.Body.String(), second.Body.String(), "saved instants have one representation regardless of database timezone")
}

func TestAgentSelfGrantHandlerCreatedLocationAndExpiry(t *testing.T) {
	f := newSelfGrantHTTPFixture()
	f.service.created = true
	expiry := time.Date(2099, 1, 11, 9, 1, 0, 0, time.UTC)
	f.service.view.Grant.ValidUntil = &expiry
	w := f.request(http.MethodPut, "agent-canonical", `{}`, http.Header{"Prefer": {"reference-id=canonical"}}, true)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	assert.Equal(t, "/api/agents/"+f.agent.String()+"/self-grant", w.Header().Get("Location"))
	assert.Equal(t, agentGrantETag(f.service.view.Revision), w.Header().Get("ETag"))
	assert.Equal(t, expiry.Format(time.RFC3339), decodeObject(t, w)["valid_until"])
	assert.Empty(t, w.Header().Get("Preference-Applied"))
	assert.NotContains(t, strings.ToLower(w.Header().Get("Vary")), "prefer")
}
