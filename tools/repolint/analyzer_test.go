package repolint_test

import (
	"testing"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/repolint"
)

func TestErrorText(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.ErrorText, "errortext")
}

func TestTestCanFail(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.TestCanFail, "testcanfail", "testcanfail/helper", "testcanfail/production", "testcanfail/wrap")
}

func TestPlugin(t *testing.T) {
	newPlugin, err := register.GetPlugin("repolint")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newPlugin(map[string]any{"unknown": true}); err == nil {
		t.Fatal("plugin accepted an unknown setting")
	}
	plugin, err := newPlugin(nil)
	if err != nil {
		t.Fatal(err)
	}
	if plugin.GetLoadMode() != register.LoadModeTypesInfo {
		t.Fatalf("load mode = %q, want %q", plugin.GetLoadMode(), register.LoadModeTypesInfo)
	}
	analyzers, err := plugin.BuildAnalyzers()
	if err != nil {
		t.Fatal(err)
	}
	if err := analysis.Validate(analyzers); err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, analyzer := range analyzers {
		names[analyzer.Name] = true
	}
	if len(names) != len(analyzers) || !names["errortext"] || !names["testcanfail"] {
		t.Fatalf("BuildAnalyzers() returned %d analyzers named %v", len(analyzers), names)
	}
}
