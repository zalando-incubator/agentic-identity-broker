package e2e_test

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Agent grants", func() {
	var (
		ctx            = context.Background()
		storageFactory *bootstrap.StorageFactory
		testStorage    *storageadapter.Adapter
		w              *agentGrantWorld
		cast           *fixtures.AgentGrantCast
		platform       id.ServiceID
	)

	triageBody := func(sets []id.PermissionSetID, bindings map[id.ServiceID]string) map[string]any {
		return fixtures.AgentGrantBody(sets, bindings, nil)
	}
	boundToTriageAccount := func() map[id.ServiceID]string { return binding(platform, w.TriageAccount.ID) }
	updateAgent := func(agent *storage.Agent, declarations ...storage.AgentPermissionSetEntry) {
		agent.PermissionSets = declarations
		agent.UpdatedAt = time.Now().UTC()
		Expect(testStorage.Agents().Update(ctx, agent)).To(Succeed())
	}

	BeforeEach(func() {
		storageFactory = bootstrap.NewStorageFactory(bootstrap.TestLogger(slog.LevelWarn))
		var err error
		testStorage, err = storageFactory.NewTestStorage()
		Expect(err).To(Succeed())
		w = newAgentGrantWorld(testStorage)
		cast = w.Cast
		platform = cast.Platform.ID
	})

	AfterEach(func() {
		if w != nil {
			w.Close()
		}
		if testStorage != nil {
			Expect(storageFactory.CloseStorage(testStorage)).To(Succeed())
		}
	})

	Context("User Story 1 - granting an agent permission sets for its own use", func() {
		Context("when neither agent has an agent grant", func() {
			// Scenario 1 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should create the grant with the mandatory set, its coverage, the binding and a strong ETag", func() {
				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, boundToTriageAccount()))

				grant := expectAgentGrant(response, http.StatusCreated)
				Expect(response.Header.Get("ETag")).To(Equal(`"1"`))
				Expect(response.Header.Get("Location")).To(BeEmpty())
				Expect(grant.ID).NotTo(BeEmpty())
				Expect(grant.AgentID).To(Equal(cast.TriageBot.ID.String()))
				Expect(grant.PermissionSets).To(Equal(ids(cast.PlatformReader.ID)))
				Expect(grant.GrantedPermissionSets).To(Equal(map[string][]string{cast.PlatformReader.ID.String(): ids(platform)}))
				Expect(grant.ServiceAccountBindings).To(Equal(map[string]string{platform.String(): w.TriageAccount.ID}))
				Expect(grant.ValidUntil).To(BeNil())
				Expect(grant.UpdatedAt).To(Equal(grant.CreatedAt))
				Expect(w.AuditEvents()).To(Equal([]string{"consent.agent_grant.created"}))
			})

			// Scenario 4 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should answer 404 for an agent without an agent grant", func() {
				expectAgentGrantNotFound(w.Get(fixtures.PlannerBotCanonicalID))
				expectAgentGrantNotFound(w.Get(cast.PlannerBot.ID.String()))
			})

			// Scenario 5 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should answer 404 for write, read and delete under an unknown agent and store nothing", func() {
				for _, unknown := range []string{"unknown-bot", id.NewAgentID().String()} {
					expectAgentNotFound(w.Put(unknown, "", triageBody(nil, boundToTriageAccount())))
					expectAgentNotFound(w.Get(unknown))
					expectAgentNotFound(w.Delete(unknown, ""))
				}

				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
				w.ExpectNoGrant(fixtures.PlannerBotCanonicalID)
				Expect(w.AuditEvents()).To(BeEmpty())
			})

			// Scenario 6 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should refuse a permission set the agent does not declare", func() {
				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(setIDs(cast.PlatformAdmin.ID), nil))

				expectValidationFailure(response, "permission set "+cast.PlatformAdmin.ID.String()+" is not declared by the agent")
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
			})

			// Scenario 8 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should refuse a past valid_until and store a future one", func() {
				past := time.Now().Add(-time.Hour)
				refused := w.Put(fixtures.TriageBotCanonicalID, "", fixtures.AgentGrantBody(nil, boundToTriageAccount(), &past))
				expectValidationFailure(refused, "valid_until must be in the future")
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)

				future := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
				created := expectAgentGrant(w.Put(fixtures.TriageBotCanonicalID, "", fixtures.AgentGrantBody(nil, boundToTriageAccount(), &future)), http.StatusCreated)
				Expect(created.ValidUntil).NotTo(BeNil())
				stored, err := time.Parse(time.RFC3339, *created.ValidUntil)
				Expect(err).To(Succeed())
				Expect(stored).To(BeTemporally("==", future))
				read, _ := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read).To(Equal(created))
			})

			// Scenario 10 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should always include the mandatory set whether or not it is listed", func() {
				onlyOptional, etag := w.Create(fixtures.TriageBotCanonicalID, triageBody(setIDs(cast.PlatformOperator.ID), nil))
				Expect(onlyOptional.PermissionSets).To(Equal(ids(cast.PlatformReader.ID, cast.PlatformOperator.ID)))

				both := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(setIDs(cast.PlatformReader.ID, cast.PlatformOperator.ID), nil))

				Expect(expectAgentGrant(both, http.StatusOK)).To(Equal(onlyOptional))
				Expect(both.Header.Get("ETag")).To(Equal(etag))
			})

			// Scenario 14 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should answer 412 for any If-Match when no grant exists and create without one", Label("docker"), func() {
				for _, backend := range agentGrantBackends {
					withAgentGrantBackend(backend, func(world *agentGrantWorld) {
						body := triageBody(nil, binding(world.Cast.Platform.ID, world.TriageAccount.ID))
						world.Create(fixtures.TriageBotCanonicalID, body)
						Expect(world.Delete(fixtures.TriageBotCanonicalID, "").StatusCode).To(Equal(http.StatusNoContent))

						expectPreconditionFailed(world.Put(fixtures.TriageBotCanonicalID, `"1"`, body))
						world.ExpectNoGrant(fixtures.TriageBotCanonicalID)
						expectPreconditionFailed(world.Delete(fixtures.TriageBotCanonicalID, `"1"`))
						world.ExpectNoGrant(fixtures.TriageBotCanonicalID)

						_, etag := world.Create(fixtures.TriageBotCanonicalID, body)
						Expect(etag).To(Equal(`"1"`))
					})
				}
			})
		})

		Context("when an agent declares a set that scopes a service outside its service requirements", func() {
			var scoped *storage.Agent

			BeforeEach(func() {
				scoped = fixtures.AgentGrantAgent("platform-only-bot", fixtures.AgentDeclares(cast.PlatformAndWiki, storage.RequirementTypeOptional))
				scoped.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: platform, RequirementType: storage.RequirementTypeOptional, RequireAllScopes: true}}
				Expect(testStorage.Agents().Create(ctx, scoped)).To(Succeed())
			})

			// Scenario 7 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should cover only services within the agent's service requirements", func() {
				grant, _ := w.Create("platform-only-bot", triageBody(setIDs(cast.PlatformAndWiki.ID), nil))

				Expect(grant.PermissionSets).To(Equal(ids(cast.PlatformAndWiki.ID)))
				Expect(grant.GrantedPermissionSets).To(Equal(map[string][]string{cast.PlatformAndWiki.ID.String(): ids(platform)}))
				Expect(grant.ServiceAccountBindings).To(BeEmpty())
			})
		})

		Context("when triage-bot holds an agent grant bound to its own account", func() {
			var (
				created     helpers.AgentGrant
				createdETag string
			)

			BeforeEach(func() {
				created, createdETag = w.Create(fixtures.TriageBotCanonicalID, triageBody(nil, boundToTriageAccount()))
				w.Logs.Reset()
			})

			// Scenario 2 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should read the grant back with the same representation and ETag", func() {
				for _, ref := range []string{fixtures.TriageBotCanonicalID, cast.TriageBot.ID.String()} {
					read, etag := w.Read(ref)
					Expect(read).To(Equal(created))
					Expect(etag).To(Equal(createdETag))
				}
			})

			// Scenario 3 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should replace the grant whole and keep exactly one grant for the agent", func() {
				response := w.Put(cast.TriageBot.ID.String(), "", triageBody(setIDs(cast.PlatformOperator.ID), nil))

				replaced := expectAgentGrant(response, http.StatusOK)
				Expect(response.Header.Get("ETag")).To(Equal(`"2"`))
				Expect([]string{replaced.ID, replaced.CreatedAt}).To(Equal([]string{created.ID, created.CreatedAt}))
				Expect(replaced.PermissionSets).To(Equal(ids(cast.PlatformReader.ID, cast.PlatformOperator.ID)))
				Expect(replaced.ServiceAccountBindings).To(BeEmpty())
				read, etag := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read).To(Equal(replaced))
				Expect(etag).To(Equal(`"2"`))
				Expect(w.AuditEvents()).To(Equal([]string{"consent.agent_grant.replaced"}))
			})

			// Scenario 9 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should answer 200 with the same ETag and no audit record for an identical write", func() {
				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, boundToTriageAccount()))

				Expect(expectAgentGrant(response, http.StatusOK)).To(Equal(created))
				Expect(response.Header.Get("ETag")).To(Equal(createdETag))
				Expect(w.AuditEvents()).To(BeEmpty())
			})

			// Scenario 11 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should keep the stored grant when mandatory sets change and apply them on the next write", func() {
				updateAgent(cast.TriageBot,
					fixtures.AgentDeclares(cast.PlatformReader, storage.RequirementTypeMandatory),
					fixtures.AgentDeclares(cast.PlatformOperator, storage.RequirementTypeMandatory))

				read, etag := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read).To(Equal(created))
				Expect(etag).To(Equal(createdETag))

				rewritten := expectAgentGrant(w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, nil)), http.StatusOK)
				Expect(rewritten.PermissionSets).To(Equal(ids(cast.PlatformReader.ID, cast.PlatformOperator.ID)))
			})

			// Scenario 13 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
			It("should return an expired grant and renew it in place keeping id and created_at", func() {
				soon := time.Now().Add(3 * time.Second)
				expectAgentGrant(w.Put(fixtures.TriageBotCanonicalID, "", fixtures.AgentGrantBody(nil, boundToTriageAccount(), &soon)), http.StatusOK)
				w.WaitUntilExpired(fixtures.TriageBotCanonicalID)

				later := time.Now().Add(24 * time.Hour)
				renewed := expectAgentGrant(w.Put(fixtures.TriageBotCanonicalID, "", fixtures.AgentGrantBody(nil, boundToTriageAccount(), &later)), http.StatusOK)
				Expect([]string{renewed.ID, renewed.CreatedAt}).To(Equal([]string{created.ID, created.CreatedAt}))
				Expect(renewed.ValidUntil).NotTo(BeNil())

				indefinite := expectAgentGrant(w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, boundToTriageAccount())), http.StatusOK)
				Expect([]string{indefinite.ID, indefinite.CreatedAt}).To(Equal([]string{created.ID, created.CreatedAt}))
				Expect(indefinite.ValidUntil).To(BeNil())
			})
		})

		// Scenario 12 from specs/20261127-144837-agent-grants/spec.md (User Story 1)
		It("should answer 412 for a stale If-Match and carry out a current or absent one", Label("docker"), func() {
			for _, backend := range agentGrantBackends {
				withAgentGrantBackend(backend, func(world *agentGrantWorld) {
					reader := triageBody(nil, binding(world.Cast.Platform.ID, world.TriageAccount.ID))
					operator := triageBody(setIDs(world.Cast.PlatformOperator.ID), nil)
					world.Create(fixtures.TriageBotCanonicalID, reader)
					current := expectAgentGrant(world.Put(fixtures.TriageBotCanonicalID, "", operator), http.StatusOK)

					expectPreconditionFailed(world.Put(fixtures.TriageBotCanonicalID, `"1"`, reader))
					expectPreconditionFailed(world.Delete(fixtures.TriageBotCanonicalID, `"1"`))
					unchanged, etag := world.Read(fixtures.TriageBotCanonicalID)
					Expect(unchanged).To(Equal(current))
					Expect(etag).To(Equal(`"2"`))

					matched := world.Put(fixtures.TriageBotCanonicalID, `"2"`, reader)
					expectAgentGrant(matched, http.StatusOK)
					Expect(matched.Header.Get("ETag")).To(Equal(`"3"`))
					unconditional := world.Put(fixtures.TriageBotCanonicalID, "", operator)
					expectAgentGrant(unconditional, http.StatusOK)
					Expect(unconditional.Header.Get("ETag")).To(Equal(`"4"`))
					Expect(world.Delete(fixtures.TriageBotCanonicalID, `"4"`).StatusCode).To(Equal(http.StatusNoContent))
					world.ExpectNoGrant(fixtures.TriageBotCanonicalID)
					world.Create(fixtures.TriageBotCanonicalID, reader)
					Expect(world.Delete(fixtures.TriageBotCanonicalID, "").StatusCode).To(Equal(http.StatusNoContent))
					world.ExpectNoGrant(fixtures.TriageBotCanonicalID)
				})
			}
		})
	})

	Context("User Story 2 - choosing the service account explicitly for every covered service", func() {
		var wikiAccount helpers.ServiceAccount

		BeforeEach(func() {
			wikiAccount = createServiceAccount(w.Admin, fixtures.CompanyWikiCanonicalID, "wiki-triage-bot", []string{"read"}, fixtures.ServiceAccountTokenT1())
			w.Logs.Reset()
		})

		Context("when the platform service holds exactly one account", func() {
			BeforeEach(func() {
				deleted := w.AdminCall(http.MethodDelete, helpers.ServiceAccountPath(fixtures.CompanyPlatformCanonicalID, fixtures.PlatformPlannerBotAccount), "", nil)
				Expect(deleted.StatusCode).To(Equal(http.StatusNoContent), string(deleted.Body))
				Expect(listServiceAccounts(w.Admin, fixtures.CompanyPlatformCanonicalID)).To(HaveLen(1))
			})

			// Scenario 1 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should store a covered non-mandatory service without a binding and choose no account", func() {
				grant, _ := w.Create(fixtures.TriageBotCanonicalID, triageBody(nil, nil))

				Expect(grant.GrantedPermissionSets).To(Equal(map[string][]string{cast.PlatformReader.ID.String(): ids(platform)}))
				Expect(grant.ServiceAccountBindings).NotTo(BeNil())
				Expect(grant.ServiceAccountBindings).To(BeEmpty())
				read, _ := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read.ServiceAccountBindings).To(BeEmpty())
			})
		})

		Context("when neither agent has an agent grant", func() {
			// Scenario 2 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should refuse a binding for a service the grant does not cover", func() {
				bindings := map[id.ServiceID]string{platform: w.TriageAccount.ID, cast.Wiki.ID: wikiAccount.ID}

				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, bindings))

				expectValidationFailure(response, "service_account_bindings["+cast.Wiki.ID.String()+"]: service is not covered by the grant")
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
			})

			// Scenario 3 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should refuse a binding to an account of another service", func() {
				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, binding(platform, wikiAccount.ID)))

				expectValidationFailure(response, "service_account_bindings["+platform.String()+"]: service account "+wikiAccount.ID+" is not an account of this service")
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
			})

			// Scenario 4 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should refuse a binding to a non-existent account", func() {
				missing := id.NewServiceAccountID().String()

				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, binding(platform, missing)))

				expectValidationFailure(response, "service_account_bindings["+platform.String()+"]: service account "+missing+" is not an account of this service")
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
			})
		})

		Context("when triage-bot holds an agent grant bound to its own account", func() {
			var (
				created     helpers.AgentGrant
				createdETag string
			)

			BeforeEach(func() {
				created, createdETag = w.Create(fixtures.TriageBotCanonicalID, triageBody(nil, boundToTriageAccount()))
			})

			// Scenario 5 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should keep the binding by ID when the account is renamed", func() {
				renamed := w.AdminCall(http.MethodPut, helpers.ServiceAccountPath(fixtures.CompanyPlatformCanonicalID, fixtures.PlatformTriageBotAccount), "",
					map[string]any{"canonical_id": "platform-triage-bot-renamed", "scopes": fixtures.PlatformTriageBotCeiling})
				Expect(renamed.StatusCode).To(Equal(http.StatusOK), string(renamed.Body))

				read, etag := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read.ServiceAccountBindings).To(Equal(map[string]string{platform.String(): w.TriageAccount.ID}))
				Expect(read).To(Equal(created))
				Expect(etag).To(Equal(createdETag))
			})

			// Scenario 6 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should keep the binding when a second account is added to the service", func() {
				second := createServiceAccount(w.Admin, fixtures.CompanyPlatformCanonicalID, "platform-triage-bot-b", []string{"read"}, fixtures.ServiceAccountTokenT1())
				Expect(second.ID).NotTo(Equal(w.TriageAccount.ID))

				read, etag := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read).To(Equal(created))
				Expect(etag).To(Equal(createdETag))
			})
		})

		Context("when the platform service is effectively mandatory for an agent", func() {
			BeforeEach(func() {
				byRequirement := fixtures.AgentGrantAgent("required-platform-bot", fixtures.AgentDeclares(cast.PlatformReader, storage.RequirementTypeMandatory))
				byRequirement.ServiceRequirements = []storage.ServiceRequirement{{ServiceID: platform, RequirementType: storage.RequirementTypeMandatory, RequireAllScopes: true}}
				bySet := fixtures.AgentGrantAgent("mandatory-set-bot", fixtures.AgentDeclares(cast.PlatformMandatory, storage.RequirementTypeMandatory))
				for _, agent := range []*storage.Agent{byRequirement, bySet} {
					Expect(testStorage.Agents().Create(ctx, agent)).To(Succeed())
				}
			})

			// Scenario 7 from specs/20261127-144837-agent-grants/spec.md (User Story 2)
			It("should refuse leaving an effectively mandatory service unbound", func() {
				for _, agentRef := range []string{"required-platform-bot", "mandatory-set-bot"} {
					By("writing a grant for " + agentRef + " without a binding")
					response := w.Put(agentRef, "", triageBody(nil, nil))

					expectValidationFailure(response, "service_account_bindings["+platform.String()+"]: service is mandatory for the agent and must be bound")
					w.ExpectNoGrant(agentRef)
					w.Create(agentRef, triageBody(nil, boundToTriageAccount()))
				}
			})
		})
	})

	Context("User Story 3 - refusing a grant that exceeds the bound account's ceiling", func() {
		Context("when neither agent has an agent grant", func() {
			// Scenario 1 from specs/20261127-144837-agent-grants/spec.md (User Story 3)
			It("should refuse effective scopes beyond the ceiling and name service, account and scopes", func() {
				response := w.Put(fixtures.PlannerBotCanonicalID, "", triageBody(setIDs(cast.PlatformAdmin.ID), binding(platform, w.PlannerAccount.ID)))

				expectValidationFailure(response, "service_account_bindings["+platform.String()+"]: scopes [admin] exceed the ceiling of service account "+w.PlannerAccount.ID)
				w.ExpectNoGrant(fixtures.PlannerBotCanonicalID)
				Expect(w.AuditEvents()).To(BeEmpty())
			})

			// Scenario 4 from specs/20261127-144837-agent-grants/spec.md (User Story 3)
			It("should apply no ceiling check to an unbound service", func() {
				grant, _ := w.Create(fixtures.TriageBotCanonicalID, triageBody(setIDs(cast.PlatformOperator.ID), nil))

				Expect(grant.PermissionSets).To(Equal(ids(cast.PlatformReader.ID, cast.PlatformOperator.ID)))
				Expect(grant.ServiceAccountBindings).To(BeEmpty())
			})
		})

		Context("when an account's ceiling lists write only", func() {
			var writeOnly helpers.ServiceAccount

			BeforeEach(func() {
				writeOnly = createServiceAccount(w.Admin, fixtures.CompanyPlatformCanonicalID, "platform-write-only", []string{"write"}, fixtures.ServiceAccountTokenT1())
			})

			// Scenario 2 from specs/20261127-144837-agent-grants/spec.md (User Story 3)
			It("should compare scopes literally so write does not contain read", func() {
				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(nil, binding(platform, writeOnly.ID)))

				expectValidationFailure(response, "service_account_bindings["+platform.String()+"]: scopes [read] exceed the ceiling of service account "+writeOnly.ID)
				w.ExpectNoGrant(fixtures.TriageBotCanonicalID)
			})
		})

		Context("when triage-bot declares a read set and a write set", func() {
			BeforeEach(func() {
				updateAgent(cast.TriageBot,
					fixtures.AgentDeclares(cast.PlatformReader, storage.RequirementTypeMandatory),
					fixtures.AgentDeclares(cast.PlatformWriter, storage.RequirementTypeOptional))
			})

			// Scenario 3 from specs/20261127-144837-agent-grants/spec.md (User Story 3)
			It("should check the union of granted sets, not each set alone", func() {
				withWriter := setIDs(cast.PlatformWriter.ID)
				grant, _ := w.Create(fixtures.TriageBotCanonicalID, triageBody(withWriter, binding(platform, w.PlannerAccount.ID)))
				Expect(grant.PermissionSets).To(Equal(ids(cast.PlatformReader.ID, cast.PlatformWriter.ID)))

				response := w.Put(fixtures.TriageBotCanonicalID, "", triageBody(withWriter, boundToTriageAccount()))

				expectValidationFailure(response, "service_account_bindings["+platform.String()+"]: scopes [write] exceed the ceiling of service account "+w.TriageAccount.ID)
				read, etag := w.Read(fixtures.TriageBotCanonicalID)
				Expect(read).To(Equal(grant))
				Expect(etag).To(Equal(`"1"`))
			})
		})

		Context("when planner-bot holds a grant within its account's ceiling", func() {
			var (
				body        map[string]any
				created     helpers.AgentGrant
				createdETag string
			)

			BeforeEach(func() {
				body = triageBody(setIDs(cast.PlatformOperator.ID), binding(platform, w.PlannerAccount.ID))
				created, createdETag = w.Create(fixtures.PlannerBotCanonicalID, body)
			})

			// Scenario 5 from specs/20261127-144837-agent-grants/spec.md (User Story 3)
			It("should accept a lowered ceiling, keep the grant and refuse its next write", func() {
				lowered := w.AdminCall(http.MethodPut, helpers.ServiceAccountPath(fixtures.CompanyPlatformCanonicalID, fixtures.PlatformPlannerBotAccount), "",
					fixtures.ServiceAccountUpdateBody([]string{"read"}, ""))
				Expect(lowered.StatusCode).To(Equal(http.StatusOK), string(lowered.Body))

				read, etag := w.Read(fixtures.PlannerBotCanonicalID)
				Expect(read).To(Equal(created))
				Expect(etag).To(Equal(createdETag))

				expectValidationFailure(w.Put(fixtures.PlannerBotCanonicalID, "", body),
					"service_account_bindings["+platform.String()+"]: scopes [write] exceed the ceiling of service account "+w.PlannerAccount.ID)
			})

			// Scenario 6 from specs/20261127-144837-agent-grants/spec.md (User Story 3)
			It("should accept a widened permission set and keep the grant", func() {
				widened := w.AdminCall(http.MethodPut, "/api/permission-sets/"+cast.PlatformOperator.ID.String(), "", map[string]any{
					"canonical_id": "platform-operator", "name": cast.PlatformOperator.Name, "description": cast.PlatformOperator.Description,
					"service_scopes": []map[string]any{{"service_id": platform.String(), "scopes": []string{"read", "write", "admin"}, "requirement_type": "optional"}},
				})
				Expect(widened.StatusCode).To(Equal(http.StatusOK), string(widened.Body))

				read, etag := w.Read(fixtures.PlannerBotCanonicalID)
				Expect(read).To(Equal(created))
				Expect(etag).To(Equal(createdETag))
			})
		})
	})
})
