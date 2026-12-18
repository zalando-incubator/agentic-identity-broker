package consent

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/servicescope"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
)

const requestedGitHubScope = "https://broker.example.com/sessions/github"

var requestedGitHubIcon = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M4 4h16v16H4z"/></svg>`

type requestedServiceLookup struct {
	services map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity
}

func (l *requestedServiceLookup) Get(_ context.Context, serviceID id.ServiceID) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	if service, ok := l.services[serviceID]; ok {
		return service, nil
	}
	return nil, ports.ErrNotFound
}

func (l *requestedServiceLookup) GetByCanonicalID(_ context.Context, canonicalID string) (*model.ThirdpartyOAuth2ProviderEntity, error) {
	for _, service := range l.services {
		if service.CanonicalID != nil && *service.CanonicalID == canonicalID {
			return service, nil
		}
	}
	return nil, ports.ErrNotFound
}

type requestedSnapshotReader map[id.ServiceID]servicescope.SessionSnapshot

func (r requestedSnapshotReader) ServiceSessionSnapshot(_ context.Context, _ id.Principal, serviceID id.ServiceID) servicescope.SessionSnapshot {
	if snapshot, ok := r[serviceID]; ok {
		return snapshot
	}
	return servicescope.SessionSnapshot{Usability: servicescope.UsabilityMissing}
}

type requestedConsentFixture struct {
	svc                       *Service
	grants                    *mockGrantRepo
	snapshots                 requestedSnapshotReader
	services                  *requestedServiceLookup
	agentID                   id.AgentID
	github                    id.ServiceID
	readSet, triageSet, other id.PermissionSetID
	future                    time.Time
}

func newRequestedConsentFixture(t *testing.T) *requestedConsentFixture {
	t.Helper()
	canonical := "github"
	f := &requestedConsentFixture{
		agentID: id.NewAgentID(), github: id.NewServiceID(), readSet: id.NewPermissionSetID(),
		triageSet: id.NewPermissionSetID(), other: id.NewPermissionSetID(), future: time.Now().Add(time.Hour),
	}
	identity := id.NewServiceID()
	agents := &mockAgentRepo{agents: map[id.AgentID]*storage.Agent{f.agentID: {
		ID: f.agentID, DisplayName: "Data Analysis Assistant",
		PermissionSets: []storage.AgentPermissionSetEntry{
			{PermissionSetID: f.other, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: f.readSet, RequirementType: storage.RequirementTypeOptional},
			{PermissionSetID: f.triageSet, RequirementType: storage.RequirementTypeOptional},
		},
		ServiceRequirements: []storage.ServiceRequirement{
			{ServiceID: f.github, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"repo", "user:email"}},
			{ServiceID: identity, RequirementType: storage.RequirementTypeOptional, RequiredScopes: []string{"profile"}},
		},
	}}}
	sets := &mockPermissionSetService{permissionSets: map[id.PermissionSetID]*storage.PermissionSet{
		f.other:     {ID: f.other, Capabilities: testCapabilities.Entries(f.other, capabilitytest.ServiceScope{ServiceID: identity, Scopes: []string{"profile"}, RequirementType: storage.RequirementTypeOptional})},
		f.readSet:   {ID: f.readSet, Capabilities: testCapabilities.Entries(f.readSet, capabilitytest.ServiceScope{ServiceID: f.github, Scopes: []string{"repo", "user:email"}, RequirementType: storage.RequirementTypeOptional})},
		f.triageSet: {ID: f.triageSet, Capabilities: testCapabilities.Entries(f.triageSet, capabilitytest.ServiceScope{ServiceID: f.github, Scopes: []string{"repo"}, RequirementType: storage.RequirementTypeOptional})},
	}}
	sessions := &mockUserSessionRepo{sessions: map[id.SessionID]*storage.UserSession{
		id.NewSessionID(): {PrincipalKind: id.PrincipalKindHuman, Principal: "alice@example.com", ServiceID: identity, AccessTokenExpiresAt: &f.future},
		id.NewSessionID(): {PrincipalKind: id.PrincipalKindHuman, Principal: "alice@example.com", ServiceID: f.github, AccessTokenExpiresAt: &f.future},
	}}
	f.grants = &mockGrantRepo{grants: map[id.GrantID]*storage.UserGrant{}}
	existing := &storage.UserGrant{ID: id.NewGrantID(), PrincipalKind: id.PrincipalKindHuman, Principal: "alice@example.com", AgentID: f.agentID, ValidUntil: &f.future,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{testCapabilities.Grant(f.other, identity)}}
	f.grants.grants[existing.ID] = existing
	f.snapshots = requestedSnapshotReader{identity: {Usability: servicescope.UsabilityUsable, Scopes: []string{"profile"}}}
	f.services = &requestedServiceLookup{services: map[id.ServiceID]*model.ThirdpartyOAuth2ProviderEntity{f.github: {ID: f.github, CanonicalID: &canonical, DisplayName: "GitHub Production", IconSVG: &requestedGitHubIcon}}}
	f.svc = newTestService(agents, nil, f.grants, f.grants, sessions, sessions, &mockConsentRefreshRepo{}, sets, slog.New(slog.DiscardHandler)).
		WithRequestedServices(servicescope.NewResolver(f.services, sets, testCapabilities, "https://broker.example.com"), servicescope.NewEvaluator(sets, testCapabilities, f.snapshots))
	return f
}

func (f *requestedConsentFixture) request(sets ...id.PermissionSetID) *GrantRequest {
	entries := []SetGrantRequest{{PermissionSetID: f.other, IncludedServiceIDs: grantedServiceIDs(f.grants.firstGrant().GrantedPermissionSets[0])}}
	for _, set := range sets {
		entries = append(entries, SetGrantRequest{PermissionSetID: set, IncludedServiceIDs: []id.ServiceID{f.github}})
	}
	return &GrantRequest{
		Principal: "alice@example.com", AgentID: f.agentID, ValidUntil: &f.future, GrantedPermissionSets: entries,
		RequestedServiceIDs:  []id.ServiceID{f.github},
		ServiceScopeBindings: map[string]id.ServiceID{requestedGitHubScope: f.github},
	}
}

// Consent with requested services from specs/055-incremental-service-authorization (FR-009–FR-011; SR-001–SR-003).
func TestRequestedServiceConsent(t *testing.T) {
	t.Run("detail lists every candidate with supplied scopes and contribution usability", func(t *testing.T) {
		f := newRequestedConsentFixture(t)
		f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo"}}
		outcomes, err := f.svc.RequestedServiceCoverage(context.Background(), "alice@example.com", f.agentID, []id.ServiceID{f.github})
		require.NoError(t, err)
		require.Len(t, outcomes, 1)
		assert.Equal(t, "GitHub Production", outcomes[0].DisplayName)
		assert.Equal(t, &requestedGitHubIcon, outcomes[0].IconSVG)
		assert.Equal(t, []string{"repo", "user:email"}, outcomes[0].RequiredScopes)
		assert.Equal(t, servicescope.UsabilityUnusableDefinitive, outcomes[0].Baseline)
		assert.Equal(t, []servicescope.Candidate{
			{PermissionSetID: f.readSet, SuppliedRequiredScopes: []string{"repo", "user:email"}, Usability: servicescope.UsabilityUnusableDefinitive,
				Capabilities: []servicescope.CoveringCapability{{CapabilityID: testCapabilities.ID(f.readSet, f.github), SuppliedRequiredScopes: []string{"repo", "user:email"}}}},
			{PermissionSetID: f.triageSet, SuppliedRequiredScopes: []string{"repo"}, Usability: servicescope.UsabilityUsable,
				Capabilities: []servicescope.CoveringCapability{{CapabilityID: testCapabilities.ID(f.triageSet, f.github), SuppliedRequiredScopes: []string{"repo"}}}},
		}, outcomes[0].Candidates)
	})

	t.Run("submission without the requested service is rejected even with a usable session", func(t *testing.T) {
		f := newRequestedConsentFixture(t)
		f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo", "user:email"}}
		req := f.request()
		_, _, err := f.svc.GrantConsent(context.Background(), req)
		require.ErrorIs(t, err, ErrRequestedServiceNotSatisfied)
		require.ErrorContains(t, err, f.github.String())
		assert.Zero(t, f.grants.updateCalls+f.grants.createCalls, "no grant is written before the check")
	})

	t.Run("partial coverage and unusable sessions are rejected before persistence", func(t *testing.T) {
		f := newRequestedConsentFixture(t)
		f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo", "user:email"}}
		_, _, err := f.svc.GrantConsent(context.Background(), f.request(f.triageSet))
		require.ErrorIs(t, err, ErrRequestedServiceNotSatisfied)
		f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityMissing}
		_, _, err = f.svc.GrantConsent(context.Background(), f.request(f.readSet))
		require.ErrorIs(t, err, ErrRequestedServiceNotSatisfied)
		assert.Zero(t, f.grants.updateCalls+f.grants.createCalls)
	})

	t.Run("a covered and usable selection is saved without auto-selecting other sets", func(t *testing.T) {
		f := newRequestedConsentFixture(t)
		f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo", "user:email"}}
		grant, _, err := f.svc.GrantConsent(context.Background(), f.request(f.readSet))
		require.NoError(t, err)
		require.Len(t, grant.GrantedPermissionSets, 2)
		assert.Equal(t, f.future, *grant.ValidUntil)
	})

	t.Run("a sealed binding reassigned before Save is rejected", func(t *testing.T) {
		f := newRequestedConsentFixture(t)
		f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo", "user:email"}}
		other := "github-old"
		f.services.services[f.github].CanonicalID = &other
		_, _, err := f.svc.GrantConsent(context.Background(), f.request(f.readSet))
		assert.ErrorIs(t, err, ErrRequestedServiceNotSatisfied)
	})
}

func (m *mockGrantRepo) firstGrant() *storage.UserGrant {
	for _, grant := range m.grants {
		return grant
	}
	return nil
}

// trackingLock runs its caller and records whether it is running, so a test can tell which
// work happens under the capability-model write lock. beforeFirst runs at the first acquisition.
type trackingLock struct {
	held        bool
	acquired    int
	beforeFirst func()
}

func (l *trackingLock) WithLock(ctx context.Context, fn func(context.Context) error) error {
	l.acquired++
	if l.acquired == 1 && l.beforeFirst != nil {
		l.beforeFirst()
	}
	l.held = true
	defer func() { l.held = false }()
	return fn(ctx)
}

type lockObservingSnapshots struct {
	requestedSnapshotReader
	lock        *trackingLock
	reads       int
	readsLocked int
}

func (r *lockObservingSnapshots) ServiceSessionSnapshot(ctx context.Context, principal id.Principal, serviceID id.ServiceID) servicescope.SessionSnapshot {
	r.reads++
	if r.lock.held {
		r.readsLocked++
	}
	return r.requestedSnapshotReader.ServiceSessionSnapshot(ctx, principal, serviceID)
}

func newLockObservingConsentFixture(t *testing.T) (*requestedConsentFixture, *trackingLock, *lockObservingSnapshots) {
	t.Helper()
	f := newRequestedConsentFixture(t)
	f.snapshots[f.github] = servicescope.SessionSnapshot{Usability: servicescope.UsabilityUsable, Scopes: []string{"repo", "user:email"}}
	lock := &trackingLock{}
	snapshots := &lockObservingSnapshots{requestedSnapshotReader: f.snapshots, lock: lock}
	sets := f.svc.psService.(*mockPermissionSetService)
	f.svc.WithRequestedServices(servicescope.NewResolver(f.services, sets, testCapabilities, "https://broker.example.com"),
		servicescope.NewEvaluator(sets, testCapabilities, snapshots)).WithWriteLock(lock, nil)
	return f, lock, snapshots
}

// Session checks can refresh provider tokens, so GrantConsent evaluates requested services
// before it takes the capability-model write lock and holds the lock only for the capability
// checks and the write.
func TestGrantConsentEvaluatesSessionsOutsideTheWriteLock(t *testing.T) {
	f, lock, snapshots := newLockObservingConsentFixture(t)

	_, _, err := f.svc.GrantConsent(context.Background(), f.request(f.readSet))
	require.NoError(t, err)
	assert.Equal(t, 1, lock.acquired)
	assert.Positive(t, snapshots.reads)
	assert.Zero(t, snapshots.readsLocked, "no session is read under the lock")
	assert.Equal(t, 1, f.grants.updateCalls)
}

// A capability that changes between the session checks and the lock invalidates those checks:
// the grant is evaluated again against the changed capability instead of being written.
func TestGrantConsentReevaluatesWhenCapabilitiesChangeBeforeTheLock(t *testing.T) {
	f, lock, snapshots := newLockObservingConsentFixture(t)
	lock.beforeFirst = func() {
		testCapabilities.Entries(f.readSet, capabilitytest.ServiceScope{ServiceID: f.github, Scopes: []string{"repo"}})
	}

	_, _, err := f.svc.GrantConsent(context.Background(), f.request(f.readSet))
	require.ErrorIs(t, err, ErrRequestedServiceNotSatisfied, "the capability no longer covers the requested scopes")
	assert.Equal(t, 1, lock.acquired)
	assert.Equal(t, 2, snapshots.reads, "the sessions are checked again after the change")
	assert.Zero(t, snapshots.readsLocked)
	assert.Zero(t, f.grants.updateCalls+f.grants.createCalls)
}
