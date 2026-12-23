package e2e_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

var _ = Describe("Service credential audit", Label("credential-lifecycle"), func() {
	const (
		changedEvent    = "service.thirdparty.credential_changed"
		rejectedEvent   = "service.thirdparty.credential_rejected"
		submittedSecret = "submitted-secret-value"
	)

	var (
		broker    *credentialBroker
		db        *sql.DB
		serviceID id.ServiceID
		before    serviceState
	)

	credentialRows := func() []model.DomainEvent {
		GinkgoHelper()
		var rows []model.DomainEvent
		for _, event := range helpers.CommittedDomainEvents(db) {
			if event.Event == changedEvent || event.Event == rejectedEvent {
				rows = append(rows, event)
			}
		}
		return rows
	}
	expectNoRecordedSecret := func() {
		GinkgoHelper()
		encoded, err := json.Marshal(helpers.CommittedDomainEvents(db))
		Expect(err).NotTo(HaveOccurred())
		for _, secret := range []string{submittedSecret, fixtures.CredentialClientSecret} {
			Expect(string(encoded)).NotTo(ContainSubstring(secret))
			Expect(broker.Logs.Raw()).NotTo(ContainSubstring(secret))
		}
	}

	BeforeEach(func() {
		ctx := context.Background()
		postgres, err := bootstrap.NewPostgresFixture(ctx)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(func() error { return postgres.Close(ctx) })
		db, err = sql.Open("pgx", postgres.ConnectionURL)
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(db.Close)
		broker = newCredentialBroker()
		Expect(broker.StartOnDatabase(postgres.ConnectionURL, fixtures.CIMDEndUserPublicURL)).To(Succeed())
		serviceID = broker.createStored("atlas-files")
		before = broker.read(serviceID.String())
	})

	Context("for an accepted credential write", func() {
		// Scenario 1 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 7)
		It("records one credential change with operator, service and metadata and no secret", func() {
			after := broker.replaceCredential(serviceID,
				fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticConfidential, "another-client", submittedSecret))

			rows := credentialRows()
			Expect(rows).To(HaveLen(1))
			Expect(rows[0].Event).To(Equal(changedEvent))
			Expect(rows[0].Attributes).To(HaveKeyWithValue("operator_principal", broker.Principal))
			Expect(rows[0].Attributes).To(HaveKeyWithValue("service_id", serviceID.String()))
			Expect(rows[0].Attributes).To(HaveKeyWithValue("operation", "credential_write"))
			Expect(rows[0].Attributes).To(HaveKeyWithValue("changes", ConsistOf("secret", "client_id")))
			for name, state := range map[string]serviceState{"previous_observed_credential": before, "credential": after} {
				group, ok := rows[0].Attributes[name].(map[string]any)
				Expect(ok).To(BeTrue(), name)
				Expect(group).To(HaveKeyWithValue("credential_source", "stored"), name)
				Expect(group).To(HaveKeyWithValue("client_registration", "static"), name)
				Expect(group).To(HaveKeyWithValue("client_id", state.credential()["client_id"]), name)
				Expect(group).To(HaveKeyWithValue("secret_stored", true), name)
				Expect(group).To(HaveKeyWithValue("managed_by", "operator"), name)
				Expect(group).To(HaveKey("changed_at"), name)
				Expect(group).NotTo(HaveKey("client_secret"), name)
			}
			expectNoRecordedSecret()
		})
	})

	Context("for a refused credential write", func() {
		// Scenario 2 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 7)
		It("records one rejection with the failed rule and no submitted value", func() {
			valid := fixtures.ServiceCredentialWrite(fixtures.CredentialModeStaticConfidential, fixtures.CredentialClientID, submittedSecret)
			for _, early := range []struct {
				reference, ifMatch string
				body               any
				status             int
			}{
				{serviceID.String(), "", valid, http.StatusPreconditionRequired},
				{serviceID.String(), `"99"`, valid, http.StatusPreconditionFailed},
				{serviceID.String(), before.ETag, map[string]any{"unknown_member": submittedSecret}, http.StatusBadRequest},
				{"atlas-files", before.ETag, valid, http.StatusBadRequest},
				{id.NewServiceID().String(), before.ETag, valid, http.StatusNotFound},
			} {
				expectErrorEnvelope(broker.writeCredential(early.reference, early.ifMatch, early.body), early.status)
			}
			Expect(credentialRows()).To(BeEmpty())

			expectErrorEnvelope(broker.writeCredential(serviceID.String(), before.ETag,
				map[string]any{"credential_source": "filesystem", "client_secret": submittedSecret}), http.StatusBadRequest)
			expectErrorEnvelope(broker.writeCredential(serviceID.String(), before.ETag,
				fixtures.ServiceCredentialWrite(fixtures.CredentialModeCIMDConfidential, "", "")), http.StatusConflict)

			rows := credentialRows()
			Expect(rows).To(HaveLen(2))
			for i, reason := range []string{"member_not_accepted", "cimd_key_unavailable"} {
				Expect(rows[i].Event).To(Equal(rejectedEvent))
				Expect(rows[i].Attributes).To(Equal(map[string]any{
					"operator_principal": broker.Principal,
					"service_id":         serviceID.String(),
					"operation":          "credential_write",
					"reason":             reason,
				}))
			}
			broker.expectUnchanged(serviceID, before)
			expectNoRecordedSecret()
		})
	})

	Context("for an accepted configuration write", func() {
		// Scenario 3 from specs/20261213-205021-decouple-credential-lifecycle/spec.md (User Story 7)
		It("records no credential change for a configuration write", func() {
			after := broker.configured(serviceID, before.ETag, before.configuration(map[string]any{"display_name": "Renamed"}))

			Expect(after.credential()).To(Equal(before.credential()))
			Expect(credentialRows()).To(BeEmpty())
			expectNoRecordedSecret()
		})
	})
})
