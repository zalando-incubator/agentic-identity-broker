// Package extproc_test exercises the production gRPC ExtProc service with controlled
// upstreams and, for broker authorization journeys, a migrated PostgreSQL-backed broker.
package extproc_test

import (
	"context"
	"testing"

	brokerbootstrap "github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/bootstrap"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var extprocPostgres *brokerbootstrap.SharedPostgresSuite

var _ = SynchronizedBeforeSuite(func() []byte {
	var data []byte
	var err error
	extprocPostgres, data, err = brokerbootstrap.StartSharedPostgresSuite(context.Background())
	Expect(err).NotTo(HaveOccurred(), "start embedded PostgreSQL with production migrations")
	return data
}, func(data []byte) {
	Expect(brokerbootstrap.ConfigureSharedPostgresFromBytes(data)).To(Succeed())
})

var _ = SynchronizedAfterSuite(func() {
	brokerbootstrap.ClearSharedPostgres()
}, func() {
	Expect(extprocPostgres.Close()).To(Succeed())
})

func TestExtProcTokenExchange(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "ExtProc Token Exchange E2E Suite")
}
