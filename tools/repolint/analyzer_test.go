package repolint_test

import (
	"testing"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/repolint"
)

const (
	brokerModule   = "github.com/agentic-identity-broker/agentic-identity-broker"
	brokerInternal = brokerModule + "/internal"
)

func TestErrorText(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.ErrorText, "errortext")
}

func TestIDConversion(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.IDConversion, brokerInternal+"/idconversion", brokerInternal+"/domain/id")
}

func TestMustParseID(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.MustParseID,
		brokerInternal+"/mustparseid", brokerInternal+"/domain/id", brokerModule+"/cmd/mustparseid", brokerModule+"/tests/fixtures")
}

func TestSQLProjection(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.SQLProjection, "sqlprojection")
}

func TestPortBypass(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.PortBypass,
		brokerInternal+"/ports", brokerInternal+"/adapters/http", brokerInternal+"/adapters/http/handlers", brokerInternal+"/domain/agents")
}

func TestRoutingWiring(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.RoutingWiring,
		brokerInternal+"/adapters/http/routing", brokerInternal+"/domain/agents", brokerInternal+"/app")
}

func TestTestCanFail(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), repolint.TestCanFail, "testcanfail", "testcanfail/helper", "testcanfail/production", "testcanfail/wrap")
}

func TestTestCanFailRawImport(t *testing.T) {
	dir, cleanup, err := analysistest.WriteFiles(map[string]string{
		"rawimport/rawimport_test.go": "package rawimport\n\nimport (\n\t\"io\"\n\t\"strings\"\n\t`testing`\n)\n\n" +
			"func TestRawImportEmpty(t *testing.T) {} // want `TestRawImportEmpty has no reachable failure call`\n\n" +
			"func TestRawImportUnresolvedCall(t *testing.T) {\n\tvar r io.Reader = strings.NewReader(\"\")\n\t_, _ = r.Read(nil)\n}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	analysistest.Run(t, dir, repolint.TestCanFail, "rawimport")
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
	if len(names) != len(analyzers) || !names["errortext"] || !names["idconversion"] || !names["mustparseid"] ||
		!names["portbypass"] || !names["routingwiring"] || !names["sqlprojection"] || !names["testcanfail"] {
		t.Fatalf("BuildAnalyzers() returned %d analyzers named %v", len(analyzers), names)
	}
}
