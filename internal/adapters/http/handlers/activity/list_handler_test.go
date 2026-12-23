package activity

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
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	brokerhttp "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/activity"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	alice         = "alice@example.com"
	exampleCursor = "AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng"

	unavailableBody = `{"error":"not found","message":"activity is not available"}`
	unsupportedBody = `{"error":"bad request","message":"query parameter is not supported"}`
	internalBody    = `{"error":"internal server error","message":"an unexpected error occurred"}`
)

type serviceDouble struct {
	unavailable bool
	page        activity.Page
	err         error
	requests    []activity.ListRequest
}

func (s *serviceDouble) Available() bool { return !s.unavailable }

func (s *serviceDouble) List(_ context.Context, request activity.ListRequest) (activity.Page, error) {
	s.requests = append(s.requests, request)
	return s.page, s.err
}

// recordingHandler keeps every log record that a handler under test writes.
type recordingHandler struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *recordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, record slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, record.Clone())
	return nil
}

func (h *recordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordingHandler) attributes(t *testing.T) []map[string]slog.Value {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	all := make([]map[string]slog.Value, 0, len(h.records))
	for _, record := range h.records {
		attributes := map[string]slog.Value{}
		record.Attrs(func(attr slog.Attr) bool {
			_, typed := attr.Value.Any().(domainevent.Definition)
			assert.False(t, typed, "the record %q carries a typed definition under %q", record.Message, attr.Key)
			attributes[attr.Key] = attr.Value
			return true
		})
		all = append(all, attributes)
	}
	return all
}

func serve(t *testing.T, service Service, logs slog.Handler, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	NewListHandler(service, slog.New(logs)).ServeHTTP(recorder, request)
	return recorder
}

func authenticated(target string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	return request.WithContext(principal.WithPrincipal(request.Context(), id.NewPrincipal(alice)))
}

func requireJSON(t *testing.T, recorder *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	require.Equal(t, status, recorder.Code, recorder.Body.String())
	assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"), "a shared cache must not keep an owner's page")
	require.JSONEq(t, body, recorder.Body.String())
}

func TestNewListHandlerRequiresALogger(t *testing.T) {
	assert.PanicsWithValue(t, "activity.NewListHandler: logger must not be nil", func() { NewListHandler(&serviceDouble{}, nil) })
}

func TestListWithoutPrincipalIsUnauthorized(t *testing.T) {
	for name, request := range map[string]*http.Request{
		"no principal": httptest.NewRequest(http.MethodGet, "/api/me/activity", nil),
		"empty principal": func() *http.Request {
			request := httptest.NewRequest(http.MethodGet, "/api/me/activity", nil)
			return request.WithContext(principal.WithPrincipal(request.Context(), id.NewPrincipal("")))
		}(),
		"no principal and an invalid query": httptest.NewRequest(http.MethodGet, "/api/me/activity?foo=1", nil),
	} {
		for _, unavailable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, unavailable %t", name, unavailable), func(t *testing.T) {
				service := &serviceDouble{unavailable: unavailable}
				logs := &recordingHandler{}

				recorder := serve(t, service, logs, request)

				requireJSON(t, recorder, http.StatusUnauthorized, `{"error":"unauthorized","message":"authentication required"}`)
				assert.Empty(t, service.requests)
				assert.Empty(t, logs.attributes(t))
			})
		}
	}
}

func TestListWritesThePage(t *testing.T) {
	berlin := time.FixedZone("CET", 3600)
	first := id.MustParseDomainEventID("01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e")
	second := id.MustParseDomainEventID("01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9d")
	service := &serviceDouble{page: activity.Page{Entries: []activity.Entry{
		{
			ID: first, Event: "consent.grant.revoked",
			OccurredAt: time.Date(2026, time.December, 2, 11, 20, 0, 456789000, berlin),
			Attributes: map[string]any{
				"agent_id":                "0f9d4c2e-1111-4222-8333-444455556666",
				"granted_permission_sets": []map[string]string{{"permission_set_id": "3b2a1c0d-3333-4444-8555-666677778888"}},
				"references": []map[string]string{
					{"type": "agent", "id": "0f9d4c2e-1111-4222-8333-444455556666", "display_name": `<b>Travel</b> & "Assistant"`},
				},
			},
		},
		{ID: second, Event: "consent.grant.revoked", OccurredAt: time.Date(2026, time.December, 2, 10, 20, 0, 0, time.UTC), Attributes: map[string]any{}},
		{ID: second, Event: "consent.grant.revoked", OccurredAt: time.Date(2026, time.December, 1, 0, 0, 0, 120000000, time.UTC)},
	}}}
	logs := &recordingHandler{}

	recorder := serve(t, service, logs, authenticated("/api/me/activity"))

	requireJSON(t, recorder, http.StatusOK, `{"data":[
		{
			"id":"01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e",
			"event":"consent.grant.revoked",
			"occurred_at":"2026-12-02T10:20:00.456789Z",
			"attributes":{
				"agent_id":"0f9d4c2e-1111-4222-8333-444455556666",
				"granted_permission_sets":[{"permission_set_id":"3b2a1c0d-3333-4444-8555-666677778888"}],
				"references":[{"type":"agent","id":"0f9d4c2e-1111-4222-8333-444455556666","display_name":"<b>Travel</b> & \"Assistant\""}]
			}
		},
		{"id":"01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9d","event":"consent.grant.revoked","occurred_at":"2026-12-02T10:20:00Z","attributes":{}},
		{"id":"01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9d","event":"consent.grant.revoked","occurred_at":"2026-12-01T00:00:00.12Z","attributes":{}}
	]}`)
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	assert.NotContains(t, body, "next_cursor")
	require.Len(t, service.requests, 1)
	assert.Equal(t, id.NewPrincipal(alice), service.requests[0].Principal)
	assert.Empty(t, logs.attributes(t), "a successful read writes no log record")
}

func TestListWritesAnEmptyList(t *testing.T) {
	for name, page := range map[string]activity.Page{
		"empty entries": {Entries: []activity.Entry{}},
		"nil entries":   {},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := serve(t, &serviceDouble{page: page}, &recordingHandler{}, authenticated("/api/me/activity"))

			require.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
			assert.Equal(t, `{"data":[]}`, strings.TrimSpace(recorder.Body.String()), "data is a list, and next_cursor is absent")
		})
	}
}

func TestListFailureIsGenericAndLogged(t *testing.T) {
	for name, test := range map[string]struct {
		err      error
		wantKind string
	}{
		"storage timeout": {
			err:      storage.NewStorageError("ListByPrincipal", storage.ErrorKindTimeout, errors.New("row-quote-marker"), "operation cancelled or timed out"),
			wantKind: "timeout",
		},
		"wrapped storage error": {
			err:      fmt.Errorf("read: %w", storage.NewStorageError("ListByPrincipal", storage.ErrorKindConnection, nil, "row-quote-marker")),
			wantKind: "connection",
		},
		"other error": {err: errors.New("row-quote-marker"), wantKind: "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			service := &serviceDouble{
				err: test.err,
				page: activity.Page{NextCursor: exampleCursor, Entries: []activity.Entry{
					{ID: id.NewDomainEventID(), Event: "consent.grant.revoked", OccurredAt: time.Now()},
				}},
			}
			var output bytes.Buffer
			capture := &recordingHandler{}
			logs := telemetry.NewContextHandler(telemetry.NewMultiHandler(slog.NewJSONHandler(&output, nil), capture))
			router := brokerhttp.NewHandler(brokerhttp.ServerConfig{
				Name: "enduser",
				Authentication: ports.AuthenticationConfig{
					Preauth: ports.PreauthConfig{PrincipalHeaderName: "X-Remote-User"},
				},
			}, func(r chi.Router) {
				r.Get("/api/me/activity", NewListHandler(service, slog.New(logs)).ServeHTTP)
			}, slog.New(slog.DiscardHandler))
			request := httptest.NewRequest(http.MethodGet, "/api/me/activity?limit=2&cursor="+exampleCursor, nil)
			request.Header.Set("X-Remote-User", alice)
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)

			requireJSON(t, recorder, http.StatusInternalServerError, internalBody)
			require.Len(t, service.requests, 1)
			assert.Equal(t, exampleCursor, service.requests[0].Cursor, "the read used the request cursor")
			assert.NotContains(t, recorder.Body.String(), "data", "no partial page")
			assert.NotContains(t, recorder.Body.String(), "row-quote-marker")

			var entry map[string]any
			require.NoError(t, json.Unmarshal(bytes.TrimSpace(output.Bytes()), &entry), "one log record: %s", output.String())
			assert.Equal(t, "activity read failed", entry["msg"])
			assert.Equal(t, "ERROR", entry["level"])
			assert.Equal(t, "activity.read.failed", entry["event"])
			assert.Equal(t, test.wantKind, entry["error_kind"])
			assert.Equal(t, alice, entry["actor"], "the authenticated reader is the actor")
			assert.Regexp(t, "^[0-9a-f]{32}$", entry["trace_id"])
			for _, absent := range []string{"error", "principal", "cursor", "limit", "query"} {
				assert.NotContains(t, entry, absent)
			}
			assert.NotContains(t, output.String(), "row-quote-marker", "a storage error can quote a row")
			assert.NotContains(t, output.String(), exampleCursor)
			require.Len(t, capture.attributes(t), 1)
		})
	}
}

func TestListRejectsAnUndefinedQueryParameter(t *testing.T) {
	for _, query := range []string{
		"foo=1",
		"foo=1&foo=2",
		"foo=",
		"foo",
		"=1",
		"principal=bob%40example.com",
		"user=bob%40example.com",
		"sub=bob%40example.com",
		"event=consent.grant.revoked",
		"since=2026-12-01T00:00:00Z",
		"Limit=5",
		"CURSOR=" + exampleCursor,
		"limit%20=5",
		"secretkey=secretvalue",
		"limit=5&x=%",
		"limit=5;x=1",
		"limit=%ZZ",
		"%ZZ=1",
		"cursor=" + exampleCursor + "&x=%zz",
		"secretkey=secretvalue&x=%",
	} {
		t.Run(query, func(t *testing.T) {
			service := &serviceDouble{}
			logs := &recordingHandler{}

			recorder := serve(t, service, logs, authenticated("/api/me/activity?"+query))

			requireJSON(t, recorder, http.StatusBadRequest, unsupportedBody)
			assert.Empty(t, service.requests, "a rejected request reaches no read")
			assert.Empty(t, logs.attributes(t), "a rejected request writes no log record")
			for _, repeated := range []string{"secretkey", "secretvalue", "foo", "bob", "%"} {
				assert.NotContains(t, recorder.Body.String(), repeated)
			}
		})
	}
}

func TestListIsNotFoundWhileUnavailable(t *testing.T) {
	queries := []string{"", "?foo=1", "?limit=0", "?cursor=garbage", "?limit=5&x=%", "?limit=5;x=1", "?limit=10", "?cursor=" + exampleCursor}
	for _, query := range queries {
		t.Run("not available "+query, func(t *testing.T) {
			service := &serviceDouble{unavailable: true}
			logs := &recordingHandler{}

			recorder := serve(t, service, logs, authenticated("/api/me/activity"+query))

			requireJSON(t, recorder, http.StatusNotFound, unavailableBody)
			assert.Empty(t, service.requests, "availability is checked before the query and before the read")
			assert.Empty(t, logs.attributes(t), "an unavailable result writes no log record")
		})
	}

	t.Run("the service reports it", func(t *testing.T) {
		service := &serviceDouble{err: fmt.Errorf("list: %w", activity.ErrUnavailable)}
		logs := &recordingHandler{}

		recorder := serve(t, service, logs, authenticated("/api/me/activity"))

		requireJSON(t, recorder, http.StatusNotFound, unavailableBody)
		assert.Empty(t, logs.attributes(t))
	})
}

func TestListTakesThePrincipalFromTheContextOnly(t *testing.T) {
	service := &serviceDouble{page: activity.Page{Entries: []activity.Entry{}}}
	request := httptest.NewRequest(http.MethodGet, "/api/me/activity", strings.NewReader(`{"principal":"bob@example.com","user":"bob@example.com"}`))
	request.Header.Set("Content-Type", "application/json")
	for _, header := range []string{"X-Forwarded-User", "X-Forwarded-Email", "X-User", "X-Principal", "X-Auth-Request-User", "From"} {
		request.Header.Set(header, "bob@example.com")
	}
	request = request.WithContext(principal.WithPrincipal(request.Context(), id.NewPrincipal(alice)))

	recorder := serve(t, service, &recordingHandler{}, request)

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Len(t, service.requests, 1)
	assert.Equal(t, id.NewPrincipal(alice), service.requests[0].Principal)
}

func TestListNeverWritesAPartialPage(t *testing.T) {
	service := &serviceDouble{page: activity.Page{Entries: []activity.Entry{
		{ID: id.NewDomainEventID(), Event: "consent.grant.revoked", OccurredAt: time.Now(), Attributes: map[string]any{"agent_id": "a"}},
		{ID: id.NewDomainEventID(), Event: "consent.grant.revoked", OccurredAt: time.Now(), Attributes: map[string]any{"unsupported": make(chan int)}},
	}}}

	recorder := serve(t, service, &recordingHandler{}, authenticated("/api/me/activity"))

	requireJSON(t, recorder, http.StatusInternalServerError, internalBody)
}

func TestListAcceptsLimitAndCursor(t *testing.T) {
	limit := func(n int) *int { return &n }
	for query, want := range map[string]activity.ListRequest{
		"":                                     {},
		"limit=1":                              {Limit: limit(1)},
		"limit=50":                             {Limit: limit(50)},
		"limit=100":                            {Limit: limit(100)},
		"limit=999":                            {Limit: limit(999)},
		"cursor=" + exampleCursor:              {Cursor: exampleCursor},
		"limit=2&cursor=" + exampleCursor:      {Limit: limit(2), Cursor: exampleCursor},
		"cursor=" + exampleCursor + "&limit=2": {Limit: limit(2), Cursor: exampleCursor},
		"cursor=not-a-cursor":                  {Cursor: "not-a-cursor"},
		"cursor=a%20b%2Bc":                     {Cursor: "a b+c"},
		"limit=%31%30":                         {Limit: limit(10)},
	} {
		t.Run(query, func(t *testing.T) {
			service := &serviceDouble{page: activity.Page{Entries: []activity.Entry{}}}
			want.Principal = id.NewPrincipal(alice)

			recorder := serve(t, service, &recordingHandler{}, authenticated("/api/me/activity?"+query))

			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			require.Len(t, service.requests, 1)
			assert.Equal(t, want, service.requests[0])
		})
	}
}

func TestListRejectsAnInvalidLimit(t *testing.T) {
	const body = `{"error":"bad request","message":"limit must be between 1 and 100"}`
	for _, query := range []string{
		"limit=0", "limit=050", "limit=00", "limit=+5", "limit=%2B5", "limit=-1", "limit=1000", "limit=abc",
		"limit=5.0", "limit=1e2", "limit=0x10", "limit=5%20", "limit=%205", "limit=%D9%A5", "limit=５",
		"limit=", "limit", "limit=2&limit=3", "limit=2&limit=2", "limit=&limit=2", "limit=99999999999999999999",
		"limit=0&cursor=", "cursor=&limit=0", "limit=2&limit=3&cursor=" + exampleCursor,
	} {
		t.Run(query, func(t *testing.T) {
			service := &serviceDouble{}
			logs := &recordingHandler{}

			recorder := serve(t, service, logs, authenticated("/api/me/activity?"+query))

			requireJSON(t, recorder, http.StatusBadRequest, body)
			assert.Empty(t, service.requests)
			assert.Empty(t, logs.attributes(t))
		})
	}

	t.Run("the service reports it", func(t *testing.T) {
		service := &serviceDouble{err: fmt.Errorf("list: %w", activity.ErrInvalidLimit)}
		logs := &recordingHandler{}

		recorder := serve(t, service, logs, authenticated("/api/me/activity?limit=101"))

		requireJSON(t, recorder, http.StatusBadRequest, body)
		require.Len(t, service.requests, 1)
		assert.Equal(t, 101, *service.requests[0].Limit)
		assert.Empty(t, logs.attributes(t))
	})
}

func TestListRejectsAnInvalidCursor(t *testing.T) {
	const body = `{"error":"bad request","message":"cursor is not valid"}`
	for _, query := range []string{
		"cursor=", "cursor", "cursor=" + exampleCursor + "&cursor=" + exampleCursor, "cursor=&cursor=" + exampleCursor,
		"limit=5&cursor=", "cursor=a&cursor=b&limit=5",
	} {
		t.Run(query, func(t *testing.T) {
			service := &serviceDouble{}
			logs := &recordingHandler{}

			recorder := serve(t, service, logs, authenticated("/api/me/activity?"+query))

			requireJSON(t, recorder, http.StatusBadRequest, body)
			assert.Empty(t, service.requests, "an empty or repeated cursor never means the first page")
			assert.Empty(t, logs.attributes(t))
		})
	}

	t.Run("the service reports it", func(t *testing.T) {
		service := &serviceDouble{err: fmt.Errorf("list: %w", activity.ErrInvalidCursor)}
		logs := &recordingHandler{}

		recorder := serve(t, service, logs, authenticated("/api/me/activity?cursor=secret-cursor-value"))

		requireJSON(t, recorder, http.StatusBadRequest, body)
		assert.NotContains(t, recorder.Body.String(), "secret-cursor-value")
		assert.Empty(t, logs.attributes(t))
	})
}

func TestListRejectsAnUndefinedParameterBesideLimitAndCursor(t *testing.T) {
	for _, query := range []string{"limit=5&foo=1", "foo=1&limit=0", "cursor=&foo=1", "limit=2&limit=3&foo=1", "cursor=" + exampleCursor + "&principal=bob"} {
		t.Run(query, func(t *testing.T) {
			service := &serviceDouble{}

			recorder := serve(t, service, &recordingHandler{}, authenticated("/api/me/activity?"+query))

			requireJSON(t, recorder, http.StatusBadRequest, unsupportedBody)
			assert.Empty(t, service.requests)
		})
	}
}

func TestListWritesNextCursorOnlyWhenTheServiceReturnsOne(t *testing.T) {
	entry := activity.Entry{
		ID: id.MustParseDomainEventID("01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e"), Event: "consent.grant.revoked",
		OccurredAt: time.Date(2026, time.December, 2, 10, 20, 0, 456000000, time.UTC), Attributes: map[string]any{},
	}
	const data = `"data":[{"id":"01a23644-ae48-7b2c-8d3e-4f5a6b7c8d9e","event":"consent.grant.revoked","occurred_at":"2026-12-02T10:20:00.456Z","attributes":{}}]`

	withCursor := serve(t, &serviceDouble{page: activity.Page{Entries: []activity.Entry{entry}, NextCursor: exampleCursor}},
		&recordingHandler{}, authenticated("/api/me/activity?limit=1"))
	requireJSON(t, withCursor, http.StatusOK, `{`+data+`,"next_cursor":"`+exampleCursor+`"}`)

	lastPage := serve(t, &serviceDouble{page: activity.Page{Entries: []activity.Entry{entry}}},
		&recordingHandler{}, authenticated("/api/me/activity?limit=1&cursor="+exampleCursor))
	requireJSON(t, lastPage, http.StatusOK, `{`+data+`}`)
	assert.NotContains(t, lastPage.Body.String(), "next_cursor")
}
