package fixtures

import (
	"context"
	"time"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
)

// Values of the cast shared by the journeys of specs/20261127-144837-agent-grants/spec.md. All
// IDs are synthetic. Service-account IDs are assigned by the broker when the accounts are created.
const (
	TriageBotCanonicalID          = "triage-bot"
	PlannerBotCanonicalID         = "planner-bot"
	PlatformTriageBotAccount      = "platform-triage-bot"
	PlatformPlannerBotAccount     = "platform-planner-bot"
	CompanyWikiCanonicalID        = "company-wiki"
	AgentGrantJourneyAlice        = "alice@example.com"
	agentGrantCompanyPlatformID   = "880e8400-e29b-41d4-a716-446655440020"
	agentGrantCompanyWikiID       = "880e8400-e29b-41d4-a716-446655440021"
	agentGrantTriageBotID         = "550e8400-e29b-41d4-a716-446655440041"
	agentGrantPlannerBotID        = "550e8400-e29b-41d4-a716-446655440042"
	agentGrantPlatformReaderID    = "770e8400-e29b-41d4-a716-446655440051"
	agentGrantPlatformOperatorID  = "770e8400-e29b-41d4-a716-446655440052"
	agentGrantPlatformAdminID     = "770e8400-e29b-41d4-a716-446655440053"
	agentGrantPlatformAndWikiID   = "770e8400-e29b-41d4-a716-446655440054"
	agentGrantPlatformWriterID    = "770e8400-e29b-41d4-a716-446655440055"
	agentGrantPlatformMandatoryID = "770e8400-e29b-41d4-a716-446655440056"
)

// Ceilings of the journeys' service accounts.
var (
	PlatformTriageBotCeiling  = []string{"read"}
	PlatformPlannerBotCeiling = []string{"read", "write"}
)

// AgentGrantCast is the spec cast: two agents, one service with a second service for coverage
// checks, and the permission sets the scenarios grant.
type AgentGrantCast struct {
	Platform *model.ThirdpartyOAuth2ProviderEntity
	// Wiki is a second service. Only Platform and wiki covers it; no agent requires it.
	Wiki              *model.ThirdpartyOAuth2ProviderEntity
	TriageBot         *storagedomain.Agent
	PlannerBot        *storagedomain.Agent
	PlatformReader    *storagedomain.PermissionSet
	PlatformOperator  *storagedomain.PermissionSet
	PlatformAdmin     *storagedomain.PermissionSet
	PlatformAndWiki   *storagedomain.PermissionSet
	PlatformWriter    *storagedomain.PermissionSet
	PlatformMandatory *storagedomain.PermissionSet
}

// NewAgentGrantCast returns the cast with the journeys' IDs. triage-bot declares Platform reader
// as mandatory and Platform operator as optional; planner-bot also declares Platform admin as
// optional. Neither declares a service requirement, and no set marks a service mandatory except
// PlatformMandatory, which no agent declares.
func NewAgentGrantCast() *AgentGrantCast {
	platform := NamedPlatformService(CompanyPlatformCanonicalID)
	platform.ID = id.MustParseServiceID(agentGrantCompanyPlatformID)
	wiki := NamedPlatformService(CompanyWikiCanonicalID)
	wiki.ID = id.MustParseServiceID(agentGrantCompanyWikiID)

	cast := &AgentGrantCast{Platform: platform, Wiki: wiki}
	cast.PlatformReader = agentGrantPermissionSet(agentGrantPlatformReaderID, "platform-reader", "Platform reader",
		storagedomain.ServiceScope{ServiceID: platform.ID, Scopes: []string{"read"}, RequirementType: storagedomain.RequirementTypeOptional})
	cast.PlatformOperator = agentGrantPermissionSet(agentGrantPlatformOperatorID, "platform-operator", "Platform operator",
		storagedomain.ServiceScope{ServiceID: platform.ID, Scopes: []string{"read", "write"}, RequirementType: storagedomain.RequirementTypeOptional})
	cast.PlatformAdmin = agentGrantPermissionSet(agentGrantPlatformAdminID, "platform-admin", "Platform admin",
		storagedomain.ServiceScope{ServiceID: platform.ID, Scopes: []string{"read", "write", "admin"}, RequirementType: storagedomain.RequirementTypeOptional})
	cast.PlatformAndWiki = agentGrantPermissionSet(agentGrantPlatformAndWikiID, "platform-and-wiki", "Platform and wiki reader",
		storagedomain.ServiceScope{ServiceID: platform.ID, Scopes: []string{"read"}, RequirementType: storagedomain.RequirementTypeOptional},
		storagedomain.ServiceScope{ServiceID: wiki.ID, Scopes: []string{"read"}, RequirementType: storagedomain.RequirementTypeOptional})
	cast.PlatformWriter = agentGrantPermissionSet(agentGrantPlatformWriterID, "platform-writer", "Platform writer",
		storagedomain.ServiceScope{ServiceID: platform.ID, Scopes: []string{"write"}, RequirementType: storagedomain.RequirementTypeOptional})
	cast.PlatformMandatory = agentGrantPermissionSet(agentGrantPlatformMandatoryID, "platform-mandatory", "Platform reader, service mandatory",
		storagedomain.ServiceScope{ServiceID: platform.ID, Scopes: []string{"read"}, RequirementType: storagedomain.RequirementTypeMandatory})

	cast.TriageBot = agentGrantAgent(agentGrantTriageBotID, TriageBotCanonicalID,
		AgentDeclares(cast.PlatformReader, storagedomain.RequirementTypeMandatory),
		AgentDeclares(cast.PlatformOperator, storagedomain.RequirementTypeOptional))
	cast.PlannerBot = agentGrantAgent(agentGrantPlannerBotID, PlannerBotCanonicalID,
		AgentDeclares(cast.PlatformReader, storagedomain.RequirementTypeMandatory),
		AgentDeclares(cast.PlatformOperator, storagedomain.RequirementTypeOptional),
		AgentDeclares(cast.PlatformAdmin, storagedomain.RequirementTypeOptional))
	return cast
}

// Seed stores the cast's services, permission sets and agents.
func (c *AgentGrantCast) Seed(ctx context.Context, store *storageadapter.Adapter) error {
	for _, service := range []*model.ThirdpartyOAuth2ProviderEntity{c.Platform, c.Wiki} {
		if err := store.Services().Create(ctx, service); err != nil {
			return err
		}
	}
	for _, set := range []*storagedomain.PermissionSet{c.PlatformReader, c.PlatformOperator, c.PlatformAdmin, c.PlatformAndWiki, c.PlatformWriter, c.PlatformMandatory} {
		if err := store.PermissionSets().Create(ctx, set); err != nil {
			return err
		}
	}
	for _, agent := range []*storagedomain.Agent{c.TriageBot, c.PlannerBot} {
		if err := store.Agents().Create(ctx, agent); err != nil {
			return err
		}
	}
	return nil
}

// AgentDeclares returns an agent's declaration of a permission set.
func AgentDeclares(set *storagedomain.PermissionSet, requirement storagedomain.RequirementType) storagedomain.AgentPermissionSetEntry {
	return storagedomain.AgentPermissionSetEntry{PermissionSetID: set.ID, RequirementType: requirement}
}

// AgentGrantAgent returns an agent with a fresh ID, the given canonical ID and declarations.
func AgentGrantAgent(canonicalID string, declarations ...storagedomain.AgentPermissionSetEntry) *storagedomain.Agent {
	return agentGrantAgent(id.NewAgentID().String(), canonicalID, declarations...)
}

func agentGrantAgent(agentID, canonicalID string, declarations ...storagedomain.AgentPermissionSetEntry) *storagedomain.Agent {
	now := time.Now().UTC()
	canonical := canonicalID
	return &storagedomain.Agent{
		ID:             id.MustParseAgentID(agentID),
		CanonicalID:    &canonical,
		DisplayName:    canonicalID,
		Description:    "Agent of the agent-grant journeys",
		PermissionSets: declarations,
		RedirectURIs:   []string{},
		AllowedScopes:  []string{},
		CreatedAt:      now,
		UpdatedAt:      now,
	}
}

func agentGrantPermissionSet(setID, canonicalID, name string, scopes ...storagedomain.ServiceScope) *storagedomain.PermissionSet {
	now := time.Now().UTC()
	canonical := canonicalID
	return &storagedomain.PermissionSet{
		ID:            id.MustParsePermissionSetID(setID),
		CanonicalID:   &canonical,
		Name:          name,
		Description:   name + " of the agent-grant journeys",
		ServiceScopes: scopes,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
}

// AgentGrantBody returns a PUT request body. permission_sets is always present; the bindings
// member is omitted when bindings is nil and valid_until when it is nil.
func AgentGrantBody(permissionSets []id.PermissionSetID, bindings map[id.ServiceID]string, validUntil *time.Time) map[string]any {
	sets := make([]string, 0, len(permissionSets))
	for _, setID := range permissionSets {
		sets = append(sets, setID.String())
	}
	body := map[string]any{"permission_sets": sets}
	if bindings != nil {
		encoded := make(map[string]string, len(bindings))
		for serviceID, accountID := range bindings {
			encoded[serviceID.String()] = accountID
		}
		body["service_account_bindings"] = encoded
	}
	if validUntil != nil {
		body["valid_until"] = validUntil.UTC().Format(time.RFC3339)
	}
	return body
}

// AgentGrantConsent returns a person's active consent to an agent for the given set and service.
func AgentGrantConsent(principal string, agentID id.AgentID, setID id.PermissionSetID, serviceID id.ServiceID) *storagedomain.UserGrant {
	now := time.Now().UTC()
	return &storagedomain.UserGrant{
		ID:        id.NewGrantID(),
		Principal: id.Principal(principal),
		AgentID:   agentID,
		GrantedPermissionSets: []storagedomain.GrantedPermissionSetEntry{
			{PermissionSetID: setID, IncludedServiceIDs: []id.ServiceID{serviceID}},
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
}
