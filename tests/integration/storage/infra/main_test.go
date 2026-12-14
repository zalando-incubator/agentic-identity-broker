//go:build integration
// +build integration

package storage_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/integration/bootstrap"
)

func TestMain(m *testing.M) {
	code := m.Run()

	if err := bootstrap.TerminateSharedPostgres(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to stop shared PostgreSQL server: %v\n", err)
	}

	os.Exit(code)
}
