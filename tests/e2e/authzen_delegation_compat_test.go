package e2e_test

import (
	"net/http"
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.yaml.in/yaml/v3"
)

func enduserOpenAPI() map[string]any {
	// Relative to the package directory, which the test binary uses as its working directory.
	raw, err := os.ReadFile("../../api/enduser/openapi.yaml")
	Expect(err).NotTo(HaveOccurred())
	var document map[string]any
	Expect(yaml.Unmarshal(raw, &document)).To(Succeed())
	return document
}

var _ = Describe("Token exchange compatibility during the AuthZEN deprecation window", Label("authzen-delegation"), func() {
	var f *authzenFixture

	BeforeEach(func() {
		f = newAuthZENFixture(nil)
		f.SeedSession(f.Repo, []string{"read:repo"})
	})

	// Scenario US4.6 from specs/054-authzen-delegation-pip/spec.md
	It("keeps principal, agent_id, and deprecated granted_permission_sets on exchange", example("delegation-lookup.rollout.exchange-fields"), func() {
		status, body := f.Exchange(authzenRepoResource)

		Expect(status).To(Equal(http.StatusOK))
		Expect(body["principal"]).To(Equal("alice@example.com"))
		Expect(body["agent_id"]).To(Equal(f.Agent.ID.String()))
		Expect(body["granted_permission_sets"]).To(Equal(map[string]any{
			f.Reader.ID.String(): []any{f.Repo.ID.String()},
			f.Writer.ID.String(): []any{f.Repo.ID.String(), f.Wiki.ID.String()},
		}))

		document := enduserOpenAPI()
		properties := document["components"].(map[string]any)["schemas"].(map[string]any)["TokenExchangeResponse"].(map[string]any)["properties"].(map[string]any)
		Expect(fact("granted_permission_sets_schema", properties["granted_permission_sets"])).To(HaveKeyWithValue("deprecated", true))
		Expect(properties["principal"]).NotTo(HaveKey("deprecated"))
		Expect(properties["agent_id"]).NotTo(HaveKey("deprecated"))
	})
})
