package e2e_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/helpers"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/livingdoc"
	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const e2eUpstreamBaseURLEnv = "E2E_UPSTREAM_BASE_URL"

var (
	suiteUpstream *helpers.MockUpstreamOAuth2Server
	suitePostgres *bootstrap.SharedPostgresSuite
)

type e2eSuiteBootstrapData struct {
	UpstreamURL string          `json:"upstream_url"`
	Postgres    json.RawMessage `json:"postgres"`
}

var _ = livingdoc.Record(func(record func(evidence.Exchange)) {
	bootstrap.ObserveHTTPExchanges(func(observed bootstrap.ObservedExchange) {
		record(livingdoc.HTTPExchange(observed.Request, observed.RequestBody, observed.Response, observed.ResponseBody))
	})
})

func example(id string) Labels { return livingdoc.Example(id) }

func fact[T any](name string, value T) T { return livingdoc.Fact(name, value) }

func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "OAuth2 Authorization Server E2E Suite")
}

func TestCredentialBrokerProcess(t *testing.T) {
	if os.Getenv("AIB_CREDENTIAL_BROKER_HELPER") != "1" {
		return
	}
	if err := bootstrap.RunCredentialBrokerProcess(); err != nil {
		t.Fatal(err)
	}
}

var _ = SynchronizedBeforeSuite(func() []byte {
	suiteUpstream = helpers.NewMockUpstreamOAuth2Server()
	var pgBytes []byte
	var err error
	suitePostgres, pgBytes, err = bootstrap.StartSharedPostgresSuite(context.Background())
	Expect(err).NotTo(HaveOccurred(), "start shared PostgreSQL container for backend E2E suite")
	payload, err := json.Marshal(e2eSuiteBootstrapData{
		UpstreamURL: suiteUpstream.URL(),
		Postgres:    pgBytes,
	})
	Expect(err).NotTo(HaveOccurred())
	return payload
}, func(data []byte) {
	var payload e2eSuiteBootstrapData
	Expect(json.Unmarshal(data, &payload)).To(Succeed())
	Expect(os.Setenv(e2eUpstreamBaseURLEnv, payload.UpstreamURL)).To(Succeed())
	Expect(bootstrap.ConfigureSharedPostgresFromBytes(payload.Postgres)).To(Succeed())
})

var _ = SynchronizedAfterSuite(func() {
	bootstrap.ClearSharedPostgres()
	_ = os.Unsetenv(e2eUpstreamBaseURLEnv)
}, func() {
	if suitePostgres != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = suitePostgres.Close(ctx)
	}
	if suiteUpstream != nil {
		suiteUpstream.Close()
	}
})
