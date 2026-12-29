//go:build integration

package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	requirementLockSpan   = "storage.lock.agent_service_requirements"
	requirementCommitSpan = "storage.commit_locked.agent_service_requirements"
)

type requirementChangeFunc = func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error)

// requirementLockFixture has two adapters on one database, as two broker replicas have.
type requirementLockFixture struct {
	first, second *Adapter
	services      []id.ServiceID
	agent         *storage.Agent
}

func newRequirementLockFixture(t *testing.T) *requirementLockFixture {
	t.Helper()
	connString, cleanup := setupMigratedConnString(t)
	t.Cleanup(cleanup)
	open := func() *Adapter {
		adapter, err := NewAdapter(testStorageConfig(connString), slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		require.NoError(t, adapter.Initialize(context.Background()))
		t.Cleanup(func() { require.NoError(t, adapter.Close(context.Background())) })
		return adapter
	}
	f := &requirementLockFixture{first: open(), second: open()}
	account := newLinkTestAccount(t, f.first)
	f.services = []id.ServiceID{account.ServiceID, newLinkTestAccount(t, f.first).ServiceID, newLinkTestAccount(t, f.first).ServiceID}
	f.agent = newLinkTestAgent(t, f.first, "requirement locks")
	f.agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{account.ServiceID: account.ID}
	f.agent.ServiceRequirements = []storage.ServiceRequirement{f.requirement(0)}
	f.agent.ClientURIs = []string{"https://agent.example.com/client.json"}
	f.agent.IconSVG = new(`<svg xmlns="http://www.w3.org/2000/svg"/>`)
	require.NoError(t, NewAgentRepository(f.first).Create(context.Background(), f.agent))
	return f
}

func (f *requirementLockFixture) requirement(index int) storage.ServiceRequirement {
	return storage.ServiceRequirement{ServiceID: f.services[index], RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"read"}}
}

// add returns a change that appends the requirement for one service.
func (f *requirementLockFixture) add(index int) requirementChangeFunc {
	return func(_ context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
		return &storage.ServiceRequirementsWrite{
			Requirements: append(current.Copy().ServiceRequirements, f.requirement(index)),
			Written:      &f.services[index], UpdatedAt: time.Now().UTC(),
		}, nil
	}
}

// row returns every column of the agent row as JSON.
func (f *requirementLockFixture) row(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var raw []byte
	require.NoError(t, f.first.db.QueryRowContext(context.Background(), `SELECT to_jsonb(a) FROM agents a WHERE id = $1`, f.agent.ID).Scan(&raw))
	var row map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &row))
	return row
}

func (f *requirementLockFixture) stored(t *testing.T) []storage.ServiceRequirement {
	t.Helper()
	agent, err := NewAgentRepository(f.first).Get(context.Background(), f.agent.ID)
	require.NoError(t, err)
	return agent.ServiceRequirements
}

func TestAgentServiceRequirements_WritesOnlyItsColumns(t *testing.T) {
	f := newRequirementLockFixture(t)
	repo := NewAgentRepository(f.first)
	before := f.row(t)
	updatedAt := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)

	require.NoError(t, repo.WithLockedServiceRequirements(context.Background(), f.agent.ID,
		func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			assert.Equal(t, f.agent.ServiceRequirements, current.ServiceRequirements)
			assert.Equal(t, f.agent.PermissionSets, current.PermissionSets)
			assert.Equal(t, f.agent.ServiceAccountLinks, current.ServiceAccountLinks)
			assert.True(t, f.agent.UpdatedAt.Equal(current.UpdatedAt))
			write, err := f.add(1)(ctx, current)
			write.UpdatedAt = updatedAt
			return write, err
		}))

	assert.Equal(t, []storage.ServiceRequirement{f.requirement(0), f.requirement(1)}, f.stored(t))
	agent, err := repo.Get(context.Background(), f.agent.ID)
	require.NoError(t, err)
	assert.True(t, updatedAt.Equal(agent.UpdatedAt))
	assert.Equal(t, f.agent.ClientURIs, agent.ClientURIs)
	assert.Equal(t, f.agent.ServiceAccountLinks, storedAgentAccountLinks(t, f.first, f.agent.ID))
	after := f.row(t)
	for _, column := range []string{"service_requirements", "updated_at"} {
		delete(before, column)
		delete(after, column)
	}
	assert.Equal(t, before, after)
}

// A stored empty scope list and a stored null mean the same, but a change must not turn the one of
// another requirement into the other.
func TestAgentServiceRequirements_KeepsOtherScopeListsAsStored(t *testing.T) {
	f := newRequirementLockFixture(t)
	_, err := f.first.db.ExecContext(context.Background(), `UPDATE agents SET service_requirements = jsonb_build_array(
		jsonb_build_object('service_id', $2::text, 'requirement_type', 'optional', 'required_scopes', '[]'::jsonb),
		jsonb_build_object('service_id', $3::text, 'requirement_type', 'optional', 'required_scopes', null)) WHERE id = $1`,
		f.agent.ID, f.services[0], f.services[1])
	require.NoError(t, err)

	require.NoError(t, NewAgentRepository(f.first).WithLockedServiceRequirements(context.Background(), f.agent.ID,
		func(_ context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			return &storage.ServiceRequirementsWrite{
				Requirements: append(current.ServiceRequirements, f.requirement(2)), Written: &f.services[2], UpdatedAt: time.Now().UTC(),
			}, nil
		}))

	var scopes string
	require.NoError(t, f.first.db.QueryRowContext(context.Background(), `SELECT jsonb_path_query_array(service_requirements, '$[*].required_scopes')
		FROM agents WHERE id = $1`, f.agent.ID).Scan(&scopes))
	assert.JSONEq(t, `[[], null, ["read"]]`, scopes)

	agent, err := NewAgentRepository(f.first).GetWithStoredRequirements(context.Background(), f.agent.ID)
	require.NoError(t, err)
	require.Len(t, agent.ServiceRequirements, 3)
	assert.Equal(t, []string{}, agent.ServiceRequirements[0].RequiredScopes)
	assert.Nil(t, agent.ServiceRequirements[1].RequiredScopes)
}

func TestAgentServiceRequirements_GetOfMissingAgent(t *testing.T) {
	f := newRequirementLockFixture(t)
	_, err := NewAgentRepository(f.first).GetWithStoredRequirements(context.Background(), id.NewAgentID())
	require.ErrorIs(t, err, ports.ErrNotFound)
}

func TestAgentServiceRequirements_StoresEmptySetAsNull(t *testing.T) {
	f := newRequirementLockFixture(t)
	require.NoError(t, NewAgentRepository(f.first).WithLockedServiceRequirements(context.Background(), f.agent.ID,
		func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			return &storage.ServiceRequirementsWrite{Requirements: []storage.ServiceRequirement{}, UpdatedAt: time.Now().UTC()}, nil
		}))

	var isNull bool
	require.NoError(t, f.first.db.QueryRowContext(context.Background(), `SELECT service_requirements IS NULL FROM agents WHERE id = $1`, f.agent.ID).Scan(&isNull))
	assert.True(t, isNull)
}

func TestAgentServiceRequirements_ResultsAndSpans(t *testing.T) {
	f := newRequirementLockFixture(t)
	repo := NewAgentRepository(f.first)
	ruleErr := errors.New("rule violated")
	missingService := id.NewServiceID()
	nothing := func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error) { return nil, nil }

	tests := []struct {
		name        string
		agentID     id.AgentID
		change      requirementChangeFunc
		wantKind    storage.ErrorKind
		wantErr     error
		wantSpans   []string
		wantOutcome string
	}{
		{name: "nil write", agentID: f.agent.ID, change: nothing, wantSpans: []string{requirementLockSpan}},
		{
			name: "callback error", agentID: f.agent.ID, wantErr: ruleErr, wantSpans: []string{requirementLockSpan},
			change: func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error) { return nil, ruleErr },
		},
		{
			name: "missing agent", agentID: id.NewAgentID(), wantErr: ports.ErrNotFound, wantKind: storage.ErrorKindNotFound,
			wantSpans: []string{requirementLockSpan}, wantOutcome: "not_found",
			change: func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
				t.Error("the change must not run without an agent")
				return nil, nil
			},
		},
		{
			name: "missing written service", agentID: f.agent.ID, wantErr: ports.ErrRequiredServiceNotFound, wantKind: storage.ErrorKindNotFound,
			wantSpans: []string{requirementLockSpan, requirementCommitSpan}, wantOutcome: "not_found",
			change: func(context.Context, *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
				return &storage.ServiceRequirementsWrite{
					Requirements: []storage.ServiceRequirement{{ServiceID: missingService, RequirementType: storage.RequirementTypeOptional}},
					Written:      &missingService, UpdatedAt: time.Now().UTC(),
				}, nil
			},
		},
	}
	before := f.row(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := recordStorageSpans(t)
			ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
			defer caller.End()

			err := repo.WithLockedServiceRequirements(ctx, tt.agentID, tt.change)

			require.ErrorIs(t, err, tt.wantErr)
			if tt.wantKind != "" {
				assert.Equal(t, tt.wantKind, requireStorageErrorKind(t, err))
			}
			spans := requireStorageSpans(t, recorder, caller.SpanContext(), tt.wantSpans...)
			assertStorageSpanResult(t, spans[len(spans)-1], codes.Unset, "", tt.wantOutcome)
			assert.Equal(t, before, f.row(t))
		})
	}

	t.Run("the change runs between both spans, with the caller's span", func(t *testing.T) {
		recorder := recordStorageSpans(t)
		ctx, caller := otel.Tracer("test").Start(context.Background(), "caller")
		defer caller.End()
		var observed callbackObservation

		require.NoError(t, repo.WithLockedServiceRequirements(ctx, f.agent.ID, func(ctx context.Context, current *storage.Agent) (*storage.ServiceRequirementsWrite, error) {
			observed = observeCallback(ctx, recorder)
			return f.add(1)(ctx, current)
		}))

		assert.Equal(t, caller.SpanContext(), observed.span)
		assert.Equal(t, []string{requirementLockSpan}, observed.endedBefore)
		for _, span := range requireStorageSpans(t, recorder, caller.SpanContext(), requirementLockSpan, requirementCommitSpan) {
			assertStorageSpanResult(t, span, codes.Unset, "", "")
			assert.Equal(t, "WithLockedServiceRequirements", spanAttributes(span)["db.operation"])
		}
	})
}
