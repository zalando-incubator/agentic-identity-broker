package approval

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	domainapproval "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

type testQueryRepo struct {
	approvals      []*storage.ToolApproval
	activeSessions []string
}

func (m *testQueryRepo) ListAllActive(_ context.Context, principalFilter *id.Principal, activeAgentSessionIDs []string) ([]*storage.ToolApproval, error) {
	m.activeSessions = append([]string(nil), activeAgentSessionIDs...)
	if principalFilter == nil {
		return m.approvals, nil
	}
	var result []*storage.ToolApproval
	for _, a := range m.approvals {
		if a.Principal == *principalFilter {
			result = append(result, a)
		}
	}
	return result, nil
}

func (m *testQueryRepo) FindPendingByKey(_ context.Context, principal id.Principal, agentID id.AgentID, toolName, hash string) (*storage.ToolApproval, error) {
	for _, approval := range m.approvals {
		if approval.Principal == principal && approval.AgentID == agentID && approval.ToolName == toolName && approval.ArgumentsHash == hash &&
			approval.Status == storage.ApprovalStatusPending && !approval.Consumed && !approval.IsExpired(time.Now()) {
			return approval, nil
		}
	}
	return nil, nil
}

func (m *testQueryRepo) ListPermanentByPrincipal(_ context.Context, _ id.Principal) ([]*storage.ToolApproval, error) {
	return nil, nil
}

type testSyncStateRepo struct {
	version  atomic.Int64
	onGet    func()
	afterGet func()
}

func newTestSyncStateRepo(v int64) *testSyncStateRepo {
	r := &testSyncStateRepo{}
	r.version.Store(v)
	return r
}

func (m *testSyncStateRepo) GetVersion(_ context.Context) (int64, error) {
	if m.onGet != nil {
		m.onGet()
		m.onGet = nil
	}
	version := m.version.Load()
	if m.afterGet != nil {
		afterGet := m.afterGet
		m.afterGet = nil
		afterGet()
	}
	return version, nil
}

func (m *testSyncStateRepo) IncrementVersion(_ context.Context) (int64, error) {
	return m.version.Add(1), nil
}

type testApprovalRepo struct{}

func (m *testApprovalRepo) Create(_ context.Context, a *storage.ToolApproval) (*storage.ToolApproval, error) {
	return a, nil
}

func (m *testApprovalRepo) Get(_ context.Context, _ id.ApprovalID) (*storage.ToolApproval, error) {
	return nil, nil
}

func (m *testApprovalRepo) Approve(_ context.Context, _ id.ApprovalID, _ storage.ApprovalDecision, _ time.Time) (*storage.ToolApproval, error) {
	return nil, nil
}

func (m *testApprovalRepo) Deny(_ context.Context, _ id.ApprovalID, _ *storage.ApprovalPersistence, _ time.Time) (*storage.ToolApproval, error) {
	return nil, nil
}

func (m *testApprovalRepo) RevokePermanent(_ context.Context, _ id.ApprovalID, _ time.Time) (*storage.ToolApproval, error) {
	return nil, nil
}

func (m *testApprovalRepo) Consume(_ context.Context, _ id.ApprovalID, _ time.Time) (*storage.ToolApproval, error) {
	return nil, nil
}

func newTestSyncService(queries *testQueryRepo, syncState *testSyncStateRepo, broadcaster *domainapproval.ApprovalSyncBroadcaster) *domainapproval.Service {
	return domainapproval.NewService(
		&testApprovalRepo{},
		queries,
		nil,
		syncState,
		nil,
		domainapproval.NewApprovalRateLimiter(50, 10),
		broadcaster,
		10*time.Minute,
		"https://broker.example.com",
		slog.New(slog.DiscardHandler),
	)
}

func TestSyncHandler_ImmediateReturn(t *testing.T) {
	t.Run("returns 200 with ETag when no If-None-Match header", func(t *testing.T) {
		syncState := newTestSyncStateRepo(7)
		queries := &testQueryRepo{}
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		svc := newTestSyncService(queries, syncState, broadcaster)
		handler := NewSyncHandler(svc, slog.New(slog.DiscardHandler))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if etag := rec.Header().Get("ETag"); etag != `"v7"` {
			t.Fatalf("expected ETag \"v7\", got %s", etag)
		}

		var resp syncResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if len(resp.Data.Pairs) != 0 {
			t.Fatalf("expected 0 pairs, got %d", len(resp.Data.Pairs))
		}
	})

	t.Run("forwards active agent sessions", func(t *testing.T) {
		queries := &testQueryRepo{}
		handler := NewSyncHandler(newTestSyncService(queries, newTestSyncStateRepo(1), nil), slog.New(slog.DiscardHandler))
		req := httptest.NewRequest(http.MethodGet, "/api/approvals?agent_session_id=session-1&agent_session_id=session-2", nil)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if len(queries.activeSessions) != 2 || queries.activeSessions[0] != "session-1" || queries.activeSessions[1] != "session-2" {
			t.Fatalf("active sessions = %v, want [session-1 session-2]", queries.activeSessions)
		}
	})

	t.Run("returns 200 immediately when server version is newer than client", func(t *testing.T) {
		syncState := newTestSyncStateRepo(10)
		queries := &testQueryRepo{}
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		svc := newTestSyncService(queries, syncState, broadcaster)
		handler := NewSyncHandler(svc, slog.New(slog.DiscardHandler))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("If-None-Match", `"v5"`)
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if etag := rec.Header().Get("ETag"); etag != `"v10"` {
			t.Fatalf("expected ETag \"v10\", got %s", etag)
		}
	})

	t.Run("returns current state when client version is ahead", func(t *testing.T) {
		syncState := newTestSyncStateRepo(5)
		queries := &testQueryRepo{}
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		handler := NewSyncHandler(newTestSyncService(queries, syncState, broadcaster), slog.New(slog.DiscardHandler))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("If-None-Match", `"v10"`)
		req.Header.Set("X-Long-Poll-Timeout", "1")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if etag := rec.Header().Get("ETag"); etag != `"v5"` {
			t.Fatalf("expected ETag \"v5\", got %s", etag)
		}
	})
}

func TestSyncHandler_ChangeDuringVersionCheck(t *testing.T) {
	syncState := newTestSyncStateRepo(5)
	queries := &testQueryRepo{}
	broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
	syncState.onGet = func() {
		syncState.version.Store(6)
		broadcaster.Broadcast()
	}
	handler := NewSyncHandler(newTestSyncService(queries, syncState, broadcaster), slog.New(slog.DiscardHandler))

	req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
	req.Header.Set("If-None-Match", `"v5"`)
	req.Header.Set("X-Long-Poll-Timeout", "1")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after a change during version check, got %d", rec.Code)
	}
	if etag := rec.Header().Get("ETag"); etag != `"v6"` {
		t.Fatalf("expected updated ETag, got %s", etag)
	}
}

func TestSyncHandler_LongPollTimeout(t *testing.T) {
	t.Run("returns 304 when long-poll times out with no changes", func(t *testing.T) {
		syncState := newTestSyncStateRepo(5)
		queries := &testQueryRepo{}
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		svc := newTestSyncService(queries, syncState, broadcaster)
		handler := NewSyncHandler(svc, slog.New(slog.DiscardHandler))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("If-None-Match", `"v5"`)
		req.Header.Set("X-Long-Poll-Timeout", "1")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotModified {
			t.Fatalf("expected 304, got %d", rec.Code)
		}
	})

	t.Run("returns 304 when the initial version matches v0", func(t *testing.T) {
		syncState := newTestSyncStateRepo(0)
		handler := NewSyncHandler(newTestSyncService(&testQueryRepo{}, syncState, domainapproval.NewApprovalSyncBroadcaster(0)), slog.New(slog.DiscardHandler))

		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
		req.Header.Set("If-None-Match", `"v0"`)
		req.Header.Set("X-Long-Poll-Timeout", "1")
		rec := httptest.NewRecorder()

		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotModified {
			t.Fatalf("expected 304, got %d", rec.Code)
		}
	})
}

func TestSyncHandler_StaleNotification(t *testing.T) {
	syncState := newTestSyncStateRepo(5)
	broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
	syncState.afterGet = broadcaster.Broadcast
	handler := NewSyncHandler(newTestSyncService(&testQueryRepo{}, syncState, broadcaster), slog.New(slog.DiscardHandler))

	req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil)
	req.Header.Set("If-None-Match", `"v5"`)
	req.Header.Set("X-Long-Poll-Timeout", "1")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotModified {
		t.Fatalf("expected 304 after a notification for an already observed version, got %d", rec.Code)
	}
	if rec.Body.Len() != 0 || rec.Header().Get("ETag") != "" {
		t.Fatalf("unchanged state must not include a body or ETag: %s, %v", rec.Body.String(), rec.Header())
	}
}

func TestSyncHandler_WakeOnChange(t *testing.T) {
	t.Run("returns 200 when broadcaster wakes handler", func(t *testing.T) {
		syncState := newTestSyncStateRepo(5)
		principal := id.Principal("user@example.com")
		agentID := id.NewAgentID()
		approval := &storage.ToolApproval{
			ID:            id.NewApprovalID(),
			Principal:     principal,
			AgentID:       agentID,
			ToolName:      "test-tool",
			ArgumentsHash: "abc123",
			Status:        storage.ApprovalStatusPending,
			CreatedAt:     time.Now(),
			ExpiresAt:     time.Now().Add(10 * time.Minute),
		}
		queries := &testQueryRepo{approvals: []*storage.ToolApproval{approval}}
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		svc := newTestSyncService(queries, syncState, broadcaster)
		handler := NewSyncHandler(svc, slog.New(slog.DiscardHandler))

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil).WithContext(ctx)
		req.Header.Set("If-None-Match", `"v5"`)
		req.Header.Set("X-Long-Poll-Timeout", "5")
		rec := httptest.NewRecorder()

		versionChecked := make(chan struct{})
		syncState.afterGet = func() { close(versionChecked) }
		done := make(chan struct{})
		go func() {
			handler.ServeHTTP(rec, req)
			close(done)
		}()
		select {
		case <-versionChecked:
		case <-ctx.Done():
			t.Fatal("long poll did not check the current version")
		}
		syncState.version.Store(6)
		broadcaster.Broadcast()
		select {
		case <-done:
		case <-ctx.Done():
			t.Fatal("long poll did not wake after the version changed")
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}

		var resp syncResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		if len(resp.Data.Pairs) != 1 {
			t.Fatalf("expected 1 pair, got %d", len(resp.Data.Pairs))
		}
	})
}

// The server's WriteTimeout (15s in production) is shorter than the default 30s long-poll.
func TestSyncHandler_LongPollOutlivesServerWriteTimeout(t *testing.T) {
	const writeTimeout = 100 * time.Millisecond

	longPoll := func(t *testing.T, syncState *testSyncStateRepo, broadcaster *domainapproval.ApprovalSyncBroadcaster, timeout string) <-chan *http.Response {
		t.Helper()
		server := httptest.NewUnstartedServer(NewSyncHandler(newTestSyncService(&testQueryRepo{}, syncState, broadcaster), slog.New(slog.DiscardHandler)))
		server.Config.WriteTimeout = writeTimeout
		server.Start()
		t.Cleanup(server.Close)

		req, err := http.NewRequest(http.MethodGet, server.URL+"/api/approvals", nil)
		if err != nil {
			t.Fatalf("failed to build request: %v", err)
		}
		req.Header.Set("If-None-Match", `"v5"`)
		req.Header.Set("X-Long-Poll-Timeout", timeout)
		responses := make(chan *http.Response, 1)
		go func() {
			resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
			if err != nil {
				t.Errorf("the long-poll response was lost to the server write timeout: %v", err)
				close(responses)
				return
			}
			responses <- resp
		}()
		return responses
	}

	t.Run("returns 304 when the long-poll times out", func(t *testing.T) {
		resp, ok := <-longPoll(t, newTestSyncStateRepo(5), domainapproval.NewApprovalSyncBroadcaster(0), "1")
		if !ok {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusNotModified {
			t.Fatalf("expected 304, got %d", resp.StatusCode)
		}
	})

	t.Run("returns 200 when a change wakes the long-poll", func(t *testing.T) {
		syncState := newTestSyncStateRepo(5)
		versionChecked := make(chan struct{})
		syncState.afterGet = func() { close(versionChecked) }
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		responses := longPoll(t, syncState, broadcaster, "5")

		select {
		case <-versionChecked:
		case <-time.After(time.Second):
			t.Fatal("long poll did not check the current version")
		}
		time.Sleep(2 * writeTimeout)
		syncState.version.Store(6)
		broadcaster.Broadcast()

		resp, ok := <-responses
		if !ok {
			return
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		if etag := resp.Header.Get("ETag"); etag != `"v6"` {
			t.Fatalf("expected updated ETag, got %s", etag)
		}
	})
}

func TestSyncHandler_ClientDisconnect(t *testing.T) {
	t.Run("exits cleanly when client context is cancelled", func(t *testing.T) {
		syncState := newTestSyncStateRepo(5)
		queries := &testQueryRepo{}
		broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
		svc := newTestSyncService(queries, syncState, broadcaster)
		handler := NewSyncHandler(svc, slog.New(slog.DiscardHandler))

		ctx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil).WithContext(ctx)
		req.Header.Set("If-None-Match", `"v5"`)
		req.Header.Set("X-Long-Poll-Timeout", "30")
		rec := httptest.NewRecorder()

		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()

		handler.ServeHTTP(rec, req)
	})
}

// approval.long_poll.connections counts the long polls that wait for a change. It has no attributes.
func TestSyncHandler_LongPollConnectionsMetric(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(provider)
	t.Cleanup(func() {
		otel.SetMeterProvider(previous)
		_ = provider.Shutdown(context.Background())
	})

	syncState := newTestSyncStateRepo(5)
	broadcaster := domainapproval.NewApprovalSyncBroadcaster(0)
	handler := NewSyncHandler(newTestSyncService(&testQueryRepo{}, syncState, broadcaster), slog.New(slog.DiscardHandler))

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/approvals", nil).WithContext(ctx)
	req.Header.Set("If-None-Match", `"v5"`)
	req.Header.Set("X-Long-Poll-Timeout", "5")
	done := make(chan struct{})
	go func() {
		handler.ServeHTTP(httptest.NewRecorder(), req)
		close(done)
	}()

	waiting := waitForLongPollConnections(ctx, t, reader, 1)
	if waiting.Description != "Number of active long-poll connections" || waiting.Unit != "{connection}" {
		t.Fatalf("unexpected description %q or unit %q", waiting.Description, waiting.Unit)
	}

	syncState.version.Store(6)
	broadcaster.Broadcast()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("long poll did not wake after the version changed")
	}
	waitForLongPollConnections(ctx, t, reader, 0)
}

// waitForLongPollConnections collects until approval.long_poll.connections has the value want, and
// fails the test if that data point has any attribute.
func waitForLongPollConnections(ctx context.Context, t *testing.T, reader *sdkmetric.ManualReader, want int64) metricdata.Metrics {
	t.Helper()
	for {
		var resourceMetrics metricdata.ResourceMetrics
		if err := reader.Collect(ctx, &resourceMetrics); err != nil {
			t.Fatalf("collect metrics: %v", err)
		}
		for _, scopeMetrics := range resourceMetrics.ScopeMetrics {
			for _, metric := range scopeMetrics.Metrics {
				if metric.Name != "approval.long_poll.connections" {
					continue
				}
				sum, ok := metric.Data.(metricdata.Sum[int64])
				if !ok || len(sum.DataPoints) != 1 {
					t.Fatalf("approval.long_poll.connections must be an Int64 up-down counter with one series, got %#v", metric.Data)
				}
				if attrs := sum.DataPoints[0].Attributes; attrs.Len() != 0 {
					t.Fatalf("approval.long_poll.connections must have no attributes, got %v", attrs.ToSlice())
				}
				if sum.DataPoints[0].Value == want {
					return metric
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("approval.long_poll.connections did not reach %d", want)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestToSummaryIncludesApprovalPatterns(t *testing.T) {
	approval := &storage.ToolApproval{ToolName: "create_pull_request", ToolPattern: "issues.*", ParamsPattern: map[string]string{"repo": "acme/*"}}
	summary := toSummary(approval)
	if summary.ToolPattern != "issues.*" || summary.ParamsPattern["repo"] != "acme/*" {
		t.Fatalf("summary omitted pattern: %#v", summary)
	}

	summary = toSummary(&storage.ToolApproval{ToolName: "create_pull_request", ToolPattern: "create_pull_request"})
	if summary.ParamsPattern == nil || len(summary.ParamsPattern) != 0 {
		t.Fatalf("nil pattern must serialize as empty object: %#v", summary.ParamsPattern)
	}
}

func TestToSummaryIncludesReviewedArgumentNames(t *testing.T) {
	for name, tc := range map[string]struct {
		arguments map[string]any
		want      string
	}{
		"sorted names without values": {map[string]any{"title": "Fix bug", "repo": "acme/app"}, `"reviewed_argument_names":["repo","title"]`},
		"no arguments":                {nil, `"reviewed_argument_names":[]`},
	} {
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(toSummary(&storage.ToolApproval{ToolName: "create_pull_request", Arguments: tc.arguments}))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(encoded), tc.want) || strings.Contains(string(encoded), "acme/app") {
				t.Fatalf("summary = %s, want %s and no argument value", encoded, tc.want)
			}
		})
	}
}

func TestToSummaryProjectsApprovedAt(t *testing.T) {
	approvedAt := time.Date(2026, time.September, 4, 10, 11, 12, 345678900, time.UTC)
	tests := []struct {
		name       string
		status     storage.ApprovalStatus
		approvalAt *time.Time
		want       bool
	}{
		{name: "approved timestamp", status: storage.ApprovalStatusApproved, approvalAt: &approvedAt, want: true},
		{name: "approved record without timestamp", status: storage.ApprovalStatusApproved, want: false},
		{name: "pending omits timestamp", status: storage.ApprovalStatusPending, approvalAt: &approvedAt, want: false},
		{name: "denied omits timestamp", status: storage.ApprovalStatusDenied, approvalAt: &approvedAt, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary := toSummary(&storage.ToolApproval{Status: tt.status, ApprovedAt: tt.approvalAt})
			body, err := json.Marshal(summary)
			if err != nil {
				t.Fatalf("marshal summary: %v", err)
			}

			var decoded map[string]json.RawMessage
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatalf("unmarshal summary: %v", err)
			}
			encodedApprovedAt, present := decoded["approved_at"]

			if !tt.want {
				if summary.ApprovedAt != nil {
					t.Fatalf("unexpected approved_at: %v", summary.ApprovedAt)
				}
				if present {
					t.Fatalf("approved_at must be omitted, got %s", encodedApprovedAt)
				}
				return
			}

			if summary.ApprovedAt == nil || !summary.ApprovedAt.Equal(*tt.approvalAt) {
				t.Fatalf("approved_at = %v, want %v", summary.ApprovedAt, tt.approvalAt)
			}
			if !present {
				t.Fatal("approved_at must be serialized")
			}
			var decodedApprovedAt time.Time
			if err := json.Unmarshal(encodedApprovedAt, &decodedApprovedAt); err != nil {
				t.Fatalf("decode approved_at: %v", err)
			}
			if !decodedApprovedAt.Equal(*tt.approvalAt) {
				t.Fatalf("serialized approved_at = %v, want %v", decodedApprovedAt, tt.approvalAt)
			}
		})
	}
}
