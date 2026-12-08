package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/routing"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHandleHealth_IncludesComponentHealth(t *testing.T) {
	server := &Server{
		config: ServerConfig{
			HealthComponents: func() map[string]string {
				return map[string]string{"upstream_jwks": "degraded"}
			},
		},
		healthState: int32(HealthStateHealthy),
		startTime:   time.Now().Add(-2 * time.Minute),
		logger:      slog.New(slog.DiscardHandler),
	}

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	server.handleHealth().ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var response HealthResponse
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&response))
	assert.Equal(t, "healthy", response.Status)
	assert.Equal(t, "degraded", response.Components["upstream_jwks"])
}

func TestHandleHealth_UsesCurrentServerStartTime(t *testing.T) {
	server := &Server{
		healthState: int32(HealthStateHealthy),
		logger:      slog.New(slog.DiscardHandler),
	}

	handler := server.handleHealth()
	server.startTime = time.Now().Add(-2 * time.Second)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var response HealthResponse
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&response))
	assert.GreaterOrEqual(t, response.UptimeSeconds, int64(1))
	assert.Less(t, response.UptimeSeconds, int64(10))
}

func TestServerServe_HealthRouteRemainsReachableWithRootSPA(t *testing.T) {
	evidence.ForTest(t, "deployment.health.beside-spa")
	logger := slog.New(slog.DiscardHandler)
	staticPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(staticPath, "index.html"), []byte("index"), 0o600))

	server := NewServer(ServerConfig{}, func(router chi.Router) {
		routing.SetupEnduserRoutes(router, &app.EnduserHandlers{
			SPA: handlers.NewSPAHandler(staticPath, logger),
		}, routing.EnduserRouteConfig{Logger: logger})
	}, logger)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(context.Background(), listener)
	}()

	url := "http://" + listener.Addr().String() + "/health"
	require.Eventually(t, func() bool {
		response, err := getWithoutKeepAlive(url)
		if err != nil {
			return false
		}
		defer func() { _ = response.Body.Close() }()
		return response.StatusCode == http.StatusOK
	}, time.Second, 10*time.Millisecond)

	require.NoError(t, server.Shutdown(context.Background(), time.Second))
	require.NoError(t, <-serveErr)
}

func TestHandleReady_WaitsForTheReadinessGate(t *testing.T) {
	ready := false
	server := &Server{
		config:      ServerConfig{Ready: func() bool { return ready }},
		healthState: int32(HealthStateHealthy),
		startTime:   time.Now(),
		logger:      slog.New(slog.DiscardHandler),
	}
	get := func() (int, string) {
		rec := httptest.NewRecorder()
		server.handleReady().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))
		var response HealthResponse
		require.NoError(t, json.NewDecoder(rec.Body).Decode(&response))
		return rec.Code, response.Status
	}

	code, status := get()
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Equal(t, "starting", status)

	healthRec := httptest.NewRecorder()
	server.handleHealth().ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	assert.Equal(t, http.StatusOK, healthRec.Code, "liveness does not wait for readiness")

	ready = true
	code, status = get()
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "healthy", status)

	server.healthState = int32(HealthStateShuttingDown)
	code, status = get()
	assert.Equal(t, http.StatusServiceUnavailable, code)
	assert.Equal(t, "shutting_down", status)
}

func TestServerServe_ReadyRouteRemainsReachableWithRootSPA(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	staticPath := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(staticPath, "index.html"), []byte("index"), 0o600))

	server := NewServer(ServerConfig{Ready: func() bool { return true }}, func(router chi.Router) {
		routing.SetupEnduserRoutes(router, &app.EnduserHandlers{
			SPA: handlers.NewSPAHandler(staticPath, logger),
		}, routing.EnduserRouteConfig{Logger: logger})
	}, logger)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- server.Serve(context.Background(), listener)
	}()

	url := "http://" + listener.Addr().String() + "/ready"
	require.Eventually(t, func() bool {
		response, err := getWithoutKeepAlive(url)
		if err != nil {
			return false
		}
		defer func() { _ = response.Body.Close() }()
		return response.StatusCode == http.StatusOK && response.Header.Get("Content-Type") == "application/json"
	}, time.Second, 10*time.Millisecond)

	require.NoError(t, server.Shutdown(context.Background(), time.Second))
	require.NoError(t, <-serveErr)
}

func TestServerServe_NoReadyRouteWithoutAReadinessGate(t *testing.T) {
	server := NewServer(ServerConfig{Name: "admin"}, func(chi.Router) {}, slog.New(slog.DiscardHandler))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(context.Background(), listener) }()

	base := "http://" + listener.Addr().String()
	require.Eventually(t, func() bool {
		response, err := getWithoutKeepAlive(base + "/health")
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == http.StatusOK
	}, time.Second, 10*time.Millisecond)
	response, err := getWithoutKeepAlive(base + "/ready")
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusNotFound, response.StatusCode)

	require.NoError(t, server.Shutdown(context.Background(), time.Second))
	require.NoError(t, <-serveErr)
}

// getWithoutKeepAlive leaves no idle or unused connection behind: http.Server.Shutdown waits up to
// five seconds for a connection that has not sent a request, which outlasts these tests' deadline.
func getWithoutKeepAlive(url string) (*http.Response, error) {
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	return client.Get(url)
}
