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
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	storagedomain "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

type activityEntry struct {
	ID         string         `json:"id"`
	Event      string         `json:"event"`
	OccurredAt string         `json:"occurred_at"`
	Attributes map[string]any `json:"attributes"`
}

type activityPage struct {
	Data       []activityEntry `json:"data"`
	NextCursor string          `json:"next_cursor"`
}

func (p activityPage) ids() []string {
	ids := make([]string, len(p.Data))
	for i, entry := range p.Data {
		ids[i] = entry.ID
	}
	return ids
}

var _ = Describe("Activity read path", func() {
	const (
		activityPath       = "/api/me/activity"
		grantRevoked       = "consent.grant.revoked"
		invalidLimit       = "limit must be between 1 and 100"
		invalidCursor      = "cursor is not valid"
		unsupportedQuery   = "query parameter is not supported"
		wellFormedCursor   = "AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yNng"
		renamedAgent       = "Research Assistant"
		unavailableMessage = `{"error":"not found","message":"activity is not available"}`
	)

	var (
		postgres    *bootstrap.PostgresFixture
		db          *sql.DB
		store       *storageadapter.Adapter
		application *app.App
		server      *bootstrap.TestServer
		cfg         *ports.Config
		logger      *slog.Logger
		client      *http.Client
		agent       *storagedomain.Agent
		alice, bob  string
		base        time.Time
	)

	// read returns the status, the Cache-Control header, and the body of one activity response.
	read := func(principal, query string) (int, string, string) {
		resp, err := server.DirectRequest(http.MethodGet, activityPath+query, principal, nil, nil)
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		defer func() { ExpectWithOffset(1, resp.Body.Close()).To(Succeed()) }()
		body, err := io.ReadAll(resp.Body)
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		return resp.StatusCode, resp.Header.Get("Cache-Control"), string(body)
	}

	// page reads one page and checks the envelope: data is a list, and next_cursor is absent or a nonempty string.
	page := func(principal, query string) (activityPage, string) {
		status, cacheControl, body := read(principal, query)
		ExpectWithOffset(1, status).To(Equal(http.StatusOK), body)
		ExpectWithOffset(1, cacheControl).To(Equal("no-store"), "a shared cache must not keep an owner's page")
		var envelope map[string]json.RawMessage
		ExpectWithOffset(1, json.Unmarshal([]byte(body), &envelope)).To(Succeed(), body)
		ExpectWithOffset(1, envelope).To(HaveKey("data"))
		ExpectWithOffset(1, string(envelope["data"])).To(HavePrefix("["), body)
		if cursor, present := envelope["next_cursor"]; present {
			ExpectWithOffset(1, string(cursor)).To(MatchRegexp(`^"[A-Za-z0-9_-]+"$`), body)
		}
		var decoded activityPage
		ExpectWithOffset(1, json.Unmarshal([]byte(body), &decoded)).To(Succeed(), body)
		return decoded, body
	}

	expectRejected := func(principal, query, message string) {
		status, cacheControl, body := read(principal, query)
		ExpectWithOffset(1, status).To(Equal(http.StatusBadRequest), "%s: %s", query, body)
		ExpectWithOffset(1, cacheControl).To(Equal("no-store"), query)
		expected, err := json.Marshal(map[string]string{"error": "bad request", "message": message})
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		ExpectWithOffset(1, body).To(MatchJSON(expected), query)
	}

	grantAndRevoke := func(principal string, validUntil *time.Time) id.GrantID {
		grantID := helpers.CreateDomainEventGrantAs(client, server, principal, agent.ID, validUntil)
		resp, err := server.DirectRequest(http.MethodDelete, "/api/consent/agents/"+agent.ID.String()+"/grants", principal, nil, nil)
		ExpectWithOffset(1, err).NotTo(HaveOccurred())
		defer func() { ExpectWithOffset(1, resp.Body.Close()).To(Succeed()) }()
		ExpectWithOffset(1, resp.StatusCode).To(Equal(http.StatusNoContent))
		return grantID
	}

	seedRevocation := func(principal string, occurredAt time.Time) model.DomainEvent {
		return helpers.AppendDomainEvent(store.DomainEvents(), grantRevoked, &principal, occurredAt, helpers.GrantRevokedAttributes(agent.ID))
	}

	BeforeEach(func() {
		postgres, db, store, application, server = nil, nil, nil, nil, nil
		alice, bob = fixtures.DefaultPrincipal().String(), fixtures.AnotherPrincipal().String()
		base = time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
		var err error
		postgres, err = bootstrap.NewPostgresFixture(context.Background())
		Expect(err).NotTo(HaveOccurred())
		db, err = sql.Open("pgx", postgres.ConnectionURL)
		Expect(err).NotTo(HaveOccurred())
		cfg = fixtures.DomainEventConfig(postgres.ConnectionURL, true)
		logger = bootstrap.TestLogger(slog.LevelInfo)
		store, err = storageadapter.NewAdapter(&cfg.Storage, logger)
		Expect(err).NotTo(HaveOccurred())
		for _, principal := range []string{alice, bob} {
			Expect(fixtures.SeedDefaultConsentData(context.Background(), store, id.NewPrincipal(principal))).To(Succeed())
		}
		agent = fixtures.ValidAgent()
		Expect(store.Agents().Create(context.Background(), agent)).To(Succeed())
		client = &http.Client{Timeout: 10 * time.Second}
	})

	JustBeforeEach(func() {
		var err error
		application, err = bootstrap.NewServerFactory(cfg, logger).BuildApp(store)
		Expect(err).NotTo(HaveOccurred())
		server, err = bootstrap.NewEndUserTestServer(application, logger)
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		if server != nil {
			server.Close()
		}
		if client != nil {
			client.CloseIdleConnections()
		}
		if store != nil {
			Expect(store.Close(context.Background())).To(Succeed())
		}
		if db != nil {
			Expect(db.Close()).To(Succeed())
		}
		if postgres != nil {
			Expect(postgres.Close(context.Background())).To(Succeed())
		}
	})

	Context("when the ledger is enabled and Alice has revoked her grant", func() {
		var (
			grantID    id.GrantID
			validUntil time.Time
		)

		JustBeforeEach(func() {
			validUntil = time.Now().Add(24 * time.Hour).UTC().Truncate(time.Microsecond)
			grantID = grantAndRevoke(alice, &validUntil)
		})

		// Scenario US1.1 from specs/20261202-084134-activity-read-path/spec.md (User Story 1)
		It("returns the revocation with IDs and recorded names after the grant is gone", example("observability-and-audit.activity.own-revocation"), func(ctx SpecContext) {
			By("the consent API reporting no grant for the agent")
			resp, err := server.AuthenticatedGET("/api/consent/agents/"+agent.ID.String()+"/grants", alice)
			Expect(err).NotTo(HaveOccurred())
			defer func() { Expect(resp.Body.Close()).To(Succeed()) }()
			grants, err := io.ReadAll(resp.Body)
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(http.StatusOK))
			Expect(grants).To(MatchJSON(`{"data":null}`))
			stored := helpers.CommittedDomainEvents(db)
			Expect(stored).To(HaveLen(1))

			By("reading activity two times")
			first, _ := page(alice, "")
			second, _ := page(alice, "")
			Expect(second).To(Equal(first))
			Expect(first.NextCursor).To(BeEmpty())
			Expect(first.Data).To(HaveLen(1))
			Expect(first.Data[0].ID).To(Equal(stored[0].ID.String()))
			Expect(first.Data[0].Event).To(Equal(grantRevoked))
			Expect(first.Data[0].OccurredAt).To(Equal(stored[0].OccurredAt.UTC().Format(time.RFC3339Nano)))
			permissionSet, err := store.PermissionSets().Get(ctx, fixtures.PlaceholderPermissionSetID)
			Expect(err).NotTo(HaveOccurred())
			service, err := store.Services().Get(ctx, fixtures.PlaceholderServiceID)
			Expect(err).NotTo(HaveOccurred())
			Expect(first.Data[0].Attributes).To(Equal(map[string]any{
				"agent_id": agent.ID.String(),
				"grant_id": grantID.String(),
				"granted_permission_sets": []any{
					map[string]any{"permission_set_id": fixtures.PlaceholderPermissionSetID.String()},
				},
				"references": []any{
					map[string]any{"type": "agent", "id": agent.ID.String(), "display_name": agent.DisplayName},
					map[string]any{"type": "permission_set", "id": permissionSet.ID.String(), "display_name": permissionSet.Name},
					map[string]any{"type": "service", "id": service.ID.String(), "display_name": service.DisplayName},
				},
			}))
			Expect(helpers.CommittedDomainEvents(db)).To(Equal(stored), "a read adds no ledger row")
		})

		// Scenario US1.2 from specs/20261202-084134-activity-read-path/spec.md (User Story 1)
		It("returns only the documented members of the entry", example("observability-and-audit.activity.documented-members"), func() {
			stored := helpers.CommittedDomainEvents(db)
			Expect(stored).To(HaveLen(1))
			occurrence := stored[0]
			Expect(occurrence.Principal).To(HaveValue(Equal(alice)))
			Expect(occurrence.Actor).To(HaveValue(Equal(alice)))
			Expect(occurrence.TraceID).NotTo(BeEmpty())
			capabilityID := fixtures.CapabilityIDFor(fixtures.PlaceholderPermissionSetID, fixtures.PlaceholderServiceID).String()
			Expect(occurrence.Attributes).To(HaveKeyWithValue("granted_permission_sets", []any{map[string]any{
				"permission_set_id":      fixtures.PlaceholderPermissionSetID.String(),
				"granted_capability_ids": []any{capabilityID},
			}}))
			Expect(occurrence.Attributes).To(HaveKeyWithValue("valid_until", validUntil.Format(time.RFC3339Nano)))
			Expect(occurrence.Attributes).To(And(HaveKey("updated_at"), HaveKey("revoked_at")))

			status, cacheControl, body := read(alice, "")
			Expect(status).To(Equal(http.StatusOK), body)
			Expect(cacheControl).To(Equal("no-store"))
			var raw struct {
				Data []map[string]any `json:"data"`
			}
			Expect(json.Unmarshal([]byte(body), &raw)).To(Succeed())
			Expect(raw.Data).To(HaveLen(1))
			Expect(raw.Data[0]).To(And(HaveLen(4), HaveKey("id"), HaveKey("event"), HaveKey("occurred_at"), HaveKey("attributes")))
			Expect(raw.Data[0]["attributes"]).To(And(HaveLen(4), HaveKey("agent_id"), HaveKey("grant_id"), HaveKey("references"),
				HaveKeyWithValue("granted_permission_sets", []any{
					map[string]any{"permission_set_id": fixtures.PlaceholderPermissionSetID.String()},
				})))

			excluded := []string{
				alice, occurrence.TraceID, capabilityID,
				occurrence.RecordedAt.UTC().Format(time.RFC3339Nano),
				validUntil.Format(time.RFC3339Nano),
				occurrence.Attributes["updated_at"].(string),
				`"principal"`, `"actor"`, `"trace_id"`, `"recorded_at"`, `"valid_until"`, `"updated_at"`, `"revoked_at"`,
				`"granted_capability_ids"`, `"references_truncated"`,
			}
			// The revocation instant can equal the event time, which the entry returns as occurred_at.
			if revokedAt := occurrence.Attributes["revoked_at"].(string); revokedAt != raw.Data[0]["occurred_at"] {
				excluded = append(excluded, revokedAt)
			}
			for _, value := range excluded {
				Expect(body).NotTo(ContainSubstring(value))
			}
		})

		// Scenario US1.4 from specs/20261202-084134-activity-read-path/spec.md (User Story 1)
		It("returns 401 without event data when no user is authenticated", example("observability-and-audit.activity.unauthenticated"), func() {
			status, _, body := read("", "")
			Expect(status).To(Equal(http.StatusUnauthorized))
			Expect(body).To(MatchJSON(`{"error":"missing or empty principal"}`))

			authenticated, _ := page(alice, "")
			Expect(authenticated.Data).To(HaveLen(1), "the same path serves the signed-in user")
		})

		Context("and an operator has then renamed and deleted the agent", func() {
			var (
				admin        *bootstrap.TestServer
				recordedName string
			)

			adminRequest := func(method string, body any, status int) {
				encoded, err := json.Marshal(body)
				ExpectWithOffset(1, err).NotTo(HaveOccurred())
				resp, err := admin.DirectRequest(method, "/api/agents/"+agent.ID.String(), fixtures.AdminPrincipal().String(),
					map[string]string{"Content-Type": "application/json"}, bytes.NewReader(encoded))
				ExpectWithOffset(1, err).NotTo(HaveOccurred())
				defer func() { ExpectWithOffset(1, resp.Body.Close()).To(Succeed()) }()
				response, err := io.ReadAll(resp.Body)
				ExpectWithOffset(1, err).NotTo(HaveOccurred())
				ExpectWithOffset(1, resp.StatusCode).To(Equal(status), "%s", response)
			}

			JustBeforeEach(func() {
				var err error
				admin, err = bootstrap.NewAdminTestServer(application, logger)
				Expect(err).NotTo(HaveOccurred())
				recordedName = agent.DisplayName
				permissionSets := make([]map[string]any, len(agent.PermissionSets))
				for i, entry := range agent.PermissionSets {
					permissionSets[i] = map[string]any{
						"permission_set_id": entry.PermissionSetID.String(),
						"requirement_type":  string(entry.RequirementType),
					}
				}
				adminRequest(http.MethodPut, map[string]any{
					"client_id":       string(*agent.ClientID),
					"display_name":    renamedAgent,
					"description":     agent.Description,
					"redirect_uris":   agent.RedirectURIs,
					"permission_sets": permissionSets,
				}, http.StatusOK)
				adminRequest(http.MethodDelete, nil, http.StatusNoContent)
			})

			AfterEach(func() {
				if admin != nil {
					admin.Close()
				}
			})

			// Scenario US1.5 from specs/20261202-084134-activity-read-path/spec.md (User Story 1)
			It("keeps the recorded agent name after the agent is renamed and deleted", example("observability-and-audit.activity.recorded-name"), func() {
				activity, body := page(alice, "")
				Expect(activity.Data).To(HaveLen(1))
				Expect(activity.Data[0].Attributes["references"]).To(ContainElement(
					map[string]any{"type": "agent", "id": agent.ID.String(), "display_name": recordedName}))
				Expect(body).NotTo(ContainSubstring(renamedAgent))
			})
		})
	})

	Context("when the ledger is enabled and Alice has no stored events", func() {
		// Scenario US1.3 from specs/20261202-084134-activity-read-path/spec.md (User Story 1)
		It("returns an empty list without a cursor when the user has no events", example("observability-and-audit.activity.no-events"), func() {
			activity, body := page(alice, "")
			Expect(activity.Data).To(BeEmpty())
			Expect(body).To(MatchJSON(`{"data":[]}`))
		})
	})

	Context("when the ledger holds a revocation of Alice without references", func() {
		var seeded model.DomainEvent

		BeforeEach(func() { seeded = seedRevocation(alice, base) })

		// Scenario US1.6 from specs/20261202-084134-activity-read-path/spec.md (User Story 1)
		It("returns an entry without references when none were recorded", func() {
			activity, _ := page(alice, "")
			Expect(activity.Data).To(HaveLen(1))
			Expect(activity.Data[0].ID).To(Equal(seeded.ID.String()))
			storedSets := seeded.Attributes["granted_permission_sets"].([]any)
			Expect(activity.Data[0].Attributes).To(Equal(map[string]any{
				"agent_id": seeded.Attributes["agent_id"],
				"grant_id": seeded.Attributes["grant_id"],
				"granted_permission_sets": []any{
					map[string]any{"permission_set_id": storedSets[0].(map[string]any)["permission_set_id"]},
				},
			}))
		})
	})

	Context("when Alice and Bob have each revoked a grant", func() {
		var aliceGrant, bobGrant id.GrantID

		JustBeforeEach(func() {
			aliceGrant = grantAndRevoke(alice, nil)
			bobGrant = grantAndRevoke(bob, nil)
		})

		// Scenario US2.1 from specs/20261202-084134-activity-read-path/spec.md (User Story 2)
		It("returns only the reader's own revocation", example("observability-and-audit.activity.own-events-only"), func() {
			activity, body := page(bob, "")
			Expect(activity.Data).To(HaveLen(1))
			Expect(activity.Data[0].Attributes).To(HaveKeyWithValue("grant_id", bobGrant.String()))
			Expect(body).NotTo(ContainSubstring(aliceGrant.String()))
			for _, occurrence := range helpers.CommittedDomainEvents(db) {
				if *occurrence.Principal == alice {
					Expect(body).NotTo(ContainSubstring(occurrence.ID.String()))
				}
			}
		})

		// Scenario US2.2 from specs/20261202-084134-activity-read-path/spec.md (User Story 2)
		It("rejects a request that names another user", example("observability-and-audit.activity.other-user-rejected"), func() {
			expectRejected(bob, "?principal="+url.QueryEscape(alice), unsupportedQuery)
		})
	})

	Context("when the ledger holds an event without a principal and one with a different-case principal", func() {
		BeforeEach(func() {
			helpers.AppendDomainEvent(store.DomainEvents(), grantRevoked, nil, base, helpers.GrantRevokedAttributes(agent.ID))
			seedRevocation(strings.ToUpper(alice[:1])+alice[1:], base.Add(time.Minute))
		})

		// Scenario US2.3 from specs/20261202-084134-activity-read-path/spec.md (User Story 2)
		It("returns neither an event without a principal nor one with a different-case principal", example("observability-and-audit.activity.exact-principal"), func() {
			Expect(helpers.CommittedDomainEvents(db)).To(HaveLen(2))
			_, body := page(alice, "")
			Expect(body).To(MatchJSON(`{"data":[]}`))
		})
	})

	Context("when the ledger holds an event of Alice that is not a supported activity event", func() {
		var supported, unsupported model.DomainEvent

		BeforeEach(func() {
			supported = seedRevocation(alice, base)
			unsupported = helpers.AppendDomainEvent(store.DomainEvents(), "consent.grant.created", &alice, base.Add(time.Minute),
				helpers.GrantRevokedAttributes(agent.ID))
		})

		// Scenario US2.4 from specs/20261202-084134-activity-read-path/spec.md (User Story 2)
		It("hides an event that is not a supported activity event", example("observability-and-audit.activity.unsupported-event"), func() {
			activity, body := page(alice, "")
			Expect(activity.ids()).To(Equal([]string{supported.ID.String()}))
			Expect(body).NotTo(ContainSubstring(unsupported.ID.String()))
			Expect(body).NotTo(ContainSubstring(unsupported.Event))
		})
	})

	Context("when a stored revocation of Alice holds a valid, an unsupported, and an extended reference", func() {
		var valid map[string]any

		BeforeEach(func() {
			valid = map[string]any{"type": "agent", "id": agent.ID.String(), "display_name": agent.DisplayName}
			attributes := helpers.GrantRevokedAttributes(agent.ID)
			attributes["references"] = []any{
				valid,
				map[string]any{"type": "capability", "id": "aa0e8400-e29b-41d4-a716-446655440003", "display_name": "Hidden Capability"},
				map[string]any{"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "Extended Service", "icon": "hidden-icon"},
			}
			helpers.AppendDomainEvent(store.DomainEvents(), grantRevoked, &alice, base, attributes)
		})

		// Scenario US2.5 from specs/20261202-084134-activity-read-path/spec.md (User Story 2)
		It("returns only the defined members of valid references of a supported type", func() {
			activity, body := page(alice, "")
			Expect(activity.Data).To(HaveLen(1))
			Expect(activity.Data[0].Attributes).To(HaveKeyWithValue("references", []any{
				valid,
				map[string]any{"type": "service", "id": "880e8400-e29b-41d4-a716-446655440002", "display_name": "Extended Service"},
			}))
			for _, hidden := range []string{"Hidden Capability", "aa0e8400-e29b-41d4-a716-446655440003", "hidden-icon",
				"icon", "capability"} {
				Expect(body).NotTo(ContainSubstring(hidden))
			}
		})
	})

	Context("when Alice has three revocations", func() {
		var oldest, middle, newest model.DomainEvent

		BeforeEach(func() {
			oldest = seedRevocation(alice, base)
			middle = seedRevocation(alice, base.Add(5*time.Minute))
			newest = seedRevocation(alice, base.Add(10*time.Minute))
		})

		// Scenario US3.1 from specs/20261202-084134-activity-read-path/spec.md (User Story 3)
		It("returns each entry one time when the cursor is followed to the end", example("observability-and-audit.activity.paging"), func() {
			first, _ := page(alice, "?limit=2")
			Expect(first.ids()).To(Equal([]string{newest.ID.String(), middle.ID.String()}))
			Expect(first.NextCursor).NotTo(BeEmpty())

			second, _ := page(alice, "?limit=2&cursor="+first.NextCursor)
			Expect(second.ids()).To(Equal([]string{oldest.ID.String()}))
			Expect(second.NextCursor).To(BeEmpty())
		})

		Context("and has read the first page before she revokes another grant", func() {
			var firstPage, secondPageBefore activityPage

			JustBeforeEach(func() {
				firstPage, _ = page(alice, "?limit=2")
				secondPageBefore, _ = page(alice, "?limit=2&cursor="+firstPage.NextCursor)
				grantAndRevoke(alice, nil)
			})

			// Scenario US3.5 from specs/20261202-084134-activity-read-path/spec.md (User Story 3)
			It("returns the same second page after a new revocation", example("observability-and-audit.activity.stable-page"), func() {
				Expect(helpers.CommittedDomainEvents(db)).To(HaveLen(4))
				secondPageAfter, _ := page(alice, "?limit=2&cursor="+firstPage.NextCursor)
				Expect(secondPageAfter).To(Equal(secondPageBefore))
				Expect(secondPageAfter.ids()).To(Equal([]string{oldest.ID.String()}))
			})
		})
	})

	Context("when Alice has three events with the same event time", func() {
		var descending []string

		BeforeEach(func() {
			descending = nil
			for range 3 {
				descending = append(descending, seedRevocation(alice, base).ID.String())
			}
			slices.Sort(descending)
			slices.Reverse(descending)
		})

		// Scenario US3.2 from specs/20261202-084134-activity-read-path/spec.md (User Story 3)
		It("pages events of the same instant in descending ID order", func() {
			var seen []string
			query := "?limit=1"
			for range 3 {
				current, _ := page(alice, query)
				Expect(current.Data).To(HaveLen(1))
				seen = append(seen, current.Data[0].ID)
				query = "?limit=1&cursor=" + current.NextCursor
			}
			Expect(seen).To(Equal(descending))
			Expect(query).To(Equal("?limit=1&cursor="), "the third page has no cursor")
		})
	})

	Context("when Alice has two revocations with ineligible events between them", func() {
		var older, newer model.DomainEvent

		BeforeEach(func() {
			older = seedRevocation(alice, base)
			helpers.AppendDomainEvent(store.DomainEvents(), "consent.grant.created", &alice, base.Add(time.Minute), helpers.GrantRevokedAttributes(agent.ID))
			seedRevocation(bob, base.Add(2*time.Minute))
			helpers.AppendDomainEvent(store.DomainEvents(), grantRevoked, nil, base.Add(3*time.Minute), helpers.GrantRevokedAttributes(agent.ID))
			newer = seedRevocation(alice, base.Add(4*time.Minute))
		})

		// Scenario US3.3 from specs/20261202-084134-activity-read-path/spec.md (User Story 3)
		It("fills the page with eligible events only", func() {
			activity, _ := page(alice, "?limit=2")
			Expect(activity.ids()).To(Equal([]string{newer.ID.String(), older.ID.String()}))
			Expect(activity.NextCursor).To(BeEmpty())
		})
	})

	Context("when the revocations of Alice and Bob alternate in time", func() {
		var aliceIDs, bobIDs []string

		BeforeEach(func() {
			aliceIDs, bobIDs = nil, nil
			for i := 4; i >= 0; i-- {
				occurredAt := base.Add(time.Duration(i) * time.Minute)
				if i%2 == 0 {
					aliceIDs = append(aliceIDs, seedRevocation(alice, occurredAt).ID.String())
				} else {
					bobIDs = append(bobIDs, seedRevocation(bob, occurredAt).ID.String())
				}
			}
		})

		// Scenario US3.4 from specs/20261202-084134-activity-read-path/spec.md (User Story 3)
		It("keeps isolation on every page and for a cursor of another user", example("observability-and-audit.activity.cursor-of-another-user"), func() {
			first, _ := page(alice, "?limit=1")
			Expect(first.Data).To(HaveLen(1))
			seen := first.ids()
			cursor := first.NextCursor
			for range len(aliceIDs) - 1 {
				Expect(cursor).NotTo(BeEmpty())
				next, _ := page(alice, "?limit=1&cursor="+cursor)
				Expect(next.Data).To(HaveLen(1))
				seen = append(seen, next.ids()...)
				cursor = next.NextCursor
			}
			Expect(cursor).To(BeEmpty())
			Expect(seen).To(Equal(aliceIDs))

			withAliceCursor, body := page(bob, "?cursor="+first.NextCursor)
			Expect(withAliceCursor.ids()).To(Equal(bobIDs))
			for _, aliceID := range aliceIDs {
				Expect(body).NotTo(ContainSubstring(aliceID))
			}
		})
	})

	Context("when a signed-in user sends invalid paging input", func() {
		BeforeEach(func() { seedRevocation(alice, base) })

		// Scenario US3.6 from specs/20261202-084134-activity-read-path/spec.md (User Story 3)
		It("rejects a cursor that cannot be read and a limit outside 1 to 100", example("observability-and-audit.activity.invalid-paging-input"), func() {
			for query, message := range map[string]string{
				"?cursor=not-a-cursor": invalidCursor,
				"?cursor=":             invalidCursor,
				"?cursor=" + wellFormedCursor + "&cursor=" + wellFormedCursor: invalidCursor,
				"?cursor=" + wellFormedCursor + "A":                           invalidCursor,
				"?limit=0":                                                    invalidLimit,
				"?limit=101":                                                  invalidLimit,
				"?limit=abc":                                                  invalidLimit,
				"?limit=050":                                                  invalidLimit,
				"?limit=+5":                                                   invalidLimit,
				"?limit=%2B5":                                                 invalidLimit,
				"?limit=":                                                     invalidLimit,
				"?limit=2&limit=3":                                            invalidLimit,
				"?limit=5&x=%":                                                unsupportedQuery,
				"?limit=5;x=1":                                                unsupportedQuery,
				"?limit=%ZZ":                                                  unsupportedQuery,
			} {
				expectRejected(alice, query, message)
			}
		})
	})

	Context("when the ledger is disabled and holds a revocation of Alice from an earlier enabled period", func() {
		var seeded model.DomainEvent

		BeforeEach(func() {
			cfg.DomainEvents.Enabled = false
			seeded = seedRevocation(alice, base)
		})

		// Scenario US4.1 from specs/20261202-084134-activity-read-path/spec.md (User Story 4)
		It("returns 404 without event data when the ledger is disabled", example("observability-and-audit.activity.ledger-off"), func() {
			Expect(helpers.CommittedDomainEvents(db)).To(HaveLen(1))
			status, cacheControl, body := read(alice, "")
			Expect(status).To(Equal(http.StatusNotFound))
			Expect(cacheControl).To(Equal("no-store"), "the answer must not outlive a change of the ledger setting")
			Expect(body).To(MatchJSON(unavailableMessage))
			Expect(body).NotTo(ContainSubstring(seeded.ID.String()))
		})
	})
})
