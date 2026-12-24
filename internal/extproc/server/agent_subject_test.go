package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	httpv3 "github.com/envoyproxy/go-control-plane/envoy/type/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

func agentBinding(grantID string, version int64) ExchangeResultBinding {
	return ExchangeResultBinding{SubjectCategory: agentSubjectCategory, AgentID: "agent-uuid", Scopes: []string{"read"}, GrantID: grantID, GrantVersion: version}
}

func TestAgentBindingIsBoundToTheGrantRevision(t *testing.T) {
	handle := &tokenResultHandle{}
	require.True(t, handle.bindOnce(agentBinding("grant-1", 1)))
	assert.True(t, handle.bindOnce(agentBinding("grant-1", 1)), "the same revision reuses the result")
	assert.False(t, handle.bindOnce(agentBinding("grant-1", 2)), "a rewritten grant has a higher version and never reuses the result")
	assert.False(t, handle.bindOnce(agentBinding("grant-2", 1)), "a recreated grant has a new ID and never reuses the result")
	human := agentBinding("grant-1", 1)
	human.SubjectCategory = grantcontext.SubjectCategoryHuman
	assert.False(t, handle.bindOnce(human), "a result bound to an agent is never reused for a human")
}

func TestAgentBindingIsBoundToTheScopeSet(t *testing.T) {
	handle := &tokenResultHandle{}
	require.True(t, handle.bindOnce(agentBinding("grant-1", 1)))
	widened := agentBinding("grant-1", 1)
	widened.Scopes = []string{"read", "write"}
	assert.False(t, handle.bindOnce(widened), "a permit for other scopes under the same revision never reuses the result")
}

// bindingRecorder records the binding the server derives from a permit.
type bindingRecorder struct {
	binding ExchangeResultBinding
}

func (r *bindingRecorder) Exchange(context.Context, string, string) (ExchangeResult, error) {
	return ExchangeResult{}, nil
}

func (r *bindingRecorder) ExchangeBound(_ context.Context, _, _ string, _ *ExchangeResult, binding ExchangeResultBinding) (ExchangeResult, error) {
	r.binding = binding
	return ExchangeResult{}, nil
}

func (r *bindingRecorder) Shutdown() {}

func TestAgentPermitBindsTheGrantRevisionAndScopes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		grant grantcontext.Grant
		scope []string
	}{
		{"first grant", grantcontext.Grant{ID: "grant-1", Version: 1}, []string{"read"}},
		{"recreated grant restarts at version 1", grantcontext.Grant{ID: "grant-2", Version: 1}, []string{"read"}},
		{"same revision, other scopes", grantcontext.Grant{ID: "grant-1", Version: 1}, []string{"read", "write"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &bindingRecorder{}
			s := &Server{exchanger: recorder}
			state := &requestState{subjectToken: "subject", resourceURI: "https://mcp.example.com",
				grantContext: &grantcontext.Result{Context: grantcontext.Context{SubjectCategory: agentSubjectCategory,
					Agent: grantcontext.EntityRef{ID: "agent-uuid"}, Resource: grantcontext.Resource{Scopes: tc.scope}, Grant: tc.grant}}}
			_, err := s.exchangeWithGrantContext(context.Background(), state, nil)
			require.NoError(t, err)
			assert.Equal(t, ExchangeResultBinding{SubjectCategory: agentSubjectCategory, AgentID: "agent-uuid", Scopes: tc.scope,
				GrantID: tc.grant.ID, GrantVersion: tc.grant.Version}, recorder.binding,
				"the permit's grant ID, version and scopes all reach the binding")
		})
	}
}

func TestAgentExchangeIdentityMustMatchThePermit(t *testing.T) {
	binding := agentBinding("grant-1", 1)
	assert.True(t, ExchangeResult{AgentID: "agent-uuid", SubjectCategory: agentSubjectCategory}.matchesIdentity(binding))
	assert.False(t, ExchangeResult{AgentID: "agent-uuid", SubjectCategory: grantcontext.SubjectCategoryHuman}.matchesIdentity(binding),
		"a category mismatch between permit and exchange response fails closed")
	assert.False(t, ExchangeResult{AgentID: "agent-uuid"}.matchesIdentity(binding))
	assert.False(t, ExchangeResult{AgentID: "other-agent", SubjectCategory: agentSubjectCategory}.matchesIdentity(binding))
}

func agentSubjectExchanger(t *testing.T, status int, body map[string]any) *TokenExchanger {
	t.Helper()
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(broker.Close)
	te := &TokenExchanger{cfg: &extprocconfig.Config{OAuth2: extprocconfig.OAuth2Config{TokenEndpoint: broker.URL, ExchangeTimeout: time.Second},
		Cache: extprocconfig.CacheConfig{DefaultTTL: time.Minute, MaxTTL: time.Hour}}, client: broker.Client(),
		logger: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), cache: make(map[tokenCacheKey]*cachedToken)}
	te.assertion.Store(&assertionState{value: "ASSERTION"})
	return te
}

func TestExchangeCarriesTheBrokersSubjectCategory(t *testing.T) {
	te := agentSubjectExchanger(t, http.StatusOK, map[string]any{"access_token": "eyJ.stored.jwt", "expires_in": 3600, "agent_id": "agent-uuid", "subject_category": "agent"})
	result, _, err := te.doExchange(context.Background(), "subject", "https://mcp.example.com")
	require.NoError(t, err)
	assert.Equal(t, agentSubjectCategory, result.SubjectCategory)
	assert.Empty(t, result.Principal)

	invalid := agentSubjectExchanger(t, http.StatusOK, map[string]any{"access_token": "token", "subject_category": "robot"})
	_, _, err = invalid.doExchange(context.Background(), "subject", "https://mcp.example.com")
	var operationErr *OperationError
	require.ErrorAs(t, err, &operationErr)
	assert.Equal(t, KindInvalidResponse, operationErr.Metadata().Kind(), "an unknown category is an invalid broker response")
}

func TestAgentSubjectDenialRecordHasAnEventAndNoCredential(t *testing.T) {
	var logs bytes.Buffer
	s := &Server{cfg: &extprocconfig.Config{}, logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	brokerErr := &BrokerExchangeError{StatusCode: 403, Code: "access_denied", Description: "the linked service account is not ready", SubjectCategory: "agent"}
	_, _ = s.exchangeErrorResponse(context.Background(), NewOperationError(brokerErr.Metadata(), brokerErr), nil)
	var record map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
	assert.Equal(t, "extproc.token_exchange.agent_subject_denied", record["event"])
	assert.Equal(t, "agent", record["subject_category"])
	assert.NotContains(t, record, "principal")
	for _, credential := range []string{"eyJ", "Bearer", "subject_token", "access_token"} {
		assert.NotContains(t, logs.String(), credential, "the denial record carries no credential")
	}
}

func TestExchangeResponseForAnAgentSubjectDenial(t *testing.T) {
	evidence.ForTest(t, "gateway-token-exchange.agent-subject.exchange-denial-body")
	s := &Server{cfg: &extprocconfig.Config{}, logger: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))}
	for _, tc := range []struct {
		name       string
		brokerErr  *BrokerExchangeError
		wantStatus httpv3.StatusCode
		wantBody   string
	}{
		{"agent-subject denial", &BrokerExchangeError{StatusCode: 403, Code: "access_denied", Description: "the linked service account is not ready", SubjectCategory: "agent"},
			httpv3.StatusCode_Forbidden, `{"error":"access_denied","error_description":"the linked service account is not ready"}`},
		{"other denial without consent link", &BrokerExchangeError{StatusCode: 403, Code: "access_denied", Description: "impersonation not permitted"},
			httpv3.StatusCode_InternalServerError, `{"error":"token_exchange_failed","error_description":"token exchange request failed"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, _ := s.exchangeErrorResponse(context.Background(), NewOperationError(tc.brokerErr.Metadata(), tc.brokerErr), nil)
			immediate := response.GetImmediateResponse()
			require.NotNil(t, immediate)
			assert.Equal(t, tc.wantStatus, immediate.Status.Code)
			assert.JSONEq(t, tc.wantBody, string(immediate.Body))
			for _, header := range immediate.Headers.SetHeaders {
				assert.NotEqual(t, "www-authenticate", header.Header.Key, "no re-authentication challenge")
			}
		})
	}
}

func TestDelegationDenialForAnAgentHasNoConsentLink(t *testing.T) {
	evidence.ForTest(t, "gateway-token-exchange.agent-subject.delegation-denial-body")
	s := &Server{cfg: &extprocconfig.Config{}, logger: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))}
	denied := &grantcontext.DeniedError{Code: "grant_missing", SubjectCategory: grantcontext.SubjectCategoryAgent}
	exchangeErr := NewOperationError(NewErrorMetadata(OperationExchange, KindRejected, DependencyBroker, 403, "access_denied"),
		&BrokerExchangeError{StatusCode: 403, Code: "access_denied", Description: "the agent holds no grant for its own use", SubjectCategory: "agent"})
	response, diagnostic := s.grantContextFailureResponse(context.Background(), denied, exchangeErr, nil)
	immediate := response.GetImmediateResponse()
	require.NotNil(t, immediate)
	assert.Equal(t, httpv3.StatusCode_Forbidden, immediate.Status.Code)
	assert.JSONEq(t, `{"error":"access_denied","error_description":"delegation denied: grant_missing"}`, evidence.Fact(t, "body", string(immediate.Body)))
	assert.Len(t, immediate.Headers.SetHeaders, 1, "only content-type: no challenge")
	assert.Equal(t, DetailGrantContextDenied, diagnostic.Detail())
	assert.Equal(t, RecoveryFixConfiguration, diagnostic.RecoveryAction(), "an administrator repairs an agent's grant, link or account")
	assert.Equal(t, TargetNone, diagnostic.RecoveryTarget())

	human := &grantcontext.DeniedError{Code: "grant_missing", ConsentURL: "https://broker.example/consent", SubjectCategory: grantcontext.SubjectCategoryHuman}
	_, humanDiagnostic := s.grantContextFailureResponse(context.Background(), human, nil, nil)
	assert.Equal(t, RecoveryReconsent, humanDiagnostic.RecoveryAction())
	assert.Equal(t, TargetConsent, humanDiagnostic.RecoveryTarget())
}

func TestDelegationDenialLogForAnAgentNamesConfigurationRecovery(t *testing.T) {
	for _, tc := range []struct {
		category       string
		action, target string
	}{
		{grantcontext.SubjectCategoryAgent, string(RecoveryFixConfiguration), string(TargetNone)},
		{grantcontext.SubjectCategoryHuman, string(RecoveryReconsent), string(TargetConsent)},
	} {
		t.Run(tc.category, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			denied := &grantcontext.DeniedError{Code: "grant_missing", SubjectCategory: tc.category}
			s := &Server{grantContextResolver: observedGrantResolver{err: denied}}
			_, err := s.resolveGrantContext(context.Background(), logger, "subject-token", "https://resource.example")
			require.ErrorIs(t, err, denied)
			var record map[string]any
			require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
			assert.Equal(t, "extproc.grant_context.denied", record["event"])
			assert.Equal(t, tc.action, record["token_exchange.recovery_action"])
			assert.Equal(t, tc.target, record["token_exchange.recovery_target"])
		})
	}
}

func TestPolicyInputCarriesTheReceivedCategoryInBothModes(t *testing.T) {
	permit := &grantcontext.Result{Context: grantcontext.Context{SubjectCategory: grantcontext.SubjectCategoryAgent,
		Agent: grantcontext.EntityRef{ID: "agent-uuid"}, Grant: grantcontext.Grant{ID: "grant-1", Version: 1}}}
	enabled := contextInputFromGrantContext(permit, "")
	assert.Equal(t, "agent", enabled.SubjectCategory)
	assert.Empty(t, enabled.Principal, "no principal reaches the policy for an agent")

	disabled := (&requestState{subjectCategory: "agent", grantedPermissionSets: map[string][]string{"set": {"svc"}}}).policyContext()
	assert.Equal(t, "agent", disabled.SubjectCategory)
	assert.Empty(t, disabled.Principal)
	headerOnly := (&requestState{}).policyContext()
	assert.Empty(t, headerOnly.SubjectCategory, "the gateway never defaults the category")
	raw, err := json.Marshal(headerOnly)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "subject_category")
}

func TestAbsentSubjectCategoryFromAnOlderBrokerMatchesHuman(t *testing.T) {
	human := ExchangeResultBinding{SubjectCategory: grantcontext.SubjectCategoryHuman, Principal: "user@example.com", AgentID: "agent-uuid"}
	absent := human
	absent.SubjectCategory = ""
	agent := ExchangeResultBinding{SubjectCategory: agentSubjectCategory, AgentID: "agent-uuid"}
	agentWithoutCategory := agent
	agentWithoutCategory.SubjectCategory = ""

	older := ExchangeResult{Principal: "user@example.com", AgentID: "agent-uuid"}
	assert.True(t, older.matchesIdentity(human), "an older broker's exchange response matches a human permit of a newer broker")
	newer := ExchangeResult{SubjectCategory: grantcontext.SubjectCategoryHuman, Principal: "user@example.com", AgentID: "agent-uuid"}
	assert.True(t, newer.matchesIdentity(absent), "a newer broker's exchange response matches an older broker's permit")
	agentResult := ExchangeResult{SubjectCategory: agentSubjectCategory, AgentID: "agent-uuid"}
	assert.False(t, agentResult.matchesIdentity(agentWithoutCategory), "an agent never matches an absent category")
	assert.False(t, (ExchangeResult{AgentID: "agent-uuid"}).matchesIdentity(agent))

	handle := &tokenResultHandle{}
	require.True(t, handle.bindOnce(absent))
	assert.True(t, handle.bindOnce(human), "a result claimed under an older broker's permit stays reusable for the same human")
	agentHandle := &tokenResultHandle{}
	require.True(t, agentHandle.bindOnce(agent))
	assert.False(t, agentHandle.bindOnce(agentWithoutCategory))
}
