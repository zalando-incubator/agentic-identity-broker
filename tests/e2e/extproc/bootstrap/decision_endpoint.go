package bootstrap

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

// DecisionRequest records one request that the decision endpoint received.
type DecisionRequest struct {
	Method string
	Path   string
	Header http.Header
	Body   []byte
}

// MockDecisionEndpoint is a test double for the decision endpoint of the assessment.
type MockDecisionEndpoint struct {
	server *httptest.Server
	done   chan struct{}

	mu       sync.Mutex
	status   int
	body     string
	delay    time.Duration
	abort    bool
	requests []DecisionRequest
}

// NewMockDecisionEndpoint starts a double that returns body with the status 200.
func NewMockDecisionEndpoint(body string) *MockDecisionEndpoint {
	m := &MockDecisionEndpoint{done: make(chan struct{}), status: http.StatusOK, body: body}
	m.server = httptest.NewServer(http.HandlerFunc(m.handle))
	return m
}

// URL returns the URL for the configuration key endpoint.
func (m *MockDecisionEndpoint) URL() string { return m.server.URL + "/v1/decisions" }

// Stop closes the server.
func (m *MockDecisionEndpoint) Stop() {
	close(m.done)
	m.server.Close()
}

// Respond sets the status and the body of each later response.
func (m *MockDecisionEndpoint) Respond(status int, body string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status, m.body = status, body
}

// Delay holds each later response for the duration, or until the client disconnects.
func (m *MockDecisionEndpoint) Delay(duration time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.delay = duration
}

// CloseConnections closes the connection of each later request without a response.
func (m *MockDecisionEndpoint) CloseConnections() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.abort = true
}

// Requests returns the received requests in their sequence.
func (m *MockDecisionEndpoint) Requests() []DecisionRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]DecisionRequest(nil), m.requests...)
}

func (m *MockDecisionEndpoint) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.requests = append(m.requests, DecisionRequest{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	status, response, delay, abort := m.status, m.body, m.delay, m.abort
	m.mu.Unlock()
	if abort {
		panic(http.ErrAbortHandler)
	}
	if delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			return
		case <-m.done:
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, response)
}
