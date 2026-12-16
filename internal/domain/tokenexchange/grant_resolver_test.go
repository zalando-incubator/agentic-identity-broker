package tokenexchange

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

const grantResolverConsentBase = "https://broker.example.com"

type failingCapabilities struct{ err error }

func (f failingCapabilities) GetByIDs(context.Context, []id.CapabilityID) ([]storagedomain.Capability, error) {
	return nil, f.err
}

// capabilityCoverageFixture holds one permission set with view, edit and admin capabilities on
// one service and a grant of view and edit.
type capabilityCoverageFixture struct {
	serviceID    id.ServiceID
	setID        id.PermissionSetID
	view         storagedomain.Capability
	edit         storagedomain.Capability
	admin        storagedomain.Capability
	set          *storagedomain.PermissionSet
	agent        *storagedomain.Agent
	grant        *storagedomain.UserGrant
	capabilities capability.Resolver
}

func newCapabilityCoverageFixture() *capabilityCoverageFixture {
	serviceID, setID := id.NewServiceID(), id.NewPermissionSetID()
	define := func(canonicalID string, scopes ...string) storagedomain.Capability {
		return storagedomain.Capability{ID: id.NewCapabilityID(), CanonicalID: canonicalID, Name: canonicalID,
			ServiceScopes: []storagedomain.CapabilityServiceScope{{ServiceID: serviceID, Scopes: scopes}}}
	}
	f := &capabilityCoverageFixture{
		serviceID: serviceID,
		setID:     setID,
		view:      define("view", "read"),
		edit:      define("edit", "write", "read"),
		admin:     define("admin", "admin"),
	}
	optional := func(capability storagedomain.Capability) storagedomain.CapabilityEntry {
		return storagedomain.CapabilityEntry{CapabilityID: capability.ID, RequirementType: storagedomain.RequirementTypeOptional}
	}
	f.set = &storagedomain.PermissionSet{ID: setID, Name: "Repo", Capabilities: []storagedomain.CapabilityEntry{optional(f.view), optional(f.edit), optional(f.admin)}}
	f.agent = &storagedomain.Agent{ID: id.NewAgentID(), PermissionSets: []storagedomain.AgentPermissionSetEntry{
		{PermissionSetID: setID, RequirementType: storagedomain.RequirementTypeOptional},
	}}
	f.grant = &storagedomain.UserGrant{GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{
		{PermissionSetID: setID, GrantedCapabilityIDs: []id.CapabilityID{f.view.ID, f.edit.ID}},
	}}
	f.capabilities = staticCapabilities{f.view, f.edit, f.admin}
	return f
}

func (f *capabilityCoverageFixture) resolve(t *testing.T) (map[id.ServiceID][]string, capability.Definitions, FailureDetail, error) {
	t.Helper()
	psService := permissionset.NewPermissionSetService(&MockPermissionSetRepository{psMap: map[id.PermissionSetID]*storagedomain.PermissionSet{f.setID: f.set}}, &MockGrantRepository{}, slog.Default())
	t.Cleanup(psService.Close)
	resolver := &GrantResolver{permissionSetService: psService, capabilities: f.capabilities, consentBaseURL: grantResolverConsentBase}
	scopes, _, defs, detail, err := resolver.resolveGrantCoverage(context.Background(), f.grant, f.agent, f.serviceID)
	return scopes, defs, detail, err
}

func TestGrantResolverSameTextHumanUsesHumanGrant(t *testing.T) {
	svc, req, grants, sessions := observationFixture(t)
	principal := id.NewPrincipal(grants.grant.AgentID.String())
	grants.grant.Principal = principal
	sessions.session.Principal = principal
	key, keyset := generateTestRSAKeySet(t)
	validator, err := NewJWTValidator(&MockJWKSProvider{keySet: keyset}, "https://issuer.example.com", "broker", 0)
	require.NoError(t, err)
	svc.jwtValidator = validator
	evaluator, err := NewCELEvaluator(CELEvaluatorConfig{PrincipalExpression: "subject_token.sub", AgentIDExpression: "subject_token.azp", AuthorizationExpression: "true"})
	require.NoError(t, err)
	svc.celEvaluator = evaluator
	claims := map[string]interface{}{"iss": "https://issuer.example.com", "aud": "broker", "sub": principal.String(),
		"azp": grants.grant.AgentID.String(), "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
	subject := signServiceTestJWT(t, key, claims)
	claims["sub"] = "gateway"
	client := signServiceTestJWT(t, key, claims)
	resolved, err := svc.GrantResolver().Resolve(t.Context(), GrantResolutionRequest{
		SubjectToken: subject, ClientAssertion: client, Resource: req.Resource, GrantType: req.GrantType,
	})
	require.NoError(t, err)
	require.NotNil(t, resolved)
	assert.Equal(t, principal, resolved.Principal)
	assert.Equal(t, id.PrincipalKindHuman, resolved.Grant.PrincipalKind)
	assert.Equal(t, grants.grant.ID, resolved.Grant.ID)
	assert.Equal(t, 1, grants.findByPrincipalAndAgentCalls)
	assert.Zero(t, sessions.findByPrincipalAndServiceCalls, "grant resolution never borrows a credential")
}

func TestResolveGrantCoverage_UnionsGrantedCapabilitiesPerService(t *testing.T) {
	t.Parallel()
	f := newCapabilityCoverageFixture()

	scopes, defs, detail, err := f.resolve(t)

	require.NoError(t, err)
	assert.Equal(t, DetailNone, detail)
	assert.Equal(t, map[id.ServiceID][]string{f.serviceID: {"read", "write"}}, scopes, "the ungranted admin capability contributes nothing")
	assert.Contains(t, defs, f.view.ID)
	assert.Contains(t, defs, f.edit.ID)
}

func TestResolveGrantCoverage_CeilingAndIntersectionApplyToTheUnion(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		requirement storagedomain.ServiceRequirement
		want        []string
		detail      FailureDetail
	}{
		"explicit ceiling intersects the union": {requirement: storagedomain.ServiceRequirement{RequiredScopes: []string{"read", "admin"}}, want: []string{"read"}},
		"require all keeps the full union":      {requirement: storagedomain.ServiceRequirement{RequiredScopes: []string{"read"}, RequireAllScopes: true}, want: []string{"read", "write"}},
		"disjoint ceiling empties the union":    {requirement: storagedomain.ServiceRequirement{RequiredScopes: []string{"admin"}}, detail: DetailGrantScopeIntersectionEmpty},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityCoverageFixture()
			requirement := tt.requirement
			requirement.ServiceID = f.serviceID
			f.agent.ServiceRequirements = []storagedomain.ServiceRequirement{requirement}

			scopes, _, detail, err := f.resolve(t)

			require.NoError(t, err)
			if tt.detail != "" {
				assert.Equal(t, tt.detail, detail)
				assert.NotContains(t, scopes, f.serviceID)
				return
			}
			assert.Equal(t, DetailNone, detail)
			assert.Equal(t, tt.want, scopes[f.serviceID])
		})
	}
}

func TestResolveGrantCoverage_FailsClosedOnStaleOrUndeclaredCapabilities(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		mutate     func(*capabilityCoverageFixture) id.CapabilityID
		wantDetail FailureDetail
	}{
		"capability removed from its set": {mutate: func(f *capabilityCoverageFixture) id.CapabilityID {
			f.set.Capabilities = f.set.Capabilities[1:]
			return f.view.ID
		}, wantDetail: DetailGrantPermissionSetMissing},
		"capability outside the agent's effective list": {mutate: func(f *capabilityCoverageFixture) id.CapabilityID {
			f.agent.PermissionSets[0].Capabilities = []storagedomain.CapabilityEntry{{CapabilityID: f.view.ID, RequirementType: storagedomain.RequirementTypeOptional}}
			return f.edit.ID
		}, wantDetail: DetailGrantPermissionSetUndeclared},
		"granted capability without a definition": {mutate: func(f *capabilityCoverageFixture) id.CapabilityID {
			f.capabilities = staticCapabilities{f.view, f.admin}
			return f.edit.ID
		}, wantDetail: DetailGrantPermissionSetMissing},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityCoverageFixture()
			culprit := tt.mutate(f)

			scopes, defs, detail, err := f.resolve(t)

			assert.Nil(t, scopes)
			assert.Nil(t, defs)
			assert.Equal(t, DetailNone, detail)
			var tokenErr *TokenExchangeError
			require.ErrorAs(t, err, &tokenErr)
			assert.Equal(t, "access_denied", tokenErr.Code())
			assert.Equal(t, http.StatusForbidden, tokenErr.HTTPStatus())
			assert.Equal(t, grantResolverConsentBase+"/agents/"+f.agent.ID.String(), tokenErr.ErrorURI())
			assert.Equal(t, tt.wantDetail, tokenErr.Diagnostic().Detail())
			assert.Equal(t, StageGrantAuthorization, tokenErr.Diagnostic().Stage())
			assert.Equal(t, RecoveryReconsent, tokenErr.Diagnostic().RecoveryAction())
			assert.Equal(t, culprit, tokenErr.Diagnostic().CapabilityID())
		})
	}
}

func TestResolveGrantCoverage_CapabilityResolutionFailureIsServerError(t *testing.T) {
	t.Parallel()
	cause := errors.New("capability repository unavailable")
	for name, resolver := range map[string]capability.Resolver{
		"repository error":  failingCapabilities{err: cause},
		"no resolver wired": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newCapabilityCoverageFixture()
			f.capabilities = resolver

			scopes, _, _, err := f.resolve(t)

			assert.Nil(t, scopes)
			var tokenErr *TokenExchangeError
			require.ErrorAs(t, err, &tokenErr)
			assert.Equal(t, "server_error", tokenErr.Code())
			assert.Equal(t, DetailGrantRepositoryUnavailable, tokenErr.Diagnostic().Detail())
			assert.Empty(t, tokenErr.ErrorURI())
			assert.True(t, tokenErr.Diagnostic().CapabilityID().IsZero())
		})
	}
}
