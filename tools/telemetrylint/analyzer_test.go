package telemetrylint_test

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/telemetrylint"
)

const (
	module = "github.com/agentic-identity-broker/agentic-identity-broker/"
	root   = module + "internal/"
)

func TestAnalyzer(t *testing.T) {
	analyzer, err := telemetrylint.NewAnalyzer(telemetrylint.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{
		root + "scopes", root + "spans", root + "metrics", root + "attrs", root + "principallog", root + "eventkey",
		root + "extproc/exempt", module + "cmd/extproc-token-exchange", root + "domain/id", root + "domain/model", root + "domain/domainevent",
	} {
		t.Run(pkg, func(t *testing.T) {
			analysistest.Run(t, analysistest.TestData(), analyzer, pkg)
		})
	}
}
