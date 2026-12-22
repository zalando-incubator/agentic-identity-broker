package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Agent self-grant validation", func() {
	var (
		storageFactory *bootstrap.StorageFactory
		stores         []*storageadapter.Adapter
		storeB         *storageadapter.Adapter
		admin, enduser *bootstrap.TestServer
		adminB, userB  *bootstrap.TestServer
		cast           *fixtures.AgentSelfGrantCast
		principal      string
		agentPath      string
		grantPath      string
		accountPath    string
		links          map[string]string
	)

	call := func(server *bootstrap.TestServer, method, path string, body any, status int) helpers.CapturedResponse {
		var reader io.Reader
		headers := map[string]string{}
		if body != nil {
			raw, ok := body.([]byte)
			if !ok {
				var err error
				raw, err = json.Marshal(body)
				Expect(err).To(Succeed())
			}
			reader = bytes.NewReader(raw)
			headers["Content-Type"] = "application/json"
		}
		response, err := server.DirectRequest(method, path, principal, headers, reader)
		Expect(err).To(Succeed())
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		raw, err := io.ReadAll(response.Body)
		Expect(err).To(Succeed())
		Expect(response.StatusCode).To(Equal(status), string(raw))
		return helpers.CapturedResponse{StatusCode: response.StatusCode, Body: raw, Header: response.Header.Clone()}
	}
	put := func(body any, status int) helpers.CapturedResponse {
		return call(admin, http.MethodPut, grantPath, body, status)
	}
	read := func() helpers.CapturedResponse {
		return call(admin, http.MethodGet, grantPath, nil, http.StatusOK)
	}
	decode := func(response helpers.CapturedResponse) selfGrantBody {
		var body selfGrantBody
		Expect(json.Unmarshal(response.Body, &body)).To(Succeed())
		Expect(response.Header.Get("ETag")).To(MatchRegexp(`^"[^"\r\n]+"$`))
		return body
	}
	entry := func(set string, capabilities ...string) selfGrantEntry {
		return selfGrantEntry{PermissionSetID: set, GrantedCapabilityIDs: capabilities}
	}
	selection := func(capabilities ...string) selfGrantBody {
		return selfGrantBody{GrantedPermissionSets: []selfGrantEntry{entry(cast.OperatorID.String(), capabilities...)}}
	}
	expectSame := func(saved, current helpers.CapturedResponse) {
		Expect(current.Body).To(Equal(saved.Body))
		Expect(current.Header.Get("ETag")).To(Equal(saved.Header.Get("ETag")))
	}
	expectValidation := func(response helpers.CapturedResponse, message string) {
		var body helpers.ServiceAccountError
		Expect(json.Unmarshal(response.Body, &body)).To(Succeed())
		Expect(body.Error).To(Equal("validation failed"))
		Expect(body.Message).To(Equal(message))
	}
	updateAgent := func(body map[string]any) {
		call(admin, http.MethodPut, agentPath, body, http.StatusOK)
	}
	updateSet := func(set, canonical string, capabilities ...fixtures.CapabilityEntryBody) {
		call(admin, http.MethodPut, "/api/permission-sets/"+set, fixtures.PermissionSetBody{
			CanonicalID: canonical, Name: canonical, Description: "Platform access", Capabilities: capabilities,
		}, http.StatusOK)
	}
	updateCeiling := func(scopes ...string) {
		call(admin, http.MethodPut, accountPath, fixtures.ServiceAccountUpdateBody(scopes, ""), http.StatusOK)
	}
	start := func(store *storageadapter.Adapter) (*bootstrap.TestServer, *bootstrap.TestServer) {
		logger := bootstrap.TestLogger(slog.LevelInfo)
		config := fixtures.DefaultOAuth2Config()
		config.Storage.Postgres.ConnectionURL = bootstrap.ConnectionURLForStorage(stores[0])
		builder, err := bootstrap.NewTestServerBuilder(config, store, bootstrap.NewServerFactory(config, logger), logger)
		Expect(err).To(Succeed())
		user, err := builder.Build()
		Expect(err).To(Succeed())
		operator, err := bootstrap.NewAdminTestServer(user.App(), logger)
		Expect(err).To(Succeed())
		return operator, user
	}

	BeforeEach(func() {
		admin, enduser, adminB, userB, cast = nil, nil, nil, nil, nil
		stores, storeB = nil, nil
		principal = fixtures.AdminPrincipal().String()
		storageFactory = bootstrap.NewStorageFactory(bootstrap.TestLogger(slog.LevelInfo))
		store, err := storageFactory.NewTestStorage()
		Expect(err).To(Succeed())
		stores = append(stores, store)
		admin, enduser = start(store)
		cast, err = fixtures.SeedAgentSelfGrantCast(admin, principal)
		Expect(err).To(Succeed())
		agentPath = "/api/agents/" + cast.AgentID.String()
		grantPath = agentPath + "/self-grant"
		accountPath = "/api/services/" + cast.PlatformID.String() + "/service-accounts/" + cast.AccountID.String()
		links = map[string]string{cast.PlatformID.String(): cast.AccountID.String()}
	})

	AfterEach(func() {
		for _, server := range []*bootstrap.TestServer{adminB, userB, admin, enduser} {
			if server != nil {
				server.Close()
			}
		}
		if storeB != nil {
			Expect(storeB.Close(context.Background())).To(Succeed())
		}
		for _, store := range stores {
			Expect(storageFactory.CloseStorage(store)).To(Succeed())
		}
	})

	Context("when an administrator repairs links and scope ceilings", func() {
		// Scenario 3.1 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 3)
		It("refuses a mandatory capability on an unlinked service and accepts it once linked", example("agent-registration.self-grant.link-required"), func() {
			refused := put(selfGrantBody{}, http.StatusBadRequest)
			expectValidation(refused, "mandatory capability requires an account link for service "+cast.PlatformID.String())
			call(admin, http.MethodGet, grantPath, nil, http.StatusNotFound)
			agent := call(admin, http.MethodGet, agentPath, nil, http.StatusOK)
			var body struct {
				Links map[string]string `json:"service_account_links"`
			}
			Expect(json.Unmarshal(agent.Body, &body)).To(Succeed())
			Expect(body.Links).To(BeEmpty(), "the sole account must not be selected implicitly")
			updateAgent(cast.AgentDefinition(links))
			saved := put(selfGrantBody{}, http.StatusCreated)
			Expect(decode(saved).GrantedPermissionSets).To(Equal([]selfGrantEntry{entry(cast.ReaderID.String(), cast.ReadID.String())}))
			expectSame(saved, read())
		})

		// Scenario 3.2 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 3)
		It("saves an optional capability on an unlinked service without creating a link", example("agent-registration.self-grant.optional-unlinked"), func() {
			updateSet(cast.ReaderID.String(), "reader", fixtures.Optional(cast.ReadID.String()))
			definition := cast.AgentDefinition(nil)
			definition["service_requirements"] = []fixtures.AgentServiceRequirementBody{{
				ServiceID: cast.PlatformID.String(), RequirementType: "mandatory", RequiredScopes: []string{"read", "write"},
			}}
			updateAgent(definition)
			requested := selfGrantBody{GrantedPermissionSets: []selfGrantEntry{entry(cast.ReaderID.String(), cast.ReadID.String())}}
			saved := put(requested, http.StatusCreated)
			Expect(decode(saved).GrantedPermissionSets).To(Equal(requested.GrantedPermissionSets), "the unselected optional Operator set must contribute no mandatory Read or required link")
			expectSame(saved, read())
			agent := call(admin, http.MethodGet, agentPath, nil, http.StatusOK)
			var body struct {
				Links map[string]string `json:"service_account_links"`
			}
			Expect(json.Unmarshal(agent.Body, &body)).To(Succeed())
			Expect(body.Links).To(BeEmpty(), "neither the mandatory service requirement nor the optional capability selects an account")
		})

		// Scenario 3.3 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 3)
		It("refuses scopes outside the linked ceiling literally and accepts the exact scope", example("agent-registration.self-grant.ceiling"), func() {
			updateAgent(cast.AgentDefinition(links))
			updateSet(cast.OperatorID.String(), "operator", fixtures.Mandatory(cast.ReadID.String()), fixtures.Optional(cast.WriteID.String()), fixtures.Optional(cast.DriveReadID.String()))
			message := "granted scopes exceed account ceiling for service " + cast.PlatformID.String()
			expectValidation(put(selection(cast.DriveReadID.String()), http.StatusBadRequest), message)
			call(admin, http.MethodGet, grantPath, nil, http.StatusNotFound)
			updateCeiling("read", "write", "drive", "drive.readonly")
			saved := put(selection(cast.DriveReadID.String()), http.StatusCreated)
			Expect(decode(saved).GrantedPermissionSets).To(ConsistOf(entry(cast.ReaderID.String(), cast.ReadID.String()), entry(cast.OperatorID.String(), cast.ReadID.String(), cast.DriveReadID.String())))
			expectSame(saved, read())

			By("checking the raw read/write union rather than intersecting with the agent's read-only requirement")
			definition := cast.AgentDefinition(links)
			definition["service_requirements"] = []fixtures.AgentServiceRequirementBody{{
				ServiceID: cast.PlatformID.String(), RequirementType: "mandatory", RequiredScopes: []string{"read"},
			}}
			updateAgent(definition)
			updateCeiling("read")
			expectValidation(put(selection(cast.WriteID.String()), http.StatusBadRequest), message)
			expectSame(saved, read())
			updateCeiling("read", "write")
			repaired := put(selection(cast.WriteID.String()), http.StatusOK)
			Expect(decode(repaired).GrantedPermissionSets).To(ConsistOf(entry(cast.ReaderID.String(), cast.ReadID.String()), entry(cast.OperatorID.String(), cast.ReadID.String(), cast.WriteID.String())))
			expectSame(repaired, read())
		})
	})

	Context("when definitions change after a grant is saved", func() {
		// Scenario 3.4 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 3)
		It("returns the saved capability IDs after a set or declaration broadens", example("agent-registration.self-grant.saved-selection"), func() {
			definition := cast.AgentDefinition(links)
			declarations := definition["permission_sets"].([]fixtures.AgentPermissionSetBody)
			declarations[1].Capabilities = []fixtures.CapabilityEntryBody{fixtures.Mandatory(cast.ReadID.String())}
			updateAgent(definition)
			saved := put(selection(cast.ReadID.String()), http.StatusCreated)
			Expect(decode(saved).GrantedPermissionSets).To(ConsistOf(entry(cast.ReaderID.String(), cast.ReadID.String()), entry(cast.OperatorID.String(), cast.ReadID.String())))
			updateSet(cast.OperatorID.String(), "operator", fixtures.Mandatory(cast.ReadID.String()), fixtures.Optional(cast.WriteID.String()), fixtures.Optional(cast.DriveReadID.String()))
			expectSame(saved, read())
			updateAgent(cast.AgentDefinition(links))
			expectSame(saved, read())
			Expect(decode(read()).GrantedPermissionSets).To(ConsistOf(entry(cast.ReaderID.String(), cast.ReadID.String()), entry(cast.OperatorID.String(), cast.ReadID.String())))
		})

		// Scenario 3.5 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 3)
		It("allows a declaration change that makes the grant stale and refuses the stale rewrite", example("agent-registration.self-grant.stale-declaration"), func() {
			updateAgent(cast.AgentDefinition(links))
			saved := put(selection(cast.WriteID.String()), http.StatusCreated)
			definition := cast.AgentDefinition(links)
			declarations := definition["permission_sets"].([]fixtures.AgentPermissionSetBody)
			declarations[1].Capabilities = []fixtures.CapabilityEntryBody{fixtures.Mandatory(cast.ReadID.String())}
			updateAgent(definition)
			expectSame(saved, read())
			refused := put(saved.Body, http.StatusBadRequest)
			expectValidation(refused, "capability "+cast.WriteID.String()+" is not effective for the agent in permission set "+cast.OperatorID.String())
			expectSame(saved, read())
			repaired := put(selfGrantBody{}, http.StatusOK)
			Expect(decode(repaired).GrantedPermissionSets).To(Equal([]selfGrantEntry{entry(cast.ReaderID.String(), cast.ReadID.String())}))

			By("requiring explicit repair after a declaration makes Write mandatory")
			definition = cast.AgentDefinition(links)
			declarations = definition["permission_sets"].([]fixtures.AgentPermissionSetBody)
			declarations[0].Capabilities = []fixtures.CapabilityEntryBody{fixtures.Mandatory(cast.ReadID.String()), fixtures.Mandatory(cast.WriteID.String())}
			updateSet(cast.ReaderID.String(), "reader", fixtures.Mandatory(cast.ReadID.String()), fixtures.Optional(cast.WriteID.String()))
			updateAgent(definition)
			expectSame(repaired, read())
			completed := put(selfGrantBody{}, http.StatusOK)
			Expect(decode(completed).GrantedPermissionSets).To(Equal([]selfGrantEntry{entry(cast.ReaderID.String(), cast.ReadID.String(), cast.WriteID.String())}))
			Expect(completed.Header.Get("ETag")).NotTo(Equal(repaired.Header.Get("ETag")))
			expectSame(completed, read())
		})

		Context("with another production broker sharing the database", func() {
			BeforeEach(func() {
				logger := bootstrap.TestLogger(slog.LevelInfo)
				config := fixtures.DefaultOAuth2Config()
				config.Storage.Postgres.ConnectionURL = bootstrap.ConnectionURLForStorage(stores[0])
				var err error
				storeB, err = storageadapter.NewAdapter(&config.Storage, logger)
				Expect(err).To(Succeed())
				adminB, userB = start(storeB)
			})

			// Scenario 3.6 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 3)
			It("allows lowering the ceiling or widening a capability and refuses the next rewrite", example("agent-registration.self-grant.stale-ceiling"), func() {
				updateAgent(cast.AgentDefinition(links))
				saved := put(selection(cast.WriteID.String()), http.StatusCreated)
				Expect(decode(saved).GrantedPermissionSets).To(ConsistOf(entry(cast.ReaderID.String(), cast.ReadID.String()), entry(cast.OperatorID.String(), cast.ReadID.String(), cast.WriteID.String())))
				updateCeiling("read")
				expectSame(saved, read())
				message := "granted scopes exceed account ceiling for service " + cast.PlatformID.String()
				expectValidation(put(saved.Body, http.StatusBadRequest), message)
				expectSame(saved, read())
				updateCeiling("read", "write")
				expectSame(saved, put(saved.Body, http.StatusOK))

				By("warming A's shared capability resolver through the computed permission-set service view")
				setPath := "/api/permission-sets/" + cast.OperatorID.String()
				warm := call(admin, http.MethodGet, setPath, nil, http.StatusOK)
				var set struct {
					ServiceScopes []fixtures.CapabilityServiceScopeBody `json:"service_scopes"`
				}
				Expect(json.Unmarshal(warm.Body, &set)).To(Succeed())
				Expect(set.ServiceScopes).To(HaveLen(1))
				Expect(set.ServiceScopes[0].Scopes).To(ConsistOf("read", "write"))

				groupPath := "/api/capability-groups/" + cast.GroupID.String()
				current := call(adminB, http.MethodGet, groupPath, nil, http.StatusOK)
				var group fixtures.CapabilityGroupResponseBody
				Expect(json.Unmarshal(current.Body, &group)).To(Succeed())
				replacement := fixtures.CapabilityGroupBody{CanonicalID: "platform", Name: group.Name, Description: group.Description}
				for _, capability := range group.Capabilities {
					body := fixtures.CapabilityBody{ID: &capability.ID, CanonicalID: capability.CanonicalID, Name: capability.Name, Description: capability.Description, ReadOnly: &capability.ReadOnly, ServiceScopes: capability.ServiceScopes}
					if capability.ID == cast.WriteID.String() {
						body.ServiceScopes = []fixtures.CapabilityServiceScopeBody{{ServiceID: cast.PlatformID.String(), Scopes: []string{"write", "drive.readonly"}}}
					}
					replacement.Capabilities = append(replacement.Capabilities, body)
				}
				call(adminB, http.MethodPut, groupPath, replacement, http.StatusOK)
				fresh := call(adminB, http.MethodGet, setPath, nil, http.StatusOK)
				Expect(json.Unmarshal(fresh.Body, &set)).To(Succeed())
				Expect(set.ServiceScopes[0].Scopes).To(ConsistOf("read", "write", "drive.readonly"))
				stale := call(admin, http.MethodGet, setPath, nil, http.StatusOK)
				Expect(json.Unmarshal(stale.Body, &set)).To(Succeed())
				Expect(set.ServiceScopes[0].Scopes).To(ConsistOf("read", "write"), "A must still exercise the warmed TTL resolver, not a direct group read")
				expectSame(saved, read())
				expectValidation(put(saved.Body, http.StatusBadRequest), message)
				expectSame(saved, read())
				updateCeiling("read", "write", "drive.readonly")
				expectSame(saved, put(saved.Body, http.StatusOK))
			})
		})
	})
})
