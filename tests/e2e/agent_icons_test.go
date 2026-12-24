package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	domainapproval "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

var _ = Describe("Agent icons", func() {
	const originalSVG = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">
  <!-- agent-icon-private-sentinel: exact whitespace and Unicode -->
  <title>Recherche — Dossiers &amp; Dateien</title>
  <path fill="#2463eb" d="M4 4h16v16H4z"/>
</svg>
`
	const replacementSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><title>Replacement — cercle</title><circle cx="12" cy="12" r="8"/></svg>`
	const peerSVG = `<svg xmlns="http://www.w3.org/2000/svg"><title>Untouched peer</title><rect width="8" height="8"/></svg>`
	const externalID = "registry:research-assistant"

	var (
		logger     *slog.Logger
		logs       *bootstrap.BufferedLogCapture
		config     *ports.Config
		postgres   *bootstrap.PostgresFixture
		store      *storageadapter.Adapter
		db         *sql.DB
		admin      *bootstrap.TestServer
		enduser    *bootstrap.TestServer
		operator   string
		principal  string
		agentID    string
		definition map[string]any
		created    map[string]any
		peer       map[string]any
		pending    *storagedomain.ToolApproval
		permanent  *storagedomain.ToolApproval
	)
	ctx := context.Background()
	reconcilePath := func(selector string) string {
		return "/api/agents?external_id=" + url.QueryEscape(selector)
	}
	startServers := func() {
		application, err := bootstrap.NewServerFactory(config, logger).BuildApp(store)
		Expect(err).NotTo(HaveOccurred())
		enduser, err = bootstrap.NewEndUserTestServer(application, logger)
		Expect(err).NotTo(HaveOccurred())
		admin, err = bootstrap.NewAdminTestServer(application, logger)
		Expect(err).NotTo(HaveOccurred())
	}
	stopServers := func() {
		if admin != nil {
			admin.CloseListener()
			admin = nil
		}
		if enduser != nil {
			enduser.Close()
			enduser = nil
		}
	}
	readObject := func(response *http.Response, status int) map[string]any {
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		Expect(response.StatusCode).To(Equal(status))
		return decodeJSON[map[string]any](response)
	}
	writeAgent := func(method, path string, body map[string]any, status int) map[string]any {
		encoded, err := json.Marshal(body)
		Expect(err).NotTo(HaveOccurred())
		response, err := admin.DirectRequest(method, path, operator,
			map[string]string{"Content-Type": "application/json"}, bytes.NewReader(encoded))
		Expect(err).NotTo(HaveOccurred())
		return readObject(response, status)
	}
	readAgent := func(identifier string) map[string]any {
		response, err := admin.AuthenticatedGET("/api/agents/"+identifier, operator)
		Expect(err).NotTo(HaveOccurred())
		return readObject(response, http.StatusOK)
	}
	listAgents := func() []map[string]any {
		response, err := admin.AuthenticatedGET("/api/agents", operator)
		Expect(err).NotTo(HaveOccurred())
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		Expect(response.StatusCode).To(Equal(http.StatusOK))
		return decodeJSON[[]map[string]any](response)
	}
	readUserData := func(path string) any {
		response, err := enduser.AuthenticatedGET(path, principal)
		Expect(err).NotTo(HaveOccurred())
		return readObject(response, http.StatusOK)["data"]
	}
	expectCurrentViews := func(source string) {
		Expect(readUserData("/api/consent/agents")).To(ContainElement(And(
			HaveKeyWithValue("agentId", agentID),
			HaveKeyWithValue("displayName", definition["display_name"]),
			HaveKeyWithValue("iconSvg", source),
		)))
		detail := readUserData("/api/consent/agents/" + agentID).(map[string]any)
		Expect(detail["agent"]).To(HaveKeyWithValue("icon_svg", source))
		Expect(readUserData("/api/approvals/" + pending.ID.String())).To(And(
			HaveKeyWithValue("agent_id", agentID),
			HaveKeyWithValue("agent_icon_svg", source),
			HaveKeyWithValue("status", "pending"),
			HaveKeyWithValue("arguments", pending.Arguments),
		))
	}
	mutationAudits := func() int {
		records, err := logs.Records()
		Expect(err).NotTo(HaveOccurred())
		count := 0
		for _, record := range records {
			if record["event"] == "agents.agent.updated" || record["msg"] == "agent created" {
				count++
			}
		}
		return count
	}
	storedAgent := func() *storagedomain.Agent {
		value, err := store.Agents().Get(ctx, id.MustParseAgentID(agentID))
		Expect(err).NotTo(HaveOccurred())
		return value
	}
	rowVersion := func() string {
		var version string
		Expect(db.QueryRowContext(ctx, "SELECT xmin::text FROM agents WHERE id = $1", agentID).Scan(&version)).To(Succeed())
		return version
	}
	seedApproval := func(tool string, approved bool) *storagedomain.ToolApproval {
		now := time.Now().UTC()
		approval := &storagedomain.ToolApproval{
			ID: id.NewApprovalID(), Principal: id.Principal(principal), AgentID: id.MustParseAgentID(agentID),
			ToolName: tool, Arguments: map[string]any{"document": "research-notes"},
			Status: storagedomain.ApprovalStatusPending, CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		}
		approval.ArgumentsHash = storagedomain.ComputeArgumentsHash(approval.Arguments)
		approval.ApprovalURL = "/approvals/" + approval.ID.String()
		Expect(domainapproval.ApplyExactPatterns(approval)).To(Succeed())
		_, err := store.ToolApprovals().Create(ctx, approval)
		Expect(err).NotTo(HaveOccurred())
		if approved {
			approval, err = store.ToolApprovals().Approve(ctx, approval.ID, storagedomain.ApprovalDecision{
				Persistence: storagedomain.ApprovalPersistencePermanent,
				ToolPattern: approval.ToolPattern, ParamsPattern: approval.ParamsPattern,
			}, now)
			Expect(err).NotTo(HaveOccurred())
		}
		return approval
	}

	BeforeEach(func() {
		logger, logs = bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
		operator = fixtures.AdminPrincipal().String()
		principal = fixtures.DefaultPrincipal().String()
		var err error
		postgres, err = bootstrap.NewPostgresFixture(ctx)
		Expect(err).NotTo(HaveOccurred())
		config = fixtures.LocalConfig()
		config.Storage = ports.StorageConfig{
			Backend: "postgres", Postgres: ports.PostgresConfig{ConnectionURL: postgres.ConnectionURL},
			Timeouts: ports.StorageTimeouts{Read: 5 * time.Second, Write: 10 * time.Second},
		}
		store, err = storageadapter.NewAdapter(&config.Storage, logger)
		Expect(err).NotTo(HaveOccurred())
		db, err = sql.Open("pgx", postgres.ConnectionURL)
		Expect(err).NotTo(HaveOccurred())
		Expect(fixtures.SeedPlaceholderGrantData(ctx, store)).To(Succeed())
		startServers()

		fixture := fixtures.LocalAgent()
		definition = map[string]any{
			"external_id": externalID, "display_name": fixture.DisplayName, "description": fixture.Description,
			"permission_sets": fixture.PermissionSets, "redirect_uris": fixture.RedirectURIs,
			"icon_svg": originalSVG,
		}
		created = writeAgent(http.MethodPost, "/api/agents", definition, http.StatusCreated)
		Expect(created["id"]).To(BeAssignableToTypeOf(""))
		agentID = created["id"].(string)
		peerDefinition := maps.Clone(definition)
		peerDefinition["external_id"] = externalID + ":peer"
		peerDefinition["display_name"] = fixtures.AnotherAgent().DisplayName
		peerDefinition["icon_svg"] = peerSVG
		peer = writeAgent(http.MethodPost, "/api/agents", peerDefinition, http.StatusCreated)
		grant := fixtures.ActiveGrant(principal, id.MustParseAgentID(agentID), fixtures.PlaceholderServiceID, []string{"read"})
		Expect(store.UserGrants().Create(ctx, grant)).To(Succeed())
		pending = seedApproval("read_document", false)
		permanent = seedApproval("list_documents", true)
	})

	AfterEach(func() {
		stopServers()
		if db != nil {
			Expect(db.Close()).To(Succeed())
			db = nil
		}
		if store != nil {
			Expect(store.Close(ctx)).To(Succeed())
			store = nil
		}
		if postgres != nil {
			Expect(postgres.Close(ctx)).To(Succeed())
			postgres = nil
		}
	})

	Context("when an operator creates artwork", func() {
		// Scenario 1.1 from specs/20261208-105237-agent-icons/spec.md (User Story 1).
		It("should return exact Agent SVG source on create get and list and retain it after a PostgreSQL-backed broker restart", example("agent-registration.icons.create"), func() {
			By("returning exact source on creation and fresh Admin reads for two distinct Agents")
			Expect(created).To(HaveKeyWithValue("icon_svg", originalSVG))
			Expect(peer).To(HaveKeyWithValue("icon_svg", peerSVG))
			Expect(readAgent(agentID)).To(Equal(created))
			Expect(readAgent(peer["id"].(string))).To(Equal(peer))
			Expect(listAgents()).To(ConsistOf(created, peer))

			By("closing the broker and storage connection before reopening the same database without reseeding")
			stopServers()
			Expect(store.Close(ctx)).To(Succeed())
			store = nil
			var err error
			store, err = storageadapter.NewAdapter(&config.Storage, logger)
			Expect(err).NotTo(HaveOccurred())
			startServers()

			By("retaining both UUIDs, exact source and all other stored response fields")
			Expect(readAgent(agentID)).To(Equal(created))
			Expect(readAgent(peer["id"].(string))).To(Equal(peer))
			Expect(listAgents()).To(ConsistOf(created, peer))
			expectCurrentViews(originalSVG)
		})
	})

	Context("when an operator reconciles artwork by External ID", func() {
		// Scenario 1.5 from specs/20261208-105237-agent-icons/spec.md (User Story 1).
		It("should keep UUID and icon on external-ID reconciliation and treat its replay as a no-op", example("agent-registration.icons.reconcile"), func() {
			By("creating a new external-ID definition with exact artwork through reconciliation")
			newDefinition := maps.Clone(definition)
			delete(newDefinition, "external_id")
			reconciled := writeAgent(http.MethodPut, reconcilePath(externalID+":new"), newDefinition, http.StatusCreated)
			Expect(reconciled).To(HaveKeyWithValue("icon_svg", originalSVG))
			Expect(reconciled["id"]).NotTo(Equal(agentID))
			Expect(readAgent(reconciled["id"].(string))).To(Equal(reconciled))

			By("changing only the existing Agent's icon while retaining UUID and creation time")
			updatedDefinition := maps.Clone(definition)
			updatedDefinition["icon_svg"] = replacementSVG
			beforeAudits := mutationAudits()
			updated := writeAgent(http.MethodPut, reconcilePath(externalID), updatedDefinition, http.StatusOK)
			Expect(updated).To(And(HaveKeyWithValue("id", agentID), HaveKeyWithValue("icon_svg", replacementSVG)))
			Expect(updated["created_at"]).To(Equal(created["created_at"]))
			Expect(mutationAudits()).To(Equal(beforeAudits + 1))
			beforeReplay, version, audits := storedAgent(), rowVersion(), mutationAudits()

			By("replaying without any database write, timestamp change or mutation audit")
			Expect(writeAgent(http.MethodPut, reconcilePath(externalID), updatedDefinition, http.StatusOK)).To(Equal(updated))
			Expect(readAgent(agentID)).To(Equal(updated))
			Expect(storedAgent()).To(Equal(beforeReplay))
			Expect(rowVersion()).To(Equal(version))
			Expect(mutationAudits()).To(Equal(audits))
			Expect(readAgent(peer["id"].(string))).To(Equal(peer))
		})

		// Scenario 1.6 from specs/20261208-105237-agent-icons/spec.md (User Story 1).
		It("should preserve an omitted icon on ID-addressed update reconciliation and replay without reconciliation writes", example("agent-registration.icons.omit-keeps"), func() {
			By("omitting only artwork in an otherwise identical ID-addressed full update")
			omitted := maps.Clone(definition)
			delete(omitted, "icon_svg")
			updated := writeAgent(http.MethodPut, "/api/agents/"+agentID, omitted, http.StatusOK)
			Expect(updated).To(HaveKeyWithValue("icon_svg", originalSVG))
			expected, actual := maps.Clone(created), maps.Clone(updated)
			delete(expected, "updated_at")
			delete(actual, "updated_at")
			Expect(actual).To(Equal(expected))
			Expect(readAgent(agentID)).To(Equal(updated))
			expectCurrentViews(originalSVG)
			beforeReconcile, version, audits := storedAgent(), rowVersion(), mutationAudits()

			By("reconciling and replaying omission without writes, mutation audits or stored timestamp changes")
			for range 2 {
				Expect(writeAgent(http.MethodPut, reconcilePath(externalID), omitted, http.StatusOK)).To(Equal(updated))
				Expect(readAgent(agentID)).To(Equal(updated))
				Expect(storedAgent()).To(Equal(beforeReconcile))
				Expect(rowVersion()).To(Equal(version))
				Expect(mutationAudits()).To(Equal(audits))
				expectCurrentViews(originalSVG)
			}
			Expect(readAgent(peer["id"].(string))).To(Equal(peer))
		})
	})

	Context("when artwork crosses the existing validation and authorization boundaries", func() {
		// Scenario 3.1 from specs/20261208-105237-agent-icons/spec.md (User Story 3).
		It("should refuse invalid oversized and prohibited icons on every Agent write path without creating or changing an Agent", example("agent-registration.icons.rejected"), func() {
			const sizeMessage = "icon_svg must contain 1 to 65536 UTF-8 bytes"
			const documentMessage = "icon_svg must be a well-formed SVG document"
			const contentMessage = "icon_svg contains prohibited content"
			const svgStart = `<svg xmlns="http://www.w3.org/2000/svg">`
			cases := []struct {
				name    string
				value   any
				message string
			}{
				{"empty", "", sizeMessage},
				{"whitespace", " \t\r\n", documentMessage},
				{"URL", "https://artwork.example.test/private-icon.svg", documentMessage},
				{"path", "/private/artwork.svg", documentMessage},
				{"data URI", "data:image/svg+xml,%3Csvg%2F%3E", documentMessage},
				{"number", 42, ""},
				{"boolean", true, ""},
				{"object", map[string]any{"source": "private-artwork"}, ""},
				{"array", []string{"private-artwork"}, ""},
				{"malformed XML", svgStart + "<path></svg>", documentMessage},
				{"wrong root", `<html xmlns="http://www.w3.org/2000/svg"/>`, documentMessage},
				{"missing namespace", `<svg/>`, documentMessage},
				{"wrong namespace", `<svg xmlns="https://example.test/not-svg"/>`, documentMessage},
				{"multiple roots", svgStart + "</svg>" + svgStart + "</svg>", documentMessage},
				{"trailing text", svgStart + "</svg>private-artwork", documentMessage},
				{"invalid XML character", svgStart + "<!--\x00--></svg>", documentMessage},
				{"oversized decoded ASCII", svgStart + strings.Repeat("x", 65537-len(svgStart)-len("</svg>")) + "</svg>", sizeMessage},
				{"oversized decoded multibyte", svgStart + strings.Repeat("é", 32769) + "</svg>", sizeMessage},
				{"script", svgStart + "<script>private-artwork</script></svg>", contentMessage},
				{"link", svgStart + `<a href="https://example.test/private-artwork"/></svg>`, contentMessage},
				{"foreignObject", svgStart + "<foreignObject>private-artwork</foreignObject></svg>", contentMessage},
				{"event handler", svgStart + `<path onload="private-artwork"/></svg>`, contentMessage},
				{"javascript URL", svgStart + `<image href="javascript:private-artwork"/></svg>`, contentMessage},
				{"vbscript URL", svgStart + `<image href="vbscript:private-artwork"/></svg>`, contentMessage},
				{"processing instruction", `<?xml-stylesheet href="private-artwork"?>` + svgStart + "</svg>", contentMessage},
				{"internal DTD", `<!DOCTYPE svg [<!ENTITY art "private-artwork">]>` + svgStart + "</svg>", contentMessage},
			}
			beforeList, beforeStored, version, audits := listAgents(), storedAgent(), rowVersion(), mutationAudits()
			for _, invalid := range cases {
				for _, branch := range []struct{ name, method, path string }{
					{"POST", http.MethodPost, "/api/agents"},
					{"ID update", http.MethodPut, "/api/agents/" + agentID},
					{"reconcile create", http.MethodPut, reconcilePath(externalID + ":rejected")},
					{"reconcile update", http.MethodPut, reconcilePath(externalID)},
				} {
					By("refusing " + invalid.name + " through " + branch.name + " atomically")
					body := maps.Clone(definition)
					delete(body, "external_id")
					body["display_name"] = "Must not be partially applied"
					body["description"] = "Rejected definition must leave every stored property unchanged"
					body["icon_svg"] = invalid.value
					rejected := writeAgent(branch.method, branch.path, body, http.StatusBadRequest)
					if invalid.message == "" {
						Expect(rejected).To(HaveKeyWithValue("error", "invalid request body"))
						Expect(rejected["message"]).NotTo(BeEmpty())
					} else {
						Expect(rejected).To(Equal(map[string]any{"error": "validation failed", "message": invalid.message}))
					}
					encoded, err := json.Marshal(rejected)
					Expect(err).NotTo(HaveOccurred())
					Expect(string(encoded)).NotTo(ContainSubstring("private-artwork"))
					Expect(listAgents()).To(ConsistOf(beforeList))
					Expect(readAgent(agentID)).To(Equal(created))
					Expect(storedAgent()).To(Equal(beforeStored))
					Expect(rowVersion()).To(Equal(version))
					Expect(mutationAudits()).To(Equal(audits))
				}
			}
		})

		// Scenario 3.3 from specs/20261208-105237-agent-icons/spec.md (User Story 3).
		It("should withhold icon bytes from unauthenticated and non-owning callers and from approval lists", example("agent-registration.icons.protected"), func() {
			By("retaining authentication refusals without artwork on every user-facing read")
			for _, path := range []string{
				"/api/consent/agents", "/api/consent/agents/" + agentID,
				"/api/approvals/" + pending.ID.String(), "/api/approvals/pending", "/api/approvals/permanent",
			} {
				response, err := enduser.PublicGET(path)
				Expect(err).NotTo(HaveOccurred())
				expectAgentIconRefusal(response, http.StatusUnauthorized)
			}
			By("retaining ownership refusals for pending and permanent approval details")
			for _, approval := range []*storagedomain.ToolApproval{pending, permanent} {
				response, err := enduser.AuthenticatedGET("/api/approvals/"+approval.ID.String(), fixtures.AnotherPrincipal().String())
				Expect(err).NotTo(HaveOccurred())
				expectAgentIconRefusal(response, http.StatusForbidden)
			}

			By("omitting source from nonempty pending and permanent lists for the authorized owner")
			for path, approval := range map[string]*storagedomain.ToolApproval{
				"/api/approvals/pending": pending, "/api/approvals/permanent": permanent,
			} {
				data := readUserData(path)
				Expect(data).To(HaveLen(1))
				Expect(data).To(ContainElement(And(
					HaveKeyWithValue("id", approval.ID.String()),
					HaveKeyWithValue("agent_id", agentID),
					Not(HaveKey("agent_icon_svg")),
				)))
				encoded, err := json.Marshal(data)
				Expect(err).NotTo(HaveOccurred())
				Expect(string(encoded)).NotTo(ContainSubstring("agent-icon-private-sentinel"))
			}
			response, err := enduser.AuthenticatedGET("/api/consent/agents", fixtures.AnotherPrincipal().String())
			Expect(err).NotTo(HaveOccurred())
			Expect(readObject(response, http.StatusOK)["data"]).To(BeEmpty())

			By("confirming the owner's fresh single-detail and consent responses contain the configured source")
			expectCurrentViews(originalSVG)
		})
	})
})

func expectAgentIconRefusal(response *http.Response, status int) {
	GinkgoHelper()
	defer func() { Expect(response.Body.Close()).To(Succeed()) }()
	Expect(response.StatusCode).To(Equal(status))
	body, err := io.ReadAll(response.Body)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(body)).NotTo(ContainSubstring("agent-icon-private-sentinel"))
	Expect(string(body)).NotTo(ContainSubstring("<svg"))
	Expect(string(body)).NotTo(ContainSubstring(`\u003csvg`))
	Expect(string(body)).NotTo(ContainSubstring("icon_svg"))
}
