package e2e_test

import (
	"net/http"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

// calendarGroupWithMetadata is the Journey 4 Calendar group: catalogue labels on the group and
// sentinel metadata on View events, none on Create and edit events.
func calendarGroupWithMetadata(googleID string) fixtures.CapabilityGroupBody {
	body := fixtures.CalendarGroupBody(googleID)
	body.Metadata = &fixtures.MetadataBody{
		Labels:      map[string]string{"catalogue.example.com/domain": "productivity"},
		Annotations: map[string]string{"gitops.example.com/source": "catalogue/google-calendar.yaml"},
	}
	body.Capabilities[0].Metadata = &fixtures.MetadataBody{Labels: fixtures.SentinelLabels(), Annotations: fixtures.SentinelAnnotations()}
	return body
}

var _ = Describe("Capability Group and Capability Metadata", func() {
	Context("with the capability fixture", func() {
		var env *capabilityEnv

		BeforeEach(func() {
			env = newCapabilityEnv()
		})

		// Spec: US4.1 — specs/20261127-140720-capability-model/spec.md (User Story 4, Scenario US4.1)
		It("stores, returns and fully replaces labels and annotations on a group and its capabilities", example("permission-sets.capability-groups.metadata"), func() {
			googleID := env.google.ID.String()
			request := calendarGroupWithMetadata(googleID)
			created := env.createGroup(request)
			Expect(created.Metadata).To(Equal(request.Metadata))
			Expect(created.Capabilities[0].Metadata).To(Equal(request.Capabilities[0].Metadata))
			Expect(created.Capabilities[1].Metadata).To(BeNil(), "empty metadata is omitted")

			By("reading the group by UUID, by canonical ID and in the list")
			Expect(env.group(created.ID)).To(Equal(created))
			Expect(env.group("google-calendar")).To(Equal(created))
			Expect(env.groups()).To(Equal([]fixtures.CapabilityGroupResponseBody{created}))

			By("replacing the group: omitted metadata empties it, sent metadata replaces it")
			update := created.AsRequest()
			update.Metadata = nil
			update.Capabilities[1].Metadata = &fixtures.MetadataBody{Labels: map[string]string{"risk": "write"}}
			resp := env.adminRequest(http.MethodPut, "/api/capability-groups/"+created.ID, update)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			updated := env.group(created.ID)
			Expect(updated.Metadata).To(BeNil())
			Expect(updated.Capabilities[0].Metadata).To(Equal(request.Capabilities[0].Metadata), "metadata sent back unchanged is kept")
			Expect(updated.Capabilities[1].Metadata).To(Equal(&fixtures.MetadataBody{Labels: map[string]string{"risk": "write"}}))
			Expect(updated.Capabilities[0].ID).To(Equal(created.Capabilities[0].ID))

			By("omitting a capability's metadata on PUT")
			update = updated.AsRequest()
			update.Capabilities[0].Metadata = nil
			resp = env.adminRequest(http.MethodPut, "/api/capability-groups/"+created.ID, update)
			Expect(resp.Status).To(Equal(http.StatusOK), string(resp.Body))
			Expect(env.group(created.ID).Capabilities[0].Metadata).To(BeNil())
		})

		// Spec: US4.2 — specs/20261127-140720-capability-model/spec.md (User Story 4, Scenario US4.2)
		It("rejects invalid group or capability metadata with 400 and changes nothing", example("permission-sets.capability-groups.metadata-invalid"), func() {
			googleID := env.google.ID.String()
			created := env.createGroup(calendarGroupWithMetadata(googleID))
			before := env.groups()

			reserved := created.AsRequest()
			reserved.Metadata = &fixtures.MetadataBody{Labels: map[string]string{"agenticidentitybroker.dev/tier": "gold"}}
			tooMany := created.AsRequest()
			tooMany.Capabilities[1].Metadata = &fixtures.MetadataBody{Labels: fixtures.LabelsOfCount(65)}
			tooLarge := calendarGroupWithMetadata(googleID)
			tooLarge.CanonicalID = "google-calendar-copy"
			tooLarge.Capabilities[0].CanonicalID, tooLarge.Capabilities[1].CanonicalID = "copy-view", "copy-edit"
			tooLarge.Capabilities[0].Metadata = &fixtures.MetadataBody{Annotations: fixtures.AnnotationsOfDecodedSize(65537)}

			for _, tc := range []struct {
				method, path string
				body         any
				message      string
			}{
				{http.MethodPut, "/api/capability-groups/" + created.ID, reserved, "metadata.labels contains a reserved key"},
				{http.MethodPut, "/api/capability-groups/" + created.ID, tooMany, "capabilities[1]: metadata.labels contains more than 64 entries"},
				{http.MethodPost, "/api/capability-groups", tooLarge, "capabilities[0]: metadata.annotations exceeds 65536 bytes"},
			} {
				resp := env.adminRequest(tc.method, tc.path, tc.body)
				Expect(resp.Status).To(Equal(http.StatusBadRequest), string(resp.Body))
				problem := capabilityDecode[struct {
					Error   string `json:"error"`
					Message string `json:"message"`
				}](resp)
				Expect(problem.Error).To(Equal("validation failed"))
				Expect(problem.Message).To(Equal(tc.message))
				Expect(env.groups()).To(Equal(before), "nothing changes")
			}
		})

		// Spec: US4.3 — specs/20261127-140720-capability-model/spec.md (User Story 4, Scenario US4.3)
		It("keeps capability metadata out of permission sets and the end-user API", example("permission-sets.capability-groups.metadata-admin-only"), func() {
			googleID := env.google.ID.String()
			env.createGroup(calendarGroupWithMetadata(googleID))
			set := env.createSet(fixtures.CalendarSetBody())
			agentID := env.createAgent(fixtures.WorkspaceAssistantBody(googleID, fixtures.AgentPermissionSetBody{
				PermissionSetID: set.ID, RequirementType: "mandatory",
			}))

			responses := map[string]capabilityResponse{
				"permission set": env.adminRequest(http.MethodGet, "/api/permission-sets/"+set.ID, nil),
				"consent detail": env.userRequest(http.MethodGet, "/api/consent/agents/"+agentID.String(), nil),
			}
			for name, resp := range responses {
				Expect(resp.Status).To(Equal(http.StatusOK), "%s: %s", name, string(resp.Body))
				for _, sentinel := range fixtures.MetadataSentinels() {
					Expect(string(resp.Body)).NotTo(ContainSubstring(sentinel), "%s carries no capability metadata", name)
				}
			}
		})
	})

	Context("with telemetry capture", func() {
		var broker *metadataBroker

		BeforeEach(func() {
			broker = newClonedMetadataBroker()
		})

		// Spec: US4.4 — specs/20261127-140720-capability-model/spec.md (User Story 4, Scenario US4.4)
		It("audits capability group writes without metadata keys or values in any log, span or metric", example("permission-sets.capability-groups.metadata-audit"), func() {
			suffix := id.NewCapabilityGroupID().String()
			body := metadataCapabilityGroupBody(suffix, broker.serviceID, fixtures.SentinelMetadataJSON())
			body = strings.Replace(body, `"read_only":true,`, `"read_only":true,"metadata":`+fixtures.SentinelMetadataJSON()+`,`, 1)
			broker.telemetry.Logs.Reset()

			created := broker.expectAdmin(http.MethodPost, "/api/capability-groups", body, http.StatusCreated)
			want := map[string]any{"labels": stringMap(fixtures.SentinelLabels()), "annotations": stringMap(fixtures.SentinelAnnotations())}
			Expect(created.body["metadata"]).To(Equal(want))
			Expect(created.body["capabilities"].([]any)[0].(map[string]any)["metadata"]).To(Equal(want))
			path := "/api/capability-groups/" + created.body["id"].(string)
			broker.expectAdmin(http.MethodPut, path, body, http.StatusOK)
			broker.expectAdmin(http.MethodDelete, path, "", http.StatusNoContent)

			Expect(fact("created_audit_records", broker.auditRecords("capability.capability_group.created"))).To(Equal(1))
			Expect(fact("updated_audit_records", broker.auditRecords("capability.capability_group.updated"))).To(Equal(1))
			Expect(fact("deleted_audit_records", broker.auditRecords("capability.capability_group.deleted"))).To(Equal(1))
			broker.expectNoSentinelLeaks()
		})
	})
})
