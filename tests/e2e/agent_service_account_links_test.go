package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Agent service account links", func() {
	var (
		factory  *bootstrap.StorageFactory
		store    *storageadapter.Adapter
		db       *sql.DB
		admin    *bootstrap.TestServer
		enduser  *bootstrap.TestServer
		logs     *bootstrap.BufferedLogCapture
		cast     *fixtures.AgentSelfGrantCast
		operator string
		path     string
		links    map[string]string
	)

	call := func(method, target string, body any, status int, prefer ...string) helpers.CapturedResponse {
		var reader io.Reader
		headers := map[string]string{}
		if body != nil {
			encoded, err := json.Marshal(body)
			Expect(err).To(Succeed())
			reader = bytes.NewReader(encoded)
			headers["Content-Type"] = "application/json"
		}
		if len(prefer) > 0 {
			headers["Prefer"] = prefer[0]
		}
		response, err := admin.DirectRequest(method, target, operator, headers, reader)
		Expect(err).To(Succeed())
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		raw, err := io.ReadAll(response.Body)
		Expect(err).To(Succeed())
		Expect(response.StatusCode).To(Equal(status), string(raw))
		return helpers.CapturedResponse{StatusCode: response.StatusCode, Header: response.Header.Clone(), Body: raw}
	}
	object := func(response helpers.CapturedResponse) map[string]any {
		body, err := response.Object()
		Expect(err).To(Succeed())
		return body
	}
	expectLinks := func(agent map[string]any, agentID string, expected map[string]string) {
		Expect(agent).To(HaveKeyWithValue("id", agentID))
		values := make(map[string]any, len(expected))
		for serviceID, accountID := range expected {
			values[serviceID] = accountID
		}
		Expect(agent).To(HaveKeyWithValue("service_account_links", values))
	}
	selector := func(externalID string) string {
		return "/api/agents?external_id=" + url.QueryEscape(externalID)
	}
	list := func(target string) []map[string]any {
		response := call(http.MethodGet, target, nil, http.StatusOK)
		var agents []map[string]any
		Expect(json.Unmarshal(response.Body, &agents)).To(Succeed())
		Expect(agents).NotTo(BeNil())
		return agents
	}
	readAgent := func(agentID, externalID string, expected map[string]string) map[string]any {
		body := object(call(http.MethodGet, "/api/agents/"+agentID, nil, http.StatusOK))
		expectLinks(body, agentID, expected)
		Expect(list(selector(externalID))).To(ConsistOf(body))
		Expect(list("/api/agents")).To(ContainElement(body))
		return body
	}
	account := func(serviceID, canonicalID string, scopes []string) string {
		jwt := fixtures.ServiceAccountTokenT1()
		response := call(http.MethodPost, helpers.ServiceAccountsPath(serviceID),
			fixtures.ServiceAccountCreateBody(canonicalID, scopes, jwt), http.StatusCreated)
		Expect(response).NotTo(helpers.ContainJWTMaterial(jwt))
		body := object(response)
		accountID, err := id.ParseServiceAccountID(body["id"].(string))
		Expect(err).To(Succeed())
		return accountID.String()
	}
	agentTimes := func(agentID string) [2]time.Time {
		var times [2]time.Time
		Expect(db.QueryRowContext(context.Background(), `SELECT created_at, updated_at FROM agents WHERE id = $1`, agentID).
			Scan(&times[0], &times[1])).To(Succeed())
		return times
	}
	grantRow := func() map[string]any {
		var grantID, selections string
		var version int64
		var validUntil sql.NullTime
		var createdAt, updatedAt time.Time
		Expect(db.QueryRowContext(context.Background(), `SELECT id, version, granted_permission_sets::text, valid_until, created_at, updated_at
			FROM user_grants WHERE principal_kind = 'agent' AND principal = $1 AND agent_id = $2`, cast.AgentID.String(), cast.AgentID.String()).
			Scan(&grantID, &version, &selections, &validUntil, &createdAt, &updatedAt)).To(Succeed())
		return map[string]any{"id": grantID, "version": version, "selections": selections, "valid_until": validUntil, "created_at": createdAt, "updated_at": updatedAt}
	}
	audits := func(prefix string) []map[string]any {
		records, err := logs.Records()
		Expect(err).To(Succeed())
		var mutations []map[string]any
		for _, record := range records {
			event, _ := record["event"].(string)
			if strings.HasPrefix(event, prefix) {
				mutations = append(mutations, record)
			}
		}
		return mutations
	}
	grantSelection := func() map[string]any {
		return map[string]any{"granted_permission_sets": []map[string]any{{
			"permission_set_id": cast.OperatorID.String(), "granted_capability_ids": []string{cast.WriteID.String()},
		}}}
	}
	expectGrant := func(saved helpers.CapturedResponse, row map[string]any) {
		current := call(http.MethodGet, path+"/self-grant", nil, http.StatusOK)
		Expect(current.Body).To(Equal(saved.Body))
		Expect(current.Header.Get("ETag")).To(Equal(saved.Header.Get("ETag")))
		Expect(grantRow()).To(Equal(row))
	}

	BeforeEach(func() {
		factory, store, db, admin, enduser, cast = nil, nil, nil, nil, nil, nil
		operator = fixtures.AdminPrincipal().String()
		logger, capture := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
		logs = capture
		factory = bootstrap.NewStorageFactory(logger)
		var err error
		store, err = factory.NewTestStorage()
		Expect(err).To(Succeed())
		db, err = sql.Open("pgx", bootstrap.ConnectionURLForStorage(store))
		Expect(err).To(Succeed())
		config := fixtures.DefaultOAuth2Config()
		config.Storage.Postgres.ConnectionURL = bootstrap.ConnectionURLForStorage(store)
		builder, err := bootstrap.NewTestServerBuilder(config, store, bootstrap.NewServerFactory(config, logger), logger)
		Expect(err).To(Succeed())
		enduser, err = builder.Build()
		Expect(err).To(Succeed())
		admin, err = bootstrap.NewAdminTestServer(enduser.App(), logger)
		Expect(err).To(Succeed())
		cast, err = fixtures.SeedAgentSelfGrantCast(admin, operator)
		Expect(err).To(Succeed())
		path = "/api/agents/" + cast.AgentID.String()
		links = map[string]string{cast.PlatformID.String(): cast.AccountID.String()}
		logs.Reset()
	})

	AfterEach(func() {
		if admin != nil {
			admin.Close()
		}
		if enduser != nil {
			enduser.Close()
		}
		if db != nil {
			Expect(db.Close()).To(Succeed())
		}
		if store != nil {
			Expect(factory.CloseStorage(store)).To(Succeed())
		}
	})

	Context("when an operator explicitly chooses accounts independently of grants", func() {
		// Scenario 2.1 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 2)
		It("keeps the agent UUID and the exact links across create, read, update and reconciliation", example("agent-registration.account-links.replace"), func() {
			secondID := account(cast.PlatformID.String(), "platform-reader", []string{"read"})
			definition := cast.AgentDefinition(links)
			definition["external_id"] = "platform/linked-triage"
			created := object(call(http.MethodPost, "/api/agents", definition, http.StatusCreated))
			agentID, err := id.ParseAgentID(created["id"].(string))
			Expect(err).To(Succeed())
			expectLinks(created, agentID.String(), links)
			Expect(readAgent(agentID.String(), "platform/linked-triage", links)).To(Equal(created))

			By("replacing, rather than merging, the account choice on ordinary PUT")
			replacement := map[string]string{cast.PlatformID.String(): secondID}
			definition["service_account_links"] = replacement
			updated := object(call(http.MethodPut, "/api/agents/"+agentID.String(), definition, http.StatusOK))
			expectLinks(updated, agentID.String(), replacement)
			Expect(updated["created_at"]).To(Equal(created["created_at"]))
			readAgent(agentID.String(), "platform/linked-triage", replacement)

			By("reconciling the same UUID and replaying without a timestamp or audit mutation")
			definition["service_account_links"] = links
			reconciled := object(call(http.MethodPut, selector("platform/linked-triage"), definition, http.StatusOK))
			expectLinks(reconciled, agentID.String(), links)
			Expect(reconciled["created_at"]).To(Equal(created["created_at"]))
			Expect(audits("agents.agent.")).NotTo(BeEmpty())
			times := agentTimes(agentID.String())
			logs.Reset()
			Expect(object(call(http.MethodPut, selector("platform/linked-triage"), definition, http.StatusOK))).To(Equal(reconciled))
			Expect(readAgent(agentID.String(), "platform/linked-triage", links)).To(Equal(reconciled))
			Expect(agentTimes(agentID.String())).To(Equal(times))
			Expect(audits("agents.agent.")).To(BeEmpty())

			By("clearing existing links with omission, null and an empty map on both replacement paths")
			for _, target := range []string{"/api/agents/" + agentID.String(), selector("platform/linked-triage")} {
				for _, clearing := range []string{"omitted", "null", "empty"} {
					definition["service_account_links"] = links
					call(http.MethodPut, target, definition, http.StatusOK)
					readAgent(agentID.String(), "platform/linked-triage", links)
					switch clearing {
					case "omitted":
						delete(definition, "service_account_links")
					case "null":
						definition["service_account_links"] = nil
					case "empty":
						definition["service_account_links"] = map[string]string{}
					}
					cleared := object(call(http.MethodPut, target, definition, http.StatusOK))
					expectLinks(cleared, agentID.String(), nil)
					readAgent(agentID.String(), "platform/linked-triage", nil)
				}
			}

			By("accepting the same explicit map on the reconciliation create branch")
			definition["external_id"] = "platform/reconciled-triage"
			definition["service_account_links"] = replacement
			response := call(http.MethodPut, selector("platform/reconciled-triage"), definition, http.StatusCreated)
			newAgent := object(response)
			newID, err := id.ParseAgentID(newAgent["id"].(string))
			Expect(err).To(Succeed())
			Expect(newID).NotTo(Equal(agentID))
			Expect(response.Header.Get("Location")).To(Equal("/api/agents/" + newID.String()))
			expectLinks(newAgent, newID.String(), replacement)
			readAgent(newID.String(), "platform/reconciled-triage", replacement)
		})

		// Scenario 2.2 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 2)
		It("selects no account by itself and refuses missing or foreign accounts without a partial write", example("agent-registration.account-links.explicit-only"), func() {
			accounts := call(http.MethodGet, helpers.ServiceAccountsPath(cast.PlatformID.String()), nil, http.StatusOK)
			Expect(accounts.ServiceAccounts()).To(HaveLen(1))
			for index, clearing := range []string{"omitted", "null", "empty"} {
				definition := cast.AgentDefinition(nil)
				externalID := "platform/unlinked-" + strconv.Itoa(index)
				definition["external_id"] = externalID
				switch clearing {
				case "null":
					definition["service_account_links"] = nil
				case "empty":
					definition["service_account_links"] = map[string]string{}
				}
				created := object(call(http.MethodPost, "/api/agents", definition, http.StatusCreated))
				agentID := created["id"].(string)
				expectLinks(created, agentID, nil)
				readAgent(agentID, externalID, nil)
			}

			otherBody := fixtures.AgentGrantPlatformBody()
			otherBody["canonical_id"] = "other-platform"
			other := object(call(http.MethodPost, "/api/services", otherBody, http.StatusCreated))
			otherService := other["id"].(string)
			foreignAccount := account(otherService, "foreign-triage", []string{"read"})
			call(http.MethodPut, path, cast.AgentDefinition(links), http.StatusOK)
			before := readAgent(cast.AgentID.String(), "platform/triage-bot", links)
			times := agentTimes(cast.AgentID.String())
			invalid := []struct {
				name    string
				links   map[string]string
				message string
			}{
				{"invalid-key", map[string]string{"not-a-uuid": cast.AccountID.String()}, "service_account_links keys and values must be UUIDs"},
				{"invalid-value", map[string]string{cast.PlatformID.String(): "not-a-uuid"}, "service_account_links keys and values must be UUIDs"},
				{"canonical-key", map[string]string{"platform": cast.AccountID.String()}, "service_account_links keys and values must be UUIDs"},
				{"canonical-value", map[string]string{cast.PlatformID.String(): "platform-triage"}, "service_account_links keys and values must be UUIDs"},
				{"missing-account", map[string]string{cast.PlatformID.String(): id.NewServiceAccountID().String()}, "is not an account of service " + cast.PlatformID.String()},
				{"foreign-account", map[string]string{cast.PlatformID.String(): foreignAccount}, "is not an account of service " + cast.PlatformID.String()},
				{"mixed-map", map[string]string{cast.PlatformID.String(): cast.AccountID.String(), otherService: cast.AccountID.String()}, "is not an account of service " + otherService},
			}
			for _, variant := range invalid {
				By("rejecting " + variant.name + " atomically on create, update and both reconciliation branches")
				definition := cast.AgentDefinition(variant.links)
				definition["display_name"] = "Must not be persisted"
				newExternalID := "platform/invalid-" + variant.name
				for _, target := range []struct{ method, path, externalID string }{
					{http.MethodPost, "/api/agents", newExternalID},
					{http.MethodPut, selector(newExternalID), newExternalID},
					{http.MethodPut, path, "platform/triage-bot"},
					{http.MethodPut, selector("platform/triage-bot"), "platform/triage-bot"},
				} {
					definition["external_id"] = target.externalID
					response := call(target.method, target.path, definition, http.StatusBadRequest)
					failure, err := response.Error()
					Expect(err).To(Succeed())
					Expect(failure.Error).To(Equal("validation failed"))
					Expect(failure.Message).To(ContainSubstring(variant.message))
					Expect(readAgent(cast.AgentID.String(), "platform/triage-bot", links)).To(Equal(before))
					Expect(agentTimes(cast.AgentID.String())).To(Equal(times))
					Expect(list(selector(newExternalID))).To(BeEmpty())
				}
			}
		})

		// Scenario 2.3 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 2)
		It("allows changing or removing a link without changing the saved grant", example("agent-registration.account-links.grant-independent"), func() {
			smallerAccount := account(cast.PlatformID.String(), "platform-read-only", []string{"read"})
			call(http.MethodPut, path, cast.AgentDefinition(links), http.StatusOK)
			expiry := time.Now().UTC().Add(3 * time.Second).Truncate(time.Second)
			selection := grantSelection()
			selection["valid_until"] = expiry
			saved := call(http.MethodPut, path+"/self-grant", selection, http.StatusCreated)
			Expect(object(saved)).To(HaveKeyWithValue("valid_until", expiry.Format(time.RFC3339)))
			Expect(saved.Header.Get("ETag")).To(MatchRegexp(`^"[^"\r\n]+"$`))
			body := object(saved)
			Expect(body["granted_permission_sets"]).To(ConsistOf(
				map[string]any{"permission_set_id": cast.ReaderID.String(), "granted_capability_ids": []any{cast.ReadID.String()}},
				map[string]any{"permission_set_id": cast.OperatorID.String(), "granted_capability_ids": []any{cast.ReadID.String(), cast.WriteID.String()}},
			))
			row := grantRow()
			expectGrant(saved, row)
			readAgent(cast.AgentID.String(), "platform/triage-bot", links)

			By("keeping the saved grant unchanged when its linked account is renamed")
			accountPath := helpers.ServiceAccountPath(cast.PlatformID.String(), cast.AccountID.String())
			logs.Reset()
			call(http.MethodPut, accountPath, map[string]any{
				"canonical_id": "platform-incident-triage", "scopes": []string{"read", "write", "drive"},
			}, http.StatusOK)
			expectGrant(saved, row)
			Expect(audits("consent.agent_grant.")).To(BeEmpty())

			By("keeping deletion protection and the saved grant after expiry")
			Eventually(time.Now, 10*time.Second, 100*time.Millisecond).Should(BeTemporally(">", expiry))
			expectGrant(saved, row)
			response := call(http.MethodDelete, accountPath, nil, http.StatusConflict)
			Expect(response.Error()).To(Equal(helpers.ServiceAccountError{Error: "conflict", Message: "service account is linked by an agent"}))
			Expect(object(call(http.MethodGet, accountPath, nil, http.StatusOK))).To(HaveKeyWithValue("id", cast.AccountID.String()))

			By("allowing smaller-ceiling rebinding and removal without rewriting the expired grant")
			logs.Reset()
			for _, desired := range []map[string]string{{cast.PlatformID.String(): smallerAccount}, {}} {
				updated := object(call(http.MethodPut, path, cast.AgentDefinition(desired), http.StatusOK))
				expectLinks(updated, cast.AgentID.String(), desired)
				readAgent(cast.AgentID.String(), "platform/triage-bot", desired)
				expectGrant(saved, row)
				Expect(audits("consent.agent_grant.")).To(BeEmpty())
			}
			call(http.MethodDelete, accountPath, nil, http.StatusNoContent)
			call(http.MethodGet, accountPath, nil, http.StatusNotFound)
			expectGrant(saved, row)
		})

		// Scenario 2.4 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 2)
		It("refuses to delete a linked account with 409 until every link is removed", example("service-accounts.remove.linked"), func() {
			call(http.MethodPut, path, cast.AgentDefinition(links), http.StatusOK)
			definition := cast.AgentDefinition(links)
			definition["external_id"] = "platform/second-linked-agent"
			second := object(call(http.MethodPost, "/api/agents", definition, http.StatusCreated))
			secondPath := "/api/agents/" + second["id"].(string)
			accountPath := helpers.ServiceAccountPath(cast.PlatformID.String(), cast.AccountID.String())
			call(http.MethodGet, path+"/self-grant", nil, http.StatusNotFound)
			call(http.MethodGet, secondPath+"/self-grant", nil, http.StatusNotFound)
			refuseDeletion := func() {
				response := call(http.MethodDelete, accountPath, nil, http.StatusConflict)
				Expect(response.Error()).To(Equal(helpers.ServiceAccountError{Error: "conflict", Message: "service account is linked by an agent"}))
				Expect(object(call(http.MethodGet, accountPath, nil, http.StatusOK))).To(HaveKeyWithValue("id", cast.AccountID.String()))
			}
			By("protecting accounts referenced by agents with no self-grant")
			refuseDeletion()
			readAgent(cast.AgentID.String(), "platform/triage-bot", links)
			readAgent(second["id"].(string), "platform/second-linked-agent", links)

			By("refusing deletion while the final link remains without a self-grant")
			definition["service_account_links"] = map[string]string{}
			call(http.MethodPut, secondPath, definition, http.StatusOK)
			readAgent(second["id"].(string), "platform/second-linked-agent", nil)
			refuseDeletion()
			call(http.MethodPut, path, cast.AgentDefinition(map[string]string{}), http.StatusOK)
			readAgent(cast.AgentID.String(), "platform/triage-bot", nil)
			call(http.MethodDelete, accountPath, nil, http.StatusNoContent)
			call(http.MethodGet, accountPath, nil, http.StatusNotFound)
			Expect(call(http.MethodGet, helpers.ServiceAccountsPath(cast.PlatformID.String()), nil, http.StatusOK).ServiceAccounts()).To(BeEmpty())
		})

		// Scenario 2.5 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 2)
		It("keeps the link to the same account UUID after a rename", example("service-accounts.change.rename-linked"), func() {
			call(http.MethodPut, path, cast.AgentDefinition(links), http.StatusOK)
			agent := readAgent(cast.AgentID.String(), "platform/triage-bot", links)
			times := agentTimes(cast.AgentID.String())
			accountPath := helpers.ServiceAccountPath(cast.PlatformID.String(), cast.AccountID.String())
			original := object(call(http.MethodGet, accountPath, nil, http.StatusOK))
			logs.Reset()
			renamed := object(call(http.MethodPut, accountPath, map[string]any{
				"canonical_id": "platform-incident-triage", "scopes": []string{"read", "write", "drive"},
			}, http.StatusOK))
			Expect(renamed["id"]).To(Equal(cast.AccountID.String()))
			Expect(renamed["canonical_id"]).To(Equal("platform-incident-triage"))
			Expect(renamed["credential_summary"]).To(Equal(original["credential_summary"]))
			Expect(object(call(http.MethodGet, helpers.ServiceAccountPath(cast.PlatformID.String(), "platform-incident-triage"), nil, http.StatusOK))).To(Equal(renamed))
			call(http.MethodGet, helpers.ServiceAccountPath(cast.PlatformID.String(), "platform-triage"), nil, http.StatusNotFound)
			Expect(readAgent(cast.AgentID.String(), "platform/triage-bot", links)).To(Equal(agent))
			canonical := object(call(http.MethodGet, path, nil, http.StatusOK, "reference-id=canonical"))
			expectLinks(canonical, cast.AgentID.String(), links)
			Expect(agentTimes(cast.AgentID.String())).To(Equal(times))
			Expect(audits("consent.agent_grant.")).To(BeEmpty())
			Expect(audits("agents.agent.")).To(BeEmpty())
		})
	})
})
