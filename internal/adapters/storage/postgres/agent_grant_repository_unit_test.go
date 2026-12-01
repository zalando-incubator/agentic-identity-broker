package postgres

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

var agentGrantRowColumns = []string{
	"id", "principal", "principal_kind", "agent_id", "valid_until", "granted_permission_sets",
	"created_at", "updated_at", "version", "binding_service_id", "binding_service_account_id",
}

func newUnitTestAgentGrantRepo(t *testing.T, cfg signingKeyRepoTestConfig) *AgentGrantRepository {
	t.Helper()
	return NewAgentGrantRepository(newUnitTestSigningKeyRepo(t, cfg).adapter)
}

func storedAgentGrantRow(grantID id.GrantID, agentID id.AgentID, version int64, now time.Time) []driver.Value {
	return []driver.Value{grantID.String(), agentID.String(), "agent", agentID.String(), nil, []byte(`[]`), now, now, version, nil, nil}
}

func requireStorageErrorKind(t *testing.T, err error, kind storage.ErrorKind) {
	t.Helper()
	var storageErr *storage.StorageError
	require.ErrorAs(t, err, &storageErr)
	assert.Equal(t, kind, storageErr.Kind)
}

func TestClassifyAgentGrantError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		kind     storage.ErrorKind
		sentinel error
	}{
		{"lost first insert", &pgconn.PgError{Code: "23505", ConstraintName: "uq_user_grants_kind_principal_agent"}, storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch},
		{"other unique violation", &pgconn.PgError{Code: "23505", ConstraintName: "user_grants_pkey"}, storage.ErrorKindConflict, nil},
		{"binding to a missing account", &pgconn.PgError{Code: "23503", ConstraintName: "fk_agent_grant_bindings_account"}, storage.ErrorKindNotFound, ports.ErrAgentGrantReferenceMissing},
		{"missing agent", &pgconn.PgError{Code: "23503", ConstraintName: "user_grants_agent_id_fkey"}, storage.ErrorKindNotFound, ports.ErrNotFound},
		{"check violation", &pgconn.PgError{Code: "23514"}, storage.ErrorKindValidation, nil},
		{"deadline", context.DeadlineExceeded, storage.ErrorKindTimeout, nil},
		{"connection failure", errors.New("connection reset"), storage.ErrorKindConnection, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyAgentGrantError("SaveAgentGrant", tc.err)
			requireStorageErrorKind(t, err, tc.kind)
			if tc.sentinel != nil {
				assert.ErrorIs(t, err, tc.sentinel)
			}
			if !errors.Is(tc.sentinel, ports.ErrAgentGrantVersionMismatch) {
				assert.NotErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			}
			if !errors.Is(tc.sentinel, ports.ErrAgentGrantReferenceMissing) {
				assert.NotErrorIs(t, err, ports.ErrAgentGrantReferenceMissing)
			}
		})
	}
}

func TestAgentGrantFromRows(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	validUntil := now.Add(24 * time.Hour)
	grantID, agentID, psID := id.NewGrantID(), id.NewAgentID(), id.NewPermissionSetID()
	serviceA, serviceB := id.MustParseServiceID("00000000-0000-4000-8000-00000000000a"), id.MustParseServiceID("00000000-0000-4000-8000-00000000000b")
	accountA, accountB := id.NewServiceAccountID(), id.NewServiceAccountID()
	base := agentGrantRow{
		ID: grantID, Principal: id.Principal(agentID.String()), PrincipalKind: storage.PrincipalKindAgent, AgentID: agentID,
		ValidUntil: &validUntil, GrantedPermissionSets: []byte(`[{"permission_set_id":"` + psID.String() + `","included_service_ids":["` + serviceA.String() + `"]}]`),
		CreatedAt: now, UpdatedAt: now.Add(time.Minute), Version: 4,
	}
	second, first := base, base
	second.BindingServiceID, second.BindingAccountID = serviceB, accountB
	first.BindingServiceID, first.BindingAccountID = serviceA, accountA

	grant, err := agentGrantFromRows("GetAgentGrant", []agentGrantRow{second, first})
	require.NoError(t, err)
	assert.Equal(t, &storage.AgentGrant{
		Grant: storage.UserGrant{
			ID: grantID, Principal: id.Principal(agentID.String()), PrincipalKind: storage.PrincipalKindAgent, AgentID: agentID,
			ValidUntil:            &validUntil,
			GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: psID, IncludedServiceIDs: []id.ServiceID{serviceA}}},
			CreatedAt:             now, UpdatedAt: now.Add(time.Minute),
		},
		Bindings: []storage.ServiceAccountBinding{{ServiceID: serviceA, ServiceAccountID: accountA}, {ServiceID: serviceB, ServiceAccountID: accountB}},
		Version:  4,
	}, grant)
	require.NoError(t, grant.Validate())

	withoutBindings, err := agentGrantFromRows("GetAgentGrant", []agentGrantRow{base})
	require.NoError(t, err)
	assert.Equal(t, []storage.ServiceAccountBinding{}, withoutBindings.Bindings)

	absent, err := agentGrantFromRows("GetAgentGrant", nil)
	require.NoError(t, err)
	assert.Nil(t, absent)

	base.GrantedPermissionSets = []byte(`{}`)
	_, err = agentGrantFromRows("GetAgentGrant", []agentGrantRow{base})
	requireStorageErrorKind(t, err, storage.ErrorKindUnknown)
}

func TestPrepareAgentGrant(t *testing.T) {
	agentID := id.NewAgentID()
	grant := &storage.AgentGrant{Grant: storage.UserGrant{AgentID: agentID}}
	require.NoError(t, prepareAgentGrant("SaveAgentGrant", grant))
	assert.Equal(t, storage.PrincipalKindAgent, grant.Grant.PrincipalKind)
	assert.Equal(t, id.Principal(agentID.String()), grant.Grant.Principal)
	assert.Zero(t, grant.Version)

	serviceA, serviceB := id.MustParseServiceID("00000000-0000-4000-8000-00000000000a"), id.MustParseServiceID("00000000-0000-4000-8000-00000000000b")
	invalid := map[string]*storage.AgentGrant{
		"nil":                 nil,
		"missing agent":       {},
		"human kind":          {Grant: storage.UserGrant{AgentID: agentID, PrincipalKind: storage.PrincipalKindHuman}},
		"another principal":   {Grant: storage.UserGrant{AgentID: agentID, Principal: "someone@example.com"}},
		"unsorted bindings":   {Grant: storage.UserGrant{AgentID: agentID}, Bindings: []storage.ServiceAccountBinding{{ServiceID: serviceB}, {ServiceID: serviceA}}},
		"duplicate a service": {Grant: storage.UserGrant{AgentID: agentID}, Bindings: []storage.ServiceAccountBinding{{ServiceID: serviceA}, {ServiceID: serviceA}}},
	}
	for name, grant := range invalid {
		t.Run(name, func(t *testing.T) {
			requireStorageErrorKind(t, prepareAgentGrant("SaveAgentGrant", grant), storage.ErrorKindValidation)
		})
	}
}

func TestAgentGrantRepositorySaveFailures(t *testing.T) {
	now := time.Now().UTC()
	agentID, grantID := id.NewAgentID(), id.NewGrantID()
	stored := storedAgentGrantRow(grantID, agentID, 2, now)
	absent := signingKeyRepoTestQueryResult{columns: agentGrantRowColumns}
	present := signingKeyRepoTestQueryResult{columns: agentGrantRowColumns, rows: [][]driver.Value{stored}}
	one := func(v int64) *int64 { return &v }
	newGrant := func() *storage.AgentGrant {
		return &storage.AgentGrant{
			Grant: storage.UserGrant{
				AgentID: agentID,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{
					{PermissionSetID: id.NewPermissionSetID(), IncludedServiceIDs: []id.ServiceID{id.NewServiceID()}},
				},
			},
			Bindings: []storage.ServiceAccountBinding{{ServiceID: id.NewServiceID(), ServiceAccountID: id.NewServiceAccountID()}},
		}
	}
	permissionSetRow := func(grant *storage.AgentGrant) signingKeyRepoTestQueryResult {
		return signingKeyRepoTestQueryResult{rows: [][]driver.Value{{grant.Grant.GrantedPermissionSets[0].PermissionSetID.String()}}}
	}
	inserted := signingKeyRepoTestQueryResult{columns: []string{"id", "created_at", "updated_at"}, rows: [][]driver.Value{{grantID.String(), now, now}}}
	versionOne := signingKeyRepoTestQueryResult{columns: []string{"version"}, rows: [][]driver.Value{{int64(1)}}}

	cases := []struct {
		name            string
		expectedVersion *int64
		cfg             func(grant *storage.AgentGrant) signingKeyRepoTestConfig
		kind            storage.ErrorKind
		sentinel        error
		outcome         string
	}{
		{
			name: "expected version of an absent grant", expectedVersion: one(1),
			cfg: func(*storage.AgentGrant) signingKeyRepoTestConfig {
				return signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{absent}}
			},
			kind: storage.ErrorKindConflict, sentinel: ports.ErrAgentGrantVersionMismatch, outcome: "conflict",
		},
		{
			name: "expected version differs", expectedVersion: one(1),
			cfg: func(*storage.AgentGrant) signingKeyRepoTestConfig {
				return signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{present}}
			},
			kind: storage.ErrorKindConflict, sentinel: ports.ErrAgentGrantVersionMismatch, outcome: "conflict",
		},
		{
			name: "missing permission set",
			cfg: func(*storage.AgentGrant) signingKeyRepoTestConfig {
				return signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{absent, {}}}
			},
			kind: storage.ErrorKindNotFound, sentinel: ports.ErrAgentGrantReferenceMissing, outcome: "not_found",
		},
		{
			name: "lost first insert",
			cfg: func(grant *storage.AgentGrant) signingKeyRepoTestConfig {
				return signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{absent, permissionSetRow(grant),
					{err: &pgconn.PgError{Code: "23505", ConstraintName: agentGrantKindUniqueConstraint}}}}
			},
			kind: storage.ErrorKindConflict, sentinel: ports.ErrAgentGrantVersionMismatch, outcome: "conflict",
		},
		{
			name: "binding to a missing account",
			cfg: func(grant *storage.AgentGrant) signingKeyRepoTestConfig {
				return signingKeyRepoTestConfig{
					queryResults: []signingKeyRepoTestQueryResult{absent, permissionSetRow(grant), inserted, versionOne},
					execErr:      &pgconn.PgError{Code: "23503", ConstraintName: agentGrantBindingAccountConstraint},
				}
			},
			kind: storage.ErrorKindNotFound, sentinel: ports.ErrAgentGrantReferenceMissing, outcome: "not_found",
		},
		{
			name: "concurrent version change on replace",
			cfg: func(grant *storage.AgentGrant) signingKeyRepoTestConfig {
				return signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{present, permissionSetRow(grant), inserted,
					{columns: []string{"version"}}}}
			},
			kind: storage.ErrorKindConflict, sentinel: ports.ErrAgentGrantVersionMismatch, outcome: "conflict",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			grant := newGrant()
			before := grant.Copy()
			repo := newUnitTestAgentGrantRepo(t, tc.cfg(grant))
			recorder := recordStorageSpans(t)

			created, err := repo.Save(context.Background(), grant, tc.expectedVersion)

			require.Error(t, err)
			assert.False(t, created)
			requireStorageErrorKind(t, err, tc.kind)
			assert.ErrorIs(t, err, tc.sentinel)
			before.Grant.PrincipalKind = storage.PrincipalKindAgent
			before.Grant.Principal = id.Principal(agentID.String())
			assert.Equal(t, before, grant, "a failed save copies nothing back")
			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.save.agent_grant"), codes.Unset, "", tc.outcome)
		})
	}
}

func TestAgentGrantRepositorySaveCopiesPersistedValuesBack(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	agentID, grantID := id.NewAgentID(), id.NewGrantID()
	created := now.Add(-time.Hour)
	stored := storedAgentGrantRow(grantID, agentID, 2, created)
	repo := newUnitTestAgentGrantRepo(t, signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{
		{columns: agentGrantRowColumns, rows: [][]driver.Value{stored}},
		{columns: []string{"id", "created_at", "updated_at"}, rows: [][]driver.Value{{grantID.String(), created, now}}},
		{columns: []string{"version"}, rows: [][]driver.Value{{int64(3)}}},
	}})
	grant := &storage.AgentGrant{Grant: storage.UserGrant{ID: id.NewGrantID(), AgentID: agentID, UpdatedAt: now}}

	wasCreated, err := repo.Save(context.Background(), grant, nil)

	require.NoError(t, err)
	assert.False(t, wasCreated)
	assert.Equal(t, grantID, grant.Grant.ID, "a replacement keeps the stored ID")
	assert.Equal(t, created, grant.Grant.CreatedAt)
	assert.Equal(t, now, grant.Grant.UpdatedAt)
	assert.Equal(t, int64(3), grant.Version)
	assert.Equal(t, storage.PrincipalKindAgent, grant.Grant.PrincipalKind)
}

func TestAgentGrantRepositoryDeleteAbsent(t *testing.T) {
	absent := signingKeyRepoTestConfig{queryResults: []signingKeyRepoTestQueryResult{{columns: agentGrantRowColumns}}}
	version := int64(1)

	repo := newUnitTestAgentGrantRepo(t, absent)
	recorder := recordStorageSpans(t)
	deleted, err := repo.Delete(context.Background(), id.NewAgentID(), nil)
	assert.Nil(t, deleted)
	requireStorageErrorKind(t, err, storage.ErrorKindNotFound)
	assert.ErrorIs(t, err, ports.ErrNotFound)
	assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, "storage.delete.agent_grant"), codes.Unset, "", "not_found")

	repo = newUnitTestAgentGrantRepo(t, absent)
	_, err = repo.Delete(context.Background(), id.NewAgentID(), &version)
	requireStorageErrorKind(t, err, storage.ErrorKindConflict)
	assert.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
}

func TestAgentGrantRepositorySpansWithoutDatabase(t *testing.T) {
	repo := NewAgentGrantRepository(&Adapter{})
	agentID := id.NewAgentID()
	calls := []struct {
		span string
		call func(ctx context.Context) error
	}{
		{"storage.get.agent_grant", func(ctx context.Context) error { _, err := repo.Get(ctx, agentID); return err }},
		{"storage.save.agent_grant", func(ctx context.Context) error {
			_, err := repo.Save(ctx, &storage.AgentGrant{Grant: storage.UserGrant{AgentID: agentID}}, nil)
			return err
		}},
		{"storage.delete.agent_grant", func(ctx context.Context) error { _, err := repo.Delete(ctx, agentID, nil); return err }},
		{"storage.list_binding_agents.agent_grant", func(ctx context.Context) error {
			_, err := repo.ListAgentsBindingServiceAccount(ctx, id.NewServiceAccountID())
			return err
		}},
	}
	for _, test := range calls {
		t.Run(test.span, func(t *testing.T) {
			recorder := recordStorageSpans(t)

			require.Error(t, test.call(context.Background()))

			assertStorageSpanResult(t, requireOneStorageSpan(t, recorder, test.span), codes.Error, "connection", "")
		})
	}
}
