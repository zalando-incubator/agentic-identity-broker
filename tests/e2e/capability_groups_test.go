package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// capabilityEnv runs the production broker on fresh in-memory storage with the Journey 1 Google
// service and a Slack service, and sends Admin API 4.0.0 and end-user requests. The end-user
// public URL is the listening origin, so a gateway can verify the delegation PDP identifier.
type capabilityEnv struct {
	store    *storageadapter.Adapter
	admin    *bootstrap.TestServer
	enduser  *bootstrap.TestServer
	upstream *helpers.MockUpstreamOAuth2Server
	google   *model.ThirdpartyOAuth2ProviderEntity
	slack    *model.ThirdpartyOAuth2ProviderEntity
	operator string
	user     id.Principal
}

// capabilityResponse is a read and closed HTTP response.
type capabilityResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

func newCapabilityEnv() *capabilityEnv {
	return newCapabilityEnvWithLogger(bootstrap.TestLogger(slog.LevelWarn))
}

// newCapabilityEnvWithLogger builds the environment with the given broker logger, so a scenario
// can read audit records.
func newCapabilityEnvWithLogger(logger *slog.Logger) *capabilityEnv {
	return newCapabilityEnvFor(logger, fixtures.OAuth2ConfigWithTokenExchange)
}

// newHybridCapabilityEnv builds the environment with the broker's own authorization server
// beside the upstream proxy, so a local agent can run the authorization code flow.
func newHybridCapabilityEnv() *capabilityEnv {
	return newCapabilityEnvFor(bootstrap.TestLogger(slog.LevelWarn), func(upstreamURL string) *ports.Config {
		config := fixtures.HybridConfig(upstreamURL)
		config.TokenExchange = fixtures.OAuth2ConfigWithTokenExchange(upstreamURL).TokenExchange
		return config
	})
}

func newCapabilityEnvFor(logger *slog.Logger, configFor func(upstreamURL string) *ports.Config) *capabilityEnv {
	e := &capabilityEnv{operator: fixtures.AdminPrincipal().String(), user: id.Principal("alice@example.com")}
	e.upstream = helpers.NewMockUpstreamOAuth2Server().WithSuccessfulTokenResponse()
	DeferCleanup(e.upstream.Close)
	factory := bootstrap.NewStorageFactory(logger)
	var err error
	e.store, err = factory.NewTestStorage()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { Expect(factory.CloseStorage(e.store)).To(Succeed()) })
	config := configFor(e.upstream.URL())
	builder, err := bootstrap.NewTestServerBuilder(config, e.store, bootstrap.NewServerFactory(config, logger), logger)
	Expect(err).NotTo(HaveOccurred())
	e.enduser, err = builder.Build()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(e.enduser.Close)
	e.admin, err = bootstrap.NewAdminTestServer(e.enduser.App(), logger)
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(e.admin.Close)
	e.google = fixtures.GoogleWorkspaceService(e.upstream.URL())
	e.slack = fixtures.SlackService(e.upstream.URL())
	for _, service := range []*model.ThirdpartyOAuth2ProviderEntity{e.google, e.slack} {
		Expect(e.store.Services().Create(context.Background(), service)).To(Succeed())
	}
	return e
}

// adminRequest sends an Admin API request as the operator. A nil body sends no body.
func (e *capabilityEnv) adminRequest(method, path string, body any) capabilityResponse {
	return capabilityDo(e.admin, method, path, e.operator, body)
}

// userRequest sends an end-user API request as Alice.
func (e *capabilityEnv) userRequest(method, path string, body any) capabilityResponse {
	return capabilityDo(e.enduser, method, path, e.user.String(), body)
}

func capabilityDo(server *bootstrap.TestServer, method, path, principal string, body any) capabilityResponse {
	var reader io.Reader
	headers := map[string]string{}
	if body != nil {
		raw, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		reader = bytes.NewReader(raw)
		headers["Content-Type"] = "application/json"
	}
	resp, err := server.DirectRequest(method, path, principal, headers, reader)
	Expect(err).NotTo(HaveOccurred())
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	Expect(err).NotTo(HaveOccurred())
	return capabilityResponse{Status: resp.StatusCode, Header: resp.Header, Body: raw}
}

// capabilityDecode decodes a response body, unwrapping a {"data": ...} envelope.
func capabilityDecode[T any](resp capabilityResponse) T {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	raw := resp.Body
	if json.Unmarshal(raw, &envelope) == nil && len(envelope.Data) > 0 && envelope.Data[0] == '{' {
		raw = envelope.Data
	}
	var value T
	Expect(json.Unmarshal(raw, &value)).To(Succeed(), string(resp.Body))
	return value
}

func (e *capabilityEnv) createGroup(body fixtures.CapabilityGroupBody) fixtures.CapabilityGroupResponseBody {
	resp := e.adminRequest(http.MethodPost, "/api/capability-groups", body)
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
	return capabilityDecode[fixtures.CapabilityGroupResponseBody](resp)
}

func (e *capabilityEnv) group(reference string) fixtures.CapabilityGroupResponseBody {
	resp := e.adminRequest(http.MethodGet, "/api/capability-groups/"+reference, nil)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	return capabilityDecode[fixtures.CapabilityGroupResponseBody](resp)
}

func (e *capabilityEnv) groups() []fixtures.CapabilityGroupResponseBody {
	resp := e.adminRequest(http.MethodGet, "/api/capability-groups", nil)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	return capabilityDecode[struct {
		Items []fixtures.CapabilityGroupResponseBody `json:"items"`
	}](resp).Items
}

func (e *capabilityEnv) createSet(body fixtures.PermissionSetBody) fixtures.PermissionSetResponseBody {
	resp := e.adminRequest(http.MethodPost, "/api/permission-sets", body)
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
	return capabilityDecode[fixtures.PermissionSetResponseBody](resp)
}

func (e *capabilityEnv) set(reference string) fixtures.PermissionSetResponseBody {
	resp := e.adminRequest(http.MethodGet, "/api/permission-sets/"+reference, nil)
	Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
	return capabilityDecode[fixtures.PermissionSetResponseBody](resp)
}

// createAgent creates the agent and returns its UUID.
func (e *capabilityEnv) createAgent(body fixtures.AgentBody) id.AgentID {
	resp := e.adminRequest(http.MethodPost, "/api/agents", body)
	Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
	return id.MustParseAgentID(capabilityDecode[struct {
		ID string `json:"id"`
	}](resp).ID)
}

// seedSession stores a usable session of the user for service with scopes.
func (e *capabilityEnv) seedSession(service *model.ThirdpartyOAuth2ProviderEntity, scopes ...string) {
	session := fixtures.SessionForServiceWithScopes(e.user.String(), service.ID, scopes)
	Expect(e.store.UserSessions().Create(context.Background(), session)).To(Succeed())
}

// consent sends today's end-user grant request: included services per permission set.
func (e *capabilityEnv) consent(agentID id.AgentID, included map[string][]string) capabilityResponse {
	return e.userRequest(http.MethodPost, "/api/consent/agents/"+agentID.String()+"/grants",
		map[string]any{"granted_permission_sets": included})
}

// storedGrant returns the user's stored grant for the agent, or nil when there is none.
func (e *capabilityEnv) storedGrant(agentID id.AgentID) *storage.UserGrant {
	grant, err := e.store.UserGrantQueries().FindByPrincipalAndAgent(context.Background(), e.user, agentID)
	if err != nil {
		return nil
	}
	return grant
}

// tasksGroup returns a valid single-capability group that a validation case then breaks.
func tasksGroup(serviceID string, mutate func(*fixtures.CapabilityBody)) fixtures.CapabilityGroupBody {
	capability := fixtures.NewCapabilityBody("google-tasks-view", "View tasks", "See your task lists", true,
		serviceID, fixtures.GoogleCalendarReadonlyScope)
	mutate(&capability)
	return fixtures.CapabilityGroupBody{
		CanonicalID:  "google-tasks",
		Name:         "Tasks",
		Description:  "Your Google task lists",
		Capabilities: []fixtures.CapabilityBody{capability},
	}
}

var _ = Describe("Capability Groups", func() {
	var env *capabilityEnv

	BeforeEach(func() {
		env = newCapabilityEnv()
	})

	Context("when the operator creates the Journey 1 Calendar group", func() {
		// Spec: US1.1 — specs/20261127-140720-capability-model/spec.md (User Story 1, Scenario US1.1)
		It("creates a capability group and returns its capabilities, canonical IDs, flags and service scopes", func() {
			googleID := env.google.ID.String()
			resp := env.adminRequest(http.MethodPost, "/api/capability-groups", fixtures.CalendarGroupBody(googleID))
			Expect(resp.Status).To(Equal(http.StatusCreated), string(resp.Body))
			created := capabilityDecode[fixtures.CapabilityGroupResponseBody](resp)
			Expect(resp.Header.Get("Location")).To(Equal("/api/capability-groups/" + created.ID))
			Expect(created.CanonicalID).To(Equal(ptr.To("google-calendar")))
			Expect(created.Name).To(Equal("Calendar"))
			Expect(created.Description).To(Equal("Your Google calendars and events"))

			withoutIDs := make([]fixtures.CapabilityResponseBody, len(created.Capabilities))
			for i, capability := range created.Capabilities {
				_, err := uuid.Parse(capability.ID)
				Expect(err).NotTo(HaveOccurred(), "every capability gets a UUID")
				withoutIDs[i] = capability
				withoutIDs[i].ID = ""
			}
			Expect(withoutIDs).To(Equal([]fixtures.CapabilityResponseBody{
				{CanonicalID: fixtures.CapabilityGoogleCalendarView, Name: "View events", Description: "See your calendars and events", ReadOnly: true,
					ServiceScopes: []fixtures.CapabilityServiceScopeBody{{ServiceID: googleID, Scopes: []string{fixtures.GoogleCalendarReadonlyScope}}}},
				{CanonicalID: fixtures.CapabilityGoogleCalendarEdit, Name: "Create and edit events", Description: "Add events and change existing ones", ReadOnly: false,
					ServiceScopes: []fixtures.CapabilityServiceScopeBody{{ServiceID: googleID, Scopes: []string{fixtures.GoogleCalendarEventsScope}}}},
			}))

			By("reading the group by UUID and by canonical ID")
			Expect(env.group(created.ID)).To(Equal(created))
			Expect(env.group("google-calendar")).To(Equal(created))

			By("listing the group")
			Expect(env.groups()).To(Equal([]fixtures.CapabilityGroupResponseBody{created}))
		})
	})

	Context("when a capability request is invalid", func() {
		var before []fixtures.CapabilityGroupResponseBody

		BeforeEach(func() {
			googleID, slackID := env.google.ID.String(), env.slack.ID.String()
			env.createGroup(fixtures.CalendarGroupBody(googleID))
			env.createGroup(fixtures.CapabilityGroupBody{
				CanonicalID: "team-chat", Name: "Team chat", Description: "Post calendar updates to channels",
				Capabilities: []fixtures.CapabilityBody{{
					CanonicalID: "post-to-channel", Name: "Post to channel", Description: "Post events to a channel", ReadOnly: ptr.To(false),
					ServiceScopes: []fixtures.CapabilityServiceScopeBody{
						{ServiceID: googleID, Scopes: []string{fixtures.GoogleCalendarReadonlyScope}},
						{ServiceID: slackID, Scopes: []string{"chat:write"}},
					},
				}},
			})
			before = env.groups()
			Expect(before).To(HaveLen(2))
		})

		// Spec: US1.2 — specs/20261127-140720-capability-model/spec.md (User Story 1, Scenario US1.2)
		It("rejects invalid capabilities with 400 and stores nothing", func() {
			googleID, slackID := env.google.ID.String(), env.slack.ID.String()
			calendar := env.group("google-calendar")
			chat := env.group("team-chat")
			addService := calendar.AsRequest()
			addService.Capabilities[0].ServiceScopes = append(addService.Capabilities[0].ServiceScopes,
				fixtures.CapabilityServiceScopeBody{ServiceID: slackID, Scopes: []string{"chat:write"}})
			removeService := chat.AsRequest()
			removeService.Capabilities[0].ServiceScopes = removeService.Capabilities[0].ServiceScopes[:1]
			renamed := calendar.AsRequest()
			renamed.Capabilities[0].CanonicalID += "-renamed"

			for _, invalid := range []struct {
				name, method, path string
				body               any
			}{
				{"a capability without a canonical ID", http.MethodPost, "/api/capability-groups",
					tasksGroup(googleID, func(c *fixtures.CapabilityBody) { c.CanonicalID = "" })},
				{"a canonical ID that another capability uses", http.MethodPost, "/api/capability-groups",
					tasksGroup(googleID, func(c *fixtures.CapabilityBody) { c.CanonicalID = fixtures.CapabilityGoogleCalendarView })},
				{"a UUID-shaped canonical ID", http.MethodPost, "/api/capability-groups",
					tasksGroup(googleID, func(c *fixtures.CapabilityBody) { c.CanonicalID = "9a7e0000-0000-4000-8000-000000000001" })},
				{"a non-URL-safe canonical ID", http.MethodPost, "/api/capability-groups",
					tasksGroup(googleID, func(c *fixtures.CapabilityBody) { c.CanonicalID = "google tasks/view" })},
				{"a capability without service scopes", http.MethodPost, "/api/capability-groups",
					tasksGroup(googleID, func(c *fixtures.CapabilityBody) { c.ServiceScopes = nil })},
				{"a capability without read_only", http.MethodPost, "/api/capability-groups",
					tasksGroup(googleID, func(c *fixtures.CapabilityBody) { c.ReadOnly = nil })},
				{"a group PUT that adds a service to an existing capability", http.MethodPut, "/api/capability-groups/" + calendar.ID, addService},
				{"a group PUT that removes a service from an existing capability", http.MethodPut, "/api/capability-groups/" + chat.ID, removeService},
				{"a group PUT that renames an existing capability", http.MethodPut, "/api/capability-groups/" + calendar.ID, renamed},
			} {
				By("submitting " + invalid.name)
				resp := env.adminRequest(invalid.method, invalid.path, invalid.body)
				Expect(resp.Status).To(Equal(http.StatusBadRequest), "%s: %s", invalid.name, resp.Body)
			}

			By("listing groups: nothing was stored or changed")
			Expect(env.groups()).To(Equal(before))
		})
	})

	Context("when a permission set or an active grant references a capability", func() {
		var (
			calendar, drive fixtures.CapabilityGroupResponseBody
			grant           *storage.UserGrant
		)

		BeforeEach(func() {
			ctx := context.Background()
			googleID := env.google.ID.String()
			calendar = env.createGroup(fixtures.CalendarGroupBody(googleID))
			drive = env.createGroup(fixtures.DriveGroupBody(googleID))
			env.createSet(fixtures.CalendarSetBody())
			reader := env.createSet(fixtures.DriveReaderSetBody())
			agentID := env.createAgent(fixtures.AgentBody{
				ClientID: "drive-reader-agent", DisplayName: "Drive reader", Description: "Reads Drive files",
				PermissionSets: []fixtures.AgentPermissionSetBody{{PermissionSetID: reader.ID, RequirementType: "optional"}},
			})
			validUntil := time.Now().Add(time.Hour)
			grant = &storage.UserGrant{
				PrincipalKind: id.PrincipalKindHuman,
				ID:            id.NewGrantID(), Principal: env.user, AgentID: agentID, ValidUntil: &validUntil,
				GrantedPermissionSets: []storage.GrantedPermissionSetEntry{{
					PermissionSetID:      id.MustParsePermissionSetID(reader.ID),
					GrantedCapabilityIDs: []id.CapabilityID{id.MustParseCapabilityID(drive.CapabilityID(fixtures.CapabilityGoogleDriveView))},
				}},
				CreatedAt: time.Now(), UpdatedAt: time.Now(),
			}
			Expect(env.store.UserGrants().Create(ctx, grant)).To(Succeed())

			By("leaving the grant as the only reference to google-drive-view")
			moved := fixtures.DriveReaderSetBody()
			moved.Capabilities = []fixtures.CapabilityEntryBody{fixtures.Optional(fixtures.CapabilityGoogleCalendarEdit)}
			resp := env.adminRequest(http.MethodPut, "/api/permission-sets/"+reader.ID, moved)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
		})

		// Spec: US1.5 — specs/20261127-140720-capability-model/spec.md (User Story 1, Scenario US1.5)
		It("refuses with 409 to delete a capability or group that a set or active grant references", func() {
			omit := func(group fixtures.CapabilityGroupResponseBody, canonicalID string) fixtures.CapabilityGroupBody {
				body := group.AsRequest()
				kept := body.Capabilities[:0]
				for _, capability := range body.Capabilities {
					if capability.CanonicalID != canonicalID {
						kept = append(kept, capability)
					}
				}
				body.Capabilities = kept
				return body
			}

			By("a permission set includes the Calendar capabilities")
			Expect(env.adminRequest(http.MethodDelete, "/api/capability-groups/"+calendar.ID, nil).Status).To(Equal(http.StatusConflict))
			Expect(env.adminRequest(http.MethodPut, "/api/capability-groups/"+calendar.ID,
				omit(calendar, fixtures.CapabilityGoogleCalendarView)).Status).To(Equal(http.StatusConflict))
			Expect(env.group(calendar.ID)).To(Equal(calendar))

			By("only an active grant references google-drive-view")
			Expect(env.adminRequest(http.MethodDelete, "/api/capability-groups/"+drive.ID, nil).Status).To(Equal(http.StatusConflict))
			Expect(env.adminRequest(http.MethodPut, "/api/capability-groups/"+drive.ID,
				omit(drive, fixtures.CapabilityGoogleDriveView)).Status).To(Equal(http.StatusConflict))
			Expect(env.group(drive.ID)).To(Equal(drive))

			By("the grant has expired")
			Expect(bootstrap.SetGrantValidUntil(context.Background(), env.store, grant.ID, time.Now().Add(-time.Hour))).To(Succeed())
			Expect(env.adminRequest(http.MethodDelete, "/api/capability-groups/"+drive.ID, nil).Status).To(Equal(http.StatusNoContent))
			Expect(env.adminRequest(http.MethodGet, "/api/capability-groups/"+drive.ID, nil).Status).To(Equal(http.StatusNotFound))
		})
	})
})
