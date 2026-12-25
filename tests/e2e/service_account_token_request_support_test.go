package e2e_test

import (
	"net/http"
	"slices"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
)

// tokenRequestBroker is the agent-subject broker with a mock provider and, after SeedJourneys, the
// objects of Journeys 1 to 3 of specs/20261223-194058-signed-assertions-client-credentials/spec.md.
// Plain HTTP is accepted for loopback only, as in production.
type tokenRequestBroker struct {
	*agentSubjectBroker
	Provider *helpers.MockTokenEndpoint
	Journey  *fixtures.TokenRequestCast
	secrets  []string
}

func newTokenRequestBroker() *tokenRequestBroker {
	provider, err := helpers.NewMockTokenEndpoint()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(func() { _ = provider.Stop() })
	return &tokenRequestBroker{
		agentSubjectBroker: newRecordedAgentSubjectBroker(func(cfg *ports.Config) {
			cfg.Security.SkipThirdpartyHTTPSValidation = false
		}),
		Provider: provider,
	}
}

// SeedJourneys creates the objects of Journeys 1 to 3 and registers their keys at the provider.
func (b *tokenRequestBroker) SeedJourneys() {
	journey, err := fixtures.SeedTokenRequestCast(b.Admin, b.Operator, b.Provider)
	Expect(err).NotTo(HaveOccurred())
	b.Journey = journey
	b.Keep(journey.Sensitive()...)
	b.RegisterKey(journey.GoogleKey)
	b.RegisterKey(journey.DirectoryKey)
	b.Logs.Reset()
}

// RegisterKey makes the provider accept assertions of the key.
func (b *tokenRequestBroker) RegisterKey(key fixtures.ServiceAccountKey) {
	Expect(b.Provider.RegisterKey(key.KeyID, key.Algorithm, key.Public)).To(Succeed())
}

// Keep remembers submitted secrets for ExpectNoSecrets.
func (b *tokenRequestBroker) Keep(secrets ...string) { b.secrets = append(b.secrets, secrets...) }

// ExpectNoSecrets scans every signal for the submitted secrets, the assertions and the provider's
// tokens and error descriptions (SC-007).
func (b *tokenRequestBroker) ExpectNoSecrets() {
	b.ExpectNoSecretInTelemetry(append(slices.Clone(b.secrets), b.Provider.Sensitive()...)...)
}

// AccountPath returns the path of an account.
func (b *tokenRequestBroker) AccountPath(serviceID id.ServiceID, accountID id.ServiceAccountID) string {
	return helpers.ServiceAccountPath(serviceID.String(), accountID.String())
}

// Account reads an account.
func (b *tokenRequestBroker) Account(serviceID id.ServiceID, accountID id.ServiceAccountID) helpers.ServiceAccount {
	account, err := b.AdminCall(http.MethodGet, b.AccountPath(serviceID, accountID), nil, http.StatusOK).ServiceAccount()
	Expect(err).NotTo(HaveOccurred())
	return account
}

// AccountStatus reads an account's status.
func (b *tokenRequestBroker) AccountStatus(serviceID id.ServiceID, accountID id.ServiceAccountID) helpers.ServiceAccountStatus {
	status, err := b.AdminCall(http.MethodGet, b.AccountPath(serviceID, accountID)+"/status", nil, http.StatusOK).Status()
	Expect(err).NotTo(HaveOccurred())
	return status
}

// UpdateAccount replaces the ceiling and, when credential is not nil, the credential.
func (b *tokenRequestBroker) UpdateAccount(serviceID id.ServiceID, accountID id.ServiceAccountID, scopes []string, credential map[string]any) helpers.ServiceAccount {
	body := map[string]any{"scopes": scopes}
	if credential != nil {
		body["credential"] = credential
	}
	account, err := b.AdminCall(http.MethodPut, b.AccountPath(serviceID, accountID), body, http.StatusOK).ServiceAccount()
	Expect(err).NotTo(HaveOccurred())
	return account
}

// ExpectProviderToken asserts a successful agent-subject exchange that hands out the provider's
// token, with the members of the merged response only.
func (b *tokenRequestBroker) ExpectProviderToken(response helpers.CapturedResponse, body map[string]any, token string, agentID id.AgentID) {
	Expect(response.StatusCode).To(Equal(http.StatusOK), string(response.Body))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(body).To(HaveKeyWithValue("access_token", token))
	Expect(body).To(HaveKeyWithValue("token_type", "Bearer"))
	Expect(body).To(HaveKeyWithValue("issued_token_type", helpers.AccessTokenTokenType))
	Expect(body).To(HaveKeyWithValue("agent_id", agentID.String()))
	Expect(body).To(HaveKeyWithValue("subject_category", "agent"))
	Expect(body).To(HaveKey("granted_permission_sets"))
	Expect(body).NotTo(HaveKey("principal"))
	Expect(body).NotTo(HaveKey("scope"))
}

// ExpectTokenRequestFailure asserts the constant server error of a failed token request and
// returns its audit record.
func (b *tokenRequestBroker) ExpectTokenRequestFailure(response helpers.CapturedResponse, body map[string]any, accountID id.ServiceAccountID, detail string) map[string]any {
	Expect(response.StatusCode).To(Equal(http.StatusInternalServerError), string(response.Body))
	Expect(response.Header.Get("Cache-Control")).To(Equal("no-store"))
	Expect(body).To(Equal(map[string]any{"error": "server_error", "error_description": "internal server error during token exchange"}))
	records := b.Records(agentSubjectFailedEvent)
	Expect(records).NotTo(BeEmpty())
	audit := records[len(records)-1]
	Expect(audit).To(HaveKeyWithValue("level", "ERROR"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.subject_category", "agent"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.service_account.id", accountID.String()))
	Expect(audit).To(HaveKeyWithValue("token_exchange.failure_stage", "refresh"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.failure_detail", detail))
	Expect(audit).To(HaveKeyWithValue("token_exchange.session.operation", "service_account_token"))
	Expect(audit).To(HaveKeyWithValue("token_exchange.session.dependency", "provider"))
	return audit
}

// CachedSessions counts the stored service-account sessions of an agent.
func (b *tokenRequestBroker) CachedSessions(agentID id.AgentID) int {
	var count int
	Expect(b.DB.QueryRow(`SELECT COUNT(*) FROM user_sessions WHERE principal_kind = 'agent' AND principal = $1`, agentID.String()).Scan(&count)).To(Succeed())
	return count
}

// expectAssertionClaims asserts the members every assertion of the broker carries: a lifetime of
// at most one hour from now and a unique identifier.
func expectAssertionClaims(request helpers.TokenRequest) {
	GinkgoHelper()
	Expect(request.VerifyError).NotTo(HaveOccurred())
	Expect(request.Header).To(HaveKeyWithValue("typ", "JWT"))
	issuedAt, ok := request.Claims["iat"].(float64)
	Expect(ok).To(BeTrue(), "iat")
	expiresAt, ok := request.Claims["exp"].(float64)
	Expect(ok).To(BeTrue(), "exp")
	Expect(issuedAt).To(BeNumerically("~", float64(time.Now().Unix()), 10))
	Expect(expiresAt - issuedAt).To(And(BeNumerically(">", 0), BeNumerically("<=", time.Hour.Seconds())))
	Expect(request.Claims["jti"]).NotTo(BeEmpty())
}

// scopeParameter joins scopes as a token request states them.
func scopeParameter(scopes ...string) string {
	sorted := slices.Clone(scopes)
	slices.Sort(sorted)
	return strings.Join(sorted, " ")
}
