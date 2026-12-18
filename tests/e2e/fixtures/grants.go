package fixtures

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// PlaceholderPermissionSetID is the stable permission set ID used by grant fixtures
// that do not require specific permission set resolution. Call SeedPlaceholderGrantData
// on the test storage before exercising paths that resolve permission set scopes.
var PlaceholderPermissionSetID = id.MustParsePermissionSetID("00000000-0000-0000-0000-000000000001")

// PlaceholderServiceID is the stable service ID paired with PlaceholderPermissionSetID
// in grant fixtures. Call SeedPlaceholderGrantData to seed the backing rows.
var PlaceholderServiceID = id.MustParseServiceID("00000000-0000-0000-0000-000000000002")

// SecondaryPlaceholderPermissionSetID is a second stable permission set ID used by
// multi-service grant fixtures. Call SeedPlaceholderGrantData to seed backing rows.
var SecondaryPlaceholderPermissionSetID = id.MustParsePermissionSetID("00000000-0000-0000-0000-000000000003")

// SecondaryPlaceholderServiceID is the stable service ID paired with SecondaryPlaceholderPermissionSetID.
var SecondaryPlaceholderServiceID = id.MustParseServiceID("00000000-0000-0000-0000-000000000004")

var capabilityNamespace = uuid.MustParse("6f0e2d1c-6a3b-4c0e-9a51-5b0d6c2e7f10")

// CapabilityIDFor returns the deterministic ID of a fixture set's capability on a service. Fixture
// sets have one capability per service, the shape the upgrade migrations produce.
func CapabilityIDFor(setID id.PermissionSetID, serviceID id.ServiceID) id.CapabilityID {
	return id.CapabilityID(uuid.NewSHA1(capabilityNamespace, []byte(setID.String()+":"+serviceID.String())))
}

// SetService is one service of a fixture permission set: the set gets one capability needing
// Scopes on ServiceID, with RequirementType in the set.
type SetService struct {
	ServiceID       id.ServiceID
	Scopes          []string
	RequirementType storagedomain.RequirementType
}

// GrantEntry returns a grant entry holding the fixture set's capabilities on services.
func GrantEntry(setID id.PermissionSetID, services ...id.ServiceID) storagedomain.GrantedPermissionSetEntry {
	granted := make([]id.CapabilityID, len(services))
	for i, serviceID := range services {
		granted[i] = CapabilityIDFor(setID, serviceID)
	}
	return storagedomain.GrantedPermissionSetEntry{PermissionSetID: setID, GrantedCapabilityIDs: granted}
}

// SeedPermissionSet stores a capability group with one capability per service and ps composed
// of those capabilities. It sets ps.Capabilities. Services must already exist.
func SeedPermissionSet(ctx context.Context, store *storageadapter.Adapter, ps *storagedomain.PermissionSet, services ...SetService) error {
	_, err := SeedPermissionSetGroup(ctx, store, ps, services...)
	return err
}

// SeedPermissionSetGroup is SeedPermissionSet that also returns the stored capability group.
func SeedPermissionSetGroup(ctx context.Context, store *storageadapter.Adapter, ps *storagedomain.PermissionSet, services ...SetService) (*storagedomain.CapabilityGroup, error) {
	if ps.ID.IsZero() {
		ps.ID = id.NewPermissionSetID()
	}
	group := &storagedomain.CapabilityGroup{
		ID:          id.NewCapabilityGroupID(),
		Name:        ps.Name,
		Description: "Capabilities of " + ps.Name,
	}
	ps.Capabilities = make([]storagedomain.CapabilityEntry, len(services))
	for i, service := range services {
		capabilityID := CapabilityIDFor(ps.ID, service.ServiceID)
		group.Capabilities = append(group.Capabilities, storagedomain.Capability{
			ID:            capabilityID,
			CanonicalID:   fmt.Sprintf("cap-%s", capabilityID),
			Name:          fmt.Sprintf("%s on %s", ps.Name, service.ServiceID),
			Description:   "Fixture capability",
			ServiceScopes: []storagedomain.CapabilityServiceScope{{ServiceID: service.ServiceID, Scopes: slices.Clone(service.Scopes)}},
		})
		requirement := service.RequirementType
		if requirement == "" {
			requirement = storagedomain.RequirementTypeOptional
		}
		ps.Capabilities[i] = storagedomain.CapabilityEntry{CapabilityID: capabilityID, RequirementType: requirement}
	}
	// A repeated seed of the same set on one database adds only the capabilities it lacks.
	existing, err := store.Capabilities().GetByIDs(ctx, capabilityEntryIDs(ps.Capabilities))
	if err != nil {
		return nil, err
	}
	group.Capabilities = slices.DeleteFunc(group.Capabilities, func(capability storagedomain.Capability) bool {
		return slices.ContainsFunc(existing, func(stored storagedomain.Capability) bool { return stored.ID == capability.ID })
	})
	if len(group.Capabilities) > 0 {
		if err := store.CapabilityGroups().Create(ctx, group); err != nil {
			return nil, err
		}
	}
	if err := store.PermissionSets().Create(ctx, ps); err != nil {
		return nil, err
	}
	return group, nil
}

func capabilityEntryIDs(entries []storagedomain.CapabilityEntry) []id.CapabilityID {
	ids := make([]id.CapabilityID, len(entries))
	for i, entry := range entries {
		ids[i] = entry.CapabilityID
	}
	return ids
}

// SetCapabilityScopes replaces the scopes on serviceID of the fixture set's capability for that
// service, as an operator edit of its capability group would.
func SetCapabilityScopes(ctx context.Context, store *storageadapter.Adapter, setID id.PermissionSetID, serviceID id.ServiceID, scopes []string) error {
	capabilityID := CapabilityIDFor(setID, serviceID)
	groups, err := store.CapabilityGroups().List(ctx)
	if err != nil {
		return err
	}
	for _, group := range groups {
		for i, capability := range group.Capabilities {
			if capability.ID != capabilityID {
				continue
			}
			for j, scope := range capability.ServiceScopes {
				if scope.ServiceID == serviceID {
					group.Capabilities[i].ServiceScopes[j].Scopes = slices.Clone(scopes)
				}
			}
			return store.CapabilityGroups().Update(ctx, group)
		}
	}
	return fmt.Errorf("capability %s not found", capabilityID)
}

// UpdatePermissionSet persists ps, expecting the agents that currently declare it.
func UpdatePermissionSet(ctx context.Context, store *storageadapter.Adapter, ps *storagedomain.PermissionSet) error {
	agents, err := store.AgentPermissionSetReferences().ListByPermissionSet(ctx, ps.ID)
	if err != nil {
		return err
	}
	expected := make([]storagedomain.AgentReference, len(agents))
	for i, agent := range agents {
		expected[i] = storagedomain.AgentReference{AgentID: agent.ID, UpdatedAt: agent.UpdatedAt}
	}
	return store.PermissionSets().Update(ctx, ps, expected)
}

// IncludedServices returns the services a stored grant includes, derived from its capabilities.
func IncludedServices(ctx context.Context, store *storageadapter.Adapter, grant *storagedomain.UserGrant) ([]id.ServiceID, error) {
	var granted []id.CapabilityID
	for _, entry := range grant.GrantedPermissionSets {
		granted = append(granted, entry.GrantedCapabilityIDs...)
	}
	capabilities, err := store.Capabilities().GetByIDs(ctx, granted)
	if err != nil {
		return nil, err
	}
	return capability.IncludedServices(granted, capability.NewDefinitions(capabilities)), nil
}

// placeholderEntry returns a GrantedPermissionSetEntry using placeholder IDs plus
// any distinct services explicitly covered by the calling fixture.
func placeholderEntry(extra ...id.ServiceID) storagedomain.GrantedPermissionSetEntry {
	includedServiceIDs := []id.ServiceID{PlaceholderServiceID}
	for _, serviceID := range extra {
		if serviceID.IsZero() || slices.Contains(includedServiceIDs, serviceID) {
			continue
		}
		includedServiceIDs = append(includedServiceIDs, serviceID)
	}
	return GrantEntry(PlaceholderPermissionSetID, includedServiceIDs...)
}

func isConflictError(err error) bool {
	var storageErr *storagedomain.StorageError
	return errors.As(err, &storageErr) && storageErr.Kind == storagedomain.ErrorKindConflict
}

// SeedPlaceholderPermissionSet stores the placeholder permission set with one capability per
// service, creating missing services, so that a placeholder grant (ActiveGrant) holds defined
// capabilities of a stored set as authorization requires. A set already stored gains the
// capabilities it lacks.
func SeedPlaceholderPermissionSet(ctx context.Context, store *storageadapter.Adapter, services ...id.ServiceID) error {
	for _, serviceID := range services {
		if _, err := store.Services().Get(ctx, serviceID); err == nil {
			continue
		} else if !ports.IsNotFoundErr(err) {
			return err
		}
		svc := ServiceWithID(serviceID)
		svc.ProtectedResources = nil
		if err := store.Services().Create(ctx, svc); err != nil {
			return err
		}
	}
	return SeedPlaceholderGrantData(ctx, store, services...)
}

// SeedPlaceholderGrantData inserts the placeholder service, permission set, and
// their FK relationship into storage. Covered services must already exist because
// permission_set_service_scopes.service_id references thirdparty_oauth2_services.
// Call this in BeforeEach blocks for tests that exercise paths that resolve permission
// set scopes (e.g. token exchange, consent info).
func SeedPlaceholderGrantData(ctx context.Context, store *storageadapter.Adapter, covered ...id.ServiceID) error {
	svc := ServiceWithID(PlaceholderServiceID)
	// Override scopes to match what the placeholder permission set declares.
	svc.Scopes = []model.OAuthScope{{ScopeValue: "read", Description: "Read access"}}
	svc.ProtectedResources = nil
	if err := store.Services().Create(ctx, svc); err != nil && !isConflictError(err) {
		return err
	}

	serviceScopes := []SetService{
		{ServiceID: PlaceholderServiceID, Scopes: []string{"read"}, RequirementType: storagedomain.RequirementTypeOptional},
	}
	seenServiceIDs := map[id.ServiceID]bool{PlaceholderServiceID: true}
	for _, serviceID := range covered {
		if seenServiceIDs[serviceID] {
			continue
		}
		seenServiceIDs[serviceID] = true
		serviceScopes = append(serviceScopes, SetService{
			ServiceID:       serviceID,
			RequirementType: storagedomain.RequirementTypeOptional,
		})
	}

	ps := &storagedomain.PermissionSet{
		ID:          PlaceholderPermissionSetID,
		Name:        "Placeholder Permission Set",
		Description: "Test fixture permission set — seeded by SeedPlaceholderGrantData",
	}
	if err := SeedPermissionSet(ctx, store, ps, serviceScopes...); err != nil {
		if !isConflictError(err) {
			return err
		}
		if len(covered) > 0 {
			if err := UpdatePermissionSet(ctx, store, ps); err != nil {
				return err
			}
		}
	}

	// Seed secondary service+PS for multi-service fixtures (GrantWithMultipleServices).
	svc2 := ServiceWithID(SecondaryPlaceholderServiceID)
	svc2.Scopes = []model.OAuthScope{{ScopeValue: "write", Description: "Write access"}}
	svc2.ProtectedResources = nil
	if err := store.Services().Create(ctx, svc2); err != nil && !isConflictError(err) {
		return err
	}

	ps2 := &storagedomain.PermissionSet{
		ID:          SecondaryPlaceholderPermissionSetID,
		Name:        "Secondary Placeholder Permission Set",
		Description: "Secondary test fixture permission set — seeded by SeedPlaceholderGrantData",
	}
	if err := SeedPermissionSet(ctx, store, ps2,
		SetService{ServiceID: SecondaryPlaceholderServiceID, Scopes: []string{"write"}, RequirementType: storagedomain.RequirementTypeOptional}); err != nil && !isConflictError(err) {
		return err
	}
	return nil
}

// SeedDefaultConsentData inserts a manual placeholder service, its permission set,
// and an active opaque session for the principal. Consent flows need session
// presence, not token decryption.
func SeedDefaultConsentData(ctx context.Context, store *storageadapter.Adapter, principal id.Principal) error {
	svc := ServiceWithID(PlaceholderServiceID)
	svc.ProtectedResources = nil
	if err := store.Services().Create(ctx, svc); err != nil && !isConflictError(err) {
		return err
	}

	ps := &storagedomain.PermissionSet{
		ID:          PlaceholderPermissionSetID,
		Name:        "Default Test Permission Set",
		Description: "Permission set for authorization-code test flows",
	}
	if err := SeedPermissionSet(ctx, store, ps, SetService{ServiceID: PlaceholderServiceID, RequirementType: storagedomain.RequirementTypeMandatory}); err != nil {
		if !isConflictError(err) {
			return err
		}
		if err := UpdatePermissionSet(ctx, store, ps); err != nil {
			return err
		}
	}

	return store.UserSessions().Create(ctx, &storagedomain.UserSession{
		ID:                   id.NewSessionID(),
		PrincipalKind:        id.PrincipalKindHuman,
		Principal:            principal,
		ServiceID:            PlaceholderServiceID,
		EncryptedAccessToken: []byte("opaque-test-token"),
		TokenType:            "Bearer",
		Scope:                []string{},
		EncryptionContext:    storagedomain.EncryptionContext{ServiceID: PlaceholderServiceID},
	})
}

// SeedGrantSessions stores a usable session for every service the grant includes,
// as FR-020 of specs/019-permission-sets/spec.md requires before consent is saved.
// Authorization redirects to consent while an included service has no session (FR-022).
// Included services that are not stored yet are created with ServiceWithID and no protected resources.
func SeedGrantSessions(ctx context.Context, store *storageadapter.Adapter, grant *storagedomain.UserGrant) error {
	included, err := IncludedServices(ctx, store, grant)
	if err != nil {
		return err
	}
	for _, serviceID := range included {
		if _, err := store.Services().Get(ctx, serviceID); err != nil {
			if !ports.IsNotFoundErr(err) {
				return err
			}
			svc := ServiceWithID(serviceID)
			svc.ProtectedResources = nil
			if err := store.Services().Create(ctx, svc); err != nil {
				return err
			}
		}
		if err := store.UserSessions().Create(ctx, SessionForService(grant.Principal.String(), serviceID)); err != nil {
			return err
		}
	}
	return nil
}

// ActiveGrant returns a user grant that is currently active (not expired).
// Principal and agentID must be provided by caller.
// ValidUntil is set to 1 hour in the future.
// Call SeedPlaceholderGrantData with the referenced service ID when the grant will
// be resolved through paths that look up permission set scopes (e.g. token exchange).
func ActiveGrant(principal string, agentID id.AgentID, serviceID id.ServiceID, scopes []string) *storagedomain.UserGrant {
	now := time.Now().UTC()
	validUntil := now.Add(1 * time.Hour)

	return &storagedomain.UserGrant{
		ID:                    id.NewGrantID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             id.Principal(principal),
		AgentID:               agentID,
		ValidUntil:            &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{placeholderEntry(serviceID)},
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

// ExpiredGrant returns a user grant that has already expired.
// ValidUntil is set to 1 hour in the past.
func ExpiredGrant(principal string, agentID id.AgentID, serviceID id.ServiceID, scopes []string) *storagedomain.UserGrant {
	now := time.Now().UTC()
	validUntil := now.Add(-1 * time.Hour)

	return &storagedomain.UserGrant{
		ID:                    id.NewGrantID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             id.Principal(principal),
		AgentID:               agentID,
		ValidUntil:            &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{placeholderEntry(serviceID)},
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

// GrantExpiringIn returns a user grant that expires in the specified duration.
// Useful for testing edge cases like grants expiring soon.
func GrantExpiringIn(principal string, agentID id.AgentID, serviceID id.ServiceID, scopes []string, duration time.Duration) *storagedomain.UserGrant {
	now := time.Now().UTC()
	validUntil := now.Add(duration)

	return &storagedomain.UserGrant{
		ID:                    id.NewGrantID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             id.Principal(principal),
		AgentID:               agentID,
		ValidUntil:            &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{placeholderEntry(serviceID)},
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

// IndefiniteGrant returns a user grant that never expires (ValidUntil is nil).
// Indefinite grants remain active until explicitly revoked.
func IndefiniteGrant(principal string, agentID id.AgentID, serviceID id.ServiceID, scopes []string) *storagedomain.UserGrant {
	now := time.Now().UTC()

	return &storagedomain.UserGrant{
		ID:                    id.NewGrantID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             id.Principal(principal),
		AgentID:               agentID,
		ValidUntil:            nil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{placeholderEntry(serviceID)},
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

// GrantWithMultipleServices returns a user grant referencing two distinct permission sets,
// each covering a different service. Requires SeedPlaceholderGrantData to be called first
// to ensure both permission sets and their backing services exist in storage.
func GrantWithMultipleServices(principal string, agentID id.AgentID) *storagedomain.UserGrant {
	now := time.Now().UTC()
	validUntil := now.Add(24 * time.Hour)

	return &storagedomain.UserGrant{
		ID:            id.NewGrantID(),
		PrincipalKind: id.PrincipalKindHuman,
		Principal:     id.Principal(principal),
		AgentID:       agentID,
		ValidUntil:    &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{
			placeholderEntry(),
			GrantEntry(SecondaryPlaceholderPermissionSetID, SecondaryPlaceholderServiceID),
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// GrantWithService returns a user grant covering the supplied service ID.
func GrantWithService(principal string, agentID id.AgentID, serviceID id.ServiceID, scopes []string) *storagedomain.UserGrant {
	now := time.Now().UTC()
	validUntil := now.Add(30 * 24 * time.Hour) // 30 days

	return &storagedomain.UserGrant{
		ID:                    id.NewGrantID(),
		PrincipalKind:         id.PrincipalKindHuman,
		Principal:             id.Principal(principal),
		AgentID:               agentID,
		ValidUntil:            &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{placeholderEntry(serviceID)},
		CreatedAt:             now,
		UpdatedAt:             now,
	}
}

// IncrementalCast is the shared cast of specs/055-incremental-service-authorization/spec.md.
type IncrementalCast struct {
	GitHub, Jira, Identity                  *model.ThirdpartyOAuth2ProviderEntity
	IdentityAccess, GitHubRead, IssueTriage *storagedomain.PermissionSet
	JiraRead                                *storagedomain.PermissionSet
	Agent                                   *storagedomain.Agent
	Grant                                   *storagedomain.UserGrant
}

// SeedIncrementalCast stores the services, permission sets and agent of the shared cast plus
// Alice's grant (Identity Access and GitHub Read Access, valid for one day) and a usable
// Corporate Identity session. GitHub and Jira sessions are left to the scenario.
func SeedIncrementalCast(ctx context.Context, store *storageadapter.Adapter, principal, providerURL string) (*IncrementalCast, error) {
	cast := &IncrementalCast{
		GitHub:   GitHubProductionService(providerURL),
		Jira:     JiraCloudService(providerURL),
		Identity: CorporateIdentityService(providerURL),
	}
	for _, service := range []*model.ThirdpartyOAuth2ProviderEntity{cast.GitHub, cast.Jira, cast.Identity} {
		if err := store.Services().Create(ctx, service); err != nil {
			return nil, err
		}
	}
	permissionSet := func(name string, service id.ServiceID, requirement storagedomain.RequirementType, scopes ...string) (*storagedomain.PermissionSet, error) {
		set := &storagedomain.PermissionSet{
			ID:          id.NewPermissionSetID(),
			Name:        name,
			Description: name + " for the incremental authorization cast",
		}
		return set, SeedPermissionSet(ctx, store, set, SetService{ServiceID: service, Scopes: scopes, RequirementType: requirement})
	}
	var err error
	if cast.IdentityAccess, err = permissionSet("Identity Access", cast.Identity.ID, storagedomain.RequirementTypeMandatory, "profile"); err != nil {
		return nil, err
	}
	if cast.GitHubRead, err = permissionSet("GitHub Read Access", cast.GitHub.ID, storagedomain.RequirementTypeOptional, "repo", "user:email"); err != nil {
		return nil, err
	}
	if cast.IssueTriage, err = permissionSet("GitHub Issue Triage", cast.GitHub.ID, storagedomain.RequirementTypeOptional, "repo"); err != nil {
		return nil, err
	}
	if cast.JiraRead, err = permissionSet("Jira Read Access", cast.Jira.ID, storagedomain.RequirementTypeOptional, "read:jira-work"); err != nil {
		return nil, err
	}
	cast.Agent = DataAnalysisAssistant(cast.IdentityAccess.ID, cast.GitHubRead.ID, cast.IssueTriage.ID, cast.Identity.ID, cast.GitHub.ID)
	if err := store.Agents().Create(ctx, cast.Agent); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	validUntil := now.Add(24 * time.Hour).Truncate(time.Second)
	cast.Grant = &storagedomain.UserGrant{
		ID:            id.NewGrantID(),
		PrincipalKind: id.PrincipalKindHuman,
		Principal:     id.Principal(principal),
		AgentID:       cast.Agent.ID,
		ValidUntil:    &validUntil,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{
			GrantEntry(cast.IdentityAccess.ID, cast.Identity.ID),
			GrantEntry(cast.GitHubRead.ID, cast.GitHub.ID),
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := store.UserGrants().Create(ctx, cast.Grant); err != nil {
		return nil, err
	}
	if err := store.UserSessions().Create(ctx, SessionForServiceWithScopes(principal, cast.Identity.ID, []string{"profile"})); err != nil {
		return nil, err
	}
	return cast, nil
}

// AddJiraRequirement lets the cast agent use Jira through an optional requirement and set.
func (c *IncrementalCast) AddJiraRequirement() {
	c.Agent.PermissionSets = append(c.Agent.PermissionSets, storagedomain.AgentPermissionSetEntry{
		PermissionSetID: c.JiraRead.ID,
		RequirementType: storagedomain.RequirementTypeOptional,
	})
	c.Agent.ServiceRequirements = append(c.Agent.ServiceRequirements, storagedomain.ServiceRequirement{
		ServiceID:       c.Jira.ID,
		RequirementType: storagedomain.RequirementTypeOptional,
		RequiredScopes:  []string{"read:jira-work"},
	})
}

// ExplicitCapabilityGrant returns an indefinite grant whose single entry holds capabilityIDs
// explicitly, as a grant approved before Full intent existed is stored (US5.2 of
// specs/20261127-103502-consent-capability-narrowing/spec.md).
func ExplicitCapabilityGrant(principal id.Principal, agentID id.AgentID, setID id.PermissionSetID, capabilityIDs ...id.CapabilityID) *storagedomain.UserGrant {
	now := time.Now().UTC()
	return &storagedomain.UserGrant{
		ID:            id.NewGrantID(),
		PrincipalKind: id.PrincipalKindHuman,
		Principal:     principal,
		AgentID:       agentID,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{
			{PermissionSetID: setID, GrantedCapabilityIDs: append([]id.CapabilityID(nil), capabilityIDs...)},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
}
