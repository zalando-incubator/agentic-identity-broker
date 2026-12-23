package bootstrap

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/authorization"
	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
	extprocserver "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/server"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/extproc/fixtures"
)

// ContractBroker serves the broker endpoints that ExtProc calls, with answers taken from the
// End-User API contract and selected by subject token: token exchange, AuthZEN discovery and
// evaluation, and the approval API. It counts every exchange, evaluation and approval creation.
type ContractBroker struct {
	server *httptest.Server
	done   chan struct{}

	mu              sync.Mutex
	exchanges       map[string]fixtures.ContractReply
	evaluations     map[string]fixtures.ContractReply
	exchangeCount   map[string]int
	evaluationCount map[string]int
	approvalCreates int
}

// NewContractBroker starts a broker without configured answers. An exchange or evaluation for a
// subject token without an answer gets 400 invalid_request.
func NewContractBroker() *ContractBroker {
	b := &ContractBroker{
		done:            make(chan struct{}),
		exchanges:       map[string]fixtures.ContractReply{},
		evaluations:     map[string]fixtures.ContractReply{},
		exchangeCount:   map[string]int{},
		evaluationCount: map[string]int{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2/token", b.handleExchange)
	mux.HandleFunc("/.well-known/authzen-configuration", b.handleDiscovery)
	mux.HandleFunc("/access/v1/evaluation", b.handleEvaluation)
	mux.HandleFunc("/api/approvals", b.handleApprovals)
	b.server = httptest.NewServer(mux)
	return b
}

// URL returns the broker's base URL, which is also its PDP identifier.
func (b *ContractBroker) URL() string { return b.server.URL }

// Stop releases pending long-polls and closes the server.
func (b *ContractBroker) Stop() {
	close(b.done)
	b.server.CloseClientConnections()
	b.server.Close()
}

// SetExchange sets the token-exchange answer for a subject token.
func (b *ContractBroker) SetExchange(subjectToken string, reply fixtures.ContractReply) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.exchanges[subjectToken] = reply
}

// SetEvaluation sets the delegation-check answer for a subject token.
func (b *ContractBroker) SetEvaluation(subjectToken string, reply fixtures.ContractReply) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.evaluations[subjectToken] = reply
}

// ExchangeCount reports the exchanges received for a subject token.
func (b *ContractBroker) ExchangeCount(subjectToken string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.exchangeCount[subjectToken]
}

// EvaluationCount reports the delegation checks received for a subject token.
func (b *ContractBroker) EvaluationCount(subjectToken string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.evaluationCount[subjectToken]
}

// ApprovalCreateCount reports the approval creations received.
func (b *ContractBroker) ApprovalCreateCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.approvalCreates
}

func (b *ContractBroker) handleExchange(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeContractReply(w, fixtures.ContractReply{Status: http.StatusBadRequest, Body: map[string]string{"error": "invalid_request"}})
		return
	}
	token := r.PostForm.Get("subject_token")
	b.mu.Lock()
	b.exchangeCount[token]++
	reply, ok := b.exchanges[token]
	b.mu.Unlock()
	if !ok {
		reply = fixtures.ContractReply{Status: http.StatusBadRequest, Body: map[string]string{"error": "invalid_request"}}
	}
	if reply.CacheControl == "" {
		reply.CacheControl = "no-store"
	}
	writeContractReply(w, reply)
}

func (b *ContractBroker) handleDiscovery(w http.ResponseWriter, _ *http.Request) {
	writeContractReply(w, fixtures.ContractReply{Status: http.StatusOK, Body: map[string]string{
		"policy_decision_point":      b.server.URL,
		"access_evaluation_endpoint": b.server.URL + "/access/v1/evaluation",
	}})
}

func (b *ContractBroker) handleEvaluation(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Subject struct {
			ID string `json:"id"`
		} `json:"subject"`
	}
	if r.Header.Get("Authorization") == "" || json.NewDecoder(r.Body).Decode(&request) != nil {
		writeContractReply(w, fixtures.ContractReply{Status: http.StatusBadRequest, CacheControl: "no-store", Body: map[string]string{"error": "invalid_request"}})
		return
	}
	b.mu.Lock()
	b.evaluationCount[request.Subject.ID]++
	reply, ok := b.evaluations[request.Subject.ID]
	b.mu.Unlock()
	if !ok {
		reply = fixtures.ContractReply{Status: http.StatusBadRequest, CacheControl: "no-store", Body: map[string]string{"error": "invalid_request"}}
	}
	writeContractReply(w, reply)
}

// handleApprovals answers approval sync with an empty snapshot, holds long-polls until their
// timeout, and counts creations.
func (b *ContractBroker) handleApprovals(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.Header.Get("If-None-Match") != "" {
			select {
			case <-r.Context().Done():
			case <-b.done:
			case <-time.After(time.Second):
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"agent-subject-v1"`)
		writeContractReply(w, fixtures.ContractReply{Status: http.StatusOK, Body: map[string]any{"data": map[string]any{"pairs": []any{}}}})
	case http.MethodPost:
		b.mu.Lock()
		b.approvalCreates++
		b.mu.Unlock()
		writeContractReply(w, fixtures.ContractReply{Status: http.StatusCreated, Body: map[string]any{
			"data": map[string]string{"id": "agent-subject-approval", "approval_url": b.server.URL + "/approvals/agent-subject-approval"},
		}})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func writeContractReply(w http.ResponseWriter, reply fixtures.ContractReply) {
	w.Header().Set("Content-Type", "application/json")
	if reply.CacheControl != "" {
		w.Header().Set("Cache-Control", reply.CacheControl)
	}
	w.WriteHeader(reply.Status)
	_ = json.NewEncoder(w).Encode(reply.Body)
}

// RecordingAuthorizer passes every evaluation to the production OPA authorizer and keeps a
// JSON copy of the policy input's context member.
type RecordingAuthorizer struct {
	next authorization.Authorizer

	mu       sync.Mutex
	contexts []map[string]any
}

// Evaluate records the input's context and evaluates the policy.
func (a *RecordingAuthorizer) Evaluate(ctx context.Context, input authorization.OPAInput) (*authorization.OPADecision, error) {
	recorded := map[string]any{}
	if raw, err := json.Marshal(input["context"]); err == nil {
		_ = json.Unmarshal(raw, &recorded)
	}
	a.mu.Lock()
	a.contexts = append(a.contexts, recorded)
	a.mu.Unlock()
	return a.next.Evaluate(ctx, input)
}

// Stop stops the production authorizer.
func (a *RecordingAuthorizer) Stop(ctx context.Context) { a.next.Stop(ctx) }

// Contexts returns the recorded policy-input contexts in evaluation order.
func (a *RecordingAuthorizer) Contexts() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]map[string]any(nil), a.contexts...)
}

// Reset forgets the recorded contexts.
func (a *RecordingAuthorizer) Reset() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.contexts = nil
}

// StartAgainstBroker follows production startup like StartWithGrantContext, with the token
// endpoint, the approval API and the PDP at brokerURL. Every policy evaluation passes through the
// returned recorder. On failure it stops every server it started.
func (e *TestEnvironment) StartAgainstBroker(brokerURL string) (recorder *RecordingAuthorizer, err error) {
	defer func() {
		if err != nil {
			e.Stop()
		}
	}()
	e.MockOAuth2 = NewMockOAuth2Server()
	e.MockOAuth2.Start()
	e.Config.OAuth2.ClientCredentialsEndpoint = e.MockOAuth2.URL() + "/oauth/token"
	e.Config.OAuth2.TokenEndpoint = brokerURL + "/oauth2/token"
	e.Config.OAuth2.TLS.AllowHTTP = true
	if e.Config.ToolApprovals.Enabled {
		e.Config.ToolApprovals.URL = brokerURL
	}
	if e.Config.GrantContext.Enabled {
		e.Config.GrantContext.PolicyDecisionPoint = brokerURL
	}
	if err := extprocconfig.Validate(e.Config); err != nil {
		return nil, err
	}
	exchanger, err := extprocserver.NewTokenExchanger(e.Config, e.logger)
	if err != nil {
		return nil, err
	}
	e.exchanger = exchanger
	authorizer, err := NewOPAAuthorizer(e.Config, e.logger)
	if err != nil {
		return nil, err
	}
	recorder = &RecordingAuthorizer{next: authorizer}
	e.authorizer = recorder
	approvalGate, err := e.newApprovalGate(exchanger)
	if err != nil {
		return nil, err
	}
	svc, err := e.newServer(exchanger, recorder, approvalGate)
	if err != nil {
		return nil, err
	}
	if e.Config.GrantContext.Enabled {
		resolver, err := grantcontext.NewPermitResolverFromConfig(context.Background(), e.Config, exchanger, e.logger)
		if err != nil {
			return nil, err
		}
		e.grantContextResolver = resolver
		svc.WithPermitResolver(resolver)
	}
	if err := e.startGRPCServer(svc); err != nil {
		return nil, err
	}
	e.startApprovalSync()
	return recorder, nil
}
