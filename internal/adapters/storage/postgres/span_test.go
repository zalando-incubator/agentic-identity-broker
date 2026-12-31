package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func recordStorageSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		require.NoError(t, provider.Shutdown(context.Background()))
	})
	return recorder
}

func spanAttributes(span sdktrace.ReadOnlySpan) map[string]string {
	attributes := make(map[string]string, len(span.Attributes()))
	for _, keyValue := range span.Attributes() {
		attributes[string(keyValue.Key)] = keyValue.Value.AsString()
	}
	return attributes
}

// assertStorageSpanResult checks the status, error.type and storage.outcome of a finished span.
// An empty wantErrorType or wantOutcome means the attribute must be absent.
func assertStorageSpanResult(t *testing.T, span sdktrace.ReadOnlySpan, wantStatus codes.Code, wantErrorType, wantOutcome string) {
	t.Helper()
	assert.Equal(t, trace.SpanKindClient, span.SpanKind())
	assert.Equal(t, wantStatus, span.Status().Code)
	assert.Empty(t, span.Events(), "storage errors must not become span events")

	attributes := spanAttributes(span)
	assert.Equal(t, "postgresql", attributes["db.system"])
	assertOptionalAttribute(t, attributes, "error.type", wantErrorType)
	assertOptionalAttribute(t, attributes, "storage.outcome", wantOutcome)
}

// requireOneStorageSpan returns the only span the recorder has ended, after checking its name.
func requireOneStorageSpan(t *testing.T, recorder *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()
	spans := recorder.Ended()
	require.Len(t, spans, 1)
	assert.Equal(t, name, spans[0].Name())
	return spans[0]
}

func assertOptionalAttribute(t *testing.T, attributes map[string]string, key, want string) {
	t.Helper()
	if want == "" {
		assert.NotContains(t, attributes, key)
		return
	}
	assert.Equal(t, want, attributes[key], key)
}

func TestStartStorageSpan_RecordsResult(t *testing.T) {
	const credential = "postgres://broker:s3cret@db.internal/broker"
	cause := errors.New("dial " + credential)

	tests := []struct {
		name           string
		err            error
		callerCanceled bool
		wantStatus     codes.Code
		wantErrorType  string
		wantOutcome    string
	}{
		{name: "success", wantStatus: codes.Unset},
		{
			name:          "connection failure",
			err:           storage.NewStorageError("Op", storage.ErrorKindConnection, cause, "query failed"),
			wantStatus:    codes.Error,
			wantErrorType: "connection",
		},
		{
			name:          "timeout",
			err:           storage.NewStorageError("Op", storage.ErrorKindTimeout, context.DeadlineExceeded, "timed out"),
			wantStatus:    codes.Error,
			wantErrorType: "timeout",
		},
		{
			name:          "unknown storage error",
			err:           storage.NewStorageError("Op", storage.ErrorKindUnknown, cause, "unexpected"),
			wantStatus:    codes.Error,
			wantErrorType: "unknown",
		},
		{
			name:          "error without a storage kind",
			err:           cause,
			wantStatus:    codes.Error,
			wantErrorType: "unknown",
		},
		{
			name:        "row not found",
			err:         storage.NewStorageError("Op", storage.ErrorKindNotFound, ports.ErrNotFound, "not found"),
			wantStatus:  codes.Unset,
			wantOutcome: "not_found",
		},
		{
			name:        "conflict",
			err:         storage.NewStorageError("Op", storage.ErrorKindConflict, cause, "conflict"),
			wantStatus:  codes.Unset,
			wantOutcome: "conflict",
		},
		{
			name:        "rejected input",
			err:         storage.NewStorageError("Op", storage.ErrorKindValidation, nil, "ID cannot be empty"),
			wantStatus:  codes.Unset,
			wantOutcome: "validation",
		},
		{
			name:           "canceled by the caller",
			err:            storage.NewStorageError("Op", storage.ErrorKindConnection, fmt.Errorf("query: %w", context.Canceled), "query failed"),
			callerCanceled: true,
			wantStatus:     codes.Unset,
			wantOutcome:    "canceled",
		},
		{
			name:           "bad connection after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindConnection, driver.ErrBadConn, "query failed"),
			callerCanceled: true,
			wantStatus:     codes.Unset,
			wantOutcome:    "canceled",
		},
		{
			name:           "bad connection with another kind after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindUnknown, driver.ErrBadConn, "failed to lock rows"),
			callerCanceled: true,
			wantStatus:     codes.Unset,
			wantOutcome:    "canceled",
		},
		{
			name:           "commit of a rolled back transaction after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindConnection, sql.ErrTxDone, "failed to commit"),
			callerCanceled: true,
			wantStatus:     codes.Unset,
			wantOutcome:    "canceled",
		},
		{
			name:          "bad connection without a cancellation",
			err:           storage.NewStorageError("Op", storage.ErrorKindConnection, driver.ErrBadConn, "query failed"),
			wantStatus:    codes.Error,
			wantErrorType: "connection",
		},
		{
			name:           "connection failure after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindConnection, cause, "query failed"),
			callerCanceled: true,
			wantStatus:     codes.Error,
			wantErrorType:  "connection",
		},
		{
			name:           "undecodable value after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindUnknown, cause, "failed to unmarshal"),
			callerCanceled: true,
			wantStatus:     codes.Error,
			wantErrorType:  "unknown",
		},
		{
			name:           "timeout after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindTimeout, context.DeadlineExceeded, "timed out"),
			callerCanceled: true,
			wantStatus:     codes.Error,
			wantErrorType:  "timeout",
		},
		{
			name:           "row not found after the caller canceled",
			err:            storage.NewStorageError("Op", storage.ErrorKindNotFound, ports.ErrNotFound, "not found"),
			callerCanceled: true,
			wantStatus:     codes.Unset,
			wantOutcome:    "not_found",
		},
		{
			name:          "statement timeout",
			err:           storage.NewStorageError("Op", storage.ErrorKindConnection, &pgconn.PgError{Code: "57014", Message: "canceling statement due to statement timeout"}, "query failed"),
			wantStatus:    codes.Error,
			wantErrorType: "timeout",
		},
		{
			name:          "query canceled by the server",
			err:           storage.NewStorageError("Op", storage.ErrorKindConnection, &pgconn.PgError{Code: "57014", Message: "canceling statement due to user request"}, "query failed"),
			wantStatus:    codes.Error,
			wantErrorType: "connection",
		},
		{
			name:          "query canceled with non-standard message containing statement timeout",
			err:           storage.NewStorageError("Op", storage.ErrorKindConnection, &pgconn.PgError{Code: "57014", Message: "custom cancel mentioning statement timeout"}, "query failed"),
			wantStatus:    codes.Error,
			wantErrorType: "connection",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			_, endSpan := startStorageSpan(ctx, "storage.get.thing", "GetThing")
			if test.callerCanceled {
				cancel()
			}
			endSpan(test.err)

			spans := recorder.Ended()
			require.Len(t, spans, 1, "the returned function must end the span")
			span := spans[0]
			assert.Equal(t, "storage.get.thing", span.Name())
			assert.Equal(t, "GetThing", spanAttributes(span)["db.operation"])
			assertStorageSpanResult(t, span, test.wantStatus, test.wantErrorType, test.wantOutcome)

			assert.NotContains(t, span.Status().Description, credential)
			for key, value := range spanAttributes(span) {
				assert.NotContains(t, value, credential, key)
			}
		})
	}
}

func TestStorageSpans_CreateSuccessorRequiresTransaction(t *testing.T) {
	recorder := recordStorageSpans(t)
	repo := NewRefreshTokenSessionRepo(&Adapter{})
	const credential = "synthetic-refresh-signature"

	err := repo.CreateSuccessor(context.Background(), &storage.RefreshTokenSession{Signature: credential}, credential)
	require.Error(t, err)
	span := requireOneStorageSpan(t, recorder, "storage.create_successor.refresh_token_session")
	assert.Equal(t, "RefreshTokenSessionRepo.CreateSuccessor", spanAttributes(span)["db.operation"])
	assertStorageSpanResult(t, span, codes.Unset, "", "validation")
	assert.NotContains(t, fmt.Sprint(span.Attributes(), span.Events(), span.Status()), credential)
}

func TestHandledAs(t *testing.T) {
	handled := errors.New("handled")
	other := errors.New("other")

	tests := []struct {
		name          string
		err           error
		wantStatus    codes.Code
		wantErrorType string
		wantOutcome   string
	}{
		{name: "success", wantStatus: codes.Unset},
		{name: "handled error", err: handled, wantStatus: codes.Unset, wantOutcome: "conflict"},
		{name: "wrapped handled error", err: fmt.Errorf("delete: %w", handled), wantStatus: codes.Unset, wantOutcome: "conflict"},
		{name: "other error", err: other, wantStatus: codes.Error, wantErrorType: "unknown"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)

			_, endSpan := startStorageSpan(context.Background(), "storage.delete.thing", "DeleteThing")
			endSpan(handledAs(test.err, storage.ErrorKindConflict, handled))

			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.delete.thing"), test.wantStatus, test.wantErrorType, test.wantOutcome)
		})
	}
}

func TestStorageSpans_FailedRepositoryCalls(t *testing.T) {
	adapter := &Adapter{}
	agents := NewAgentRepository(adapter)
	approvals := NewToolApprovalRepository(adapter)
	syncState := NewApprovalSyncStateRepository(adapter)
	grants := NewUserGrantRepository(adapter)
	authCodes := NewAuthorizationCodeRepo(adapter)
	pkce := NewPKCESessionRepo(adapter)
	refreshTokens := NewRefreshTokenSessionRepo(adapter)
	replays := NewClientAssertionReplayRepo(adapter)
	credentials := NewClientCredentialRepo(adapter)
	now := time.Now()

	var (
		agentID    id.AgentID
		approvalID id.ApprovalID
		codeID     id.AuthorizationCodeID
		principal  id.Principal
	)

	calls := []struct {
		span string
		call func(ctx context.Context) error
	}{
		{"storage.get.agent", func(ctx context.Context) error {
			_, err := agents.Get(ctx, agentID)
			return err
		}},
		{"storage.get_version.approval_sync", func(ctx context.Context) error {
			_, err := syncState.GetVersion(ctx)
			return err
		}},
		{"storage.increment_version.approval_sync", func(ctx context.Context) error {
			_, err := syncState.IncrementVersion(ctx)
			return err
		}},
		{"storage.create.tool_approval", func(ctx context.Context) error {
			_, err := approvals.Create(ctx, nil)
			return err
		}},
		{"storage.get.tool_approval", func(ctx context.Context) error {
			_, err := approvals.Get(ctx, approvalID)
			return err
		}},
		{"storage.approve.tool_approval", func(ctx context.Context) error {
			_, err := approvals.Approve(ctx, approvalID, storage.ApprovalDecision{}, now)
			return err
		}},
		{"storage.deny.tool_approval", func(ctx context.Context) error {
			_, err := approvals.Deny(ctx, approvalID, nil, now)
			return err
		}},
		{"storage.consume.tool_approval", func(ctx context.Context) error {
			_, err := approvals.Consume(ctx, approvalID, now)
			return err
		}},
		{"storage.revoke_permanent.tool_approval", func(ctx context.Context) error {
			_, err := approvals.RevokePermanent(ctx, approvalID, now)
			return err
		}},
		{"storage.list_active.tool_approval", func(ctx context.Context) error {
			_, err := approvals.ListAllActive(ctx, nil, nil)
			return err
		}},
		{"storage.list_permanent.tool_approval", func(ctx context.Context) error {
			_, err := approvals.ListPermanentByPrincipal(ctx, principal)
			return err
		}},
		{"storage.count_pending.tool_approval", func(ctx context.Context) error {
			_, err := approvals.CountPendingByPrincipalAndAgent(ctx, principal, agentID)
			return err
		}},
		{"storage.count_pending_by_agent.tool_approval", func(ctx context.Context) error {
			_, err := approvals.CountPendingByAgent(ctx)
			return err
		}},
		{"storage.create.user_grant", func(ctx context.Context) error {
			return grants.Create(ctx, nil)
		}},
		{"storage.list.user_grants_by_principal", func(ctx context.Context) error {
			_, err := grants.ListByPrincipal(ctx, principal)
			return err
		}},
		{"storage.create.authorization_code", func(ctx context.Context) error {
			return authCodes.Create(ctx, &storage.AuthorizationCode{})
		}},
		{"storage.find.authorization_code", func(ctx context.Context) error {
			_, err := authCodes.FindByCodeHash(ctx, "")
			return err
		}},
		{"storage.mark_used.authorization_code", func(ctx context.Context) error {
			return authCodes.MarkUsed(ctx, codeID)
		}},
		{"storage.delete_expired.authorization_code", func(ctx context.Context) error {
			_, err := authCodes.DeleteExpired(ctx)
			return err
		}},
		{"storage.create.pkce_session", func(ctx context.Context) error {
			return pkce.Create(ctx, &storage.PKCESession{})
		}},
		{"storage.find.pkce_session", func(ctx context.Context) error {
			_, err := pkce.FindBySignature(ctx, "")
			return err
		}},
		{"storage.delete.pkce_session", func(ctx context.Context) error {
			return pkce.Delete(ctx, "")
		}},
		{"storage.delete_expired.pkce_session", func(ctx context.Context) error {
			_, err := pkce.DeleteExpired(ctx)
			return err
		}},
		{"storage.create.refresh_token_session", func(ctx context.Context) error {
			return refreshTokens.Create(ctx, &storage.RefreshTokenSession{})
		}},
		{"storage.find.refresh_token_session", func(ctx context.Context) error {
			_, err := refreshTokens.FindBySignature(ctx, "")
			return err
		}},
		{"storage.mark_used.refresh_token_session", func(ctx context.Context) error {
			return refreshTokens.MarkUsed(ctx, "")
		}},
		{"storage.revoke_by_request.refresh_token_session", func(ctx context.Context) error {
			return refreshTokens.RevokeByRequestID(ctx, "")
		}},
		{"storage.revoke_by_principal_and_agent.refresh_token_session", func(ctx context.Context) error {
			_, err := refreshTokens.RevokeByPrincipalAndAgent(ctx, principal, agentID)
			return err
		}},
		{"storage.revoke_by_agent.refresh_token_session", func(ctx context.Context) error {
			_, err := refreshTokens.RevokeByAgent(ctx, agentID)
			return err
		}},
		{"storage.delete_expired.refresh_token_session", func(ctx context.Context) error {
			_, err := refreshTokens.DeleteExpired(ctx)
			return err
		}},
		{"storage.consume.client_assertion_replay", func(ctx context.Context) error {
			return replays.Consume(ctx, "", "", now)
		}},
		{"storage.delete_expired.client_assertion_replay", func(ctx context.Context) error {
			_, err := replays.DeleteExpired(ctx)
			return err
		}},
		{"storage.create.client_credential", func(ctx context.Context) error {
			return credentials.Create(ctx, &storage.ClientCredential{})
		}},
		{"storage.get.client_credential", func(ctx context.Context) error {
			_, err := credentials.GetByAgentID(ctx, agentID)
			return err
		}},
		{"storage.delete.client_credential", func(ctx context.Context) error {
			return credentials.Delete(ctx, agentID)
		}},
		{"storage.rotate.client_credential", func(ctx context.Context) error {
			return credentials.Rotate(ctx, agentID, &storage.ClientCredential{})
		}},
	}

	for _, test := range calls {
		t.Run(test.span, func(t *testing.T) {
			recorder := recordStorageSpans(t)

			require.Error(t, test.call(context.Background()), "an adapter without a database must fail")

			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, test.span), codes.Error, "connection", "")
		})
	}
}

// errCallbackRan is what a lock callback returns in the tests where it must not run. The call then
// fails without errDatabaseUnreachable.
var errCallbackRan = errors.New("the callback ran without the lock")

// errDatabaseUnreachable is the error of every connection attempt through unreachableConnector.
var errDatabaseUnreachable = errors.New("dial tcp 192.0.2.1:5432: connect: connection refused")

// unreachableConnector fails every connection attempt, as a database that is down does. Unlike an
// adapter without a database, it also reaches the methods that have no nil-database guard.
type unreachableConnector struct{}

func (unreachableConnector) Connect(context.Context) (driver.Conn, error) {
	return nil, errDatabaseUnreachable
}

func (unreachableConnector) Driver() driver.Driver { return unreachableDriver{} }

type unreachableDriver struct{}

func (unreachableDriver) Open(string) (driver.Conn, error) { return nil, errDatabaseUnreachable }

func newUnreachableAdapter(t *testing.T) *Adapter {
	t.Helper()
	db := sqlx.NewDb(sql.OpenDB(unreachableConnector{}), "pgx")
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	return &Adapter{
		db:                 db,
		timeouts:           ports.StorageTimeouts{Read: time.Second, Write: time.Second},
		lockedSessionSlots: make(chan struct{}, 1),
	}
}

// requireStorageSpan returns the ended span with the given name. A method that calls another
// repository method also ends the span of that method.
func requireStorageSpan(t *testing.T, recorder *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()
	for _, span := range recorder.Ended() {
		if span.Name() == name {
			return span
		}
	}
	require.Failf(t, "span not ended", "no span named %s", name)
	return nil
}

func TestStorageSpans_UnreachableDatabase(t *testing.T) {
	adapter := newUnreachableAdapter(t)
	agents := NewAgentRepository(adapter)
	grants := NewUserGrantRepository(adapter)
	credentials := NewClientCredentialRepo(adapter)
	refreshTokens := NewRefreshTokenSessionRepo(adapter)
	approvals := NewToolApprovalRepository(adapter)
	permissionSets := NewPermissionSetRepository(adapter)
	capabilities := NewCapabilityRepository(adapter)
	signingKeys := NewSigningKeyRepo(adapter)
	providers := NewPostgresThirdpartyOAuth2ProviderRepository(adapter)
	sessions := NewUserSessionRepository(adapter)
	now := time.Now().UTC()

	agentID := id.NewAgentID()
	serviceID := id.NewServiceID()
	permissionSetID := id.NewPermissionSetID()
	principal := id.Principal("span@example.com")
	kid := id.NewKeyID("kid-span")
	agent := func() *storage.Agent {
		return &storage.Agent{
			ID: agentID, DisplayName: "Agent", Description: "Agent",
			PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: permissionSetID, RequirementType: storage.RequirementTypeMandatory}},
		}
	}
	session := func() *storage.UserSession {
		return &storage.UserSession{PrincipalKind: id.PrincipalKindHuman,
			ID: id.NewSessionID(), Principal: principal, ServiceID: serviceID,
			EncryptedAccessToken: []byte("access"), TokenType: "Bearer", Scope: []string{},
			EncryptionContext: storage.EncryptionContext{ServiceID: serviceID},
			InitiatedAt:       now, CreatedAt: now, UpdatedAt: now,
		}
	}

	calls := []struct {
		span string
		call func(ctx context.Context) error
	}{
		{"storage.create.agent", func(ctx context.Context) error {
			return agents.Create(ctx, agent())
		}},
		{"storage.get_by_ids.agent", func(ctx context.Context) error {
			_, err := agents.GetByIDs(ctx, []id.AgentID{agentID})
			return err
		}},
		{"storage.get_by_canonical_id.agent", func(ctx context.Context) error {
			_, err := agents.GetByCanonicalID(ctx, "agent")
			return err
		}},
		{"storage.update.agent", func(ctx context.Context) error {
			return agents.Update(ctx, agent())
		}},
		{"storage.delete.agent", func(ctx context.Context) error {
			_, err := agents.Delete(ctx, agentID)
			return err
		}},
		{"storage.list.agent", func(ctx context.Context) error {
			_, err := agents.List(ctx)
			return err
		}},
		{"storage.get_by_external_id.agent", func(ctx context.Context) error {
			_, err := agents.GetByExternalID(ctx, id.ExternalID("external"))
			return err
		}},
		{"storage.get_by_client_id.agent", func(ctx context.Context) error {
			_, err := agents.GetByClientID(ctx, id.ClientID("client"))
			return err
		}},
		{"storage.exists_other_with_client_id.agent", func(ctx context.Context) error {
			_, err := agents.ExistsOtherWithClientID(ctx, id.ClientID("client"), nil)
			return err
		}},
		{"storage.get_by_client_uri.agent", func(ctx context.Context) error {
			_, err := agents.GetByClientURI(ctx, "https://agent.example.com/client.json")
			return err
		}},
		{"storage.get.user_grant", func(ctx context.Context) error {
			_, err := grants.Get(ctx, id.NewGrantID())
			return err
		}},
		{"storage.update.user_grant", func(ctx context.Context) error {
			return grants.Update(ctx, &storage.UserGrant{ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: principal, AgentID: agentID})
		}},
		{"storage.delete.user_grant", func(ctx context.Context) error {
			return grants.Delete(ctx, id.NewGrantID())
		}},
		{"storage.list_by_principal_and_agent.user_grant", func(ctx context.Context) error {
			_, err := grants.ListByPrincipalAndAgent(ctx, principal, agentID)
			return err
		}},
		{"storage.find_by_principal_and_agent.user_grant", func(ctx context.Context) error {
			_, err := grants.FindByPrincipalAndAgent(ctx, principal, agentID)
			return err
		}},
		{"storage.delete_by_agent.user_grant", func(ctx context.Context) error {
			return grants.DeleteByAgent(ctx, agentID)
		}},
		{"storage.count_agents_by_principal_and_service.user_grant", func(ctx context.Context) error {
			_, err := grants.CountAgentsByPrincipalAndServiceID(ctx, principal, serviceID)
			return err
		}},
		{"storage.list_agents_by_principal_and_service.user_grant", func(ctx context.Context) error {
			_, err := grants.ListByPrincipalAndServiceID(ctx, principal, serviceID)
			return err
		}},
		{"storage.count_referencing_permission_set.user_grant", func(ctx context.Context) error {
			_, err := grants.CountGrantsReferencingPermissionSet(ctx, permissionSetID)
			return err
		}},
		{"storage.delete_by_principal_and_agent.user_grant", func(ctx context.Context) error {
			_, err := grants.DeleteByPrincipalAndAgentID(ctx, principal, agentID)
			return err
		}},
		{"storage.get_by_client_id.client_credential", func(ctx context.Context) error {
			_, err := credentials.GetByClientID(ctx, id.ClientID(agentID.String()))
			return err
		}},
		{"storage.find_pending.tool_approval", func(ctx context.Context) error {
			_, err := approvals.FindPendingByKey(ctx, principal, agentID, "tool", "hash")
			return err
		}},
		{"storage.create.permission_set", func(ctx context.Context) error {
			return permissionSets.Create(ctx, &storage.PermissionSet{ID: permissionSetID})
		}},
		{"storage.get.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.Get(ctx, permissionSetID)
			return err
		}},
		{"storage.get_by_canonical_id.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.GetByCanonicalID(ctx, "permission-set")
			return err
		}},
		{"storage.get_canonical_ids.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.GetCanonicalIDs(ctx, []id.PermissionSetID{permissionSetID})
			return err
		}},
		{"storage.get_by_ids.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.GetByIDs(ctx, []id.PermissionSetID{permissionSetID})
			return err
		}},
		{"storage.update.permission_set", func(ctx context.Context) error {
			return permissionSets.Update(ctx, &storage.PermissionSet{ID: permissionSetID}, nil)
		}},
		{"storage.delete.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.Delete(ctx, permissionSetID)
			return err
		}},
		{"storage.create.capability_group", func(ctx context.Context) error {
			return capabilities.Create(ctx, &storage.CapabilityGroup{})
		}},
		{"storage.get.capability_group", func(ctx context.Context) error {
			_, err := capabilities.Get(ctx, id.NewCapabilityGroupID())
			return err
		}},
		{"storage.list.capability_group", func(ctx context.Context) error {
			_, err := capabilities.List(ctx)
			return err
		}},
		{"storage.update.capability_group", func(ctx context.Context) error {
			return capabilities.Update(ctx, &storage.CapabilityGroup{ID: id.NewCapabilityGroupID()})
		}},
		{"storage.delete.capability_group", func(ctx context.Context) error {
			_, err := capabilities.Delete(ctx, id.NewCapabilityGroupID())
			return err
		}},
		{"storage.get_by_ids.capability", func(ctx context.Context) error {
			_, err := capabilities.GetByIDs(ctx, []id.CapabilityID{id.NewCapabilityID()})
			return err
		}},
		{"storage.count_referencing_permission_sets.capability", func(ctx context.Context) error {
			_, err := capabilities.CountPermissionSetsReferencingCapability(ctx, id.NewCapabilityID())
			return err
		}},
		{"storage.resolve_canonical_id.capability_group", func(ctx context.Context) error {
			_, err := capabilities.ResolveGroupCanonicalID(ctx, "group")
			return err
		}},
		{"storage.resolve_canonical_id.capability", func(ctx context.Context) error {
			_, err := capabilities.ResolveCapabilityCanonicalID(ctx, "capability")
			return err
		}},
		{"storage.count_referencing_capability.user_grant", func(ctx context.Context) error {
			_, err := grants.CountActiveGrantsReferencingCapability(ctx, id.NewCapabilityID())
			return err
		}},
		{"storage.list_by_permission_set.agent", func(ctx context.Context) error {
			_, err := agents.ListByPermissionSet(ctx, permissionSetID)
			return err
		}},
		{"storage.list.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.List(ctx, serviceID)
			return err
		}},
		{"storage.count_referencing_agents.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.CountAgentsReferencingPermissionSet(ctx, permissionSetID)
			return err
		}},
		{"storage.count_by_service.permission_set", func(ctx context.Context) error {
			_, err := permissionSets.CountPermissionSetsForService(ctx, serviceID)
			return err
		}},
		{"storage.create.signing_key", func(ctx context.Context) error {
			return signingKeys.Create(ctx, &storage.SigningKey{KID: kid, KeyDomain: storage.KeyDomainTokenSigning})
		}},
		{"storage.create_current.signing_key", func(ctx context.Context) error {
			return signingKeys.CreateAndSetCurrent(ctx, &storage.SigningKey{KID: kid, KeyDomain: storage.KeyDomainTokenSigning})
		}},
		{"storage.get.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.GetByKIDInDomain(ctx, storage.KeyDomainTokenSigning, kid)
			return err
		}},
		{"storage.get_current.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.GetCurrentInDomain(ctx, storage.KeyDomainTokenSigning)
			return err
		}},
		{"storage.list_active.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.ListActiveInDomain(ctx, storage.KeyDomainTokenSigning)
			return err
		}},
		{"storage.get_key_set_version.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.KeySetVersion(ctx)
			return err
		}},
		{"storage.set_current.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.SetCurrentInDomain(ctx, storage.KeyDomainTokenSigning, kid, now)
			return err
		}},
		{"storage.set_public_jwk.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.SetPublicJWK(ctx, kid, []byte(`{}`))
			return err
		}},
		{"storage.delete.signing_key", func(ctx context.Context) error {
			return signingKeys.DeleteInDomain(ctx, storage.KeyDomainTokenSigning, kid)
		}},
		{"storage.lock_bootstrap.signing_key", func(ctx context.Context) error {
			return signingKeys.WithBootstrapLock(ctx, func(context.Context) error { return errCallbackRan })
		}},
		{"storage.lock.capability_model", func(ctx context.Context) error {
			return NewCapabilityModelLock(adapter).WithLock(ctx, func(context.Context) error { return errCallbackRan })
		}},
		{"storage.count_active.signing_key", func(ctx context.Context) error {
			_, err := signingKeys.CountActiveInDomain(ctx, storage.KeyDomainTokenSigning)
			return err
		}},
		{"storage.create.thirdparty_provider", func(ctx context.Context) error {
			return providers.Create(ctx, newTestEntity())
		}},
		{"storage.get.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.Get(ctx, serviceID)
			return err
		}},
		{"storage.get_by_ids.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.GetByIDs(ctx, []id.ServiceID{serviceID})
			return err
		}},
		{"storage.get_by_canonical_id.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.GetByCanonicalID(ctx, "service")
			return err
		}},
		{"storage.get_canonical_ids.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.GetCanonicalIDs(ctx, []id.ServiceID{serviceID})
			return err
		}},
		{"storage.update.thirdparty_provider", func(ctx context.Context) error {
			return providers.Update(ctx, &model.ThirdpartyOAuth2ProviderEntity{ID: serviceID}, nil)
		}},
		{"storage.delete.thirdparty_provider", func(ctx context.Context) error {
			return providers.Delete(ctx, serviceID)
		}},
		{"storage.list.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.List(ctx)
			return err
		}},
		{"storage.find_by_protected_resource.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.FindByProtectedResource(ctx, "https://api.example.com")
			return err
		}},
		{"storage.list_protected_resources.thirdparty_provider", func(ctx context.Context) error {
			_, _, err := providers.ListProtectedResources(ctx, serviceID)
			return err
		}},
		{"storage.add_protected_resource.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.AddProtectedResource(ctx, serviceID, "https://api.example.com")
			return err
		}},
		{"storage.remove_protected_resource.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.RemoveProtectedResource(ctx, serviceID, "https://api.example.com")
			return err
		}},
		{"storage.rename_protected_resource.thirdparty_provider", func(ctx context.Context) error {
			_, err := providers.RenameProtectedResource(ctx, serviceID, "https://api.example.com", "https://api.example.org")
			return err
		}},
		{"storage.record_discovery_failure.thirdparty_provider", func(ctx context.Context) error {
			return providers.RecordDiscoveryFailure(ctx, serviceID, 1, now, "metadata_unreachable")
		}},
		{"storage.create.user_session", func(ctx context.Context) error {
			return sessions.Create(ctx, session())
		}},
		{"storage.create_if_absent.user_session", func(ctx context.Context) error {
			_, err := sessions.CreateIfAbsent(ctx, session())
			return err
		}},
		{"storage.get.user_session", func(ctx context.Context) error {
			_, err := sessions.Get(ctx, id.NewSessionID())
			return err
		}},
		{"storage.find_by_principal_and_service.user_session", func(ctx context.Context) error {
			_, err := sessions.FindByPrincipalAndService(ctx, principal, serviceID)
			return err
		}},
		{"storage.lock.user_session", func(ctx context.Context) error {
			_, err := sessions.WithLockedSession(ctx, principal, serviceID, func(context.Context, *storage.UserSession) (bool, error) {
				return false, errCallbackRan
			})
			return err
		}},
		{"storage.list_by_principal.user_session", func(ctx context.Context) error {
			_, err := sessions.ListByPrincipal(ctx, principal)
			return err
		}},
		{"storage.list_summaries_by_principal.user_session", func(ctx context.Context) error {
			_, err := sessions.ListSummariesByPrincipal(ctx, principal)
			return err
		}},
		{"storage.list_active_services_by_principal.user_session", func(ctx context.Context) error {
			_, err := sessions.ListActiveServiceIDsByPrincipal(ctx, principal)
			return err
		}},
		{"storage.list_active_by_principal.user_session", func(ctx context.Context) error {
			_, err := sessions.ListActiveByPrincipal(ctx, principal)
			return err
		}},
		{"storage.list_expiring.user_session", func(ctx context.Context) error {
			_, err := sessions.ListExpiringSessions(ctx, expiryOnly(now), storage.SessionExpiryCursor{}, 10)
			return err
		}},
		{"storage.delete.user_session", func(ctx context.Context) error {
			return sessions.Delete(ctx, id.NewSessionID())
		}},
		{"storage.delete_by_principal_and_service.user_session", func(ctx context.Context) error {
			return sessions.DeleteByPrincipalAndService(ctx, principal, serviceID)
		}},
		{"storage.count_by_service.user_session", func(ctx context.Context) error {
			_, err := sessions.CountByService(ctx, serviceID)
			return err
		}},
		{"storage.count_by_expiry.user_session", func(ctx context.Context) error {
			_, err := sessions.CountSessionsByExpiry(ctx, now, now)
			return err
		}},
	}

	for _, test := range calls {
		t.Run(test.span, func(t *testing.T) {
			recorder := recordStorageSpans(t)

			err := test.call(context.Background())
			require.ErrorIs(t, err, errDatabaseUnreachable, "the call must reach the database")
			var storageErr *storage.StorageError
			require.ErrorAs(t, err, &storageErr)

			assertStorageSpanResult(t, requireStorageSpan(t, recorder, test.span), codes.Error, string(storageErr.Kind), "")
		})
	}

	// CreateSuccessor rejects a call outside the rotation transaction before it reaches the database.
	t.Run("storage.create_successor.refresh_token_session", func(t *testing.T) {
		recorder := recordStorageSpans(t)

		require.Error(t, refreshTokens.CreateSuccessor(context.Background(), &storage.RefreshTokenSession{}, ""))

		assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.create_successor.refresh_token_session"), codes.Unset, "", "validation")
	})
}

func TestUserSessionSpans_RejectedInput(t *testing.T) {
	sessions := NewUserSessionRepository(newUnreachableAdapter(t))
	serviceID := id.NewServiceID()
	var noPrincipal id.Principal
	var noService id.ServiceID

	calls := []struct {
		span        string
		wantMessage string
		call        func(ctx context.Context) error
	}{
		{"storage.create.user_session", "session cannot be nil", func(ctx context.Context) error {
			return sessions.Create(ctx, nil)
		}},
		{"storage.create_if_absent.user_session", "principal is required", func(ctx context.Context) error {
			_, err := sessions.CreateIfAbsent(ctx, &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindHuman, ServiceID: serviceID})
			return err
		}},
		{"storage.get.user_session", "session ID cannot be empty", func(ctx context.Context) error {
			_, err := sessions.Get(ctx, id.SessionID{})
			return err
		}},
		{"storage.find_by_principal_and_service.user_session", "principal and serviceID required", func(ctx context.Context) error {
			_, err := sessions.FindByPrincipalAndService(ctx, "span@example.com", noService)
			return err
		}},
		{"storage.lock.user_session", "principal and serviceID required", func(ctx context.Context) error {
			_, err := sessions.WithLockedSession(ctx, noPrincipal, serviceID, func(context.Context, *storage.UserSession) (bool, error) {
				return false, nil
			})
			return err
		}},
		{"storage.list_by_principal.user_session", "principal required", func(ctx context.Context) error {
			_, err := sessions.ListByPrincipal(ctx, noPrincipal)
			return err
		}},
		{"storage.list_summaries_by_principal.user_session", "principal required", func(ctx context.Context) error {
			_, err := sessions.ListSummariesByPrincipal(ctx, noPrincipal)
			return err
		}},
		{"storage.list_active_services_by_principal.user_session", "principal required", func(ctx context.Context) error {
			_, err := sessions.ListActiveServiceIDsByPrincipal(ctx, noPrincipal)
			return err
		}},
		{"storage.list_active_by_principal.user_session", "principal required", func(ctx context.Context) error {
			_, err := sessions.ListActiveByPrincipal(ctx, noPrincipal)
			return err
		}},
		{"storage.delete.user_session", "session ID cannot be empty", func(ctx context.Context) error {
			return sessions.Delete(ctx, id.SessionID{})
		}},
		{"storage.delete_by_principal_and_service.user_session", "principal and serviceID required", func(ctx context.Context) error {
			return sessions.DeleteByPrincipalAndService(ctx, noPrincipal, serviceID)
		}},
		{"storage.count_by_service.user_session", "serviceID required", func(ctx context.Context) error {
			_, err := sessions.CountByService(ctx, noService)
			return err
		}},
	}

	for _, test := range calls {
		t.Run(test.span, func(t *testing.T) {
			recorder := recordStorageSpans(t)

			err := test.call(context.Background())
			require.EqualError(t, err, test.wantMessage, "callers must get the same error as before")
			var storageErr *storage.StorageError
			assert.NotErrorAs(t, err, &storageErr, "the rejection must not become a StorageError")

			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, test.span), codes.Unset, "", "validation")
		})
	}
}

// expiryOnly selects sessions by access-token expiry alone. Every session counts as long-lived
// because the lookahead is zero, and as kept alive because Now lies after every last write.
func expiryOnly(threshold time.Time) storage.SessionSweepSelection {
	return storage.SessionSweepSelection{Now: time.Date(9999, time.December, 31, 0, 0, 0, 0, time.UTC), Threshold: threshold}
}
