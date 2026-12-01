package consent_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage/memory"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const agOperator = id.Principal("ops-admin@example.com")

var (
	agServiceA  = id.MustParseServiceID("a0000000-0000-4000-8000-000000000001")
	agServiceB  = id.MustParseServiceID("a0000000-0000-4000-8000-000000000002")
	agServiceC  = id.MustParseServiceID("a0000000-0000-4000-8000-000000000003")
	agReader    = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000001")
	agOperatorS = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000002")
	agAdmin     = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000003")
	agWriter    = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000004")
	agBoth      = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000005")
	agMandatory = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000006")
	agElsewhere = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000007")
	agCaseRead  = id.MustParsePermissionSetID("b0000000-0000-4000-8000-000000000008")
)

// fakeAccounts is a ServiceAccountReader over a fixed set of accounts. It hands out only the
// ceiling; the account carries no credential to read.
type fakeAccounts struct {
	accounts map[id.ServiceAccountID]*model.ServiceAccount
	err      error
	calls    int
}

func (f *fakeAccounts) Get(_ context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	account, ok := f.accounts[accountID]
	if !ok || account.ServiceID != serviceID {
		return nil, storage.NewStorageError("GetServiceAccount", storage.ErrorKindNotFound, ports.ErrNotFound, "service account not found")
	}
	copied := *account
	return &copied, nil
}

func (f *fakeAccounts) add(serviceID id.ServiceID, scopes ...string) id.ServiceAccountID {
	accountID := id.NewServiceAccountID()
	f.accounts[accountID] = &model.ServiceAccount{ID: accountID, ServiceID: serviceID, CanonicalID: "account-" + accountID.String(), Kind: model.ServiceAccountKindJWTBearer, Scopes: scopes}
	return accountID
}

// permissionSetQuerier answers the consent querier from the memory permission-set store.
type permissionSetQuerier struct {
	repo *memory.PermissionSetRepository
}

func (q permissionSetQuerier) ValidateIDs(context.Context, []id.PermissionSetID) error { return nil }

func (q permissionSetQuerier) GetByIDs(ctx context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	return q.repo.GetByIDs(ctx, ids)
}

// scriptedGrants wraps the memory agent-grant store and can fail Save or Delete with scripted
// errors and count writes.
type scriptedGrants struct {
	ports.AgentGrantRepository
	saveErrs   []error
	deleteErrs []error
	saves      int
	deletes    int
}

func (s *scriptedGrants) Save(ctx context.Context, grant *storage.AgentGrant, expectedVersion *int64) (bool, error) {
	s.saves++
	if len(s.saveErrs) > 0 {
		err := s.saveErrs[0]
		s.saveErrs = s.saveErrs[1:]
		if err != nil {
			return false, err
		}
	}
	return s.AgentGrantRepository.Save(ctx, grant, expectedVersion)
}

func (s *scriptedGrants) Delete(ctx context.Context, agentID id.AgentID, expectedVersion *int64) (*storage.AgentGrant, error) {
	s.deletes++
	if len(s.deleteErrs) > 0 {
		err := s.deleteErrs[0]
		s.deleteErrs = s.deleteErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	return s.AgentGrantRepository.Delete(ctx, agentID, expectedVersion)
}

type agentGrantHarness struct {
	service  *consent.AgentGrantService
	agents   *memory.AgentRepository
	sets     *memory.PermissionSetRepository
	grants   *scriptedGrants
	accounts *fakeAccounts
	logs     *bytes.Buffer
	agent    *storage.Agent
	now      time.Time
}

func versionMismatch() error {
	return storage.NewStorageError("SaveAgentGrant", storage.ErrorKindConflict, ports.ErrAgentGrantVersionMismatch, "version mismatch")
}

// newAgentGrantHarness seeds sets on services A, B and C and an agent that declares Reader as
// mandatory and Operator, Admin, Writer, Both and CaseRead as optional, without service
// requirements.
func newAgentGrantHarness(t *testing.T) *agentGrantHarness {
	t.Helper()
	ctx := context.Background()
	h := &agentGrantHarness{
		agents:   memory.NewAgentRepository(),
		accounts: &fakeAccounts{accounts: map[id.ServiceAccountID]*model.ServiceAccount{}},
		logs:     &bytes.Buffer{},
		now:      time.Now().UTC().Truncate(time.Microsecond),
	}
	h.sets = memory.NewPermissionSetRepository().WithAgentRepository(h.agents)
	for setID, scopes := range map[id.PermissionSetID][]storage.ServiceScope{
		agReader:    {{ServiceID: agServiceA, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}},
		agOperatorS: {{ServiceID: agServiceA, Scopes: []string{"read", "write"}, RequirementType: storage.RequirementTypeOptional}},
		agAdmin:     {{ServiceID: agServiceA, Scopes: []string{"read", "write", "admin"}, RequirementType: storage.RequirementTypeOptional}},
		agWriter:    {{ServiceID: agServiceA, Scopes: []string{"write"}, RequirementType: storage.RequirementTypeOptional}},
		agBoth: {
			{ServiceID: agServiceA, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional},
			{ServiceID: agServiceB, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional},
		},
		agMandatory: {{ServiceID: agServiceB, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeMandatory}},
		agElsewhere: {{ServiceID: agServiceC, Scopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}},
		agCaseRead:  {{ServiceID: agServiceA, Scopes: []string{"Read"}, RequirementType: storage.RequirementTypeOptional}},
	} {
		require.NoError(t, h.sets.Create(ctx, &storage.PermissionSet{ID: setID, Name: "set " + setID.String(), Description: "set", ServiceScopes: scopes}))
	}
	h.agent = &storage.Agent{
		DisplayName: "triage-bot", Description: "agent",
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: agReader, RequirementType: storage.RequirementTypeMandatory},
			{PermissionSetID: agOperatorS, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: agAdmin, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: agWriter, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: agBoth, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: agCaseRead, RequirementType: storage.RequirementTypeOptional},
		},
	}
	require.NoError(t, h.agents.Create(ctx, h.agent))
	userGrants := memory.NewUserGrantRepository().WithPermissionSetRepository(h.sets)
	h.grants = &scriptedGrants{AgentGrantRepository: memory.NewAgentGrantRepository(userGrants, &fakeAccounts{accounts: h.accounts.accounts})}
	handler := principalPolicyHandler{next: slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug})}
	h.service = consent.NewAgentGrantService(h.agents, permissionSetQuerier{h.sets}, h.accounts, h.grants, func() time.Time { return h.now }, slog.New(handler))
	return h
}

func (h *agentGrantHarness) updateAgent(t *testing.T, mutate func(*storage.Agent)) {
	t.Helper()
	agent, err := h.agents.Get(context.Background(), h.agent.ID)
	require.NoError(t, err)
	mutate(agent)
	require.NoError(t, h.agents.Update(context.Background(), agent))
}

func (h *agentGrantHarness) put(req consent.AgentGrantRequest, expectedVersion *int64) (*storage.AgentGrant, consent.AgentGrantOutcome, error) {
	return h.service.Put(context.Background(), agOperator, h.agent.ID, req, expectedVersion)
}

func (h *agentGrantHarness) records(t *testing.T) []map[string]any {
	t.Helper()
	var records []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(h.logs.Bytes()))
	for {
		var record map[string]any
		err := decoder.Decode(&record)
		if errors.Is(err, io.EOF) {
			return records
		}
		require.NoError(t, err)
		records = append(records, record)
	}
}

func (h *agentGrantHarness) events(t *testing.T) []string {
	t.Helper()
	events := []string{}
	for _, record := range h.records(t) {
		if event, ok := record["event"].(string); ok {
			events = append(events, event)
		}
	}
	return events
}

// principalPolicyHandler stands in for the principal policy of LOGGING.md section 5.
type principalPolicyHandler struct{ next slog.Handler }

func (h principalPolicyHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h principalPolicyHandler) Handle(ctx context.Context, record slog.Record) error {
	rendered := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		if principal, ok := attr.Value.Any().(id.Principal); ok {
			attr = slog.String(attr.Key, "policy("+principal.String()+")")
		}
		rendered.AddAttrs(attr)
		return true
	})
	return h.next.Handle(ctx, rendered)
}

func (h principalPolicyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return principalPolicyHandler{h.next.WithAttrs(attrs)}
}

func (h principalPolicyHandler) WithGroup(name string) slog.Handler {
	return principalPolicyHandler{h.next.WithGroup(name)}
}

func requireValidation(t *testing.T, err error, message string) {
	t.Helper()
	require.ErrorIs(t, err, consent.ErrAgentGrantInvalid)
	var validation *consent.AgentGrantValidationError
	require.ErrorAs(t, err, &validation)
	assert.Equal(t, message, validation.Message)
}

func bindings(pairs ...any) map[id.ServiceID]id.ServiceAccountID {
	out := map[id.ServiceID]id.ServiceAccountID{}
	for i := 0; i < len(pairs); i += 2 {
		out[pairs[i].(id.ServiceID)] = pairs[i+1].(id.ServiceAccountID)
	}
	return out
}

func version(v int64) *int64 { return &v }

func TestAgentGrantService_UnknownAgent(t *testing.T) {
	h := newAgentGrantHarness(t)
	ctx := context.Background()
	unknown := id.NewAgentID()

	_, err := h.service.Get(ctx, unknown)
	assert.ErrorIs(t, err, consent.ErrAgentGrantAgentNotFound)
	_, _, err = h.service.Put(ctx, agOperator, unknown, consent.AgentGrantRequest{}, nil)
	assert.ErrorIs(t, err, consent.ErrAgentGrantAgentNotFound)
	assert.ErrorIs(t, h.service.Delete(ctx, agOperator, unknown, nil), consent.ErrAgentGrantAgentNotFound)
	assert.Zero(t, h.grants.saves)
}

func TestAgentGrantService_GetWithoutGrant(t *testing.T) {
	h := newAgentGrantHarness(t)
	_, err := h.service.Get(context.Background(), h.agent.ID)
	assert.ErrorIs(t, err, consent.ErrAgentGrantNotFound)
}

func TestAgentGrantService_CreateAddsMandatorySetsCoverageAndBinding(t *testing.T) {
	h := newAgentGrantHarness(t)
	account := h.accounts.add(agServiceA, "read")

	grant, outcome, err := h.put(consent.AgentGrantRequest{Bindings: bindings(agServiceA, account)}, nil)

	require.NoError(t, err)
	assert.Equal(t, consent.AgentGrantCreated, outcome)
	assert.Equal(t, int64(1), grant.Version)
	assert.Equal(t, storage.PrincipalKindAgent, grant.Grant.PrincipalKind)
	assert.Equal(t, id.Principal(h.agent.ID.String()), grant.Grant.Principal)
	assert.Equal(t, []storage.GrantedPermissionSetEntry{{PermissionSetID: agReader, IncludedServiceIDs: []id.ServiceID{agServiceA}}}, grant.Grant.GrantedPermissionSets)
	assert.Equal(t, []storage.ServiceAccountBinding{{ServiceID: agServiceA, ServiceAccountID: account}}, grant.Bindings)
	assert.Equal(t, h.now, grant.Grant.CreatedAt)
	stored, err := h.service.Get(context.Background(), h.agent.ID)
	require.NoError(t, err)
	assert.Equal(t, grant, stored)
}

func TestAgentGrantService_ListedMandatorySetChangesNothing(t *testing.T) {
	h := newAgentGrantHarness(t)
	onlyOptional, _, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS}}, nil)
	require.NoError(t, err)
	assert.Equal(t, []id.PermissionSetID{agReader, agOperatorS}, onlyOptional.PermissionSetIDs())

	both, outcome, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS, agReader}}, nil)

	require.NoError(t, err)
	assert.Equal(t, consent.AgentGrantUnchanged, outcome)
	assert.Equal(t, onlyOptional.Version, both.Version)
	assert.Equal(t, 1, h.grants.saves, "an unchanged write calls no Save")
}

func TestAgentGrantService_RulesInOrder(t *testing.T) {
	past := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	missingSet := id.MustParsePermissionSetID("b0000000-0000-4000-8000-0000000000ff")
	type setup func(t *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string)
	tests := map[string]setup{
		"rule 1 past valid_until wins over every later rule": func(_ *testing.T, _ *agentGrantHarness) (consent.AgentGrantRequest, string) {
			return consent.AgentGrantRequest{ValidUntil: &past, PermissionSetIDs: []id.PermissionSetID{agElsewhere, agElsewhere}}, "valid_until must be in the future"
		},
		"rule 2 duplicates win over undeclared sets": func(_ *testing.T, _ *agentGrantHarness) (consent.AgentGrantRequest, string) {
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agElsewhere, agElsewhere}}, "permission_sets must not contain duplicates"
		},
		"rule 3 an undeclared set": func(_ *testing.T, _ *agentGrantHarness) (consent.AgentGrantRequest, string) {
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS, agElsewhere}}, "permission set " + agElsewhere.String() + " is not declared by the agent"
		},
		"rule 4 nothing to grant": func(t *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			h.updateAgent(t, func(a *storage.Agent) { a.PermissionSets[0].RequirementType = storage.RequirementTypeOptional })
			return consent.AgentGrantRequest{}, "agent grant must contain at least one permission set"
		},
		"rule 5 a granted set no longer exists": func(t *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			h.updateAgent(t, func(a *storage.Agent) {
				a.PermissionSets = append(a.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: missingSet, RequirementType: storage.RequirementTypeOptional})
			})
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{missingSet}}, "permission set " + missingSet.String() + " no longer exists"
		},
		"rule 6 a set covering no service of the agent": func(t *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			h.updateAgent(t, func(a *storage.Agent) {
				a.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: agServiceA, RequirementType: storage.RequirementTypeOptional, RequireAllScopes: true}}
				a.PermissionSets = append(a.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: agElsewhere, RequirementType: storage.RequirementTypeOptional})
			})
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agElsewhere}}, "permission set " + agElsewhere.String() + " covers no service of the agent"
		},
		"rule 7 an uncovered service wins over a foreign account": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			return consent.AgentGrantRequest{Bindings: bindings(agServiceA, h.accounts.add(agServiceB), agServiceC, h.accounts.add(agServiceC))},
				"service_account_bindings[" + agServiceC.String() + "]: service is not covered by the grant"
		},
		"rule 7 names the lowest uncovered service first": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			return consent.AgentGrantRequest{Bindings: bindings(agServiceC, h.accounts.add(agServiceC), agServiceB, h.accounts.add(agServiceB))},
				"service_account_bindings[" + agServiceB.String() + "]: service is not covered by the grant"
		},
		"rule 8 an account of another service": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			foreign := h.accounts.add(agServiceB, "read")
			return consent.AgentGrantRequest{Bindings: bindings(agServiceA, foreign)},
				"service_account_bindings[" + agServiceA.String() + "]: service account " + foreign.String() + " is not an account of this service"
		},
		"rule 8 a missing account reads alike": func(_ *testing.T, _ *agentGrantHarness) (consent.AgentGrantRequest, string) {
			missing := id.NewServiceAccountID()
			return consent.AgentGrantRequest{Bindings: bindings(agServiceA, missing)},
				"service_account_bindings[" + agServiceA.String() + "]: service account " + missing.String() + " is not an account of this service"
		},
		"rule 9 a service a granted set marks mandatory left unbound": func(t *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			h.updateAgent(t, func(a *storage.Agent) {
				a.PermissionSets = append(a.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: agMandatory, RequirementType: storage.RequirementTypeOptional})
			})
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agMandatory}, Bindings: bindings(agServiceA, h.accounts.add(agServiceA, "write"))},
				"service_account_bindings[" + agServiceB.String() + "]: service is mandatory for the agent and must be bound"
		},
		"rule 9 a service the requirements mark mandatory left unbound": func(t *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			h.updateAgent(t, func(a *storage.Agent) {
				a.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: agServiceA, RequirementType: storage.RequirementTypeMandatory, RequireAllScopes: true}}
			})
			return consent.AgentGrantRequest{}, "service_account_bindings[" + agServiceA.String() + "]: service is mandatory for the agent and must be bound"
		},
		"rule 10 effective scopes beyond the ceiling, sorted": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			account := h.accounts.add(agServiceA, "read")
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agAdmin}, Bindings: bindings(agServiceA, account)},
				"service_account_bindings[" + agServiceA.String() + "]: scopes [admin write] exceed the ceiling of service account " + account.String()
		},
		"rule 10 compares byte for byte": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			account := h.accounts.add(agServiceA, "read", "write")
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agCaseRead}, Bindings: bindings(agServiceA, account)},
				"service_account_bindings[" + agServiceA.String() + "]: scopes [Read] exceed the ceiling of service account " + account.String()
		},
		"rule 10 write does not contain read": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			account := h.accounts.add(agServiceA, "write")
			return consent.AgentGrantRequest{Bindings: bindings(agServiceA, account)},
				"service_account_bindings[" + agServiceA.String() + "]: scopes [read] exceed the ceiling of service account " + account.String()
		},
		"rule 10 checks the union of granted sets": func(_ *testing.T, h *agentGrantHarness) (consent.AgentGrantRequest, string) {
			account := h.accounts.add(agServiceA, "read")
			return consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agWriter}, Bindings: bindings(agServiceA, account)},
				"service_account_bindings[" + agServiceA.String() + "]: scopes [write] exceed the ceiling of service account " + account.String()
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			h := newAgentGrantHarness(t)
			req, message := setup(t, h)

			_, _, err := h.put(req, nil)

			requireValidation(t, err, message)
			assert.Zero(t, h.grants.saves, "a refused write stores nothing")
			assert.Empty(t, h.events(t), "a refused write writes no audit record")
		})
	}
}

func TestAgentGrantService_AcceptedBindingsAndCoverage(t *testing.T) {
	t.Run("a covered non-mandatory service may stay unbound", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.accounts.add(agServiceA, "read")
		grant, _, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agAdmin}}, nil)
		require.NoError(t, err)
		assert.Empty(t, grant.Bindings, "no ceiling check and no default account for an unbound service")
	})
	t.Run("an account whose credential has expired is accepted", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		account := h.accounts.add(agServiceA, "read")
		expired := h.now.Add(-time.Hour)
		h.accounts.accounts[account].CredentialExpiresAt = &expired
		_, _, err := h.put(consent.AgentGrantRequest{Bindings: bindings(agServiceA, account)}, nil)
		require.NoError(t, err)
	})
	t.Run("the union within the ceiling is stored", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		account := h.accounts.add(agServiceA, "read", "write")
		_, _, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agWriter}, Bindings: bindings(agServiceA, account)}, nil)
		require.NoError(t, err)
	})
	t.Run("service requirements limit coverage and narrow scopes before the ceiling check", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.updateAgent(t, func(a *storage.Agent) {
			a.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: agServiceA, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"read"}}}
		})
		account := h.accounts.add(agServiceA, "read")
		grant, _, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agAdmin, agBoth}, Bindings: bindings(agServiceA, account)}, nil)
		require.NoError(t, err)
		for _, entry := range grant.Grant.GrantedPermissionSets {
			assert.Equal(t, []id.ServiceID{agServiceA}, entry.IncludedServiceIDs, "service B lies outside the requirements")
		}
	})
	t.Run("only the account's ceiling is read", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		account := h.accounts.add(agServiceA, "read")
		_, _, err := h.put(consent.AgentGrantRequest{Bindings: bindings(agServiceA, account)}, nil)
		require.NoError(t, err)
		assert.Equal(t, 1, h.accounts.calls)
	})
}

func TestAgentGrantService_CopyOnWrite(t *testing.T) {
	h := newAgentGrantHarness(t)
	created, _, err := h.put(consent.AgentGrantRequest{}, nil)
	require.NoError(t, err)
	h.updateAgent(t, func(a *storage.Agent) { a.PermissionSets[1].RequirementType = storage.RequirementTypeMandatory })
	require.NoError(t, h.sets.Update(context.Background(), &storage.PermissionSet{ID: agReader, Name: "set " + agReader.String(), Description: "set",
		ServiceScopes: []storage.ServiceScope{{ServiceID: agServiceA, Scopes: []string{"read"}}, {ServiceID: agServiceB, Scopes: []string{"read"}}}}))

	stored, err := h.service.Get(context.Background(), h.agent.ID)
	require.NoError(t, err)
	assert.Equal(t, created, stored)

	rewritten, outcome, err := h.put(consent.AgentGrantRequest{}, nil)
	require.NoError(t, err)
	assert.Equal(t, consent.AgentGrantReplaced, outcome)
	assert.Equal(t, []id.PermissionSetID{agReader, agOperatorS}, rewritten.PermissionSetIDs())
	assert.Equal(t, []id.ServiceID{agServiceA, agServiceB}, rewritten.Grant.GrantedPermissionSets[0].IncludedServiceIDs)
}

func TestAgentGrantService_RoundTripOfARemovedDeclarationIsRefused(t *testing.T) {
	h := newAgentGrantHarness(t)
	grant, _, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS}}, nil)
	require.NoError(t, err)
	h.updateAgent(t, func(a *storage.Agent) { a.PermissionSets = a.PermissionSets[:1] })

	_, _, err = h.put(consent.AgentGrantRequest{PermissionSetIDs: grant.PermissionSetIDs()}, nil)

	requireValidation(t, err, "permission set "+agOperatorS.String()+" is not declared by the agent")
}

func TestAgentGrantService_ReplaceKeepsIdentityAndAudits(t *testing.T) {
	h := newAgentGrantHarness(t)
	account := h.accounts.add(agServiceA, "read", "write")
	created, _, err := h.put(consent.AgentGrantRequest{Bindings: bindings(agServiceA, account)}, nil)
	require.NoError(t, err)
	h.now = h.now.Add(time.Hour)
	until := h.now.Add(24 * time.Hour)

	replaced, outcome, err := h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS}, ValidUntil: &until}, nil)

	require.NoError(t, err)
	assert.Equal(t, consent.AgentGrantReplaced, outcome)
	assert.Equal(t, created.Grant.ID, replaced.Grant.ID)
	assert.Equal(t, created.Grant.CreatedAt, replaced.Grant.CreatedAt)
	assert.Equal(t, h.now, replaced.Grant.UpdatedAt)
	assert.Equal(t, int64(2), replaced.Version)
	assert.Empty(t, replaced.Bindings)

	records := h.records(t)
	require.Len(t, records, 2)
	assert.Equal(t, "consent.agent_grant.created", records[0]["event"])
	replacedRecord := records[1]
	assert.Equal(t, "consent.agent_grant.replaced", replacedRecord["event"])
	assert.Equal(t, "INFO", replacedRecord["level"])
	assert.Equal(t, "policy("+agOperator.String()+")", replacedRecord["operator_principal"])
	assert.Equal(t, h.agent.ID.String(), replacedRecord["agent_id"])
	assert.Equal(t, created.Grant.ID.String(), replacedRecord["grant_id"])
	assert.Equal(t, []any{agReader.String(), agOperatorS.String()}, replacedRecord["permission_sets"])
	assert.Equal(t, map[string]any{agReader.String(): []any{agServiceA.String()}, agOperatorS.String(): []any{agServiceA.String()}}, replacedRecord["granted_permission_sets"])
	assert.Equal(t, map[string]any{}, replacedRecord["service_account_bindings"])
	assert.Equal(t, until.Format(time.RFC3339Nano), replacedRecord["valid_until"])
	assert.Equal(t, []any{agReader.String()}, replacedRecord["previous_observed_permission_sets"])
	assert.Equal(t, map[string]any{agServiceA.String(): account.String()}, replacedRecord["previous_observed_service_account_bindings"])
	assert.NotContains(t, replacedRecord, "previous_observed_valid_until")
	assert.NotContains(t, replacedRecord, "principal")
}

func TestAgentGrantService_Preconditions(t *testing.T) {
	past := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	t.Run("a current If-Match is carried out and a different one is refused", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		_, _, err = h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS}}, version(2))
		assert.ErrorIs(t, err, consent.ErrAgentGrantPreconditionFailed)
		assert.ErrorIs(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, version(2)), consent.ErrAgentGrantPreconditionFailed)
		_, _, err = h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS}}, version(1))
		require.NoError(t, err)
		require.NoError(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, version(2)))
	})
	t.Run("any If-Match without a grant is refused and creates or deletes nothing", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		_, _, err := h.put(consent.AgentGrantRequest{}, version(1))
		assert.ErrorIs(t, err, consent.ErrAgentGrantPreconditionFailed)
		assert.ErrorIs(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, version(1)), consent.ErrAgentGrantPreconditionFailed)
		assert.ErrorIs(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, nil), consent.ErrAgentGrantNotFound)
		assert.Zero(t, h.grants.saves)
		_, err = h.service.Get(context.Background(), h.agent.ID)
		assert.ErrorIs(t, err, consent.ErrAgentGrantNotFound)
	})
	t.Run("a rule failure wins over a stale If-Match and over If-Match without a grant", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		_, _, err := h.put(consent.AgentGrantRequest{ValidUntil: &past}, version(1))
		requireValidation(t, err, "valid_until must be in the future")
		_, _, err = h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		_, _, err = h.put(consent.AgentGrantRequest{ValidUntil: &past}, version(9))
		requireValidation(t, err, "valid_until must be in the future")
	})
	t.Run("an identical write keeps the version and writes nothing", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		created, _, err := h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		h.logs.Reset()
		same, outcome, err := h.put(consent.AgentGrantRequest{}, version(1))
		require.NoError(t, err)
		assert.Equal(t, consent.AgentGrantUnchanged, outcome)
		assert.Equal(t, created, same)
		assert.Equal(t, 1, h.grants.saves)
		assert.Empty(t, h.events(t))
	})
}

func TestAgentGrantService_ConcurrentCommits(t *testing.T) {
	t.Run("without If-Match a lost race is re-read and applied again", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.grants.saveErrs = []error{versionMismatch(), versionMismatch()}
		grant, outcome, err := h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		assert.Equal(t, consent.AgentGrantCreated, outcome)
		assert.Equal(t, int64(1), grant.Version)
		assert.Equal(t, 3, h.grants.saves)
	})
	t.Run("a third lost race answers precondition failed and changes nothing", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.grants.saveErrs = []error{versionMismatch(), versionMismatch(), versionMismatch()}
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		assert.ErrorIs(t, err, consent.ErrAgentGrantPreconditionFailed)
		assert.Equal(t, 3, h.grants.saves)
		assert.Empty(t, h.events(t))
	})
	t.Run("with If-Match a mismatch at save answers precondition failed at once", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		h.grants.saveErrs = []error{versionMismatch()}
		_, _, err = h.put(consent.AgentGrantRequest{PermissionSetIDs: []id.PermissionSetID{agOperatorS}}, version(1))
		assert.ErrorIs(t, err, consent.ErrAgentGrantPreconditionFailed)
		assert.Equal(t, 2, h.grants.saves)
	})
	t.Run("a delete that loses three races answers precondition failed", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		h.grants.deleteErrs = []error{versionMismatch(), versionMismatch(), versionMismatch()}
		assert.ErrorIs(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, nil), consent.ErrAgentGrantPreconditionFailed)
		_, err = h.service.Get(context.Background(), h.agent.ID)
		require.NoError(t, err)
	})
}

func TestAgentGrantService_StoreErrors(t *testing.T) {
	t.Run("a reference removed during the write is a validation error", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.grants.saveErrs = []error{storage.NewStorageError("SaveAgentGrant", storage.ErrorKindNotFound, ports.ErrAgentGrantReferenceMissing, "missing")}
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		requireValidation(t, err, "agent grant references a permission set or service account that no longer exists")
		assert.Empty(t, h.events(t))
	})
	t.Run("a storage failure on save writes one write_failed record", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.grants.saveErrs = []error{storage.NewStorageError("SaveAgentGrant", storage.ErrorKindConnection, errors.New("down"), "down")}
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		require.Error(t, err)
		assert.NotErrorIs(t, err, consent.ErrAgentGrantInvalid)
		records := h.records(t)
		require.Len(t, records, 1)
		assert.Equal(t, "consent.agent_grant.write_failed", records[0]["event"])
		assert.Equal(t, "ERROR", records[0]["level"])
		assert.Equal(t, "put", records[0]["operation"])
		assert.Equal(t, "connection", records[0]["error_kind"])
		assert.Equal(t, "policy("+agOperator.String()+")", records[0]["operator_principal"])
	})
	t.Run("a storage failure on delete writes one write_failed record", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		_, _, err := h.put(consent.AgentGrantRequest{}, nil)
		require.NoError(t, err)
		h.logs.Reset()
		h.grants.deleteErrs = []error{storage.NewStorageError("DeleteAgentGrant", storage.ErrorKindTimeout, errors.New("slow"), "slow")}
		require.Error(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, nil))
		assert.Equal(t, []string{"consent.agent_grant.write_failed"}, h.events(t))
	})
	t.Run("an unreadable account fails closed", func(t *testing.T) {
		h := newAgentGrantHarness(t)
		h.accounts.err = storage.NewStorageError("GetServiceAccount", storage.ErrorKindConnection, errors.New("down"), "down")
		_, _, err := h.put(consent.AgentGrantRequest{Bindings: bindings(agServiceA, id.NewServiceAccountID())}, nil)
		require.Error(t, err)
		assert.NotErrorIs(t, err, consent.ErrAgentGrantInvalid)
		assert.Zero(t, h.grants.saves)
	})
}

func TestAgentGrantService_DeleteAudits(t *testing.T) {
	h := newAgentGrantHarness(t)
	account := h.accounts.add(agServiceA, "read")
	created, _, err := h.put(consent.AgentGrantRequest{Bindings: bindings(agServiceA, account)}, nil)
	require.NoError(t, err)
	h.logs.Reset()

	require.NoError(t, h.service.Delete(context.Background(), agOperator, h.agent.ID, nil))

	records := h.records(t)
	require.Len(t, records, 1)
	assert.Equal(t, "consent.agent_grant.deleted", records[0]["event"])
	assert.Equal(t, created.Grant.ID.String(), records[0]["grant_id"])
	assert.Equal(t, []any{agReader.String()}, records[0]["permission_sets"])
	assert.Equal(t, map[string]any{agServiceA.String(): account.String()}, records[0]["service_account_bindings"])
	_, err = h.service.Get(context.Background(), h.agent.ID)
	assert.ErrorIs(t, err, consent.ErrAgentGrantNotFound)
}
