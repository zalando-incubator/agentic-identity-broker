package consent

import (
	"context"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/testutil/capabilitytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type consentGrantStore struct {
	ports.UserGrantQueryRepository
	grant *storage.UserGrant
	err   error
}

func (r consentGrantStore) FindByPrincipalAndAgent(context.Context, id.Principal, id.AgentID) (*storage.UserGrant, error) {
	return r.grant, r.err
}

type consentSessionStore struct {
	ports.UserSessionRepository
	sessions map[id.ServiceID]*storage.UserSession
	calls    map[id.ServiceID]int
	err      error
}

func (r *consentSessionStore) FindByPrincipalAndService(_ context.Context, _ id.Principal, serviceID id.ServiceID) (*storage.UserSession, error) {
	r.calls[serviceID]++
	return r.sessions[serviceID], r.err
}

// capabilityResolver returns testCapabilities, or a resolver failing with err.
func capabilityResolver(err error) capability.Resolver {
	if err == nil {
		return testCapabilities
	}
	failing := capabilitytest.New()
	failing.FailWith(err)
	return failing
}

func TestCheckConsent(t *testing.T) {
	principal := id.NewPrincipal("user@example.com")
	serviceID, optionalID := id.NewServiceID(), id.NewServiceID()
	permissionSetID, secondSetID := id.NewPermissionSetID(), id.NewPermissionSetID()
	future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	testCapabilities.Entries(permissionSetID, capabilitytest.ServiceScope{ServiceID: serviceID})
	testCapabilities.Entries(secondSetID, capabilitytest.ServiceScope{ServiceID: serviceID})
	for _, tc := range []struct {
		name            string
		grantMissing    bool
		grantExpiry     *time.Time
		grantError      error
		secondSet       bool
		declared        bool
		included        bool
		mandatory       bool
		optional        bool
		session         *storage.UserSession
		sessionError    error
		capabilityError error
		stale           bool
		undefined       bool
		narrowed        bool
		want            ports.ConsentReason
		calls           int
		wantError       error
	}{
		{name: "missing grant", grantMissing: true, want: ports.ConsentGrantMissing},
		{name: "missing grant reported as not found", grantError: ports.ErrNotFound, want: ports.ConsentGrantMissing},
		{name: "storage not-found grant means consent", grantError: storage.NewStorageError("find grant", storage.ErrorKindNotFound, nil, "not found"), want: ports.ConsentGrantMissing},
		{name: "expired grant", grantExpiry: &past, want: ports.ConsentGrantExpired},
		{name: "undeclared granted permission set", included: true, want: ports.ConsentPermissionSetUndeclared},
		{name: "granted capability the set no longer includes needs consent", declared: true, included: true, stale: true, want: ports.ConsentCapabilityStale},
		{name: "granted capability without a definition needs consent", declared: true, included: true, undefined: true, want: ports.ConsentCapabilityStale},
		{name: "granted capability outside the agent entry's list needs consent", declared: true, included: true, narrowed: true, want: ports.ConsentPermissionSetUndeclared},
		{name: "selected service needs a connection", declared: true, included: true, want: ports.ConsentIncludedSessionMissing, calls: 1},
		{name: "selected service has no usable token", declared: true, included: true, session: &storage.UserSession{AccessTokenExpiresAt: &past}, want: ports.ConsentIncludedSessionUnusable, calls: 1},
		{name: "provider rejected refresh while access token still valid", declared: true, included: true, session: &storage.UserSession{AccessTokenExpiresAt: &future, EncryptedRefreshToken: []byte("encrypted"), RefreshRejectedAt: &past}, want: ports.ConsentIncludedSessionUnusable, calls: 1},
		{name: "mandatory service needs a connection", mandatory: true, want: ports.ConsentMandatorySessionMissing, calls: 1},
		{name: "mandatory session needs reauthentication", mandatory: true, session: &storage.UserSession{AccessTokenExpiresAt: &past}, want: ports.ConsentMandatorySessionUnusable, calls: 1},
		{name: "mandatory service lacks required scope", mandatory: true, session: &storage.UserSession{Scope: []string{"read"}}, want: ports.ConsentMandatoryScopeInsufficient, calls: 1},
		{name: "selected mandatory session lacks required scope", declared: true, included: true, mandatory: true, session: &storage.UserSession{Scope: []string{"read"}}, want: ports.ConsentMandatoryScopeInsufficient, calls: 1},
		{name: "refreshable selected mandatory session is ready", declared: true, included: true, mandatory: true, secondSet: true, session: &storage.UserSession{Scope: []string{"read", "write"}, AccessTokenExpiresAt: &past, EncryptedRefreshToken: []byte("encrypted")}, calls: 1},
		{name: "unselected optional service does not block", optional: true},
		{name: "repository failure is not consent", grantError: assert.AnError, want: ports.ConsentGrantLookupFailed, wantError: assert.AnError},
		{name: "capability lookup failure is not consent", declared: true, included: true, capabilityError: assert.AnError, want: ports.ConsentGrantLookupFailed, wantError: assert.AnError},
		{name: "session repository failure is not consent", declared: true, included: true, sessionError: assert.AnError, want: ports.ConsentSessionLookupFailed, calls: 1, wantError: assert.AnError},
		{name: "mandatory session repository failure is not consent", mandatory: true, sessionError: assert.AnError, want: ports.ConsentSessionLookupFailed, calls: 1, wantError: assert.AnError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &storage.Agent{ID: id.NewAgentID(), ConsentGranularity: storage.ConsentGranularityServices}
			if tc.declared {
				agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: permissionSetID}}
				if tc.secondSet {
					agent.PermissionSets = append(agent.PermissionSets, storage.AgentPermissionSetEntry{PermissionSetID: secondSetID})
				}
				if tc.narrowed {
					agent.PermissionSets[0].Capabilities = []storage.CapabilityEntry{{CapabilityID: id.NewCapabilityID(), RequirementType: storage.RequirementTypeOptional}}
				}
			}
			if tc.mandatory {
				agent.ServiceRequirements = append(agent.ServiceRequirements, storage.ServiceRequirement{ServiceID: serviceID, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"write"}})
			}
			if tc.optional {
				agent.ServiceRequirements = append(agent.ServiceRequirements, storage.ServiceRequirement{ServiceID: optionalID, RequirementType: storage.RequirementTypeOptional})
			}
			grant := &storage.UserGrant{ID: id.NewGrantID(), AgentID: agent.ID, PrincipalKind: id.PrincipalKindHuman, Principal: principal}
			if tc.grantExpiry != nil {
				grant.ValidUntil = tc.grantExpiry
			}
			if tc.included {
				grant.GrantedPermissionSets = []storage.GrantedPermissionSetEntry{testCapabilities.Grant(permissionSetID, serviceID)}
				if tc.secondSet {
					grant.GrantedPermissionSets = append(grant.GrantedPermissionSets, testCapabilities.Grant(secondSetID, serviceID))
				}
				if tc.stale {
					grant.GrantedPermissionSets[0].GrantedCapabilityIDs = []id.CapabilityID{id.NewCapabilityID()}
				}
			}
			if tc.grantMissing {
				grant = nil
			}
			store := &consentSessionStore{sessions: map[id.ServiceID]*storage.UserSession{serviceID: tc.session}, calls: make(map[id.ServiceID]int), err: tc.sessionError}
			resolver := capabilityResolver(tc.capabilityError)
			if tc.undefined {
				resolver = capabilitytest.New()
			}
			got, err := CheckConsent(context.Background(), consentGrantStore{grant: grant, err: tc.grantError}, store, testCapabilities.PermissionSets(), resolver, principal, agent)
			if tc.wantError == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.wantError, "expected repository cause, got %v", err)
			}
			assert.Equal(t, tc.want, got.Reason)
			assert.Equal(t, tc.calls, store.calls[serviceID])
			assert.Zero(t, store.calls[optionalID])
			if tc.want == ports.ConsentMandatoryScopeInsufficient {
				assert.Equal(t, []string{"write"}, got.RequiredScopes)
				assert.Equal(t, []string{"read"}, got.SessionScopes)
			} else {
				assert.Nil(t, got.RequiredScopes)
				assert.Nil(t, got.SessionScopes)
			}
			if tc.calls > 0 && tc.want != "" {
				assert.Equal(t, serviceID, got.ServiceID)
			}
		})
	}
}

// FR-023, US1.7: a capability made mandatory after consent asks for consent again, unless the
// agent's service requirements exclude a service it needs, so consent could not grant it.
func TestCheckConsentRequiresConsentForNewlyMandatoryCapability(t *testing.T) {
	principal := id.NewPrincipal("user@example.com")
	google, slack := id.NewServiceID(), id.NewServiceID()
	future := time.Now().Add(time.Hour)
	for _, tc := range []struct {
		name         string
		slack        storage.RequirementType
		requirements []storage.ServiceRequirement
		want         ports.ConsentReason
	}{
		{name: "an optional capability the grant lacks does not block", slack: storage.RequirementTypeOptional, want: ports.ConsentReady},
		{name: "a capability made mandatory after consent needs consent again", slack: storage.RequirementTypeMandatory, want: ports.ConsentMandatoryCapabilityMissing},
		{name: "a mandatory capability on a service outside the agent's requirements does not block", slack: storage.RequirementTypeMandatory,
			requirements: []storage.ServiceRequirement{{ServiceID: google, RequirementType: storage.RequirementTypeOptional}}, want: ports.ConsentReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := capabilitytest.New()
			setID := id.NewPermissionSetID()
			catalog.Entries(setID,
				capabilitytest.ServiceScope{ServiceID: google, RequirementType: storage.RequirementTypeOptional},
				capabilitytest.ServiceScope{ServiceID: slack, RequirementType: tc.slack})
			agent := &storage.Agent{ID: id.NewAgentID(), PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: setID}}, ServiceRequirements: tc.requirements}
			grant := &storage.UserGrant{ID: id.NewGrantID(), AgentID: agent.ID, PrincipalKind: id.PrincipalKindHuman, Principal: principal,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(setID, google)}}
			store := &consentSessionStore{sessions: map[id.ServiceID]*storage.UserSession{google: {AccessTokenExpiresAt: &future}}, calls: make(map[id.ServiceID]int)}

			got, err := CheckConsent(context.Background(), consentGrantStore{grant: grant}, store, catalog.PermissionSets(), catalog, principal, agent)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.Reason)
		})
	}
}

func TestCheckConsentResolvesFullIntent(t *testing.T) {
	principal := id.NewPrincipal("alice@example.com")
	google, zoom := id.NewServiceID(), id.NewServiceID()
	setID := id.NewPermissionSetID()
	catalog := capabilitytest.New()
	catalog.Entries(setID, capabilitytest.ServiceScope{ServiceID: google}, capabilitytest.ServiceScope{ServiceID: zoom})
	agent := &storage.Agent{ID: id.NewAgentID(), PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: setID}}, ConsentGranularity: storage.ConsentGranularityServices}
	grant := &storage.UserGrant{ID: id.NewGrantID(), AgentID: agent.ID, Principal: principal,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{PermissionSetID: setID, Intent: storage.GrantIntentFull}}}
	usable := &storage.UserSession{Scope: []string{"read"}}

	t.Run("a service Full now resolves to needs a login, not new consent", func(t *testing.T) {
		store := &consentSessionStore{sessions: map[id.ServiceID]*storage.UserSession{google: usable}, calls: map[id.ServiceID]int{}}
		got, err := CheckConsent(context.Background(), consentGrantStore{grant: grant}, store, catalog.PermissionSets(), catalog, principal, agent)
		require.NoError(t, err)
		assert.Equal(t, ports.ConsentIncludedSessionMissing, got.Reason)
		assert.Equal(t, zoom, got.ServiceID)
	})

	t.Run("a ready Full grant returns its resolved selection", func(t *testing.T) {
		store := &consentSessionStore{sessions: map[id.ServiceID]*storage.UserSession{google: usable, zoom: usable}, calls: map[id.ServiceID]int{}}
		got, err := CheckConsent(context.Background(), consentGrantStore{grant: grant}, store, catalog.PermissionSets(), catalog, principal, agent)
		require.NoError(t, err)
		assert.Equal(t, ports.ConsentReady, got.Reason)
		require.Len(t, got.GrantedPermissionSets, 1)
		assert.Equal(t, storage.GrantIntentFull, got.GrantedPermissionSets[0].Intent)
		assert.Equal(t, []id.CapabilityID{catalog.ID(setID, google), catalog.ID(setID, zoom)}, got.GrantedPermissionSets[0].GrantedCapabilityIDs)
		assert.Empty(t, grant.GrantedPermissionSets[0].GrantedCapabilityIDs, "the stored grant is not changed")
	})
}

func TestCheckConsentMandatoryCapabilityMissing(t *testing.T) {
	principal := id.NewPrincipal("alice@example.com")
	google, zoom := id.NewServiceID(), id.NewServiceID()
	setID := id.NewPermissionSetID()
	catalog := capabilitytest.New()
	catalog.Entries(setID, capabilitytest.ServiceScope{ServiceID: google}, capabilitytest.ServiceScope{ServiceID: zoom})
	agent := &storage.Agent{ConsentGranularity: storage.ConsentGranularityServices, ID: id.NewAgentID(), PermissionSets: []storage.AgentPermissionSetEntry{{PermissionSetID: setID,
		Capabilities: []storage.CapabilityEntry{
			{CapabilityID: catalog.ID(setID, google), RequirementType: storage.RequirementTypeOptional},
			{CapabilityID: catalog.ID(setID, zoom), RequirementType: storage.RequirementTypeMandatory},
		}}}}
	grant := &storage.UserGrant{ID: id.NewGrantID(), AgentID: agent.ID, Principal: principal,
		GrantedPermissionSets: []storage.GrantedPermissionSetEntry{catalog.Grant(setID, google)}}
	store := &consentSessionStore{sessions: map[id.ServiceID]*storage.UserSession{google: {Scope: []string{"read"}}}, calls: map[id.ServiceID]int{}}

	got, err := CheckConsent(context.Background(), consentGrantStore{grant: grant}, store, catalog.PermissionSets(), catalog, principal, agent)
	require.NoError(t, err)
	assert.Equal(t, ports.ConsentMandatoryCapabilityMissing, got.Reason)
	assert.Zero(t, store.calls[google], "consent is decided before any session lookup")
}
