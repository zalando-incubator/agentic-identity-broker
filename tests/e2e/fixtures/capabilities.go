package fixtures

import (
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

// Journey 1 of specs/20261127-140720-capability-model/spec.md: Google scopes and the
// capability canonical IDs that the sample policy examples/policies/capability-tool-map.rego maps
// tools to.
const (
	GoogleCalendarReadonlyScope = "https://www.googleapis.com/auth/calendar.readonly"
	GoogleCalendarEventsScope   = "https://www.googleapis.com/auth/calendar.events"
	GoogleDriveReadonlyScope    = "https://www.googleapis.com/auth/drive.readonly"
	GoogleDriveScope            = "https://www.googleapis.com/auth/drive"

	CapabilityGoogleCalendarView = "google-calendar-view"
	CapabilityGoogleCalendarEdit = "google-calendar-edit"
	CapabilityGoogleDriveView    = "google-drive-view"
	CapabilityGoogleDriveShare   = "google-drive-share"

	// GoogleMCPResource is the protected resource of the Journey 1 Google service.
	GoogleMCPResource = "https://mcp.example.com/google"
)

// GoogleScopes lists every scope of the Journey 1 Google service.
var GoogleScopes = []string{GoogleCalendarReadonlyScope, GoogleCalendarEventsScope, GoogleDriveReadonlyScope, GoogleDriveScope}

// GoogleWorkspaceService returns the Journey 1 Google service with a fresh ID, canonical ID
// google, every Google scope, the Google MCP protected resource, and provider endpoints on
// providerURL.
func GoogleWorkspaceService(providerURL string) *model.ThirdpartyOAuth2ProviderEntity {
	return scopedService("google", "Google", providerURL, GoogleMCPResource, GoogleScopes...)
}

// SlackService returns a Slack service with a fresh ID, canonical ID slack, scope chat:write and
// provider endpoints on providerURL.
func SlackService(providerURL string) *model.ThirdpartyOAuth2ProviderEntity {
	return scopedService("slack", "Slack", providerURL, "https://mcp.example.com/slack", "chat:write")
}

func scopedService(canonicalID, name, providerURL, resource string, scopes ...string) *model.ThirdpartyOAuth2ProviderEntity {
	serviceID := id.NewServiceID()
	service := ServiceWithID(serviceID.String())
	service.CanonicalID = ptr.To(canonicalID)
	service.DisplayName = name
	service.Endpoints.TokenEndpoint = providerURL + "/oauth/token"
	service.Endpoints.AuthorizeEndpoint = providerURL + "/oauth/authorize"
	service.ProtectedResources = []string{resource}
	service.Scopes = make([]model.OAuthScope, len(scopes))
	for i, scope := range scopes {
		service.Scopes[i] = model.OAuthScope{ScopeValue: scope, Description: name + " " + scope}
	}
	now := time.Now()
	service.CreatedAt, service.UpdatedAt = now, now
	return service
}

// CapabilityServiceScopeBody is one {service_id, scopes} pair of an Admin API 4.0.0 capability.
type CapabilityServiceScopeBody struct {
	ServiceID string   `json:"service_id"`
	Scopes    []string `json:"scopes"`
}

// CapabilityBody is one capability of an Admin API 4.0.0 capability-group request. ReadOnly
// and ServiceScopes are omitted when nil, so validation cases can leave them out.
type CapabilityBody struct {
	ID            *string                      `json:"id,omitempty"`
	CanonicalID   string                       `json:"canonical_id,omitempty"`
	Name          string                       `json:"name"`
	Description   string                       `json:"description"`
	ReadOnly      *bool                        `json:"read_only,omitempty"`
	ServiceScopes []CapabilityServiceScopeBody `json:"service_scopes,omitempty"`
	Metadata      *MetadataBody                `json:"metadata,omitempty"`
}

// CapabilityGroupBody is an Admin API 4.0.0 capability-group POST or PUT body.
type CapabilityGroupBody struct {
	CanonicalID  string           `json:"canonical_id,omitempty"`
	Name         string           `json:"name"`
	Description  string           `json:"description"`
	Capabilities []CapabilityBody `json:"capabilities"`
	Metadata     *MetadataBody    `json:"metadata,omitempty"`
}

// MetadataBody is the Admin API 4.1.0 metadata member of a capability group or capability. Empty
// maps are omitted, as in responses.
type MetadataBody struct {
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// NewCapabilityBody returns a capability that needs scopes on serviceID.
func NewCapabilityBody(canonicalID, name, description string, readOnly bool, serviceID string, scopes ...string) CapabilityBody {
	return CapabilityBody{
		CanonicalID:   canonicalID,
		Name:          name,
		Description:   description,
		ReadOnly:      ptr.To(readOnly),
		ServiceScopes: []CapabilityServiceScopeBody{{ServiceID: serviceID, Scopes: scopes}},
	}
}

// CalendarGroupBody returns the Journey 1 Step 1 Calendar group on the Google service.
func CalendarGroupBody(googleServiceID string) CapabilityGroupBody {
	return CapabilityGroupBody{
		CanonicalID: "google-calendar",
		Name:        "Calendar",
		Description: "Your Google calendars and events",
		Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilityGoogleCalendarView, "View events", "See your calendars and events", true,
				googleServiceID, GoogleCalendarReadonlyScope),
			NewCapabilityBody(CapabilityGoogleCalendarEdit, "Create and edit events", "Add events and change existing ones", false,
				googleServiceID, GoogleCalendarEventsScope),
		},
	}
}

// DriveGroupBody returns the Drive group with google-drive-view and google-drive-share on the
// Google service.
func DriveGroupBody(googleServiceID string) CapabilityGroupBody {
	return CapabilityGroupBody{
		CanonicalID: "google-drive",
		Name:        "Drive",
		Description: "Your Google Drive files",
		Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilityGoogleDriveView, "View files", "Open and download your files", true,
				googleServiceID, GoogleDriveReadonlyScope),
			NewCapabilityBody(CapabilityGoogleDriveShare, "Share files", "Change who can access your files", false,
				googleServiceID, GoogleDriveScope),
		},
	}
}

// CapabilityEntryBody is a {capability_id, requirement_type} entry of a permission set or an
// agent permission-set entry. CapabilityID is a UUID or a capability canonical ID.
type CapabilityEntryBody struct {
	CapabilityID    string `json:"capability_id"`
	RequirementType string `json:"requirement_type"`
}

// Mandatory returns a mandatory capability entry.
func Mandatory(capabilityID string) CapabilityEntryBody {
	return CapabilityEntryBody{CapabilityID: capabilityID, RequirementType: "mandatory"}
}

// Optional returns an optional capability entry.
func Optional(capabilityID string) CapabilityEntryBody {
	return CapabilityEntryBody{CapabilityID: capabilityID, RequirementType: "optional"}
}

// PermissionSetBody is an Admin API 4.0.0 permission-set POST or PUT body.
type PermissionSetBody struct {
	CanonicalID  string                `json:"canonical_id,omitempty"`
	Name         string                `json:"name"`
	Description  string                `json:"description"`
	Capabilities []CapabilityEntryBody `json:"capabilities"`
}

// CalendarSetBody returns the Journey 1 Step 2 Google Calendar set, with both Calendar
// capabilities optional.
func CalendarSetBody() PermissionSetBody {
	return PermissionSetBody{
		CanonicalID:  "google-calendar",
		Name:         "Google Calendar",
		Description:  "Work with your calendar",
		Capabilities: []CapabilityEntryBody{Optional(CapabilityGoogleCalendarView), Optional(CapabilityGoogleCalendarEdit)},
	}
}

// DriveReaderSetBody returns a set that includes only google-drive-view.
func DriveReaderSetBody() PermissionSetBody {
	return PermissionSetBody{
		CanonicalID:  "google-drive-reader",
		Name:         "Google Drive reader",
		Description:  "Read your Drive files",
		Capabilities: []CapabilityEntryBody{Optional(CapabilityGoogleDriveView)},
	}
}

// WorkspaceReaderSetBody returns a second set that also includes google-drive-view, next to
// google-calendar-view (US3.3).
func WorkspaceReaderSetBody() PermissionSetBody {
	return PermissionSetBody{
		CanonicalID:  "google-workspace-reader",
		Name:         "Google Workspace reader",
		Description:  "Read your calendar and Drive files",
		Capabilities: []CapabilityEntryBody{Optional(CapabilityGoogleCalendarView), Optional(CapabilityGoogleDriveView)},
	}
}

// AgentPermissionSetBody is a permission-set entry of an Admin API agent request. Capabilities
// is omitted when nil, which means every capability of the set with the set's requirements.
type AgentPermissionSetBody struct {
	PermissionSetID string                `json:"permission_set_id"`
	RequirementType string                `json:"requirement_type"`
	Capabilities    []CapabilityEntryBody `json:"capabilities,omitempty"`
}

// AgentServiceRequirementBody is a service requirement of an Admin API agent request.
type AgentServiceRequirementBody struct {
	ServiceID       string   `json:"service_id"`
	RequirementType string   `json:"requirement_type"`
	RequiredScopes  []string `json:"required_scopes,omitempty"`
}

// AgentBody is an Admin API agent POST or PUT body. ConsentGranularity is omitted when empty,
// so the broker derives it.
type AgentBody struct {
	ClientID            string                        `json:"client_id,omitempty"`
	ConsentGranularity  string                        `json:"consent_granularity,omitempty"`
	DisplayName         string                        `json:"display_name"`
	Description         string                        `json:"description"`
	PermissionSets      []AgentPermissionSetBody      `json:"permission_sets"`
	ServiceRequirements []AgentServiceRequirementBody `json:"service_requirements,omitempty"`
	RedirectURIs        []string                      `json:"redirect_uris,omitempty"`
}

// WorkspaceAssistantBody returns the Journey 1 Workspace Assistant with the given set entries
// and an optional Google requirement whose ceiling is every Google scope.
func WorkspaceAssistantBody(googleServiceID string, entries ...AgentPermissionSetBody) AgentBody {
	return AgentBody{
		ClientID:       "workspace-assistant-" + id.NewAgentID().String()[:8],
		DisplayName:    "Workspace Assistant",
		Description:    "Plans your week across calendar and files",
		PermissionSets: entries,
		ServiceRequirements: []AgentServiceRequirementBody{
			{ServiceID: googleServiceID, RequirementType: "optional", RequiredScopes: GoogleScopes},
		},
	}
}

// CapabilityResponseBody is one capability of an Admin API 4.0.0 capability-group response.
type CapabilityResponseBody struct {
	ID            string                       `json:"id"`
	CanonicalID   string                       `json:"canonical_id"`
	Name          string                       `json:"name"`
	Description   string                       `json:"description"`
	ReadOnly      bool                         `json:"read_only"`
	ServiceScopes []CapabilityServiceScopeBody `json:"service_scopes"`
	Metadata      *MetadataBody                `json:"metadata,omitempty"`
}

// CapabilityGroupResponseBody is an Admin API 4.0.0 capability-group response.
type CapabilityGroupResponseBody struct {
	ID           string                   `json:"id"`
	CanonicalID  *string                  `json:"canonical_id"`
	Name         string                   `json:"name"`
	Description  string                   `json:"description"`
	Capabilities []CapabilityResponseBody `json:"capabilities"`
	Metadata     *MetadataBody            `json:"metadata,omitempty"`
	CreatedAt    string                   `json:"created_at"`
	UpdatedAt    string                   `json:"updated_at"`
}

// CapabilityID returns the UUID of the group's capability with canonicalID, or empty.
func (g CapabilityGroupResponseBody) CapabilityID(canonicalID string) string {
	for _, capability := range g.Capabilities {
		if capability.CanonicalID == canonicalID {
			return capability.ID
		}
	}
	return ""
}

// AsRequest returns the group as a PUT body that keeps every capability's identity and metadata.
func (g CapabilityGroupResponseBody) AsRequest() CapabilityGroupBody {
	body := CapabilityGroupBody{Name: g.Name, Description: g.Description, Capabilities: make([]CapabilityBody, len(g.Capabilities)), Metadata: g.Metadata}
	if g.CanonicalID != nil {
		body.CanonicalID = *g.CanonicalID
	}
	for i, capability := range g.Capabilities {
		body.Capabilities[i] = CapabilityBody{
			ID:            ptr.To(capability.ID),
			CanonicalID:   capability.CanonicalID,
			Name:          capability.Name,
			Description:   capability.Description,
			ReadOnly:      ptr.To(capability.ReadOnly),
			ServiceScopes: append([]CapabilityServiceScopeBody(nil), capability.ServiceScopes...),
			Metadata:      capability.Metadata,
		}
	}
	return body
}

// PermissionSetCapabilityBody is one capability entry of an Admin API 4.0.0 permission-set
// response.
type PermissionSetCapabilityBody struct {
	CapabilityID    string `json:"capability_id"`
	CanonicalID     string `json:"canonical_id"`
	RequirementType string `json:"requirement_type"`
}

// PermissionSetResponseBody is an Admin API 4.0.0 permission-set response.
type PermissionSetResponseBody struct {
	ID           string                        `json:"id"`
	CanonicalID  *string                       `json:"canonical_id"`
	Name         string                        `json:"name"`
	Description  string                        `json:"description"`
	Capabilities []PermissionSetCapabilityBody `json:"capabilities"`
}

// Cast of specs/20261127-103502-consent-capability-narrowing/spec.md § Concrete Example Journeys:
// the Workspace Assistant's eight Google capabilities in three groups, Manage spaces and Join
// meetings for User Story 5, and the Ops Copilot's GitHub, PagerDuty and Slack sets.
const (
	GoogleDriveFileScope        = "https://www.googleapis.com/auth/drive.file"
	GoogleChatReadonlyScope     = "https://www.googleapis.com/auth/chat.messages.readonly"
	GoogleChatCreateScope       = "https://www.googleapis.com/auth/chat.messages.create"
	GoogleChatSpacesScope       = "https://www.googleapis.com/auth/chat.spaces"
	CapabilityGoogleCalendarDel = "google-calendar-delete"
	CapabilityGoogleDriveEdit   = "google-drive-edit"
	CapabilityGoogleChatRead    = "google-chat-read"
	CapabilityGoogleChatSend    = "google-chat-send"
	CapabilityGoogleChatSpaces  = "google-chat-spaces"
	CapabilityZoomMeetingsJoin  = "zoom-meetings-join"

	CapabilityGitHubRepoRead       = "github-repo-read"
	CapabilityGitHubRepoWrite      = "github-repo-write"
	CapabilityPagerDutyView        = "pagerduty-incidents-view"
	CapabilityPagerDutyAcknowledge = "pagerduty-incidents-ack"
	CapabilitySlackChannelsPost    = "slack-channels-post"

	ZoomMeetingReadScope = "meeting:read"
	GitHubRepoScope      = "repo"
	GitHubReadScope      = "repo:read"
	PagerDutyReadScope   = "incidents.read"
	PagerDutyWriteScope  = "incidents.write"
	SlackChatWriteScope  = "chat:write"
	PagerDutyMCPResource = "https://mcp.example.com/pagerduty"
	ZoomMCPResource      = "https://mcp.example.com/zoom"
)

// WorkspaceGoogleScopes lists every Google scope of the Workspace Assistant cast, including
// chat.spaces for Manage spaces.
var WorkspaceGoogleScopes = []string{
	GoogleCalendarReadonlyScope, GoogleCalendarEventsScope, GoogleDriveReadonlyScope, GoogleDriveFileScope, GoogleDriveScope,
	GoogleChatReadonlyScope, GoogleChatCreateScope, GoogleChatSpacesScope,
}

// WorkspaceCalendarGroupBody returns the Calendar group of the Workspace Assistant cast.
func WorkspaceCalendarGroupBody(googleServiceID string) CapabilityGroupBody {
	group := CalendarGroupBody(googleServiceID)
	group.Capabilities = append(group.Capabilities, NewCapabilityBody(CapabilityGoogleCalendarDel, "Delete events", "Remove events from your calendars", false,
		googleServiceID, GoogleCalendarEventsScope))
	return group
}

// WorkspaceDriveGroupBody returns the Drive group of the Workspace Assistant cast.
func WorkspaceDriveGroupBody(googleServiceID string) CapabilityGroupBody {
	return CapabilityGroupBody{
		CanonicalID: "google-drive",
		Name:        "Drive",
		Description: "Your Google Drive files",
		Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilityGoogleDriveView, "View and download files", "Open and download your files", true, googleServiceID, GoogleDriveReadonlyScope),
			NewCapabilityBody(CapabilityGoogleDriveEdit, "Create and edit files", "Add files and change the files it created", false, googleServiceID, GoogleDriveFileScope),
			NewCapabilityBody(CapabilityGoogleDriveShare, "Share files", "Change who can access your files", false, googleServiceID, GoogleDriveScope),
		},
	}
}

// WorkspaceChatGroupBody returns the Chat group of the Workspace Assistant cast.
func WorkspaceChatGroupBody(googleServiceID string) CapabilityGroupBody {
	return CapabilityGroupBody{
		CanonicalID: "google-chat",
		Name:        "Chat",
		Description: "Your Google Chat messages",
		Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilityGoogleChatRead, "Read messages", "Read your chat messages", true, googleServiceID, GoogleChatReadonlyScope),
			NewCapabilityBody(CapabilityGoogleChatSend, "Send messages", "Send messages for you", false, googleServiceID, GoogleChatCreateScope),
		},
	}
}

// ManageSpacesCapabilityBody returns Manage spaces, added to the Chat group in User Story 5.
func ManageSpacesCapabilityBody(googleServiceID string) CapabilityBody {
	return NewCapabilityBody(CapabilityGoogleChatSpaces, "Manage spaces", "Create and change chat spaces", false, googleServiceID, GoogleChatSpacesScope)
}

// MeetingsGroupBody returns the Meetings group with Join meetings on Zoom (US5.4).
func MeetingsGroupBody(zoomServiceID string) CapabilityGroupBody {
	return CapabilityGroupBody{
		CanonicalID:  "zoom-meetings",
		Name:         "Meetings",
		Description:  "Your Zoom meetings",
		Capabilities: []CapabilityBody{NewCapabilityBody(CapabilityZoomMeetingsJoin, "Join meetings", "Join meetings for you", false, zoomServiceID, ZoomMeetingReadScope)},
	}
}

// WorkspaceCanonicalIDs lists the Workspace Assistant's eight capabilities in set order.
var WorkspaceCanonicalIDs = []string{
	CapabilityGoogleCalendarView, CapabilityGoogleCalendarEdit, CapabilityGoogleCalendarDel,
	CapabilityGoogleDriveView, CapabilityGoogleDriveEdit, CapabilityGoogleDriveShare,
	CapabilityGoogleChatRead, CapabilityGoogleChatSend,
}

// GoogleWorkspaceSetBody returns the Google Workspace set with the eight capabilities optional.
func GoogleWorkspaceSetBody() PermissionSetBody {
	body := PermissionSetBody{CanonicalID: "google-workspace", Name: "Google Workspace", Description: "Calendar, Drive and Chat"}
	for _, canonicalID := range WorkspaceCanonicalIDs {
		body.Capabilities = append(body.Capabilities, Optional(canonicalID))
	}
	return body
}

// WorkspaceAssistantEntry returns the Workspace Assistant's mandatory Google Workspace entry: all
// eight capabilities, with View events tightened to mandatory.
func WorkspaceAssistantEntry(setID string) AgentPermissionSetBody {
	entry := AgentPermissionSetBody{PermissionSetID: setID, RequirementType: "mandatory"}
	for _, canonicalID := range WorkspaceCanonicalIDs {
		if canonicalID == CapabilityGoogleCalendarView {
			entry.Capabilities = append(entry.Capabilities, Mandatory(canonicalID))
			continue
		}
		entry.Capabilities = append(entry.Capabilities, Optional(canonicalID))
	}
	return entry
}

// ZoomService returns the Zoom service with a fresh ID, scope meeting:read and the Zoom MCP
// protected resource.
func ZoomService(providerURL string) *model.ThirdpartyOAuth2ProviderEntity {
	return scopedService("zoom", "Zoom", providerURL, ZoomMCPResource, ZoomMeetingReadScope)
}

// OpsGitHubService returns the Ops Copilot's GitHub service.
func OpsGitHubService(providerURL string) *model.ThirdpartyOAuth2ProviderEntity {
	return scopedService("github-production", "GitHub Production", providerURL, "https://mcp.example.com/github", GitHubReadScope, GitHubRepoScope)
}

// PagerDutyService returns the Ops Copilot's PagerDuty service.
func PagerDutyService(providerURL string) *model.ThirdpartyOAuth2ProviderEntity {
	return scopedService("pagerduty", "PagerDuty", providerURL, PagerDutyMCPResource, PagerDutyReadScope, PagerDutyWriteScope)
}

// OpsGroupBodies returns the Ops Copilot's groups: GitHub repositories, incidents and Slack.
func OpsGroupBodies(githubID, pagerDutyID, slackID string) []CapabilityGroupBody {
	return []CapabilityGroupBody{
		{CanonicalID: "github-repositories", Name: "Repositories", Description: "Your GitHub repositories", Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilityGitHubRepoRead, "Read repositories", "Read code and issues", true, githubID, GitHubReadScope),
			NewCapabilityBody(CapabilityGitHubRepoWrite, "Write repositories", "Push code and edit issues", false, githubID, GitHubRepoScope),
		}},
		{CanonicalID: "pagerduty-incidents", Name: "Incidents", Description: "Your PagerDuty incidents", Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilityPagerDutyView, "View incidents", "See incidents and their timelines", true, pagerDutyID, PagerDutyReadScope),
			NewCapabilityBody(CapabilityPagerDutyAcknowledge, "Acknowledge incidents", "Acknowledge incidents for you", false, pagerDutyID, PagerDutyWriteScope),
		}},
		{CanonicalID: "slack-notifications", Name: "Notifications", Description: "Slack channel updates", Capabilities: []CapabilityBody{
			NewCapabilityBody(CapabilitySlackChannelsPost, "Post updates", "Post incident updates to channels", false, slackID, SlackChatWriteScope),
		}},
	}
}

// OpsSetBodies returns GitHub Repositories, Incident Timeline (View incidents only, so US5.5 can
// add Acknowledge incidents) and Slack Notifications with its mandatory write capability.
func OpsSetBodies() []PermissionSetBody {
	return []PermissionSetBody{
		{CanonicalID: "github-repositories", Name: "GitHub Repositories", Description: "Code and issues",
			Capabilities: []CapabilityEntryBody{Optional(CapabilityGitHubRepoRead), Optional(CapabilityGitHubRepoWrite)}},
		{CanonicalID: "incident-timeline", Name: "Incident Timeline", Description: "Incidents",
			Capabilities: []CapabilityEntryBody{Optional(CapabilityPagerDutyView)}},
		{CanonicalID: "slack-notifications", Name: "Slack Notifications", Description: "Channel updates",
			Capabilities: []CapabilityEntryBody{Mandatory(CapabilitySlackChannelsPost)}},
	}
}
