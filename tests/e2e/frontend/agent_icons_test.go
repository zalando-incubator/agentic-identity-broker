package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/pages"
	"github.com/mxschmitt/playwright-go"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	agentIconSquare  = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><metadata id="agent-icon-artwork">Original square Δ #1</metadata><rect x="8" y="8" width="48" height="48" rx="8" fill="#287c65"/></svg>`
	agentIconCircle  = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64"><metadata id="agent-icon-artwork">Original circle &amp; blue</metadata><circle cx="32" cy="32" r="24" fill="#426ba8"/></svg>`
	agentIconDiamond = `<svg xmlns="http://www.w3.org/2000/svg" width="6400" height="3200" viewBox="0 0 64 64"><metadata id="agent-icon-artwork">Replacement diamond</metadata><path d="M32 4L60 32 32 60 4 32Z" fill="#a25b27"/></svg>`
)

type agentIconBrowserAgent struct {
	ID         string
	Name       string
	Definition map[string]any
	Approval   *storage.ToolApproval
}

type agentIconBrowserJourney struct {
	ctx             context.Context
	admin           *bootstrap.TestServer
	consent         *pages.ConsentPage
	approval        *pages.ApprovalPage
	list            *pages.ToolAuthorizationsPage
	icons           *pages.AgentIconsPage
	agents          []agentIconBrowserAgent
	resources       *httptest.Server
	requests        atomic.Int64
	browserRequests atomic.Int64
	executions      atomic.Int64
	navigations     atomic.Int64
	cimdToken       string
	logoRequests    atomic.Int64
}

func (j *agentIconBrowserJourney) adminJSON(method, path string, body map[string]any, status int) map[string]any {
	GinkgoHelper()
	var input io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		input = bytes.NewReader(encoded)
	}
	response, err := j.admin.DirectRequest(method, path, fixtures.AdminPrincipal().String(), map[string]string{"Content-Type": "application/json"}, input)
	Expect(err).NotTo(HaveOccurred())
	defer func() { Expect(response.Body.Close()).To(Succeed()) }()
	data, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(response.StatusCode).To(Equal(status), "%s %s: %s", method, path, data)
	var result map[string]any
	Expect(json.Unmarshal(data, &result)).To(Succeed())
	return result
}

func agentIconDefinition(agent *storage.Agent) map[string]any {
	body := map[string]any{
		"display_name": agent.DisplayName, "description": agent.Description,
		"external_id":          "urn:agent-icons:" + agent.ID.String(),
		"permission_sets":      []map[string]any{{"permission_set_id": fixtures.PlaceholderPermissionSetID.String(), "requirement_type": "mandatory"}},
		"service_requirements": []map[string]any{{"service_id": fixtures.PlaceholderServiceID.String(), "requirement_type": "mandatory", "required_scopes": []string{"read"}}},
		"redirect_uris":        agent.RedirectURIs,
	}
	if agent.ClientID != nil {
		body["client_id"] = agent.ClientID.String()
	}
	return body
}

func (j *agentIconBrowserJourney) attach(agentID, name string, definition map[string]any) {
	GinkgoHelper()
	grant := fixtures.IndefiniteGrant(fixtures.DefaultPrincipal().String(), id.MustParseAgentID(agentID), fixtures.PlaceholderServiceID, []string{"read"})
	grant.GrantedPermissionSets = []storage.GrantedPermissionSetEntry{fixtures.GrantEntry(fixtures.PlaceholderPermissionSetID, fixtures.PlaceholderServiceID)}
	Expect(GetTestStorage().UserGrants().Create(j.ctx, grant)).To(Succeed())
	approval := newPendingApproval(id.Principal(fixtures.DefaultPrincipal().String()), id.MustParseAgentID(agentID), "read_file_"+fmt.Sprint(len(j.agents)), time.Now().Add(time.Hour))
	_, err := GetTestStorage().ToolApprovals().Create(j.ctx, approval)
	Expect(err).NotTo(HaveOccurred())
	j.agents = append(j.agents, agentIconBrowserAgent{ID: agentID, Name: name, Definition: definition, Approval: approval})
}

func (j *agentIconBrowserJourney) write(index int, source any, reconcile bool) map[string]any {
	GinkgoHelper()
	agent := j.agents[index]
	body := make(map[string]any, len(agent.Definition)+1)
	for key, value := range agent.Definition {
		body[key] = value
	}
	body["icon_svg"] = source
	path := "/api/agents/" + agent.ID
	if reconcile {
		path = "/api/agents?external_id=" + url.QueryEscape(body["external_id"].(string))
	}
	result := j.adminJSON(http.MethodPut, path, body, http.StatusOK)
	Expect(result).To(HaveKeyWithValue("id", agent.ID))
	return result
}

func expectAgentIconMember(entry map[string]any, field, source string) {
	GinkgoHelper()
	if source == "" {
		Expect(entry).NotTo(HaveKey(field))
	} else {
		Expect(entry).To(HaveKeyWithValue(field, source))
	}
}

func (j *agentIconBrowserJourney) expectAdmin(index int, source string) {
	GinkgoHelper()
	entry := j.adminJSON(http.MethodGet, "/api/agents/"+j.agents[index].ID, nil, http.StatusOK)
	expectAgentIconMember(entry, "icon_svg", source)
	Expect(entry).To(HaveKeyWithValue("display_name", j.agents[index].Name))
}

// Full document navigation intentionally gets current server data without altering SPA cache policy.
func (j *agentIconBrowserJourney) fresh(surface pages.AgentIconSurface, index int, source string, action func() error) {
	GinkgoHelper()
	agent := j.agents[index]
	path := "/api/consent/agents"
	if surface == pages.AgentIconDetail {
		path += "/" + agent.ID
	}
	if surface == pages.AgentIconApproval {
		path = "/api/approvals/" + agent.Approval.ID.String()
	}
	response, err := GetTestPage().ExpectResponse(func(response playwright.Response) bool {
		target, parseErr := url.Parse(response.URL())
		return parseErr == nil && target.Path == path && response.Request().Method() == http.MethodGet
	}, action)
	Expect(err).NotTo(HaveOccurred(), "fresh GET %s must reach the production broker", path)
	Expect(response.Status()).To(Equal(http.StatusOK))
	var envelope map[string]any
	Expect(response.JSON(&envelope)).To(Succeed())
	var entry map[string]any
	field := "iconSvg"
	switch surface {
	case pages.AgentIconOverview:
		entries, ok := envelope["data"].([]any)
		Expect(ok).To(BeTrue())
		for _, candidate := range entries {
			item, ok := candidate.(map[string]any)
			Expect(ok).To(BeTrue())
			if item["agentId"] == agent.ID {
				entry = item
			}
		}
	case pages.AgentIconDetail:
		data, ok := envelope["data"].(map[string]any)
		Expect(ok).To(BeTrue())
		entry, ok = data["agent"].(map[string]any)
		Expect(ok).To(BeTrue())
		field = "icon_svg"
	case pages.AgentIconApproval:
		var ok bool
		entry, ok = envelope["data"].(map[string]any)
		Expect(ok).To(BeTrue())
		field = "agent_icon_svg"
		Expect(entry).To(HaveKeyWithValue("status", "pending"))
		Expect(entry).To(HaveKeyWithValue("agent_id", agent.ID))
		Expect(entry).To(HaveKeyWithValue("arguments", agent.Approval.Arguments))
	}
	Expect(entry).NotTo(BeNil())
	expectAgentIconMember(entry, field, source)
}

func (j *agentIconBrowserJourney) open(surface pages.AgentIconSurface, index int, source string) {
	GinkgoHelper()
	j.fresh(surface, index, source, func() error {
		switch surface {
		case pages.AgentIconOverview:
			return j.consent.NavigateToOverview(j.ctx)
		case pages.AgentIconDetail:
			return j.consent.NavigateToAgent(j.ctx, j.agents[index].ID)
		default:
			return j.approval.NavigateToApproval(j.ctx, j.agents[index].Approval.ID.String())
		}
	})
	if surface == pages.AgentIconApproval {
		Expect(j.approval.WaitForReviewPage(j.ctx)).To(Succeed())
	}
}

func (j *agentIconBrowserJourney) expectIdentity(surface pages.AgentIconSurface, index int, source string) {
	GinkgoHelper()
	name := j.agents[index].Name
	if source != "" {
		Expect(j.icons.WaitForImage(surface, name)).To(Succeed())
	}
	Eventually(func(g Gomega) {
		identity, err := j.icons.ReadIdentity(surface, name)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(identity.NameVisible).To(BeTrue(), "Agent name remains authoritative")
		g.Expect(identity.InlineArt).To(BeZero())
		g.Expect(identity.Embeddings).To(BeZero())
		if source == "" {
			g.Expect(identity.Images).To(BeEmpty(), "no broken or stale image")
			g.Expect(identity.Initials).To(Equal(1))
		} else {
			g.Expect(identity.Initials).To(BeZero())
			g.Expect(identity.Images).To(HaveLen(1))
			image := identity.Images[0]
			g.Expect(image.Source).To(HavePrefix("data:image/svg+xml;charset=utf-8,"))
			g.Expect(image.Decoded).To(Equal(source), "source exactness is not a load observation")
			g.Expect(image.Alt).To(BeEmpty())
			g.Expect(image.HiddenFromAccessibility).To(BeTrue())
			g.Expect(image.Focusable).To(BeFalse())
			g.Expect(image.Complete).To(BeTrue())
			g.Expect(image.NaturalWidth).To(BeNumerically(">", 0))
			g.Expect(image.Visible).To(BeTrue())
		}
	}).Should(Succeed())
}

func (j *agentIconBrowserJourney) controls(surface pages.AgentIconSurface, index int) {
	GinkgoHelper()
	switch surface {
	case pages.AgentIconOverview:
		Expect(j.icons.KeyboardReach("Revoke access for " + j.agents[index].Name)).To(Succeed())
	case pages.AgentIconDetail:
		Expect(j.icons.MandatoryPermissionAvailable("Placeholder Permission Set", "Test Service "+fixtures.PlaceholderServiceID.String())).To(BeTrue())
		Expect(j.consent.IsSaveButtonEnabled(j.ctx)).To(BeTrue())
		Expect(j.icons.KeyboardReach("Save")).To(Succeed())
	case pages.AgentIconApproval:
		Expect(j.approval.HasVisibleText(j.ctx, "/tmp/test")).To(BeTrue())
		Expect(j.approval.HasVisibleText(j.ctx, "recursive:")).To(BeTrue())
		Expect(j.approval.HasVisibleText(j.ctx, "true")).To(BeTrue())
		Expect(j.icons.ApprovalDecisionsAvailable()).To(BeTrue())
		Expect(j.icons.KeyboardReach("Approve")).To(Succeed())
		Expect(j.icons.KeyboardReach("Deny")).To(Succeed())
	}
}

func (j *agentIconBrowserJourney) screenshot(state string, surface pages.AgentIconSurface) {
	GinkgoHelper()
	Expect(j.icons.TakeScreenshot(j.ctx, "agent_icons_"+state+"_"+string(surface))).To(Succeed())
}

// capture reopens one surface for a single representative screenshot of a state.
func (j *agentIconBrowserJourney) capture(state string, surface pages.AgentIconSurface, index int, source string) {
	GinkgoHelper()
	j.open(surface, index, source)
	j.expectIdentity(surface, index, source)
	j.screenshot(state, surface)
}

func (j *agentIconBrowserJourney) all(index int, source string) {
	GinkgoHelper()
	j.expectAdmin(index, source)
	for _, surface := range []pages.AgentIconSurface{pages.AgentIconOverview, pages.AgentIconDetail, pages.AgentIconApproval} {
		j.open(surface, index, source)
		j.expectIdentity(surface, index, source)
		j.controls(surface, index)
	}
}

func (j *agentIconBrowserJourney) cimdDetail(source string, failImage bool) {
	GinkgoHelper()
	j.fresh(pages.AgentIconDetail, 0, source, func() error {
		return j.consent.NavigateToAgentWithSessionToken(j.ctx, j.agents[0].ID, j.cimdToken)
	})
	j.expectIdentity(pages.AgentIconDetail, 0, source)
	if failImage {
		Expect(j.icons.FailImage(pages.AgentIconDetail, j.agents[0].Name)).To(Succeed())
		j.expectIdentity(pages.AgentIconDetail, 0, "")
	}
	j.controls(pages.AgentIconDetail, 0)
	summary, err := j.icons.ReadCIMDSummary()
	Expect(err).NotTo(HaveOccurred())
	Expect(summary.Text).To(ContainSubstring("cimd-example.com"))
	Expect(summary.Text).To(ContainSubstring(j.agents[0].Name))
	Expect(summary.Text).To(ContainSubstring("Test Service " + fixtures.PlaceholderServiceID.String()))
	Expect(summary.Images).To(BeZero(), "CIMD information is not a fourth artwork surface")
	Consistently(func() int64 { return j.logoRequests.Load() }, 500*time.Millisecond, 25*time.Millisecond).Should(BeZero(), "client logo must never be fetched")
}

func (j *agentIconBrowserJourney) expectListInitials() {
	GinkgoHelper()
	Expect(j.list.NavigateToToolAuthorizations(j.ctx)).To(Succeed())
	Expect(j.list.WaitForLoaded(j.ctx)).To(Succeed())
	for index := range j.agents {
		j.expectIdentity(pages.AgentIconApprovalList, index, "")
	}
}

func agentIconExternalDocument(origin string) string {
	return `<svg xmlns="http://www.w3.org/2000/svg" xmlns:x="http://www.w3.org/1999/xlink" width="64" height="64" viewBox="0 0 64 64"><metadata id="agent-icon-artwork">Synthetic inert external references</metadata><style>@import url('` + origin + `/import.css'); @font-face {font-family:probe;src:url('` + origin + `/font.woff')} .probe {fill:url('` + origin + `/paint.svg#paint');background-image:url('` + origin + `/background.png')}</style><rect width="64" height="64" fill="#287c65"/><image href="` + origin + `/attribute.png" width="10" height="10"/><use x:href="` + origin + `/reuse.svg#shape"/><text class="probe" style="font-family:probe" x="2" y="30">Inert</text><image width="10" height="10"><animate attributeName="href" values="#local;` + origin + `/animated.png;javascript:window.__agentIconExecuted=true" dur=".1s" repeatCount="indefinite"/></image></svg>`
}

var _ = Describe("Configurable Agent icons", Label("built-frontend"), func() {
	var j *agentIconBrowserJourney

	BeforeEach(func() {
		j = &agentIconBrowserJourney{ctx: context.Background()}
		var err error
		j.admin, err = bootstrap.NewAdminTestServer(GetTestServer().App(), GetLogger())
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(j.admin.CloseListener)
		Expect(fixtures.SeedPlaceholderGrantData(j.ctx, GetTestStorage())).To(Succeed())
		Expect(GetTestStorage().UserSessions().Create(j.ctx, fixtures.SessionForServiceWithScopes(fixtures.DefaultPrincipal().String(), fixtures.PlaceholderServiceID, []string{"read"}))).To(Succeed())
		for _, agent := range []*storage.Agent{fixtures.ValidAgent(), fixtures.AnotherAgent()} {
			agent.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: fixtures.PlaceholderServiceID, RequirementType: storage.RequirementTypeMandatory, RequiredScopes: []string{"read"}}}
			definition := agentIconDefinition(agent)
			externalID := id.ExternalID(definition["external_id"].(string))
			agent.ExternalID = &externalID
			Expect(GetTestStorage().Agents().Create(j.ctx, agent)).To(Succeed())
			j.attach(agent.ID.String(), agent.DisplayName, definition)
		}
		j.consent = pages.NewConsentPage(GetTestPage(), GetFrontendURL())
		j.approval = pages.NewApprovalPage(GetTestPage(), GetFrontendURL())
		j.list = pages.NewToolAuthorizationsPage(GetTestPage(), GetFrontendURL())
		j.icons = pages.NewAgentIconsPage(GetTestPage(), GetFrontendURL())
		logoURI := GetFrontendURL() + "/agent-icons-client-logo.png"
		j.cimdToken = newCIMDSessionToken(id.MustParseAgentID(j.agents[0].ID), "https://cimd-example.com/callback", &ports.SessionCIMDMetadata{
			ClientID: "https://cimd-example.com/client_metadata.json", ClientName: "Client-asserted name",
			RedirectURIs: []string{"https://cimd-example.com/callback"}, LogoURI: logoURI,
		})
		GetTestPage().OnRequest(func(request playwright.Request) {
			if request.URL() == logoURI {
				j.logoRequests.Add(1)
			}
		})
	})

	Context("when an operator assigns artwork to existing Agents", func() {
		// Scenario 1.2 from specs/20261208-105237-agent-icons/spec.md (User Story 1).
		It("should show a newly set icon beside the unchanged name on the delegation overview and Agent detail [US1.2]", example("agent-registration.icons.shown-as-image"), func() {
			for _, surface := range []pages.AgentIconSurface{pages.AgentIconOverview, pages.AgentIconDetail} {
				j.open(surface, 0, "")
				j.expectIdentity(surface, 0, "")
			}
			j.cimdDetail("", false)
			j.write(0, agentIconSquare, false)
			j.expectAdmin(0, agentIconSquare)
			for _, surface := range []pages.AgentIconSurface{pages.AgentIconOverview, pages.AgentIconDetail} {
				j.open(surface, 0, agentIconSquare)
				j.expectIdentity(surface, 0, agentIconSquare)
				j.controls(surface, 0)
				j.screenshot("configured", surface)
			}
			j.cimdDetail(agentIconSquare, false)
		})

		// Scenario 1.3 from specs/20261208-105237-agent-icons/spec.md (User Story 1).
		It("should show the requesting Agent icon on the tool-approval detail with unchanged arguments and decisions [US1.3]", example("agent-registration.icons.approval-detail"), func() {
			j.write(0, agentIconSquare, false)
			j.open(pages.AgentIconApproval, 0, agentIconSquare)
			j.expectIdentity(pages.AgentIconApproval, 0, agentIconSquare)
			j.controls(pages.AgentIconApproval, 0)
			Expect(j.approval.GetToolName(j.ctx)).To(Equal(j.agents[0].Approval.ToolName))
			j.screenshot("configured", pages.AgentIconApproval)
			j.expectListInitials()
			j.open(pages.AgentIconApproval, 0, agentIconSquare)
			Expect(j.approval.ClickApprove(j.ctx)).To(Succeed())
			Expect(j.approval.WaitForApprovedConfirmation(j.ctx)).To(Succeed())
		})

		// Scenario 1.4 from specs/20261208-105237-agent-icons/spec.md (User Story 1).
		It("should replace one Agent icon on every surface while another Agent keeps its own [US1.4]", example("agent-registration.icons.replace"), func() {
			j.write(0, agentIconSquare, false)
			j.write(1, agentIconCircle, false)
			j.all(0, agentIconSquare)
			j.all(1, agentIconCircle)
			j.write(0, agentIconDiamond, false)
			j.all(0, agentIconDiamond)
			j.all(1, agentIconCircle)
			j.capture("replaced", pages.AgentIconOverview, 0, agentIconDiamond)
			j.capture("replaced", pages.AgentIconApproval, 0, agentIconDiamond)
			j.expectListInitials()
		})
	})

	Context("when artwork is absent or unavailable", func() {
		// Scenario 2.1 from specs/20261208-105237-agent-icons/spec.md (User Story 2).
		It("should show existing initial fallbacks for Agents created or reconciled without an icon [US2.1]", example("agent-registration.icons.no-icon"), func() {
			j.all(0, "")
			for _, reconcile := range []bool{false, true} {
				for _, explicitNull := range []bool{false, true} {
					agent := fixtures.LocalAgent()
					agent.DisplayName = fmt.Sprintf("Absent Artwork %t %t", reconcile, explicitNull)
					body := agentIconDefinition(agent)
					if explicitNull {
						body["icon_svg"] = nil
					}
					method, path := http.MethodPost, "/api/agents"
					if reconcile {
						method, path = http.MethodPut, path+"?external_id="+url.QueryEscape(body["external_id"].(string))
					}
					created := j.adminJSON(method, path, body, http.StatusCreated)
					agentID, ok := created["id"].(string)
					Expect(ok).To(BeTrue())
					expectAgentIconMember(created, "icon_svg", "")
					j.attach(agentID, agent.DisplayName, body)
					j.all(len(j.agents)-1, "")
				}
			}
			j.capture("unset", pages.AgentIconOverview, 0, "")
			j.capture("unset", pages.AgentIconApproval, 0, "")
			j.expectListInitials()
			Expect(j.approval.NavigateToApproval(j.ctx, j.agents[0].Approval.ID.String())).To(Succeed())
			Expect(j.approval.WaitForReviewPage(j.ctx)).To(Succeed())
			Expect(j.approval.ClickDeny(j.ctx)).To(Succeed())
			Expect(j.approval.WaitForDeniedConfirmation(j.ctx)).To(Succeed())
		})

		// Scenario 2.2 from specs/20261208-105237-agent-icons/spec.md (User Story 2).
		It("should show the existing fallback and keep page actions working after an image load failure [US2.2]", example("agent-registration.icons.broken-image"), func() {
			j.write(0, agentIconSquare, false)
			for _, surface := range []pages.AgentIconSurface{pages.AgentIconOverview, pages.AgentIconDetail, pages.AgentIconApproval} {
				j.open(surface, 0, agentIconSquare)
				Expect(j.icons.FailImage(surface, j.agents[0].Name)).To(Succeed())
				j.expectIdentity(surface, 0, "")
				j.controls(surface, 0)
				if surface == pages.AgentIconDetail {
					j.screenshot("failed", surface)
				}
				switch surface {
				case pages.AgentIconOverview:
					Expect(j.consent.ClickOverviewRevokeButtonForAgent(j.ctx, j.agents[0].Name)).To(Succeed())
					Expect(j.consent.WaitForRevokeDialog(j.ctx)).To(Succeed())
					Expect(j.consent.GetRevokeDialog(j.ctx).InnerText()).To(ContainSubstring(j.agents[0].Name))
					Expect(j.consent.CancelRevoke(j.ctx)).To(Succeed())
				case pages.AgentIconDetail:
					Expect(j.consent.ExpectGrantSuccess(func() error { return j.consent.SaveConsent(j.ctx) })).To(Succeed())
				case pages.AgentIconApproval:
					Expect(j.approval.ClickDeny(j.ctx)).To(Succeed())
					Expect(j.approval.WaitForDeniedConfirmation(j.ctx)).To(Succeed())
				}
			}
			j.cimdDetail(agentIconSquare, true)
		})

		// Scenario 2.3 from specs/20261208-105237-agent-icons/spec.md (User Story 2).
		It("should load a replacement icon after an earlier load failure [US2.3]", func() {
			j.write(0, agentIconSquare, false)
			for _, surface := range []pages.AgentIconSurface{pages.AgentIconOverview, pages.AgentIconApproval, pages.AgentIconDetail} {
				j.open(surface, 0, agentIconSquare)
				Expect(j.icons.FailImage(surface, j.agents[0].Name)).To(Succeed())
				j.expectIdentity(surface, 0, "")
			}
			Expect(j.icons.RememberDocument()).To(Succeed())
			j.write(0, agentIconCircle, false)
			Expect(j.consent.ExpectGrantSuccess(func() error {
				j.fresh(pages.AgentIconDetail, 0, agentIconCircle, func() error { return j.consent.SaveConsent(j.ctx) })
				return nil
			})).To(Succeed())
			Expect(j.icons.DocumentPreserved()).To(BeTrue())
			j.expectIdentity(pages.AgentIconDetail, 0, agentIconCircle)
			j.screenshot("recovered", pages.AgentIconDetail)
			j.all(0, agentIconCircle)
		})

		// Scenario 2.4 from specs/20261208-105237-agent-icons/spec.md (User Story 2).
		It("should return every surface to its fallback after explicit removal [US2.4]", example("agent-registration.icons.null-removes"), func() {
			for _, reconcile := range []bool{false, true} {
				j.write(0, agentIconSquare, false)
				j.all(0, agentIconSquare)
				removed := j.write(0, nil, reconcile)
				expectAgentIconMember(removed, "icon_svg", "")
				j.all(0, "")
				if !reconcile {
					j.capture("removed", pages.AgentIconOverview, 0, "")
				}
				if reconcile {
					beforeReplay, err := GetTestStorage().Agents().Get(j.ctx, id.MustParseAgentID(j.agents[0].ID))
					Expect(err).NotTo(HaveOccurred())
					replay := j.write(0, nil, true)
					Expect(replay).To(Equal(removed), "replayed removal is a no-op, including UUID and updated_at")
					Expect(replay["updated_at"]).NotTo(BeEmpty())
					afterReplay, err := GetTestStorage().Agents().Get(j.ctx, beforeReplay.ID)
					Expect(err).NotTo(HaveOccurred())
					Expect(afterReplay.UpdatedAt).To(Equal(beforeReplay.UpdatedAt), "no-op preserves full database timestamp precision")
					j.all(0, "")
				}
			}
		})
	})

	Context("when accepted artwork includes external references", func() {
		BeforeEach(func() {
			j.resources = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				j.requests.Add(1)
				w.Header().Set("Content-Type", "application/javascript")
				_, _ = io.WriteString(w, "window.__agentIconExecuted=true; alert('artwork executed');")
			}))
			DeferCleanup(j.resources.Close)
			Expect(GetTestPage().AddInitScript(playwright.Script{Content: playwright.String("window.__agentIconExecuted=false;")})).To(Succeed())
			GetTestPage().OnRequest(func(request playwright.Request) {
				if strings.HasPrefix(request.URL(), j.resources.URL) {
					j.browserRequests.Add(1)
				}
			})
			GetTestPage().OnDialog(func(dialog playwright.Dialog) { j.executions.Add(1); _ = dialog.Dismiss() })
			GetTestPage().OnFrameNavigated(func(frame playwright.Frame) {
				if strings.HasPrefix(frame.URL(), j.resources.URL) {
					j.navigations.Add(1)
				}
			})
		})

		// Scenario 3.2 from specs/20261208-105237-agent-icons/spec.md (User Story 3).
		It("should keep accepted external references inert with no requests script execution or navigation [US3.2]", example("agent-registration.icons.inert"), func() {
			source := agentIconExternalDocument(j.resources.URL)
			j.write(0, source, false)
			j.expectAdmin(0, source)
			for _, surface := range []pages.AgentIconSurface{pages.AgentIconOverview, pages.AgentIconDetail, pages.AgentIconApproval} {
				j.open(surface, 0, source)
				j.expectIdentity(surface, 0, source)
				j.controls(surface, 0)
				if surface == pages.AgentIconApproval {
					j.screenshot("external_references_inert", surface)
				}
				before := GetTestPage().URL()
				Consistently(func(g Gomega) {
					g.Expect(j.requests.Load()).To(BeZero())
					g.Expect(j.browserRequests.Load()).To(BeZero())
					g.Expect(j.executions.Load()).To(BeZero())
					g.Expect(j.navigations.Load()).To(BeZero())
					g.Expect(GetTestContext().Pages()).To(HaveLen(1), "no artwork-created popup")
					g.Expect(GetTestPage().URL()).To(Equal(before))
					executed, err := GetTestPage().Evaluate(`() => window.__agentIconExecuted`)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(executed).To(BeFalse())
				}, 500*time.Millisecond, 25*time.Millisecond).Should(Succeed())
			}
		})
	})
})
