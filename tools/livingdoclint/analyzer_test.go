package livingdoclint_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoclint"
)

const root = "github.com/agentic-identity-broker/agentic-identity-broker/"

func TestAnalyzer(t *testing.T) {
	for _, pkg := range []string{"internal/unit", "tests/e2e"} {
		t.Run(pkg, func(t *testing.T) {
			analysistest.Run(t, analysistest.TestData(), livingdoclint.Analyzer, root+pkg)
		})
	}
}
