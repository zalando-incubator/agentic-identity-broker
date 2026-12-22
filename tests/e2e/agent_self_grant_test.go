package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

type selfGrantEntry struct {
	PermissionSetID      string   `json:"permission_set_id"`
	GrantedCapabilityIDs []string `json:"granted_capability_ids"`
}

type selfGrantBody struct {
	GrantedPermissionSets []selfGrantEntry `json:"granted_permission_sets,omitempty"`
	ValidUntil            *time.Time       `json:"valid_until,omitempty"`
}

type selfGrantSnapshot struct {
	ID        string
	Version   int64
	CreatedAt time.Time
	UpdatedAt time.Time
}

var _ = Describe("Agent self-grant lifecycle", func() {
	var (
		postgres *bootstrap.PostgresFixture
		db       *sql.DB
		store    *storageadapter.Adapter
		admin    *bootstrap.TestServer
		enduser  *bootstrap.TestServer
		logs     *bootstrap.BufferedLogCapture
		cast     *fixtures.AgentSelfGrantCast
		path     string
		links    map[string]string
		operator string
	)

	request := func(server *bootstrap.TestServer, method, target, principal string, body any, headers map[string]string) helpers.CapturedResponse {
		var reader io.Reader
		if headers == nil {
			headers = map[string]string{}
		}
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
		response, err := server.DirectRequest(method, target, principal, headers, reader)
		Expect(err).To(Succeed())
		defer func() { Expect(response.Body.Close()).To(Succeed()) }()
		raw, err := io.ReadAll(response.Body)
		Expect(err).To(Succeed())
		return helpers.CapturedResponse{StatusCode: response.StatusCode, Header: response.Header.Clone(), Body: raw}
	}
	adminCall := func(method, target string, body any, headers map[string]string, status int) helpers.CapturedResponse {
		response := request(admin, method, target, operator, body, headers)
		Expect(response.StatusCode).To(Equal(status), string(response.Body))
		return response
	}
	put := func(body any, etag string, status int) helpers.CapturedResponse {
		headers := map[string]string{}
		if etag != "" {
			headers["If-Match"] = etag
		}
		response := adminCall(http.MethodPut, path, body, headers, status)
		if status == http.StatusCreated || status == http.StatusOK {
			linked := adminCall(http.MethodGet, "/api/agents/"+cast.AgentID.String(), nil, nil, http.StatusOK)
			var agent struct {
				Links map[string]string `json:"service_account_links"`
			}
			Expect(json.Unmarshal(linked.Body, &agent)).To(Succeed())
			Expect(agent.Links).To(Equal(links))
		}
		return response
	}
	read := func() helpers.CapturedResponse {
		return adminCall(http.MethodGet, path, nil, nil, http.StatusOK)
	}
	decode := func(response helpers.CapturedResponse) selfGrantBody {
		var body selfGrantBody
		decoder := json.NewDecoder(bytes.NewReader(response.Body))
		decoder.DisallowUnknownFields()
		Expect(decoder.Decode(&body)).To(Succeed(), string(response.Body))
		Expect(response.Header.Get("Content-Type")).To(ContainSubstring("application/json"))
		Expect(response.Header.Get("ETag")).To(MatchRegexp(`^"[^"\r\n]+"$`))
		return body
	}
	entry := func(set string, capabilities ...string) selfGrantEntry {
		return selfGrantEntry{PermissionSetID: set, GrantedCapabilityIDs: capabilities}
	}
	mandatory := func() selfGrantEntry {
		return entry(cast.ReaderID.String(), cast.ReadID.String())
	}
	optionalRequest := func() selfGrantBody {
		return selfGrantBody{GrantedPermissionSets: []selfGrantEntry{entry(cast.OperatorID.String(), cast.WriteID.String())}}
	}
	expectSame := func(saved, current helpers.CapturedResponse) {
		Expect(current.Body).To(Equal(saved.Body))
		Expect(current.Header.Get("ETag")).To(Equal(saved.Header.Get("ETag")))
	}
	snapshot := func() selfGrantSnapshot {
		var saved selfGrantSnapshot
		Expect(db.QueryRowContext(context.Background(), `SELECT id, version, created_at, updated_at
			FROM user_grants WHERE principal_kind = 'agent' AND principal = $1 AND agent_id = $2`, cast.AgentID.String(), cast.AgentID.String()).
			Scan(&saved.ID, &saved.Version, &saved.CreatedAt, &saved.UpdatedAt)).To(Succeed())
		return saved
	}
	audits := func() []map[string]any {
		records, err := logs.Records()
		Expect(err).To(Succeed())
		var mutations []map[string]any
		for _, record := range records {
			event, _ := record["event"].(string)
			if strings.HasPrefix(event, "consent.agent_grant.") {
				mutations = append(mutations, record)
			}
		}
		return mutations
	}
	expectAudit := func(event string) {
		records := audits()
		Expect(records).To(HaveLen(1))
		Expect(fact("audit_event", records[0]["event"])).To(Equal(event))
		Expect(records[0]).To(HaveKeyWithValue("agent_id", cast.AgentID.String()))
		Expect(records[0]).To(HaveKeyWithValue("operator_principal", operator))
		Expect(records[0]).NotTo(HaveKey("principal"))
	}
	updateAgent := func(body map[string]any) {
		adminCall(http.MethodPut, "/api/agents/"+cast.AgentID.String(), body, nil, http.StatusOK)
	}
	updateSet := func(setID, canonicalID string, capabilities ...fixtures.CapabilityEntryBody) {
		adminCall(http.MethodPut, "/api/permission-sets/"+setID, fixtures.PermissionSetBody{
			CanonicalID: canonicalID, Name: canonicalID, Description: "Platform access", Capabilities: capabilities,
		}, nil, http.StatusOK)
	}
	expectValidation := func(response helpers.CapturedResponse, reference string) {
		var body helpers.ServiceAccountError
		Expect(json.Unmarshal(response.Body, &body)).To(Succeed())
		Expect(body.Error).To(Equal("validation failed"))
		Expect(body.Message).To(ContainSubstring(reference))
	}
	expectValidationMessage := func(response helpers.CapturedResponse, message string) {
		var body helpers.ServiceAccountError
		Expect(json.Unmarshal(response.Body, &body)).To(Succeed())
		Expect(body).To(Equal(helpers.ServiceAccountError{Error: "validation failed", Message: message}))
	}

	BeforeEach(func() {
		postgres, db, store, admin, enduser, cast = nil, nil, nil, nil, nil, nil
		operator = fixtures.AdminPrincipal().String()
		logger, capture := bootstrap.NewBufferedJSONLogger(slog.LevelInfo)
		logs = capture
		var err error
		postgres, err = bootstrap.NewPostgresFixture(context.Background())
		Expect(err).To(Succeed())
		db, err = sql.Open("pgx", postgres.ConnectionURL)
		Expect(err).To(Succeed())
		config := fixtures.DefaultOAuth2Config()
		config.Storage.Postgres.ConnectionURL = postgres.ConnectionURL
		store, err = storageadapter.NewAdapter(&config.Storage, logger)
		Expect(err).To(Succeed())
		builder, err := bootstrap.NewTestServerBuilder(config, store, bootstrap.NewServerFactory(config, logger), logger)
		Expect(err).To(Succeed())
		enduser, err = builder.Build()
		Expect(err).To(Succeed())
		admin, err = bootstrap.NewAdminTestServer(enduser.App(), logger)
		Expect(err).To(Succeed())
		cast, err = fixtures.SeedAgentSelfGrantCast(admin, operator)
		Expect(err).To(Succeed())
		path = "/api/agents/" + cast.AgentID.String() + "/self-grant"
		links = map[string]string{cast.PlatformID.String(): cast.AccountID.String()}
		updateAgent(cast.AgentDefinition(links))
		logs.Reset()
	})

	AfterEach(func() {
		if admin != nil {
			admin.Close()
		}
		if enduser != nil {
			enduser.Close()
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

	Context("when an operator manages saved capability selections", func() {
		// Scenario 1.1 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("adds the mandatory set and capabilities to a requested optional selection", example("agent-registration.self-grant.create"), func() {
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			requested := optionalRequest()
			expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
			requested.ValidUntil = &expiry
			created := put(requested, "", http.StatusCreated)
			Expect(created.Header.Get("Location")).To(Equal(path))
			body := decode(created)
			Expect(body.GrantedPermissionSets).To(ConsistOf(mandatory(), entry(cast.OperatorID.String(), cast.ReadID.String(), cast.WriteID.String())))
			Expect(body.ValidUntil).To(HaveValue(BeTemporally("==", expiry)))
			expectSame(created, read())
			expectAudit("consent.agent_grant.created")
		})

		// Scenario 1.2 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("accepts a read body back unchanged with the same selections and ETag", example("agent-registration.self-grant.replay"), func() {
			requested := optionalRequest()
			expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second).Add(123456789 * time.Nanosecond)
			requested.ValidUntil = &expiry
			created := put(requested, "", http.StatusCreated)
			Expect(decode(created).ValidUntil).To(HaveValue(BeTemporally("==", expiry.Truncate(time.Microsecond))))
			expectAudit("consent.agent_grant.created")
			saved := read()
			savedRow := snapshot()
			logs.Reset()
			By("replaying the original nanosecond expiry without a write or audit")
			for _, tag := range []string{"", saved.Header.Get("ETag")} {
				expectSame(saved, put(requested, tag, http.StatusOK))
				Expect(snapshot()).To(Equal(savedRow))
				Expect(audits()).To(BeEmpty())
			}
			replay := func() {
				logs.Reset()
				for _, prefer := range []string{"", "reference-id=canonical"} {
					headers := map[string]string{}
					if prefer != "" {
						headers["Prefer"] = prefer
					}
					current := adminCall(http.MethodGet, path, nil, headers, http.StatusOK)
					expectSame(saved, current)
					Expect(current.Header.Get("Preference-Applied")).To(BeEmpty())
					Expect(strings.ToLower(strings.Join(current.Header.Values("Vary"), ","))).NotTo(ContainSubstring("prefer"))
					headers["If-Match"] = saved.Header.Get("ETag")
					replaced := adminCall(http.MethodPut, path, saved.Body, headers, http.StatusOK)
					expectSame(saved, replaced)
					Expect(replaced.Header.Get("Preference-Applied")).To(BeEmpty())
					Expect(strings.ToLower(strings.Join(replaced.Header.Values("Vary"), ","))).NotTo(ContainSubstring("prefer"))
					Expect(snapshot()).To(Equal(savedRow), "a read-to-write replay must preserve timestamps and revision")
				}
				Expect(audits()).To(BeEmpty())
			}
			By("replaying complete UUID bodies, including already-mandatory entries")
			replay()
			By("renaming a referenced canonical ID without changing its UUID")
			updateSet(cast.ReaderID.String(), "platform-reader", fixtures.Mandatory(cast.ReadID.String()))
			replay()
			By("reordering unchanged agent declarations and permission-set capability entries")
			definition := cast.AgentDefinition(links)
			declarations := definition["permission_sets"].([]fixtures.AgentPermissionSetBody)
			definition["permission_sets"] = []fixtures.AgentPermissionSetBody{declarations[1], declarations[0]}
			updateAgent(definition)
			updateSet(cast.OperatorID.String(), "operator", fixtures.Optional(cast.WriteID.String()), fixtures.Mandatory(cast.ReadID.String()))
			replay()
			By("treating a reordered explicit selection and equivalent expiry instant as the same grant")
			reordered := decode(saved)
			reordered.GrantedPermissionSets[0], reordered.GrantedPermissionSets[1] = reordered.GrantedPermissionSets[1], reordered.GrantedPermissionSets[0]
			for i := range reordered.GrantedPermissionSets {
				ids := reordered.GrantedPermissionSets[i].GrantedCapabilityIDs
				if len(ids) == 2 {
					ids[0], ids[1] = ids[1], ids[0]
				}
			}
			offsetExpiry := expiry.In(time.FixedZone("offset", 3600))
			reordered.ValidUntil = &offsetExpiry
			expectSame(saved, put(reordered, saved.Header.Get("ETag"), http.StatusOK))
			Expect(snapshot()).To(Equal(savedRow))
			Expect(audits()).To(BeEmpty())
		})

		// Scenario 1.3 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("refuses an undeclared set or an ineligible capability and keeps the previous grant", example("agent-registration.self-grant.not-eligible"), func() {
			definition := cast.AgentDefinition(links)
			declarations := definition["permission_sets"].([]fixtures.AgentPermissionSetBody)
			declarations[1].Capabilities = []fixtures.CapabilityEntryBody{fixtures.Mandatory(cast.ReadID.String())}
			updateAgent(definition)
			saved := put(map[string]any{}, "", http.StatusCreated)
			undeclared := adminCall(http.MethodPost, "/api/permission-sets", fixtures.PermissionSetBody{
				CanonicalID: "undeclared", Name: "Undeclared", Description: "Not declared by triage-bot",
				Capabilities: []fixtures.CapabilityEntryBody{fixtures.Optional(cast.ReadID.String())},
			}, nil, http.StatusCreated)
			var set struct {
				ID string `json:"id"`
			}
			Expect(json.Unmarshal(undeclared.Body, &set)).To(Succeed())
			Expect(set.ID).NotTo(BeEmpty())
			savedRow := snapshot()
			logs.Reset()
			for _, invalid := range []selfGrantEntry{entry(set.ID, cast.ReadID.String()), entry(cast.OperatorID.String(), cast.WriteID.String())} {
				response := put(selfGrantBody{GrantedPermissionSets: []selfGrantEntry{invalid}}, saved.Header.Get("ETag"), http.StatusBadRequest)
				expectValidation(response, invalid.PermissionSetID)
				if invalid.PermissionSetID == cast.OperatorID.String() {
					expectValidation(response, cast.WriteID.String())
				}
				expectSame(saved, read())
				Expect(snapshot()).To(Equal(savedRow))
			}
			Expect(audits()).To(BeEmpty())
		})

		// Scenario 1.4 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("refuses stale replacements and deletions including a recreated grant and lets unconditional writes win", example("agent-registration.self-grant.stale-if-match"), func() {
			original := put(optionalRequest(), "", http.StatusCreated)
			changed := put(map[string]any{}, original.Header.Get("ETag"), http.StatusOK)
			Expect(decode(changed).GrantedPermissionSets).To(Equal([]selfGrantEntry{mandatory()}))
			Expect(changed.Header.Get("ETag")).NotTo(Equal(original.Header.Get("ETag")))
			checkStale := func(etag string, saved helpers.CapturedResponse) {
				row := snapshot()
				logs.Reset()
				for _, method := range []string{http.MethodPut, http.MethodDelete} {
					var body any
					if method == http.MethodPut {
						body = optionalRequest()
					}
					response := adminCall(method, path, body, map[string]string{"If-Match": etag}, http.StatusPreconditionFailed)
					var failure helpers.ServiceAccountError
					Expect(json.Unmarshal(response.Body, &failure)).To(Succeed())
					Expect(failure).To(Equal(helpers.ServiceAccountError{Error: "precondition failed", Message: "self-grant version does not match"}))
					expectSame(saved, read())
					Expect(snapshot()).To(Equal(row))
				}
				Expect(audits()).To(BeEmpty())
			}
			checkStale(original.Header.Get("ETag"), changed)
			By("validating the request even when its validator is stale")
			past := time.Now().UTC().Add(-time.Hour)
			expectValidation(put(selfGrantBody{ValidUntil: &past}, original.Header.Get("ETag"), http.StatusBadRequest), "valid_until")
			expectSame(changed, read())
			Expect(audits()).To(BeEmpty())
			By("allowing an unconditional replacement and deletion")
			winner := put(optionalRequest(), "", http.StatusOK)
			Expect(winner.Header.Get("ETag")).NotTo(Equal(changed.Header.Get("ETag")))
			oldRow := snapshot()
			adminCall(http.MethodDelete, path, nil, nil, http.StatusNoContent)
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			put(winner.Body, winner.Header.Get("ETag"), http.StatusPreconditionFailed)
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			By("recreating an identical representation with a fresh incarnation")
			recreated := put(winner.Body, "", http.StatusCreated)
			Expect(recreated.Body).To(Equal(winner.Body))
			Expect(recreated.Header.Get("ETag")).NotTo(Equal(winner.Header.Get("ETag")))
			Expect(snapshot().ID).NotTo(Equal(oldRow.ID))
			Expect(snapshot().Version).To(Equal(int64(1)))
			checkStale(winner.Header.Get("ETag"), recreated)
			adminCall(http.MethodDelete, path, nil, map[string]string{"If-Match": recreated.Header.Get("ETag")}, http.StatusNoContent)
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
		})

		// Scenario 1.5 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("keeps an expired grant readable until deletion and treats an omitted expiry as indefinite", example("agent-registration.self-grant.expiry"), func() {
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			expiry := time.Now().UTC().Add(3 * time.Second).Truncate(time.Second)
			created := put(selfGrantBody{ValidUntil: &expiry}, "", http.StatusCreated)
			Expect(decode(created).ValidUntil).To(HaveValue(BeTemporally("==", expiry)))
			row := snapshot()
			logs.Reset()
			Eventually(time.Now, 10*time.Second, 100*time.Millisecond).Should(BeTemporally(">", expiry))
			expectSame(created, read())
			Expect(snapshot()).To(Equal(row))
			Expect(audits()).To(BeEmpty())
			By("retaining the expired grant when an expired body is replayed")
			expectValidation(put(created.Body, created.Header.Get("ETag"), http.StatusBadRequest), "valid_until")
			expectSame(created, read())
			adminCall(http.MethodDelete, path, nil, map[string]string{"If-Match": created.Header.Get("ETag")}, http.StatusNoContent)
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			indefinite := put(map[string]any{}, "", http.StatusCreated)
			Expect(decode(indefinite).ValidUntil).To(BeNil())
			Expect(indefinite.Header.Get("ETag")).NotTo(Equal(created.Header.Get("ETag")))
			By("setting and then clearing expiry by omission or explicit null")
			for _, clearing := range []map[string]any{{}, {"valid_until": nil}} {
				future := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
				timed := put(selfGrantBody{ValidUntil: &future}, "", http.StatusOK)
				Expect(decode(timed).ValidUntil).To(HaveValue(BeTemporally("==", future)))
				cleared := put(clearing, timed.Header.Get("ETag"), http.StatusOK)
				Expect(decode(cleared).ValidUntil).To(BeNil())
				Expect(cleared.Header.Get("ETag")).NotTo(Equal(timed.Header.Get("ETag")))
				expectSame(cleared, read())
			}
		})

		// Scenario 1.6 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("exposes no self-grant operation to a caller without operator access or on the end-user server", example("agent-registration.self-grant.admin-only"), func() {
			attempt := func() {
				for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
					var body any
					if method == http.MethodPut {
						body = optionalRequest()
					}
					userResponse := request(enduser, method, path, fixtures.DefaultPrincipal().String(), body, nil)
					Expect(userResponse.StatusCode).To(Equal(http.StatusNotFound), string(userResponse.Body))
					protected := request(admin, method, path, "", body, nil)
					Expect(protected.StatusCode).To(Equal(http.StatusUnauthorized), string(protected.Body))
					for _, response := range []helpers.CapturedResponse{userResponse, protected} {
						Expect(response.Header.Get("ETag")).To(BeEmpty())
						Expect(string(response.Body)).NotTo(ContainSubstring("granted_permission_sets"))
					}
				}
			}
			By("refusing creation before any grant exists")
			attempt()
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			Expect(audits()).To(BeEmpty())
			saved := put(optionalRequest(), "", http.StatusCreated)
			expectAudit("consent.agent_grant.created")
			row := snapshot()
			logs.Reset()
			By("refusing reads, replacements and revocations of an existing grant")
			attempt()
			expectSame(saved, read())
			Expect(snapshot()).To(Equal(row))
			Expect(audits()).To(BeEmpty())
		})

		// Scenario 1.7 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("requires an explicit capability for a mandatory set without mandatory capabilities", example("agent-registration.self-grant.mandatory-set-choice"), func() {
			updateSet(cast.ReaderID.String(), "reader", fixtures.Optional(cast.ReadID.String()))
			expectValidation(put(map[string]any{}, "", http.StatusBadRequest), cast.ReaderID.String())
			adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			Expect(audits()).To(BeEmpty())
			choice := selfGrantBody{GrantedPermissionSets: []selfGrantEntry{mandatory()}}
			saved := put(choice, "", http.StatusCreated)
			Expect(decode(saved).GrantedPermissionSets).To(Equal(choice.GrantedPermissionSets))
			row := snapshot()
			logs.Reset()
			By("rejecting an empty replacement without erasing a previous valid selection")
			expectValidation(put(map[string]any{}, saved.Header.Get("ETag"), http.StatusBadRequest), cast.ReaderID.String())
			expectSame(saved, read())
			Expect(snapshot()).To(Equal(row))
			Expect(audits()).To(BeEmpty())
			expectSame(saved, put(choice, saved.Header.Get("ETag"), http.StatusOK))
			Expect(audits()).To(BeEmpty())
		})

		// Scenario 1.8 from specs/20261211-122920-agent-grants-account-links/spec.md (User Story 1)
		It("refuses an explicitly selected optional set that would be empty and stores an explicit choice", example("agent-registration.self-grant.empty-selection"), func() {
			updateSet(cast.OperatorID.String(), "operator", fixtures.Optional(cast.WriteID.String()))
			for _, selection := range []map[string]any{
				{"permission_set_id": cast.OperatorID.String()},
				{"permission_set_id": cast.OperatorID.String(), "granted_capability_ids": []string{}},
			} {
				invalid := map[string]any{"granted_permission_sets": []map[string]any{selection}}
				expectValidationMessage(put(invalid, "", http.StatusBadRequest), "select at least one capability for permission set "+cast.OperatorID.String())
				adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			}
			Expect(audits()).To(BeEmpty())
			By("naming unresolved permission-set and capability references")
			for _, invalid := range []selfGrantEntry{entry("no-such-set", cast.ReadID.String()), entry(cast.OperatorID.String(), "no-such-capability")} {
				reference, kind := "no-such-set", "permission set"
				if invalid.PermissionSetID == cast.OperatorID.String() {
					reference, kind = "no-such-capability", "capability"
				}
				response := put(selfGrantBody{GrantedPermissionSets: []selfGrantEntry{invalid}}, "", http.StatusBadRequest)
				expectValidationMessage(response, "unknown or invalid "+kind+" reference "+reference)
				adminCall(http.MethodGet, path, nil, nil, http.StatusNotFound)
			}
			Expect(audits()).To(BeEmpty())
			By("leaving the optional set ungranted when it is omitted")
			saved := put(map[string]any{}, "", http.StatusCreated)
			Expect(decode(saved).GrantedPermissionSets).To(Equal([]selfGrantEntry{mandatory()}))
			row := snapshot()
			logs.Reset()
			emptySelection := selfGrantBody{GrantedPermissionSets: []selfGrantEntry{entry(cast.OperatorID.String(), []string{}...)}}
			expectValidationMessage(put(emptySelection, saved.Header.Get("ETag"), http.StatusBadRequest), "select at least one capability for permission set "+cast.OperatorID.String())
			expectSame(saved, read())
			Expect(snapshot()).To(Equal(row))
			Expect(audits()).To(BeEmpty())
			By("saving only the explicitly selected optional capability")
			repaired := put(optionalRequest(), saved.Header.Get("ETag"), http.StatusOK)
			Expect(decode(repaired).GrantedPermissionSets).To(ConsistOf(mandatory(), entry(cast.OperatorID.String(), cast.WriteID.String())))
			Expect(repaired.Header.Get("ETag")).NotTo(Equal(saved.Header.Get("ETag")))
			expectSame(repaired, read())
			expectAudit("consent.agent_grant.updated")
		})
	})
})
