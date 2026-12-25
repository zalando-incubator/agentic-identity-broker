package consent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type agentGrantRepositoryFake struct {
	row                  *storage.UserGrant
	gets, saves, deletes int
	save                 func(*storage.UserGrant, *storage.GrantRevision) (bool, error)
	deleteErr            error
	now                  func() time.Time
	onRead               func()
}

func (r *agentGrantRepositoryFake) Get(_ context.Context, agentID id.AgentID) (*storage.UserGrant, error) {
	r.gets++
	if r.onRead != nil {
		r.onRead()
	}
	if r.row == nil || r.row.AgentID != agentID {
		return nil, ports.ErrNotFound
	}
	return r.row.Copy(), nil
}

func (r *agentGrantRepositoryFake) Save(_ context.Context, grant *storage.UserGrant, expected *storage.GrantRevision) (bool, error) {
	r.saves++
	if r.save != nil {
		return r.save(grant, expected)
	}
	if (r.row == nil && expected != nil) || (r.row != nil && (expected == nil || *expected != grantRevision(r.row))) {
		return false, ports.ErrAgentGrantVersionMismatch
	}
	created := r.row == nil
	if created {
		grant.ID, grant.Version, grant.CreatedAt = id.NewGrantID(), 1, r.now()
	} else {
		grant.ID, grant.Version, grant.CreatedAt = r.row.ID, r.row.Version+1, r.row.CreatedAt
	}
	grant.UpdatedAt = r.now()
	r.row = grant.Copy()
	return created, nil
}

func (r *agentGrantRepositoryFake) Delete(_ context.Context, agentID id.AgentID, expected *storage.GrantRevision) (*storage.UserGrant, error) {
	r.deletes++
	if r.deleteErr != nil {
		return nil, r.deleteErr
	}
	if expected != nil && (r.row == nil || *expected != grantRevision(r.row)) {
		return nil, ports.ErrAgentGrantVersionMismatch
	}
	if r.row == nil || r.row.AgentID != agentID {
		return nil, ports.ErrNotFound
	}
	old := r.row.Copy()
	r.row = nil
	return old, nil
}

func grantRevision(g *storage.UserGrant) storage.GrantRevision {
	return storage.GrantRevision{GrantID: g.ID, Version: g.Version}
}

type agentGrantAgentFake struct {
	row                 *storage.Agent
	gets, canonicalGets int
	beforeGet           func(id.AgentID)
}

func (r *agentGrantAgentFake) Get(_ context.Context, agentID id.AgentID) (*storage.Agent, error) {
	r.gets++
	if r.beforeGet != nil {
		r.beforeGet(agentID)
	}
	if r.row == nil || r.row.ID != agentID {
		return nil, ports.ErrNotFound
	}
	return r.row.Copy(), nil
}
func (r *agentGrantAgentFake) GetByCanonicalID(_ context.Context, canonicalID string) (*storage.Agent, error) {
	r.canonicalGets++
	if r.row == nil || r.row.CanonicalID == nil || *r.row.CanonicalID != canonicalID {
		return nil, ports.ErrNotFound
	}
	return r.row.Copy(), nil
}

type agentGrantSetFake struct {
	rows       []*storage.PermissionSet
	calls      int
	beforeRead func()
}

func (r *agentGrantSetFake) GetByIDs(_ context.Context, ids []id.PermissionSetID) ([]*storage.PermissionSet, error) {
	r.calls++
	if r.beforeRead != nil {
		r.beforeRead()
	}
	var result []*storage.PermissionSet
	for _, row := range r.rows {
		if slices.Contains(ids, row.ID) {
			result = append(result, row.Copy())
		}
	}
	return result, nil
}

type agentGrantCapabilityFake struct {
	rows       []storage.Capability
	calls      int
	beforeRead func()
}

func (r *agentGrantCapabilityFake) GetByIDs(_ context.Context, ids []id.CapabilityID) ([]storage.Capability, error) {
	r.calls++
	if r.beforeRead != nil {
		r.beforeRead()
	}
	var result []storage.Capability
	for _, row := range r.rows {
		if slices.Contains(ids, row.ID) {
			result = append(result, row)
		}
	}
	return result, nil
}

type agentGrantCeilingFake struct {
	rows       []model.ServiceAccount
	calls      int
	requests   []map[id.ServiceID]id.ServiceAccountID
	err        error
	beforeRead func()
}

func (r *agentGrantCeilingFake) GetCeilings(_ context.Context, links map[id.ServiceID]id.ServiceAccountID) ([]model.ServiceAccount, error) {
	r.calls++
	r.requests = append(r.requests, maps.Clone(links))
	if r.beforeRead != nil {
		r.beforeRead()
	}
	return slices.Clone(r.rows), r.err
}

type agentGrantLockFake struct {
	calls      int
	held       bool
	beforeLock func()
}

func (l *agentGrantLockFake) WithLock(ctx context.Context, fn func(context.Context) error) error {
	l.calls++
	if l.beforeLock != nil {
		l.beforeLock()
	}
	l.held = true
	defer func() { l.held = false }()
	return fn(ctx)
}

type agentGrantFixture struct {
	service       *AgentGrantService
	repo          *agentGrantRepositoryFake
	agents        *agentGrantAgentFake
	sets          *agentGrantSetFake
	capabilities  *agentGrantCapabilityFake
	ceilings      *agentGrantCeilingFake
	lock          *agentGrantLockFake
	now           time.Time
	logs          bytes.Buffer
	auditObserver func(slog.Record)
	ctx           context.Context
	request       []storage.GrantedPermissionSetEntry
}

type agentGrantAuditHandler struct {
	slog.Handler
	fixture *agentGrantFixture
}

func (h agentGrantAuditHandler) Handle(ctx context.Context, record slog.Record) error {
	if h.fixture.auditObserver != nil {
		h.fixture.auditObserver(record)
	}
	return h.Handler.Handle(ctx, record)
}

func (h agentGrantAuditHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return agentGrantAuditHandler{Handler: h.Handler.WithAttrs(attrs), fixture: h.fixture}
}

func (h agentGrantAuditHandler) WithGroup(name string) slog.Handler {
	return agentGrantAuditHandler{Handler: h.Handler.WithGroup(name), fixture: h.fixture}
}

func newAgentGrantFixture(t *testing.T) *agentGrantFixture {
	t.Helper()
	f := &agentGrantFixture{now: time.Date(2040, 1, 2, 3, 4, 5, 0, time.UTC)}
	canonical := "test-agent"
	f.agents = &agentGrantAgentFake{row: &storage.Agent{ID: id.NewAgentID(), CanonicalID: &canonical}}
	f.repo = &agentGrantRepositoryFake{now: func() time.Time { return f.now }}
	f.sets, f.capabilities = &agentGrantSetFake{}, &agentGrantCapabilityFake{}
	for i := 0; i < 2; i++ {
		ps := &storage.PermissionSet{ID: id.NewPermissionSetID()}
		for j := 0; j < 2; j++ {
			c := storage.Capability{ID: id.NewCapabilityID(), CanonicalID: fmt.Sprintf("cap-%d-%d", i, j)}
			f.capabilities.rows = append(f.capabilities.rows, c)
			ps.Capabilities = append(ps.Capabilities, storage.CapabilityEntry{CapabilityID: c.ID, RequirementType: storage.RequirementTypeOptional})
		}
		f.sets.rows = append(f.sets.rows, ps)
		f.agents.row.PermissionSets = append(f.agents.row.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: ps.ID, RequirementType: storage.RequirementTypeOptional})
		f.request = append(f.request, storage.GrantedPermissionSetEntry{PermissionSetID: ps.ID, GrantedCapabilityIDs: []id.CapabilityID{ps.Capabilities[0].CapabilityID, ps.Capabilities[1].CapabilityID}})
	}
	f.ceilings, f.lock = &agentGrantCeilingFake{}, &agentGrantLockFake{}
	f.ctx = security.WithSecurityContext(t.Context(), security.SecurityContext{Actor: id.NewPrincipal("admin-operator")})
	f.service = NewAgentGrantService(f.repo, f.agents, slog.New(agentGrantAuditHandler{Handler: slog.NewJSONHandler(&f.logs, nil), fixture: f})).
		WithDefinitions(f.sets, f.capabilities, f.ceilings, f.lock).
		WithClock(func() time.Time { return f.now })
	return f
}

func (f *agentGrantFixture) seed() *storage.UserGrant {
	f.repo.row = &storage.UserGrant{ID: id.NewGrantID(), Version: 7, PrincipalKind: id.PrincipalKindAgent,
		Principal: id.NewPrincipal(f.agents.row.ID.String()), AgentID: f.agents.row.ID,
		GrantedPermissionSets: f.request, CreatedAt: f.now.Add(-2 * time.Hour), UpdatedAt: f.now.Add(-time.Hour)}
	f.repo.row = f.repo.row.Copy()
	return f.repo.row.Copy()
}
func (f *agentGrantFixture) replace(expiry *time.Time, expected *storage.GrantRevision) (*AgentGrantView, bool, error) {
	return f.service.Replace(f.ctx, f.agents.row.ID.String(), f.request, expiry, expected)
}

func (f *agentGrantFixture) link(serviceID id.ServiceID, scopes ...string) {
	accountID := id.NewServiceAccountID()
	if f.agents.row.ServiceAccountLinks == nil {
		f.agents.row.ServiceAccountLinks = make(map[id.ServiceID]id.ServiceAccountID)
	}
	f.agents.row.ServiceAccountLinks[serviceID] = accountID
	f.ceilings.rows = append(f.ceilings.rows, model.ServiceAccount{
		ID: accountID, ServiceID: serviceID, Kind: model.ServiceAccountKindJWTBearer, Scopes: scopes,
	})
}

func assertAgentGrantValidation(t *testing.T, err error, reason AgentGrantRejectionReason, serviceID id.ServiceID) {
	t.Helper()
	require.ErrorIs(t, err, ErrGrantValidation)
	var invalid *AgentGrantValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, reason, invalid.Reason)
	assert.Contains(t, invalid.Message, serviceID.String())
	require.NotErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
}

func TestAgentGrantEmptySelectionMessage(t *testing.T) {
	f := newAgentGrantFixture(t)
	f.request[0].GrantedCapabilityIDs = nil
	_, _, err := f.replace(nil, nil)
	var invalid *AgentGrantValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, AgentGrantEmptyPermissionSet, invalid.Reason)
	assert.Equal(t, fmt.Sprintf("select at least one capability for permission set %s", f.request[0].PermissionSetID), invalid.Message)
	assert.Zero(t, f.repo.saves)
}

func TestAgentGrantNanosecondExpiryReplay(t *testing.T) {
	f := newAgentGrantFixture(t)
	expiry := f.now.Add(time.Hour).Add(123456789 * time.Nanosecond)
	original := expiry
	created, isNew, err := f.replace(&expiry, nil)
	require.NoError(t, err)
	require.True(t, isNew)
	require.NotNil(t, created.Grant.ValidUntil)
	assert.Equal(t, expiry.Truncate(time.Microsecond), *created.Grant.ValidUntil)
	assert.Equal(t, original, expiry, "normalization must not mutate the caller's timestamp")
	// PostgreSQL persists timestamps at microsecond precision.
	storedExpiry := expiry.Truncate(time.Microsecond)
	f.repo.row.ValidUntil = &storedExpiry
	saved := f.repo.row.Copy()
	f.logs.Reset()
	for _, expected := range []*storage.GrantRevision{nil, &created.Revision} {
		replayed, isNew, err := f.replace(&expiry, expected)
		require.NoError(t, err)
		assert.False(t, isNew)
		assert.Equal(t, saved, replayed.Grant)
		assert.Equal(t, saved, f.repo.row)
		assert.Equal(t, 1, f.repo.saves)
		assert.Empty(t, f.logs.String())
	}
}

func TestAgentGrantRejectionsCarryResolvedAgentID(t *testing.T) {
	for _, operation := range []string{"validation", "replace precondition", "replace retries", "delete precondition"} {
		t.Run(operation, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			expected := &storage.GrantRevision{GrantID: id.NewGrantID(), Version: 1}
			var err error
			switch operation {
			case "validation":
				expiry := f.now
				_, _, err = f.service.Replace(f.ctx, "test-agent", f.request, &expiry, nil)
				require.ErrorIs(t, err, ErrGrantValidation)
			case "replace precondition":
				_, _, err = f.service.Replace(f.ctx, "test-agent", f.request, nil, expected)
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			case "replace retries":
				f.repo.save = func(*storage.UserGrant, *storage.GrantRevision) (bool, error) {
					return false, ports.ErrAgentGrantVersionMismatch
				}
				_, _, err = f.service.Replace(f.ctx, "test-agent", f.request, nil, nil)
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
				assert.Equal(t, 3, f.repo.saves)
			case "delete precondition":
				err = f.service.Delete(f.ctx, "test-agent", expected)
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			}
			var rejected *AgentGrantWriteError
			require.ErrorAs(t, err, &rejected)
			assert.Equal(t, f.agents.row.ID, rejected.AgentID)
		})
	}
}

func TestAgentGrantSelectedServiceView(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*agentGrantFixture, id.ServiceID, id.ServiceID)
		reason AgentGrantRejectionReason
	}{
		{"mandatory selected capability needs a link", func(f *agentGrantFixture, _, _ id.ServiceID) {
			f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
		}, AgentGrantMissingAccountLink},
		{"agent capability tightening needs a link", func(f *agentGrantFixture, _, _ id.ServiceID) {
			f.agents.row.PermissionSets[0].Capabilities = []storage.CapabilityEntry{{CapabilityID: f.capabilities.rows[0].ID, RequirementType: storage.RequirementTypeMandatory}}
		}, AgentGrantMissingAccountLink},
		{"mandatory set alone does not make an optional capability mandatory", func(f *agentGrantFixture, _, _ id.ServiceID) {
			f.agents.row.PermissionSets[0].RequirementType = storage.RequirementTypeMandatory
		}, ""},
		{"optional selected capability may remain unlinked", func(_ *agentGrantFixture, _, _ id.ServiceID) {}, ""},
		{"mandatory service requirement alone needs no link", func(f *agentGrantFixture, a, _ id.ServiceID) {
			f.agents.row.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: a, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"read"}}}
		}, ""},
		{"unselected optional set contributes no mandatory link", func(f *agentGrantFixture, a, b id.ServiceID) {
			f.capabilities.rows[2].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: b, Scopes: []string{"write"}}}
			f.sets.rows[1].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
			f.agents.row.ServiceRequirements = []storage.ServiceRequirement{
				{ServiceID: a, RequirementType: storage.RequirementTypeOptional},
				{ServiceID: b, RequirementType: storage.RequirementTypeMandatory},
			}
		}, ""},
		{"unselected capability scopes do not enter the union", func(f *agentGrantFixture, a, _ id.ServiceID) {
			f.capabilities.rows[1].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"write"}}}
			f.link(a, "read")
		}, ""},
		{"linked optional capability still checks its ceiling", func(f *agentGrantFixture, a, _ id.ServiceID) {
			f.link(a, "write")
		}, AgentGrantCeilingExceeded},
		{"raw scopes are not capped by agent required scopes", func(f *agentGrantFixture, a, _ id.ServiceID) {
			f.capabilities.rows[0].ServiceScopes[0].Scopes = []string{"read", "write"}
			f.agents.row.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: a, RequiredScopes: []string{"read"}, RequirementType: storage.RequirementTypeOptional}}
			f.link(a, "read")
		}, AgentGrantCeilingExceeded},
		{"scope-less mandatory service still needs a link", func(f *agentGrantFixture, _, _ id.ServiceID) {
			f.capabilities.rows[0].ServiceScopes[0].Scopes = nil
			f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
		}, AgentGrantMissingAccountLink},
		{"scope-less service with a supported linked account succeeds", func(f *agentGrantFixture, a, _ id.ServiceID) {
			f.capabilities.rows[0].ServiceScopes[0].Scopes = nil
			f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
			f.link(a, "unrelated")
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a, b := id.NewServiceID(), id.NewServiceID()
			f.request = f.request[:1]
			f.request[0].GrantedCapabilityIDs = f.request[0].GrantedCapabilityIDs[:1]
			f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
			tc.setup(f, a, b)
			links := f.agents.row.Copy().ServiceAccountLinks
			view, _, err := f.replace(nil, nil)
			if tc.reason != "" {
				assertAgentGrantValidation(t, err, tc.reason, a)
				assert.Zero(t, f.repo.saves)
				assert.Nil(t, f.repo.row)
				assert.Empty(t, f.logs.String())
			} else {
				require.NoError(t, err)
				assert.Equal(t, f.request, view.Grant.GrantedPermissionSets)
				assert.Equal(t, links, f.agents.row.ServiceAccountLinks, "no implicit account selection or link creation")
			}
		})
	}
}

func TestAgentGrantSelectedServiceUnion(t *testing.T) {
	for _, missing := range []string{"", "second service link", "read", "write", "post"} {
		t.Run(missing, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a, b := id.NewServiceID(), id.NewServiceID()
			f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{
				{ServiceID: a, Scopes: []string{"read", "write"}}, {ServiceID: b, Scopes: []string{"post"}},
			}
			f.capabilities.rows[1].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
			f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
			// The same capability is optional in the second selected set.
			f.sets.rows[1].Capabilities = []storage.CapabilityEntry{{CapabilityID: f.capabilities.rows[0].ID, RequirementType: storage.RequirementTypeOptional}}
			f.request[1].GrantedCapabilityIDs = []id.CapabilityID{f.capabilities.rows[0].ID}
			aScopes, bScopes := []string{"read", "write"}, []string{"post"}
			aScopes = slices.DeleteFunc(aScopes, func(scope string) bool { return scope == missing })
			bScopes = slices.DeleteFunc(bScopes, func(scope string) bool { return scope == missing })
			f.link(a, aScopes...)
			if missing != "second service link" {
				f.link(b, bScopes...)
			}
			view, _, err := f.replace(nil, nil)
			if missing == "" {
				require.NoError(t, err)
				assert.Equal(t, f.request, view.Grant.GrantedPermissionSets, "shared IDs remain selected in each set without duplicate scope requirements")
			} else {
				serviceID, reason := a, AgentGrantCeilingExceeded
				if missing == "post" || missing == "second service link" {
					serviceID = b
				}
				if missing == "second service link" {
					reason = AgentGrantMissingAccountLink
				}
				assertAgentGrantValidation(t, err, reason, serviceID)
				assert.Zero(t, f.repo.saves)
				assert.Nil(t, f.repo.row)
				assert.Empty(t, f.logs.String())
			}
		})
	}
}

func TestAgentGrantAllLinkedCeilingsSnapshot(t *testing.T) {
	f := newAgentGrantFixture(t)
	a, b, outside := id.NewServiceID(), id.NewServiceID(), id.NewServiceID()
	f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
	f.capabilities.rows[1].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: b}}
	f.link(a, "read")
	f.link(b, "anything")
	f.link(outside, "unselected")
	links := maps.Clone(f.agents.row.ServiceAccountLinks)
	assertLocked := func() { assert.True(t, f.lock.held) }
	f.sets.beforeRead, f.capabilities.beforeRead, f.ceilings.beforeRead = assertLocked, assertLocked, assertLocked
	f.agents.beforeGet = func(id.AgentID) {
		if f.agents.gets > 1 {
			assertLocked()
		}
	}
	_, _, err := f.replace(nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []map[id.ServiceID]id.ServiceAccountID{links}, f.ceilings.requests, "one batch includes every exact linked pair, not just selected services")
	assert.Equal(t, 1, f.ceilings.calls)
	assert.Equal(t, 1, f.sets.calls)
	assert.Equal(t, 1, f.capabilities.calls)
	assert.Equal(t, links, f.agents.row.ServiceAccountLinks)
}

func TestAgentGrantCeilingSnapshotExactCoverage(t *testing.T) {
	for _, mutation := range []string{"missing row", "wrong service", "wrong account", "duplicate row", "extra row"} {
		t.Run(mutation, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a, b := id.NewServiceID(), id.NewServiceID()
			f.link(a, "read")
			f.link(b, "read")
			before := f.seed()
			switch mutation {
			case "missing row":
				f.ceilings.rows = f.ceilings.rows[1:]
			case "wrong service":
				f.ceilings.rows[0].ServiceID = id.NewServiceID()
			case "wrong account":
				f.ceilings.rows[0].ID = id.NewServiceAccountID()
			case "duplicate row":
				f.ceilings.rows = append(f.ceilings.rows, f.ceilings.rows[0])
			case "extra row":
				f.ceilings.rows = append(f.ceilings.rows, model.ServiceAccount{ID: id.NewServiceAccountID(), ServiceID: id.NewServiceID(), Kind: model.ServiceAccountKindJWTBearer})
			}
			_, _, err := f.replace(nil, nil)
			require.ErrorIs(t, err, ErrGrantValidation, "incomplete or inexact snapshot coverage must fail closed even for an equal selection")
			assert.Zero(t, f.repo.gets)
			assert.Zero(t, f.repo.saves)
			assert.Equal(t, before, f.repo.row)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantSnapshotReadFailureIsAtomic(t *testing.T) {
	f := newAgentGrantFixture(t)
	f.link(id.NewServiceID(), "read")
	before := f.seed()
	f.ceilings.err = errors.New("snapshot unavailable")
	_, _, err := f.replace(nil, nil)
	require.ErrorIs(t, err, f.ceilings.err)
	assert.Zero(t, f.repo.gets)
	assert.Zero(t, f.repo.saves)
	assert.Equal(t, before, f.repo.row)
	assert.Empty(t, f.logs.String())
}

func TestAgentGrantUnsupportedLinkedKinds(t *testing.T) {
	for _, view := range []string{"mandatory", "scope-less", "optional", "outside selected view"} {
		for _, kind := range []model.ServiceAccountKind{"", "undefined"} {
			t.Run(view+"/"+string(kind), func(t *testing.T) {
				f := newAgentGrantFixture(t)
				a := id.NewServiceID()
				if view != "outside selected view" {
					f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
				}
				if view == "scope-less" {
					f.capabilities.rows[0].ServiceScopes[0].Scopes = nil
				}
				if view == "mandatory" {
					f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
				}
				f.link(a, "read")
				f.ceilings.rows[0].Kind = kind
				before := f.seed()
				_, _, err := f.replace(nil, nil)
				assertAgentGrantValidation(t, err, AgentGrantUnsupportedAccountKind, a)
				require.EqualError(t, err, fmt.Sprintf("linked service account for service %s has an unsupported kind", a))
				assert.Zero(t, f.repo.saves)
				assert.Zero(t, f.repo.gets)
				assert.Equal(t, before, f.repo.row)
				assert.Empty(t, f.logs.String())
			})
		}
	}
}

func TestAgentGrantClientCredentialsAccountUsesTheLiteralCeiling(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ceiling []string
		reason  AgentGrantRejectionReason
	}{
		{"within the ceiling", []string{"read", "write"}, ""},
		{"beyond the ceiling", []string{"read:all"}, AgentGrantCeilingExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a := id.NewServiceID()
			f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
			f.link(a, tc.ceiling...)
			f.ceilings.rows[0].Kind = model.ServiceAccountKindClientCredentials
			_, _, err := f.replace(nil, nil)
			if tc.reason == "" {
				require.NoError(t, err)
				assert.Equal(t, 1, f.repo.saves)
				return
			}
			assertAgentGrantValidation(t, err, tc.reason, a)
			assert.Zero(t, f.repo.saves)
		})
	}
}

func TestAgentGrantLinkedKindValidationPrecedesExpiryAndSelection(t *testing.T) {
	for _, fault := range []string{"expired", "undeclared selection"} {
		t.Run(fault, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a := id.NewServiceID()
			f.link(a, "read")
			f.ceilings.rows[0].Kind = "undefined"
			var expiry *time.Time
			if fault == "expired" {
				expiry = &f.now
			} else {
				f.request[0].PermissionSetID = id.NewPermissionSetID()
			}
			_, _, err := f.replace(expiry, nil)
			assertAgentGrantValidation(t, err, AgentGrantUnsupportedAccountKind, a)
			assert.Zero(t, f.repo.gets)
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantMissingUnselectedDefinitionsFailClosed(t *testing.T) {
	for _, missing := range []string{"set", "capability"} {
		t.Run(missing, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			f.request = f.request[:1]
			before := f.seed()
			if missing == "set" {
				f.sets.rows = f.sets.rows[:1]
			} else {
				f.capabilities.rows = f.capabilities.rows[:3]
			}
			_, _, err := f.replace(nil, nil)
			require.ErrorIs(t, err, ErrGrantValidation, "every definition offered by the declaration is required, even outside the selected view")
			assert.Equal(t, before, f.repo.row)
			assert.Zero(t, f.repo.gets)
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantServiceErrorsDeterministic(t *testing.T) {
	for _, reason := range []AgentGrantRejectionReason{AgentGrantMissingAccountLink, AgentGrantCeilingExceeded, AgentGrantUnsupportedAccountKind} {
		t.Run(string(reason), func(t *testing.T) {
			f := newAgentGrantFixture(t)
			ids := []id.ServiceID{id.NewServiceID(), id.NewServiceID()}
			slices.SortFunc(ids, func(a, b id.ServiceID) int { return strings.Compare(a.String(), b.String()) })
			// Catalogue, declaration and snapshot order deliberately oppose UUID order.
			f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: ids[1], Scopes: []string{"read"}}, {ServiceID: ids[0], Scopes: []string{"read"}}}
			f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
			if reason != AgentGrantMissingAccountLink {
				f.link(ids[1], "write")
				f.link(ids[0], "write")
			}
			if reason == AgentGrantUnsupportedAccountKind {
				for i := range f.ceilings.rows {
					f.ceilings.rows[i].Kind = "undefined"
				}
			}
			_, _, err := f.replace(nil, nil)
			assertAgentGrantValidation(t, err, reason, ids[0])
			assert.NotContains(t, err.Error(), ids[1].String())
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantCurrentValidationBeforePreconditionOrNoop(t *testing.T) {
	for _, fault := range []string{"missing link", "ceiling exceeded", "unsupported kind", "missing set", "missing capability"} {
		for _, precondition := range []string{"absent", "current", "stale"} {
			t.Run(fault+"/"+precondition, func(t *testing.T) {
				f := newAgentGrantFixture(t)
				a := id.NewServiceID()
				f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
				f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
				f.link(a, "read")
				before := f.seed()
				var expected *storage.GrantRevision
				if precondition != "absent" {
					r := grantRevision(before)
					if precondition == "stale" {
						r.Version--
					}
					expected = &r
				}
				switch fault {
				case "missing link":
					delete(f.agents.row.ServiceAccountLinks, a)
					f.ceilings.rows = nil
				case "ceiling exceeded":
					f.ceilings.rows[0].Scopes = []string{"write"}
				case "unsupported kind":
					f.ceilings.rows[0].Kind = "undefined"
				case "missing set":
					f.sets.rows = f.sets.rows[1:]
				case "missing capability":
					f.capabilities.rows = f.capabilities.rows[1:]
				}
				_, _, err := f.replace(nil, expected)
				require.ErrorIs(t, err, ErrGrantValidation)
				require.NotErrorIs(t, err, ports.ErrAgentGrantVersionMismatch, "invalid current inputs are 400 even with stale If-Match, never an accepted no-op")
				assert.Zero(t, f.repo.gets)
				assert.Zero(t, f.repo.saves)
				assert.Equal(t, before, f.repo.row)
				assert.Empty(t, f.logs.String())
			})
		}
	}
}

func TestAgentGrantUsesFreshLockedServiceDefinitions(t *testing.T) {
	for _, change := range []string{"scope widening", "link removal", "mandatory tightening"} {
		t.Run(change, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a := id.NewServiceID()
			f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
			f.link(a, "read")
			f.lock.beforeLock = func() {
				switch change {
				case "scope widening":
					f.capabilities.rows[0].ServiceScopes[0].Scopes = []string{"read", "write"}
				case "link removal":
					f.agents.row.ServiceAccountLinks = nil
					f.ceilings.rows = nil
					f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
				case "mandatory tightening":
					f.capabilities.rows[1].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: id.NewServiceID()}}
					f.sets.rows[0].Capabilities[1].RequirementType = storage.RequirementTypeMandatory
				}
			}
			f.sets.beforeRead = func() { assert.True(t, f.lock.held) }
			f.capabilities.beforeRead = func() { assert.True(t, f.lock.held) }
			f.ceilings.beforeRead = func() { assert.True(t, f.lock.held) }
			_, _, err := f.replace(nil, nil)
			require.ErrorIs(t, err, ErrGrantValidation)
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantCASRetryRevalidatesLinksScopesAndCeilings(t *testing.T) {
	for _, change := range []string{"link removal", "ceiling reduction", "scope widening", "unsupported kind"} {
		t.Run(change, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			a := id.NewServiceID()
			f.capabilities.rows[0].ServiceScopes = []storage.CapabilityServiceScope{{ServiceID: a, Scopes: []string{"read"}}}
			f.sets.rows[0].Capabilities[0].RequirementType = storage.RequirementTypeMandatory
			f.link(a, "read")
			f.repo.save = func(*storage.UserGrant, *storage.GrantRevision) (bool, error) {
				switch change {
				case "link removal":
					f.agents.row.ServiceAccountLinks = nil
					f.ceilings.rows = nil
				case "ceiling reduction":
					f.ceilings.rows[0].Scopes = []string{"write"}
				case "scope widening":
					f.capabilities.rows[0].ServiceScopes[0].Scopes = []string{"read", "write"}
				case "unsupported kind":
					f.ceilings.rows[0].Kind = "undefined"
				}
				return false, ports.ErrAgentGrantVersionMismatch
			}
			_, _, err := f.replace(nil, nil)
			require.ErrorIs(t, err, ErrGrantValidation, "a CAS conflict restarts the entire validation against current inputs")
			assert.Equal(t, 1, f.repo.saves)
			assert.Equal(t, 2, f.lock.calls)
			assert.Equal(t, 2, f.sets.calls)
			assert.Equal(t, 2, f.capabilities.calls)
			assert.Equal(t, 2, f.ceilings.calls)
			assert.Nil(t, f.repo.row)
			assert.Empty(t, f.logs.String())
		})
	}
}

type agentGrantHumanRevokerSpy struct {
	*lifecycleRefreshRepo
	calls int
}

func (r *agentGrantHumanRevokerSpy) RevokeByPrincipalAndAgent(ctx context.Context, principal id.Principal, agentID id.AgentID) (int, error) {
	r.calls++
	return r.lifecycleRefreshRepo.RevokeByPrincipalAndAgent(ctx, principal, agentID)
}

func TestAgentGrantDeleteHasNoHumanSideEffects(t *testing.T) {
	f := newAgentGrantFixture(t)
	agentGrant := f.seed()
	human := agentGrant.Copy()
	human.ID, human.PrincipalKind = id.NewGrantID(), id.PrincipalKindHuman
	grants := &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{human.ID: human}}
	refresh := &agentGrantHumanRevokerSpy{lifecycleRefreshRepo: &lifecycleRefreshRepo{}}
	row := &storage.RefreshTokenSession{Signature: "same-text-human", Principal: human.Principal, AgentID: human.AgentID}
	require.NoError(t, refresh.Create(f.ctx, row))
	humanService := NewService(nil, nil, grants, grants, nil, nil, refresh, nil, slog.New(slog.NewJSONHandler(&f.logs, nil)))

	require.NoError(t, f.service.Delete(f.ctx, human.AgentID.String(), nil))
	assert.Nil(t, f.repo.row)
	assert.Zero(t, refresh.calls)
	stored, err := refresh.FindBySignature(f.ctx, row.Signature)
	require.NoError(t, err)
	assert.Equal(t, row, stored)
	assert.Equal(t, human, grants.grants[human.ID])
	assert.NotContains(t, f.logs.String(), `"event":"consent.grant.revoked"`)
	assert.Contains(t, f.logs.String(), `"event":"consent.agent_grant.revoked"`)

	require.NoError(t, humanService.RevokeConsent(f.ctx, human.Principal, human.AgentID))
	assert.Equal(t, 1, refresh.calls, "the human revoker is live, not a no-op double")
	stored, err = refresh.FindBySignature(f.ctx, row.Signature)
	require.NoError(t, err)
	assert.NotNil(t, stored.UsedAt)
}

func TestAgentGrantLifecycle(t *testing.T) {
	f := newAgentGrantFixture(t)
	_, err := f.service.Get(f.ctx, f.agents.row.ID.String())
	require.ErrorIs(t, err, ErrGrantNotFound)
	expiry := f.now.Add(time.Hour)
	view, created, err := f.replace(&expiry, nil)
	require.NoError(t, err)
	require.True(t, created)
	require.NotNil(t, view)
	assert.Equal(t, id.PrincipalKindAgent, view.Grant.PrincipalKind)
	assert.Equal(t, f.agents.row.ID.String(), view.Grant.Principal.String())
	assert.Equal(t, f.agents.row.ID, view.Grant.AgentID)
	assert.Equal(t, int64(1), view.Grant.Version)
	assert.Equal(t, grantRevision(view.Grant), view.Revision)
	original := view.Grant.Copy()
	f.now = expiry.Add(time.Second)
	expired, err := f.service.Get(f.ctx, f.agents.row.ID.String())
	require.NoError(t, err, "expired grants remain readable")
	assert.Equal(t, original, expired.Grant)
	_, _, err = f.replace(&expiry, nil)
	require.ErrorIs(t, err, ErrGrantValidation, "expiry is judged against the injected clock")
	revision := grantRevision(original)
	require.NoError(t, f.service.Delete(f.ctx, f.agents.row.ID.String(), &revision))
	assert.Nil(t, f.repo.row)
	recreated, created, err := f.replace(nil, nil)
	require.NoError(t, err)
	require.True(t, created)
	assert.NotEqual(t, original.ID, recreated.Grant.ID)
	assert.Equal(t, int64(1), recreated.Grant.Version)
}

func TestAgentGrantExpiryValidation(t *testing.T) {
	for _, delta := range []time.Duration{-time.Second, 0, time.Second} {
		t.Run(delta.String(), func(t *testing.T) {
			f := newAgentGrantFixture(t)
			expiry := f.now.Add(delta)
			_, _, err := f.replace(&expiry, nil)
			if delta > 0 {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, ErrGrantValidation)
				assert.Zero(t, f.repo.saves)
				assert.Empty(t, f.logs.String())
			}
		})
	}
}

func TestAgentGrantDuplicateResolvedReferences(t *testing.T) {
	for _, kind := range []string{"set UUID repeated", "set canonical and UUID alias", "capability UUID repeated", "capability canonical and UUID alias"} {
		t.Run(kind, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			// The handler resolves canonical and UUID aliases to the same typed ID, preserving both occurrences.
			if kind == "set UUID repeated" || kind == "set canonical and UUID alias" {
				f.request = append(f.request, f.request[0])
			} else {
				f.request[0].GrantedCapabilityIDs = append(f.request[0].GrantedCapabilityIDs, f.request[0].GrantedCapabilityIDs[0])
			}
			_, _, err := f.replace(nil, nil)
			require.ErrorIs(t, err, ErrGrantValidation)
			assert.Zero(t, f.repo.saves)
			assert.Nil(t, f.repo.row)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantNoopPreservesStoredRepresentation(t *testing.T) {
	f := newAgentGrantFixture(t)
	before := f.seed()
	beforeBytes, err := json.Marshal(before)
	require.NoError(t, err)
	slices.Reverse(f.agents.row.PermissionSets)
	for _, ps := range f.sets.rows {
		slices.Reverse(ps.Capabilities)
	}
	slices.Reverse(f.request)
	for i := range f.request {
		slices.Reverse(f.request[i].GrantedCapabilityIDs)
	}
	revision := grantRevision(before)
	view, created, err := f.replace(nil, &revision)
	require.NoError(t, err)
	require.NotNil(t, view)
	assert.False(t, created)
	assert.Equal(t, before, view.Grant)
	afterBytes, err := json.Marshal(view.Grant)
	require.NoError(t, err)
	assert.Equal(t, beforeBytes, afterBytes, "saved arrays and timestamps must survive membership-equivalent permutations")
	assert.Equal(t, grantRevision(before), view.Revision)
	assert.Zero(t, f.repo.saves)
	assert.Empty(t, f.logs.String())
}

func TestAgentGrantStaleNoopAndOldIncarnation(t *testing.T) {
	for _, oldIncarnation := range []bool{false, true} {
		t.Run(fmt.Sprint(oldIncarnation), func(t *testing.T) {
			f := newAgentGrantFixture(t)
			before := f.seed()
			stale := grantRevision(before)
			if oldIncarnation {
				stale.GrantID = id.NewGrantID()
			} else {
				stale.Version--
			}
			_, _, err := f.replace(nil, &stale)
			require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			require.ErrorIs(t, f.service.Delete(f.ctx, f.agents.row.ID.String(), &stale), ports.ErrAgentGrantVersionMismatch)
			assert.Equal(t, before, f.repo.row)
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantValidationBeforePreconditions(t *testing.T) {
	for _, invalid := range []string{"expiry", "selection"} {
		t.Run(invalid, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			f.seed()
			stale := storage.GrantRevision{GrantID: id.NewGrantID(), Version: 1}
			var expiry *time.Time
			if invalid == "expiry" {
				at := f.now
				expiry = &at
			} else {
				f.request[0].PermissionSetID = id.NewPermissionSetID()
			}
			_, _, err := f.replace(expiry, &stale)
			require.ErrorIs(t, err, ErrGrantValidation)
			require.NotErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			assert.Zero(t, f.repo.gets, "validate before loading the grant/precondition")
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantAbsentRowPreconditions(t *testing.T) {
	for _, operation := range []string{"replace", "delete", "unconditional delete"} {
		t.Run(operation, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			expected := &storage.GrantRevision{GrantID: id.NewGrantID(), Version: 1}
			var err error
			if operation == "replace" {
				_, _, err = f.replace(nil, expected)
			} else {
				if operation == "unconditional delete" {
					expected = nil
				}
				err = f.service.Delete(f.ctx, f.agents.row.ID.String(), expected)
			}
			if expected == nil {
				require.ErrorIs(t, err, ErrGrantNotFound)
			} else {
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			}
			assert.Zero(t, f.repo.saves)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantUnknownAgentBeforeGrantAccess(t *testing.T) {
	for _, ref := range []string{id.NewAgentID().String(), "unknown-canonical"} {
		for _, operation := range []string{"get", "replace", "delete"} {
			t.Run(ref+"/"+operation, func(t *testing.T) {
				f := newAgentGrantFixture(t)
				var err error
				switch operation {
				case "get":
					_, err = f.service.Get(f.ctx, ref)
				case "replace":
					_, _, err = f.service.Replace(f.ctx, ref, f.request, nil, nil)
				case "delete":
					err = f.service.Delete(f.ctx, ref, nil)
				}
				require.ErrorIs(t, err, ErrAgentNotFound)
				assert.Zero(t, f.lock.calls)
				assert.Zero(t, f.repo.gets)
				assert.Zero(t, f.repo.saves)
				assert.Zero(t, f.repo.deletes)
				assert.Empty(t, f.logs.String())
			})
		}
	}
}

func TestAgentGrantLockedAgentReread(t *testing.T) {
	for _, disappears := range []bool{false, true} {
		t.Run(fmt.Sprint(disappears), func(t *testing.T) {
			f := newAgentGrantFixture(t)
			pinned := f.agents.row.ID
			f.lock.beforeLock = func() {
				if disappears {
					f.agents.row = nil
				} else {
					renamed := "renamed-agent"
					f.agents.row.CanonicalID = &renamed
				}
			}
			f.agents.beforeGet = func(got id.AgentID) { assert.Equal(t, pinned, got, "locked reread must use the resolved UUID") }
			view, _, err := f.service.Replace(f.ctx, "test-agent", f.request, nil, nil)
			if disappears {
				require.ErrorIs(t, err, ErrAgentNotFound)
				assert.Zero(t, f.repo.gets)
				assert.Zero(t, f.repo.saves)
				assert.Empty(t, f.logs.String())
			} else {
				require.NoError(t, err)
				assert.Equal(t, pinned, view.Grant.AgentID)
			}
			assert.Equal(t, 1, f.agents.canonicalGets)
			assert.Positive(t, f.agents.gets)
		})
	}
}

func TestAgentGrantCASRetriesFreshValidation(t *testing.T) {
	for _, race := range []string{"concurrent insert", "changed revision", "delete recreate", "exhaustion", "explicit precondition"} {
		t.Run(race, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			var expected *storage.GrantRevision
			if race != "concurrent insert" {
				old := f.seed()
				r := grantRevision(old)
				if race == "explicit precondition" {
					expected = &r
				}
			}
			serviceID, accountID := id.NewServiceID(), id.NewServiceAccountID()
			f.agents.row.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{serviceID: accountID}
			f.ceilings.rows = []model.ServiceAccount{{ID: accountID, ServiceID: serviceID, Kind: model.ServiceAccountKindJWTBearer, Scopes: []string{"read"}}}
			var observed []*storage.GrantRevision
			assertLocked := func() { assert.True(t, f.lock.held, "fresh definitions must be read under the write lock") }
			f.sets.beforeRead, f.capabilities.beforeRead, f.ceilings.beforeRead = assertLocked, assertLocked, assertLocked
			f.repo.onRead = assertLocked
			f.repo.save = func(grant *storage.UserGrant, revision *storage.GrantRevision) (bool, error) {
				assert.True(t, f.lock.held)
				if revision == nil {
					observed = append(observed, nil)
				} else {
					copyRevision := *revision
					observed = append(observed, &copyRevision)
				}
				if f.repo.row == nil {
					assert.Nil(t, revision, "insert must be insert-only")
				} else {
					require.NotNil(t, revision)
					assert.Equal(t, grantRevision(f.repo.row), *revision)
				}
				if f.repo.saves == 1 || race == "exhaustion" {
					if f.repo.row == nil {
						f.seed()
					} else {
						f.repo.row.Version++
					}
					if race == "delete recreate" {
						f.repo.row.ID = id.NewGrantID()
						f.repo.row.Version = 1
					}
					// A fresh incarnation/revision has different membership, so a retry still has work to do.
					f.repo.row.GrantedPermissionSets = nil
					assert.Empty(t, f.logs.String(), "a CAS loser must not audit success")
					return false, ports.ErrAgentGrantVersionMismatch
				}
				f.repo.row = grant.Copy()
				f.repo.row.ID = revision.GrantID
				f.repo.row.Version = revision.Version + 1
				f.repo.row.UpdatedAt = f.now
				*grant = *f.repo.row.Copy()
				return false, nil
			}
			// Ensure the initial seeded row is not a no-op.
			expiry := f.now.Add(time.Hour)
			_, _, err := f.replace(&expiry, expected)
			wantAttempts := 2
			switch race {
			case "exhaustion":
				wantAttempts = 3
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			case "explicit precondition":
				wantAttempts = 1
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
			default:
				require.NoError(t, err)
			}
			assert.Len(t, observed, wantAttempts)
			assert.Equal(t, wantAttempts, f.lock.calls, "release and reacquire on every attempt")
			assert.Equal(t, wantAttempts, f.sets.calls)
			assert.Equal(t, wantAttempts, f.capabilities.calls)
			assert.Equal(t, wantAttempts, f.ceilings.calls)
			assert.GreaterOrEqual(t, f.agents.gets, wantAttempts+1)
			if race == "exhaustion" || race == "explicit precondition" {
				assert.Empty(t, f.logs.String())
			}
		})
	}
}

func TestAgentGrantCASRetryRejectsFreshInvalidDefinitions(t *testing.T) {
	f := newAgentGrantFixture(t)
	f.repo.save = func(*storage.UserGrant, *storage.GrantRevision) (bool, error) {
		f.capabilities.rows = nil
		return false, ports.ErrAgentGrantVersionMismatch
	}
	_, _, err := f.replace(nil, nil)
	require.Error(t, err)
	require.ErrorIs(t, err, ErrGrantValidation)
	var invalid *AgentGrantValidationError
	require.ErrorAs(t, err, &invalid)
	assert.Equal(t, AgentGrantUnknownReference, invalid.Reason)
	assert.Equal(t, 1, f.repo.saves, "a retry must reject capabilities removed since the failed attempt")
	assert.Equal(t, 2, f.lock.calls)
	assert.Equal(t, 2, f.capabilities.calls)
	assert.Empty(t, f.logs.String())
}

func TestAgentGrantEqualTimestampsDistinctRevisions(t *testing.T) {
	f := newAgentGrantFixture(t)
	first := f.seed()
	firstView, err := f.service.Get(f.ctx, f.agents.row.ID.String())
	require.NoError(t, err)
	// The repository returns a real change within the same timestamp tick.
	f.repo.row.Version++
	f.repo.row.GrantedPermissionSets = nil
	secondView, err := f.service.Get(f.ctx, f.agents.row.ID.String())
	require.NoError(t, err)
	assert.Equal(t, firstView.Grant.UpdatedAt, secondView.Grant.UpdatedAt)
	assert.NotEqual(t, firstView.Revision, secondView.Revision)
	assert.Equal(t, grantRevision(first), firstView.Revision)
	assert.Equal(t, grantRevision(f.repo.row), secondView.Revision)
	stale := grantRevision(first)
	_, _, err = f.replace(nil, &stale)
	require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
	assert.Zero(t, f.repo.saves)
	assert.Empty(t, f.logs.String())
}

func TestAgentGrantFailedWritesDoNotAudit(t *testing.T) {
	failure := errors.New("write failed")
	for _, operation := range []string{"save", "delete"} {
		t.Run(operation, func(t *testing.T) {
			f := newAgentGrantFixture(t)
			before := f.seed()
			if operation == "save" {
				f.repo.save = func(*storage.UserGrant, *storage.GrantRevision) (bool, error) { return false, failure }
				expiry := f.now.Add(time.Hour)
				_, _, err := f.replace(&expiry, nil)
				require.ErrorIs(t, err, failure)
			} else {
				f.repo.deleteErr = failure
				require.ErrorIs(t, f.service.Delete(f.ctx, f.agents.row.ID.String(), nil), failure)
			}
			assert.Equal(t, before, f.repo.row)
			assert.Empty(t, f.logs.String())
		})
	}
}

func TestAgentGrantPostCommitAuditKeys(t *testing.T) {
	for _, tc := range []struct {
		operation  string
		withExpiry bool
	}{
		{"created", true}, {"created", false},
		{"updated", true}, {"updated", false},
		{"revoked", true}, {"revoked", false},
	} {
		t.Run(fmt.Sprintf("%s/expiry=%t", tc.operation, tc.withExpiry), func(t *testing.T) {
			operation := tc.operation
			f := newAgentGrantFixture(t)
			f.link(id.NewServiceID())
			f.ceilings.rows[0].Credential = model.NewEncryptedSecret([]byte("PRIVATE_GRANT_ACCOUNT_CREDENTIAL"))
			f.ceilings.rows[0].Summary = model.CredentialSummary{Fingerprint: "PRIVATE_GRANT_ACCOUNT_SUMMARY"}
			expiry := f.now.Add(time.Hour)
			var before, after *storage.UserGrant
			if operation != "created" {
				f.seed()
				if tc.withExpiry || operation == "updated" {
					f.repo.row.ValidUntil = &expiry
				}
				before = f.repo.row.Copy()
			}
			f.auditObserver = func(record slog.Record) {
				assert.False(t, f.lock.held, "audit must run after the transaction lock is released")
				if operation == "revoked" {
					assert.Nil(t, f.repo.row, "audit must follow committed deletion")
				} else {
					require.NotNil(t, f.repo.row, "audit must follow committed save")
				}
				record.Attrs(func(attr slog.Attr) bool {
					if attr.Key == "operator_principal" {
						assert.IsType(t, id.Principal(""), attr.Value.Any(), "principal policy must receive a typed principal")
					}
					if attr.Key == "event" {
						assert.IsType(t, "", attr.Value.Any(), "operational-only audit must not carry a ledger definition")
					}
					return true
				})
			}
			if operation == "revoked" {
				require.NoError(t, f.service.Delete(f.ctx, f.agents.row.ID.String(), nil))
				after = before
			} else {
				var nextExpiry *time.Time
				if tc.withExpiry {
					value := expiry.Add(time.Hour)
					nextExpiry = &value
				}
				view, _, err := f.replace(nextExpiry, nil)
				require.NoError(t, err)
				after = view.Grant
				assert.Equal(t, after, f.repo.row, "the audited write must be committed")
			}
			for _, forbidden := range []string{"PRIVATE_GRANT_ACCOUNT_CREDENTIAL", "PRIVATE_GRANT_ACCOUNT_SUMMARY", "credential", "summary"} {
				assert.NotContains(t, f.logs.String(), forbidden)
			}
			decoder := json.NewDecoder(&f.logs)
			var record map[string]any
			require.NoError(t, decoder.Decode(&record))
			keys := []string{"time", "level", "msg", "event", "operator_principal", "agent_id", "grant_id", "granted_permission_sets", "version"}
			if after.ValidUntil != nil {
				keys = append(keys, "valid_until")
			}
			if operation == "updated" {
				keys = append(keys, "previous_observed_granted_permission_sets", "previous_observed_valid_until")
			}
			actualKeys := make([]string, 0, len(record))
			for key := range record {
				actualKeys = append(actualKeys, key)
			}
			assert.ElementsMatch(t, keys, actualKeys)
			assert.Equal(t, "consent.agent_grant."+operation, record["event"])
			assert.Equal(t, "INFO", record["level"])
			assert.Equal(t, "admin-operator", record["operator_principal"])
			assert.Equal(t, after.AgentID.String(), record["agent_id"])
			assert.Equal(t, after.ID.String(), record["grant_id"])
			assert.Equal(t, float64(after.Version), record["version"])
			assert.NotContains(t, record, "principal")
			wantEntries, err := json.Marshal(after.GrantedPermissionSets)
			require.NoError(t, err)
			gotEntries, err := json.Marshal(record["granted_permission_sets"])
			require.NoError(t, err)
			assert.JSONEq(t, string(wantEntries), string(gotEntries))
			if after.ValidUntil != nil {
				assert.Equal(t, after.ValidUntil.Format(time.RFC3339), record["valid_until"])
			} else {
				assert.NotContains(t, record, "valid_until")
			}
			if operation == "updated" {
				oldEntries, err := json.Marshal(before.GrantedPermissionSets)
				require.NoError(t, err)
				gotOld, err := json.Marshal(record["previous_observed_granted_permission_sets"])
				require.NoError(t, err)
				assert.JSONEq(t, string(oldEntries), string(gotOld))
				assert.Equal(t, before.ValidUntil.Format(time.RFC3339), record["previous_observed_valid_until"])
			}
			require.ErrorIs(t, decoder.Decode(&record), io.EOF, "exactly one audit per committed mutation")
			assert.False(t, f.lock.held)
			if operation == "revoked" {
				assert.Zero(t, f.lock.calls, "delete needs no invariant lock")
				assert.Nil(t, f.repo.row)
			}
		})
	}
}
