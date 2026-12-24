package grantcontext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

const (
	testSubject   = "subject-token-marker"
	testAssertion = "assertion-marker"
	testResource  = "https://api.example.com/repos"
)

type staticAssertion struct {
	value string
	err   error
}

func (s staticAssertion) ClientAssertion() (string, error) { return s.value, s.err }

const permitContextJSON = `{
	"subject": {"id": "alice@example.com"},
	"agent": {"id": "550e8400-e29b-41d4-a716-446655440000", "canonical_id": "data-assistant", "extra": 1},
	"resource": {"service_id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api",
		"resource_uri": "https://api.example.com/repos", "scopes": ["read:repo"]},
	"grant": {"id": "990e8400-e29b-41d4-a716-446655440020", "updated_at": "2026-10-26T09:59:00Z", "valid_until": "2026-10-26T10:30:00Z"},
	"permission_sets": [{"id": "770e8400-e29b-41d4-a716-446655440001", "canonical_id": "repo-reader",
		"services": [{"id": "880e8400-e29b-41d4-a716-446655440010", "canonical_id": "repo-api", "scopes": ["read:repo"], "unknown": true}]}],
	"granted_capabilities": [
		{"id": "9a7e0000-0000-4000-8000-000000000002", "canonical_id": "repo-browse", "unknown": true},
		{"id": "9a7e0000-0000-4000-8000-000000000001", "canonical_id": "repo-read"}],
	"unknown_member": {"secret": "do-not-copy"}
}`

type brokerStub struct {
	status       int
	cacheControl []string
	body         string
	delay        time.Duration
	beforeReply  func()
	requests     atomic.Int32
	lastBody     atomic.Value
	lastAuth     atomic.Value
}

func (b *brokerStub) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.requests.Add(1)
		raw, _ := io.ReadAll(r.Body)
		b.lastBody.Store(string(raw))
		b.lastAuth.Store(r.Header.Get("Authorization"))
		if b.delay > 0 {
			time.Sleep(b.delay)
		}
		if b.beforeReply != nil {
			b.beforeReply()
		}
		for _, value := range b.cacheControl {
			w.Header().Add("Cache-Control", value)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(b.status)
		_, _ = w.Write([]byte(b.body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newTestClient(t *testing.T, srv *httptest.Server, maxStaleness time.Duration) *Client {
	t.Helper()
	endpoint, err := url.Parse(srv.URL + "/access/v1/evaluation")
	require.NoError(t, err)
	client, err := NewClient(srv.Client(), &Metadata{PolicyDecisionPoint: srv.URL, AccessEvaluationEndpoint: endpoint},
		staticAssertion{value: testAssertion}, maxStaleness)
	require.NoError(t, err)
	return client
}

func permitStub(cacheControl ...string) *brokerStub {
	return &brokerStub{status: http.StatusOK, cacheControl: cacheControl, body: `{"decision": true, "context": ` + permitContextJSON + `}`}
}

func TestClient_PermitSendsExactRequestAndDecodesTypedContext(t *testing.T) {
	evidence.ForTest(t, "delegation-lookup.resolver.request")
	t.Parallel()
	broker := permitStub("private, max-age=15")
	client := newTestClient(t, broker.server(t), time.Minute)
	start := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	client.now = func() time.Time { return start }

	result, err := client.Evaluate(context.Background(), testSubject, testResource)

	require.NoError(t, err)
	assert.JSONEq(t, `{"subject":{"type":"urn:ietf:params:oauth:token-type:jwt","id":"`+testSubject+`"},
		"action":{"name":"urn:ietf:params:oauth:grant-type:token-exchange"},
		"resource":{"type":"protected_resource","id":"`+testResource+`"}}`, broker.lastBody.Load().(string))
	assert.Equal(t, "Bearer "+testAssertion, broker.lastAuth.Load())
	assert.Equal(t, start.Add(15*time.Second), result.Deadline)
	assert.Equal(t, Context{
		Principal: "alice@example.com",
		Agent:     EntityRef{ID: "550e8400-e29b-41d4-a716-446655440000", CanonicalID: "data-assistant"},
		Resource: Resource{ServiceID: "880e8400-e29b-41d4-a716-446655440010", CanonicalID: "repo-api",
			ResourceURI: "https://api.example.com/repos", Scopes: []string{"read:repo"}},
		Grant: Grant{ID: "990e8400-e29b-41d4-a716-446655440020", UpdatedAt: "2026-10-26T09:59:00Z", ValidUntil: "2026-10-26T10:30:00Z"},
		PermissionSets: []PermissionSet{{ID: "770e8400-e29b-41d4-a716-446655440001", CanonicalID: "repo-reader",
			Services: []Service{{ID: "880e8400-e29b-41d4-a716-446655440010", CanonicalID: "repo-api", Scopes: []string{"read:repo"}}}}},
		GrantedCapabilities: []EntityRef{
			{ID: "9a7e0000-0000-4000-8000-000000000002", CanonicalID: "repo-browse"},
			{ID: "9a7e0000-0000-4000-8000-000000000001", CanonicalID: "repo-read"},
		},
	}, result.Context)
}

func TestClient_DeadlineUsesClockReadBeforeSendAndMaxStaleness(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		maxAge       string
		maxStaleness time.Duration
		want         time.Duration
	}{
		{"max-age below staleness", "max-age=15", time.Minute, 15 * time.Second},
		{"staleness below max-age", "max-age=60", 2 * time.Second, 2 * time.Second},
		{"max-age above broker cap is still bounded by staleness", "max-age=3600", time.Minute, time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			broker := permitStub("private, " + tt.maxAge)
			start := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
			var elapsed atomic.Int64
			// The broker advances the clock before it replies, so a read after the response sees a later time.
			broker.beforeReply = func() { elapsed.Add(int64(time.Hour)) }
			client := newTestClient(t, broker.server(t), tt.maxStaleness)
			var reads atomic.Int32
			client.now = func() time.Time {
				reads.Add(1)
				return start.Add(time.Duration(elapsed.Load()))
			}

			result, err := client.Evaluate(context.Background(), testSubject, testResource)

			require.NoError(t, err)
			assert.Equal(t, int32(1), reads.Load(), "the clock is read once, before the POST")
			assert.Equal(t, start.Add(tt.want), result.Deadline, "a delayed response must not extend the deadline")
		})
	}
}

func TestClient_UnusableMaxAgeFailsClosed(t *testing.T) {
	t.Parallel()
	for name, values := range map[string][]string{
		"missing":         nil,
		"no max-age":      {"private"},
		"zero":            {"private, max-age=0"},
		"negative":        {"max-age=-5"},
		"malformed":       {"max-age=abc"},
		"non-integer":     {"max-age=1.5"},
		"quoted":          {`max-age="15"`},
		"empty":           {"max-age="},
		"duplicate":       {"max-age=10, max-age=10"},
		"duplicate split": {"max-age=10", "private, max-age=20"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client := newTestClient(t, permitStub(values...).server(t), time.Minute)
			_, err := client.Evaluate(context.Background(), testSubject, testResource)
			var resolveErr *Error
			require.ErrorAs(t, err, &resolveErr)
			assert.Equal(t, CategoryInvalidResponse, resolveErr.Category)
		})
	}
}

func TestParseMaxAge_QuotedArgumentsAreNotDirectives(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		values []string
		want   time.Duration
		ok     bool
	}{
		"quoted comma and max-age": {[]string{`private, ext="a, max-age=5", max-age=15`}, 15 * time.Second, true},
		"escaped quote":            {[]string{`ext="a\", max-age=5", max-age=15`}, 15 * time.Second, true},
		"only quoted max-age":      {[]string{`ext="max-age=5"`}, 0, false},
		"two real directives":      {[]string{`ext="x", max-age=15, max-age=15`}, 0, false},
		"unterminated quote":       {[]string{`ext="a, max-age=15`}, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, ok := parseMaxAge(tt.values)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestClient_TypedContextValidation(t *testing.T) {
	t.Parallel()
	mutate := func(path string, value any) string {
		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(permitContextJSON), &doc))
		parts := strings.Split(path, ".")
		cursor := doc
		for i, part := range parts {
			if i == len(parts)-1 {
				if value == "<delete>" {
					delete(cursor, part)
				} else {
					cursor[part] = value
				}
				break
			}
			switch next := cursor[part].(type) {
			case map[string]any:
				cursor = next
			case []any:
				cursor = next[0].(map[string]any)
			}
		}
		raw, err := json.Marshal(doc)
		require.NoError(t, err)
		return string(raw)
	}
	invalid := map[string]string{
		"missing subject":                mutate("subject", "<delete>"),
		"empty subject id":               mutate("subject.id", ""),
		"null agent id":                  mutate("agent.id", nil),
		"null agent canonical id":        mutate("agent.canonical_id", nil),
		"empty agent canonical id":       mutate("agent.canonical_id", ""),
		"empty resource canonical id":    mutate("resource.canonical_id", ""),
		"missing resource uri":           mutate("resource.resource_uri", "<delete>"),
		"null scopes":                    mutate("resource.scopes", nil),
		"string scopes":                  mutate("resource.scopes", "read:repo"),
		"null resource scope element":    mutate("resource.scopes", []any{nil}),
		"null service scope element":     mutate("permission_sets.services.scopes", []any{nil}),
		"bad updated_at":                 mutate("grant.updated_at", "yesterday"),
		"null valid_until":               mutate("grant.valid_until", nil),
		"empty valid_until":              mutate("grant.valid_until", ""),
		"empty permission sets":          mutate("permission_sets", []any{}),
		"null permission sets":           mutate("permission_sets", nil),
		"empty permission set canonical": mutate("permission_sets.canonical_id", ""),
		"missing services":               mutate("permission_sets.services", "<delete>"),
		"empty service canonical": `{"subject":{"id":"a"},"agent":{"id":"x"},"resource":{"service_id":"r","resource_uri":"https://a","scopes":[]},
			"grant":{"id":"g","updated_at":"2026-10-26T09:59:00Z"},"permission_sets":[{"id":"p","services":[{"id":"s","canonical_id":"","scopes":[]}]}],"granted_capabilities":[{"id":"c","canonical_id":"cap"}]}`,
		"null service scopes": `{"subject":{"id":"a"},"agent":{"id":"x"},"resource":{"service_id":"r","resource_uri":"https://a","scopes":[]},
			"grant":{"id":"g","updated_at":"2026-10-26T09:59:00Z"},"permission_sets":[{"id":"p","services":[{"id":"s","scopes":null}]}],"granted_capabilities":[{"id":"c","canonical_id":"cap"}]}`,
		"context not object":                  `"permit"`,
		"missing granted capabilities":        mutate("granted_capabilities", "<delete>"),
		"null granted capabilities":           mutate("granted_capabilities", nil),
		"empty granted capabilities":          mutate("granted_capabilities", []any{}),
		"string granted capabilities":         mutate("granted_capabilities", "repo-read"),
		"null granted capability entry":       mutate("granted_capabilities", []any{nil}),
		"granted capability entry not object": mutate("granted_capabilities", []any{"repo-read"}),
		"duplicate granted capability id": mutate("granted_capabilities", []any{
			map[string]any{"id": "c1", "canonical_id": "a"}, map[string]any{"id": "c1", "canonical_id": "b"}}),
		"duplicate granted capability canonical id": mutate("granted_capabilities", []any{
			map[string]any{"id": "c1", "canonical_id": "a"}, map[string]any{"id": "c2", "canonical_id": "a"}}),
		"unsorted granted capabilities": mutate("granted_capabilities", []any{
			map[string]any{"id": "c1", "canonical_id": "b"}, map[string]any{"id": "c2", "canonical_id": "a"}}),
		"granted capabilities sorted case-insensitively only": mutate("granted_capabilities", []any{
			map[string]any{"id": "c1", "canonical_id": "b"}, map[string]any{"id": "c2", "canonical_id": "C"}}),
	}
	for _, path := range []string{"subject.id", "agent.id", "resource.service_id", "resource.resource_uri", "grant.id", "grant.updated_at", "permission_sets.id", "permission_sets.services.id", "granted_capabilities.id", "granted_capabilities.canonical_id"} {
		for _, value := range []any{"<delete>", nil, 42, ""} {
			invalid[path+"/"+fmt.Sprint(value)] = mutate(path, value)
		}
	}
	for _, path := range []string{"agent.canonical_id", "resource.canonical_id", "permission_sets.canonical_id", "permission_sets.services.canonical_id", "grant.valid_until"} {
		for _, value := range []any{nil, 42, ""} {
			invalid[path+"/"+fmt.Sprint(value)] = mutate(path, value)
		}
	}
	for name, ctxJSON := range invalid {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			broker := &brokerStub{status: http.StatusOK, cacheControl: []string{"max-age=30"}, body: `{"decision":true,"context":` + ctxJSON + `}`}
			_, err := newTestClient(t, broker.server(t), time.Minute).Evaluate(context.Background(), testSubject, testResource)
			var resolveErr *Error
			require.ErrorAs(t, err, &resolveErr)
			assert.Equal(t, CategoryInvalidResponse, resolveErr.Category)
		})
	}

	t.Run("absent optional members and empty arrays are accepted", func(t *testing.T) {
		t.Parallel()
		minimal := `{"subject":{"id":"a"},"agent":{"id":"x"},"resource":{"service_id":"r","resource_uri":"https://a","scopes":[]},
			"grant":{"id":"g","updated_at":"2026-10-26T09:59:00Z"},"permission_sets":[{"id":"p","services":[]}],"granted_capabilities":[{"id":"c","canonical_id":"cap"}]}`
		broker := &brokerStub{status: http.StatusOK, cacheControl: []string{"max-age=30"}, body: `{"decision":true,"context":` + minimal + `}`}
		result, err := newTestClient(t, broker.server(t), time.Minute).Evaluate(context.Background(), testSubject, testResource)
		require.NoError(t, err)
		assert.Empty(t, result.Context.Agent.CanonicalID)
		assert.Empty(t, result.Context.Grant.ValidUntil)
		assert.NotNil(t, result.Context.Resource.Scopes)
		assert.NotNil(t, result.Context.PermissionSets[0].Services)
	})
}

func TestClient_PolicyDenialExactVariant(t *testing.T) {
	for _, tt := range []struct {
		name, context string
		category      string
	}{
		{"human", `{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}`, SubjectCategoryHuman},
		{"agent", `{"subject_category":"agent","reason_admin":{"code":"client_policy_denied"}}`, SubjectCategoryAgent},
		{"without subject category", `{"reason_admin":{"code":"client_policy_denied"}}`, ""},
		{"empty subject category", `{"subject_category":"","reason_admin":{"code":"client_policy_denied"}}`, ""},
		{"unknown subject category", `{"subject_category":"robot","reason_admin":{"code":"client_policy_denied"}}`, ""},
		{"wrong subject category type", `{"subject_category":1,"reason_admin":{"code":"client_policy_denied"}}`, ""},
		{"agent with consent", `{"subject_category":"agent","reason_admin":{"code":"client_policy_denied"},"reason_user":{"consent_url":"https://broker.example/consent"}}`, ""},
		{"null reason user", `{"subject_category":"human","reason_admin":{"code":"client_policy_denied"},"reason_user":null}`, ""},
		{"consent mixed in", `{"subject_category":"human","reason_admin":{"code":"client_policy_denied"},"reason_user":{"consent_url":"https://broker.example/consent"}}`, ""},
		{"unknown", `{"reason_admin":{"code":"unknown"}}`, ""},
		{"missing code", `{"reason_admin":{}}`, ""},
		{"wrong code type", `{"reason_admin":{"code":1}}`, ""},
		{"permit mixed in", `{"subject_category":"human","reason_admin":{"code":"client_policy_denied"},"subject":{"id":"credential-marker"}}`, ""},
		{"unknown context member", `{"subject_category":"human","reason_admin":{"code":"client_policy_denied"},"extra":"label-marker"}`, ""},
		{"unknown admin member", `{"subject_category":"human","reason_admin":{"code":"client_policy_denied","extra":"label-marker"}}`, ""},
		{"duplicate code", `{"reason_admin":{"code":"grant_missing","code":"client_policy_denied"}}`, ""},
		{"duplicate admin", `{"reason_admin":{"code":"grant_missing"},"reason_admin":{"code":"client_policy_denied"}}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			broker := &brokerStub{status: 200, body: `{"decision":false,"context":` + tt.context + `}`}
			result, err := newTestClient(t, broker.server(t), time.Minute).Evaluate(context.Background(), testSubject, testResource)
			require.Error(t, err)
			assert.Empty(t, result)
			if tt.category != "" {
				var denied *PolicyDeniedError
				require.ErrorAs(t, err, &denied)
				assert.Equal(t, "privileged client authorization failed", err.Error())
				assert.Equal(t, &PolicyDeniedError{SubjectCategory: tt.category}, denied)
			} else {
				var invalid *Error
				require.ErrorAs(t, err, &invalid)
				assert.Equal(t, CategoryInvalidResponse, invalid.Category)
			}
		})
	}
}

func TestClient_PolicyDenialRejectsMalformedEnvelope(t *testing.T) {
	for _, body := range []string{
		`{"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}},"extra":"credential-marker"}`,
		`{"decision":true,"decision":false,"context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}}`,
		`{"decision":false,"Context":{"subject_category":"human","reason_admin":{"code":"client_policy_denied"}}}`,
	} {
		t.Run(body, func(t *testing.T) {
			broker := &brokerStub{status: http.StatusOK, body: body}
			result, err := newTestClient(t, broker.server(t), time.Minute).Evaluate(context.Background(), testSubject, testResource)
			var invalid *Error
			require.ErrorAs(t, err, &invalid)
			assert.Equal(t, CategoryInvalidResponse, invalid.Category)
			assert.Empty(t, result)
		})
	}
}

func TestClient_DenialAndFailures(t *testing.T) {
	t.Parallel()
	consent := "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000"
	tests := []struct {
		name     string
		broker   *brokerStub
		denied   *DeniedError
		category string
	}{
		{name: "allowlisted denial", broker: &brokerStub{status: 200, body: `{"decision":false,"context":{"reason_admin":{"code":"grant_missing"},"reason_user":{"consent_url":"` + consent + `"}}}`},
			denied: &DeniedError{Code: "grant_missing", ConsentURL: consent}},
		{name: "unknown denial code is generalized", broker: &brokerStub{status: 200, body: `{"decision":false,"context":{"reason_admin":{"code":"<script>"},"reason_user":{"consent_url":"` + consent + `"}}}`},
			denied: &DeniedError{Code: "grant_context_denied", ConsentURL: consent}},
		{name: "relative consent URL", broker: &brokerStub{status: 200, body: `{"decision":false,"context":{"reason_admin":{"code":"grant_missing"},"reason_user":{"consent_url":"/agents/x"}}}`},
			category: CategoryInvalidResponse},
		{name: "javascript consent URL", broker: &brokerStub{status: 200, body: `{"decision":false,"context":{"reason_admin":{"code":"grant_missing"},"reason_user":{"consent_url":"javascript:alert(1)"}}}`},
			category: CategoryInvalidResponse},
		{name: "denial without context", broker: &brokerStub{status: 200, body: `{"decision":false}`}, category: CategoryInvalidResponse},
		{name: "non-boolean decision", broker: &brokerStub{status: 200, body: `{"decision":"true"}`}, category: CategoryInvalidResponse},
		{name: "malformed JSON", broker: &brokerStub{status: 200, body: `{`}, category: CategoryInvalidResponse},
		{name: "server error", broker: &brokerStub{status: 500, body: `{"error":"server_error"}`}, category: CategoryRejected},
		{name: "unauthorized", broker: &brokerStub{status: 401, body: `{}`}, category: CategoryRejected},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := newTestClient(t, tt.broker.server(t), time.Minute).Evaluate(context.Background(), testSubject, testResource)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), testSubject)
			assert.NotContains(t, err.Error(), testAssertion)
			if tt.denied != nil {
				var denied *DeniedError
				require.ErrorAs(t, err, &denied)
				assert.Equal(t, tt.denied, denied)
				return
			}
			var resolveErr *Error
			require.ErrorAs(t, err, &resolveErr)
			assert.Equal(t, tt.category, resolveErr.Category)
		})
	}
}

func TestClient_TimeoutAndAssertionFailure(t *testing.T) {
	t.Parallel()
	broker := permitStub("max-age=30")
	broker.delay = 200 * time.Millisecond
	srv := broker.server(t)
	client := newTestClient(t, srv, time.Minute)
	client.httpClient = &http.Client{Timeout: 20 * time.Millisecond}
	_, err := client.Evaluate(context.Background(), testSubject, testResource)
	var resolveErr *Error
	require.ErrorAs(t, err, &resolveErr)
	assert.Equal(t, CategoryTimeout, resolveErr.Category)

	client = newTestClient(t, srv, time.Minute)
	client.assertions = staticAssertion{err: errors.New("assertion expired")}
	_, err = client.Evaluate(context.Background(), testSubject, testResource)
	require.ErrorAs(t, err, &resolveErr)
	assert.Equal(t, CategoryUnavailable, resolveErr.Category)
}

// stallingBodyServer sends 200 headers with a usable max-age and part of the body, then
// stalls the body until the client goes away.
func stallingBodyServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Consuming the request body lets the server notice the client closing the connection.
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Cache-Control", "max-age=30")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"decision":`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv
}

// bodyReadSignal closes reading when the client first reads a response body.
type bodyReadSignal struct {
	base    http.RoundTripper
	once    sync.Once
	reading chan struct{}
}

func newBodyReadSignal(base http.RoundTripper) *bodyReadSignal {
	return &bodyReadSignal{base: base, reading: make(chan struct{})}
}

func (s *bodyReadSignal) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := s.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &signalingBody{ReadCloser: resp.Body, signal: s}
	return resp, nil
}

func (s *bodyReadSignal) reached() bool {
	select {
	case <-s.reading:
		return true
	default:
		return false
	}
}

type signalingBody struct {
	io.ReadCloser
	signal *bodyReadSignal
}

func (b *signalingBody) Read(p []byte) (int, error) {
	b.signal.once.Do(func() { close(b.signal.reading) })
	return b.ReadCloser.Read(p)
}

func TestClient_BodyReadTimeoutIsTimeout(t *testing.T) {
	t.Parallel()
	srv := stallingBodyServer(t)
	signal := newBodyReadSignal(srv.Client().Transport)
	client := newTestClient(t, srv, time.Minute)
	client.httpClient = &http.Client{Timeout: 250 * time.Millisecond, Transport: signal}

	_, err := client.Evaluate(context.Background(), testSubject, testResource)

	require.True(t, signal.reached(), "the timeout must expire while the client reads the body")
	var resolveErr *Error
	require.ErrorAs(t, err, &resolveErr)
	assert.Equal(t, CategoryTimeout, resolveErr.Category)
}

// cancellationTestTimeout bounds a cancellation test if the caller context stops reaching the
// request; the result is then a timeout instead of context.Canceled.
const cancellationTestTimeout = 10 * time.Second

func TestClient_PreservesCallerCancellation(t *testing.T) {
	t.Parallel()
	t.Run("before headers", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			cancel()
			<-r.Context().Done()
		}))
		t.Cleanup(srv.Close)
		client := newTestClient(t, srv, time.Minute)
		client.httpClient = &http.Client{Timeout: cancellationTestTimeout, Transport: srv.Client().Transport}

		_, err := client.Evaluate(ctx, testSubject, testResource)

		require.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), srv.URL)
	})
	t.Run("while reading the body", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		srv := stallingBodyServer(t)
		signal := newBodyReadSignal(srv.Client().Transport)
		client := newTestClient(t, srv, time.Minute)
		client.httpClient = &http.Client{Timeout: cancellationTestTimeout, Transport: signal}
		go func() {
			select {
			case <-signal.reading:
				cancel()
			case <-ctx.Done():
			}
		}()

		_, err := client.Evaluate(ctx, testSubject, testResource)

		require.True(t, signal.reached(), "the caller must cancel while the client reads the body")
		require.ErrorIs(t, err, context.Canceled)
		assert.NotContains(t, err.Error(), srv.URL)
	})
}

func TestResolver_MalformedGrantedCapabilitiesAreNeverCached(t *testing.T) {
	t.Parallel()
	for name, capabilities := range map[string]string{
		"absent":    ``,
		"null":      `,"granted_capabilities":null`,
		"empty":     `,"granted_capabilities":[]`,
		"unsorted":  `,"granted_capabilities":[{"id":"c1","canonical_id":"b"},{"id":"c2","canonical_id":"a"}]`,
		"duplicate": `,"granted_capabilities":[{"id":"c1","canonical_id":"a"},{"id":"c1","canonical_id":"b"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctxJSON := `{"subject":{"id":"a"},"agent":{"id":"x"},"resource":{"service_id":"r","resource_uri":"https://a","scopes":[]},
				"grant":{"id":"g","updated_at":"2026-10-26T09:59:00Z"},"permission_sets":[{"id":"p","services":[]}]` + capabilities + `}`
			broker := &brokerStub{status: http.StatusOK, cacheControl: []string{"private, max-age=30"}, body: `{"decision":true,"context":` + ctxJSON + `}`}
			resolver := NewPermitResolver(newTestClient(t, broker.server(t), time.Minute), time.Minute)
			t.Cleanup(resolver.Shutdown)

			for range 2 {
				_, hit, err := resolver.Resolve(context.Background(), testSubject, testResource)
				var resolveErr *Error
				require.ErrorAs(t, err, &resolveErr)
				assert.Equal(t, CategoryInvalidResponse, resolveErr.Category)
				assert.False(t, hit)
			}
			assert.Equal(t, int32(2), broker.requests.Load(), "a malformed permit leaves no cache entry")
		})
	}
}
