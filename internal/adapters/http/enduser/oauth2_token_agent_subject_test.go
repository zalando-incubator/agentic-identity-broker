package enduser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/telemetry"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

const storedJWTSentinel = "eyJ.STORED_JWT_SENTINEL.sig"

func agentExchangeAuthorization() tokenexchange.AuthorizationRef {
	return tokenexchange.AuthorizationRef{
		SubjectCategory:  id.SubjectCategoryAgent,
		AgentID:          id.MustParseAgentID("550e8400-e29b-41d4-a716-446655440000"),
		GrantID:          id.MustParseGrantID("aa0e8400-e29b-41d4-a716-446655440030"),
		GrantVersion:     1,
		ServiceAccountID: id.MustParseServiceAccountID("990e8400-e29b-41d4-a716-446655440040"),
	}
}

func agentExchangeRecord(t *testing.T, logs *bytes.Buffer) map[string]any {
	t.Helper()
	var record map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &record))
	return record
}

func recordKeys(record map[string]any) []string {
	keys := make([]string, 0, len(record))
	for key := range record {
		keys = append(keys, key)
	}
	return keys
}

func TestAgentSubjectExchangeSuccessRendersTheStoredJWTAndAuditsTheAccount(t *testing.T) {
	var logs bytes.Buffer
	handler := &OAuth2TokenHandler{Logger: slog.New(telemetry.NewPrincipalPolicyHandler(slog.NewJSONHandler(&logs, nil)))}
	response := tokenexchange.NewTokenExchangeResponseFull(storedJWTSentinel, "Bearer", tokenexchange.AccessTokenType, "", "", ptr.To(int64(2642395)))
	response.AgentID = "550e8400-e29b-41d4-a716-446655440000"
	response.SubjectCategory = id.SubjectCategoryAgent
	response.GrantedPermissionSets = map[string][]string{"770e8400-e29b-41d4-a716-446655440001": {"880e8400-e29b-41d4-a716-446655440010"}}
	response.ExcessScopes = []string{"write"}
	response.Service = tokenexchange.ServiceRef{ID: id.MustParseServiceID("880e8400-e29b-41d4-a716-446655440010")}
	response.Authorization = agentExchangeAuthorization()
	ctx, span := otel.Tracer("tokenexchange-test").Start(context.Background(), "tokenexchange.exchange")
	writer := httptest.NewRecorder()
	handler.writeTokenExchangeSuccess(ctx, span, writer, response, tokenexchange.ExchangeThirdParty)
	span.End()

	require.Equal(t, http.StatusOK, writer.Code)
	assert.JSONEq(t, `{"access_token":"`+storedJWTSentinel+`","token_type":"Bearer",
		"issued_token_type":"urn:ietf:params:oauth:token-type:access_token","expires_in":2642395,
		"granted_permission_sets":{"770e8400-e29b-41d4-a716-446655440001":["880e8400-e29b-41d4-a716-446655440010"]},
		"agent_id":"550e8400-e29b-41d4-a716-446655440000","subject_category":"agent"}`, writer.Body.String())

	record := agentExchangeRecord(t, &logs)
	assert.ElementsMatch(t, []string{"time", "level", "msg", "event", "token_exchange.outcome", "token_exchange.recovery_action",
		"token_exchange.recovery_target", "token_exchange.exchange_kind", "token_exchange.service.id", "token_exchange.subject_category",
		"token_exchange.agent.id", "token_exchange.grant.id", "token_exchange.grant.version", "token_exchange.service_account.id",
		"service_id", "agent_id", "grant_id", "excess_scopes"}, recordKeys(record))
	assert.Equal(t, "token_exchange.token.exchanged", record["event"])
	assert.Equal(t, record["token_exchange.agent.id"], record["agent_id"])
	assert.Equal(t, record["token_exchange.grant.id"], record["grant_id"])
	assert.Equal(t, "INFO", record["level"])
	assert.Equal(t, "agent", record["token_exchange.subject_category"])
	assert.Equal(t, []any{"write"}, record["excess_scopes"])
	assert.NotContains(t, logs.String(), storedJWTSentinel, "no record contains the stored JWT")
}

func TestAgentSubjectExchangeDenialCarriesCategoryWithoutConsentLink(t *testing.T) {
	var logs bytes.Buffer
	handler := &OAuth2TokenHandler{Logger: slog.New(telemetry.NewPrincipalPolicyHandler(slog.NewJSONHandler(&logs, nil)))}
	const description = "the agent links no service account for the requested service"
	err := tokenexchange.NewAccessDeniedError(description).WithObservation(
		tokenexchange.NewDiagnosticFor(id.SubjectCategoryAgent, tokenexchange.StageGrantAuthorization, tokenexchange.DetailAccountLinkMissing),
		tokenexchange.ServiceRef{ID: id.NewServiceID()}, agentExchangeAuthorization())
	ctx, span := otel.Tracer("tokenexchange-test").Start(context.Background(), "tokenexchange.exchange")
	writer := httptest.NewRecorder()
	handler.writeTokenExchangeFailure(ctx, span, writer, err, tokenexchange.NewDiagnostic(tokenexchange.StageExchangeRouting, tokenexchange.DetailInternalUnclassified))
	span.End()

	require.Equal(t, http.StatusForbidden, writer.Code)
	assert.Equal(t, "no-store", writer.Header().Get("Cache-Control"))
	assert.JSONEq(t, `{"error":"access_denied","error_description":"`+description+`","subject_category":"agent"}`, writer.Body.String())
	record := agentExchangeRecord(t, &logs)
	assert.Equal(t, "token_exchange.token.exchange_failed", record["event"])
	assert.Equal(t, "WARN", record["level"], "a fail-closed denial is logged at Warn")
	assert.Equal(t, "account_link_missing", record["token_exchange.failure_detail"])
	assert.Equal(t, "agent_delegation", record["token_exchange.recovery_target"])
	assert.NotContains(t, record, "principal")
}

func TestHumanExchangeDenialHasNoCategoryOnTheErrorBody(t *testing.T) {
	handler := &OAuth2TokenHandler{Logger: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))}
	err := tokenexchange.NewAccessDeniedError("denied").WithErrorURI("https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000").WithObservation(
		tokenexchange.NewDiagnostic(tokenexchange.StageGrantAuthorization, tokenexchange.DetailGrantMissing), tokenexchange.ServiceRef{},
		tokenexchange.AuthorizationRef{SubjectCategory: id.SubjectCategoryHuman, Principal: "alice@example.com"})
	ctx, span := otel.Tracer("tokenexchange-test").Start(context.Background(), "tokenexchange.exchange")
	writer := httptest.NewRecorder()
	handler.writeTokenExchangeFailure(ctx, span, writer, err, tokenexchange.NewDiagnostic(tokenexchange.StageExchangeRouting, tokenexchange.DetailInternalUnclassified))
	span.End()
	var body map[string]any
	require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &body))
	assert.NotContains(t, body, "subject_category")
	assert.Equal(t, "https://broker.example.com/agents/550e8400-e29b-41d4-a716-446655440000", body["error_uri"])
}

func TestAgentSubjectExchangeDependencyFailureIsLoggedAtError(t *testing.T) {
	var logs bytes.Buffer
	handler := &OAuth2TokenHandler{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	err := tokenexchange.NewServerErrorWithCause("failed", errors.New("connection refused")).WithObservation(
		tokenexchange.NewDiagnostic(tokenexchange.StageGrantAuthorization, tokenexchange.DetailAccountRepositoryUnavailable),
		tokenexchange.ServiceRef{}, agentExchangeAuthorization())
	ctx, span := otel.Tracer("tokenexchange-test").Start(context.Background(), "tokenexchange.exchange")
	writer := httptest.NewRecorder()
	handler.writeTokenExchangeFailure(ctx, span, writer, err, tokenexchange.NewDiagnostic(tokenexchange.StageExchangeRouting, tokenexchange.DetailInternalUnclassified))
	span.End()
	require.Equal(t, http.StatusInternalServerError, writer.Code)
	assert.NotContains(t, writer.Body.String(), "subject_category", "only an agent-subject denial carries the member")
	assert.Equal(t, "ERROR", agentExchangeRecord(t, &logs)["level"])
}

func TestAgentSubjectExchangeTokenRequestFailures(t *testing.T) {
	const sentinel = "SENTINEL_ASSERTION_AND_PROVIDER_TEXT"
	base := []string{"time", "level", "msg", "event", "token_exchange.outcome", "token_exchange.recovery_action",
		"token_exchange.recovery_target", "token_exchange.exchange_kind", "token_exchange.failure_stage", "token_exchange.failure_detail",
		"token_exchange.service.id", "token_exchange.subject_category", "token_exchange.agent.id", "token_exchange.grant.id",
		"token_exchange.grant.version", "token_exchange.service_account.id", "service_id", "agent_id", "grant_id"}
	session := []string{"token_exchange.session.operation", "token_exchange.session.detail", "token_exchange.session.kind", "token_exchange.session.dependency"}
	metadata := func(detail oauth2session.ErrorDetail, dependency oauth2session.Dependency) oauth2session.ErrorMetadata {
		return oauth2session.NewErrorMetadata(oauth2session.OperationServiceAccountToken, detail).WithDependency(dependency)
	}
	for _, tc := range []struct {
		class      model.TokenRequestFailureClass
		detail     tokenexchange.FailureDetail
		cause      error
		keys       []string
		target     string
		dependency any
		oauthCode  any
	}{
		{model.TokenRequestProviderUnavailable, tokenexchange.DetailProviderUnavailable,
			oauth2session.NewOperationError(metadata(oauth2session.DetailProviderUnavailable, oauth2session.DependencyProvider), errors.New(sentinel)),
			session, "none", "provider", nil},
		{model.TokenRequestProviderClientRejected, tokenexchange.DetailProviderClientRejected,
			oauth2session.NewOperationError(metadata(oauth2session.DetailProviderClientRejected, oauth2session.DependencyProvider).WithProviderResponse(http.StatusUnauthorized, "invalid_client"), errors.New(sentinel)),
			append([]string{"token_exchange.session.status_code", "token_exchange.session.oauth_code"}, session...), "service_account", "provider", "invalid_client"},
		{model.TokenRequestProviderRejected, tokenexchange.DetailProviderRejected,
			oauth2session.NewOperationError(metadata(oauth2session.DetailProviderRejected, oauth2session.DependencyProvider).WithProviderResponse(http.StatusBadRequest, sentinel), errors.New(sentinel)),
			append([]string{"token_exchange.session.status_code", "token_exchange.session.oauth_code"}, session...), "service_account", "provider", "unknown"},
		{model.TokenRequestProviderResponseInvalid, tokenexchange.DetailProviderResponseInvalid,
			oauth2session.NewOperationError(metadata(oauth2session.DetailProviderResponseInvalid, oauth2session.DependencyProvider).WithProviderResponse(http.StatusOK, ""), errors.New(sentinel)),
			append([]string{"token_exchange.session.status_code"}, session...), "none", "provider", nil},
		{model.TokenRequestSigningFailed, tokenexchange.DetailProviderUnavailable,
			oauth2session.NewOperationError(metadata(oauth2session.DetailProviderUnavailable, oauth2session.DependencySigning), errors.New(sentinel)),
			session, "none", "signing", nil},
		{model.TokenRequestCredentialUnreadable, tokenexchange.DetailAccountDecryptionFailed,
			oauth2session.ErrServiceAccountDecryption, nil, "broker_configuration", nil, nil},
		{model.TokenRequestConfiguration, tokenexchange.DetailSessionConfiguration,
			oauth2session.NewOperationError(metadata(oauth2session.DetailConfiguration, oauth2session.DependencyNone), errors.New(sentinel)),
			session, "service_account", "none", nil},
	} {
		t.Run(string(tc.class), func(t *testing.T) {
			var logs bytes.Buffer
			handler := &OAuth2TokenHandler{Logger: slog.New(telemetry.NewPrincipalPolicyHandler(slog.NewJSONHandler(&logs, nil)))}
			stage := tokenexchange.StageRefresh
			if tc.class == model.TokenRequestCredentialUnreadable {
				stage = tokenexchange.StageSessionLookup
			}
			err := tokenexchange.NewServerErrorWithCause(sentinel, tc.cause).WithObservation(
				tokenexchange.NewDiagnosticFor(id.SubjectCategoryAgent, stage, tc.detail), tokenexchange.ServiceRef{ID: id.NewServiceID()}, agentExchangeAuthorization())
			ctx, span := otel.Tracer("tokenexchange-test").Start(context.Background(), "tokenexchange.exchange")
			writer := httptest.NewRecorder()
			handler.writeTokenExchangeFailure(ctx, span, writer, err, tokenexchange.NewDiagnostic(tokenexchange.StageExchangeRouting, tokenexchange.DetailInternalUnclassified))
			span.End()

			require.Equal(t, http.StatusInternalServerError, writer.Code)
			var body map[string]any
			require.NoError(t, json.Unmarshal(writer.Body.Bytes(), &body))
			assert.ElementsMatch(t, []string{"error", "error_description"}, recordKeys(body), "no error_uri and no subject_category")
			assert.Equal(t, "server_error", body["error"])
			assert.NotContains(t, writer.Body.String(), sentinel)

			record := agentExchangeRecord(t, &logs)
			assert.ElementsMatch(t, append(append([]string{}, base...), tc.keys...), recordKeys(record))
			assert.Equal(t, "token_exchange.token.exchange_failed", record["event"])
			assert.Equal(t, "ERROR", record["level"])
			assert.Equal(t, string(tc.detail), record["token_exchange.failure_detail"])
			assert.Equal(t, string(stage), record["token_exchange.failure_stage"])
			assert.Equal(t, tc.target, record["token_exchange.recovery_target"])
			assert.Equal(t, tc.dependency, record["token_exchange.session.dependency"])
			assert.Equal(t, tc.oauthCode, record["token_exchange.session.oauth_code"])
			assert.NotContains(t, logs.String(), sentinel)
		})
	}
}
