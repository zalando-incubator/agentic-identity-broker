package repolint_test

import (
	"fmt"
	"path/filepath"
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

func TestBuilderWiring(t *testing.T) {
	for _, variant := range []string{"wired", "duplicate", "funcvalue", "absent", "factory", "declared", "nofactory", "reassigned", "otherfile"} {
		t.Run(variant, func(t *testing.T) {
			analysistest.Run(t, analysistest.TestData(), repolint.BuilderWiring, brokerModule+"/builderwiring/"+variant+"/internal/app")
		})
	}
	t.Run("missing builder.go in production internal/app", func(t *testing.T) {
		dir, cleanup, err := analysistest.WriteFiles(map[string]string{
			brokerInternal + "/app/wire.go": "package app // want `^internal/app does not contain builder\\.go; keep local OAuth2 wiring in builder\\.go so that builderwiring checks it \\(constitution Principle XII, tools/repolint/builderwiring\\.go\\)$`\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		analysistest.Run(t, dir, repolint.BuilderWiring, brokerInternal+"/app")
	})
	t.Run("fixture internal/app without builder.go is skipped", func(t *testing.T) {
		dir, cleanup, err := analysistest.WriteFiles(map[string]string{
			brokerModule + "/tools/lintrules/testdata/handlercomment/internal/app/app.go": "package app\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		analysistest.Run(t, dir, repolint.BuilderWiring, brokerModule+"/tools/lintrules/testdata/handlercomment/internal/app")
	})
}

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

// routeReport reports the result of RouteTable as diagnostics, so that a fixture states each
// extracted route in a want comment at its registration.
var routeReport = &analysis.Analyzer{
	Name:     "routereport",
	Doc:      "report the result of routetable",
	Requires: []*analysis.Analyzer{repolint.RouteTable},
	Run: func(pass *analysis.Pass) (any, error) {
		routes, ok := pass.ResultOf[repolint.RouteTable].(*repolint.Routes)
		if !ok {
			return nil, fmt.Errorf("routetable returned %T", pass.ResultOf[repolint.RouteTable])
		}
		for _, setup := range routes.Setups {
			for _, route := range setup.Routes {
				path := route.Path
				if route.TrailingSlash {
					path += " (also with a trailing slash)"
				}
				pass.Reportf(route.Pos, "%s: %s %s", setup.Name, route.Method, path)
			}
			for _, unextracted := range setup.Unextracted {
				pass.Reportf(unextracted.Pos, "%s: unextracted: %s", setup.Name, unextracted.Reason)
			}
		}
		return nil, nil
	},
}

func routesTestData() string {
	return filepath.Join(analysistest.TestData(), "routes")
}

func TestRouteTable(t *testing.T) {
	analysistest.Run(t, routesTestData(), routeReport, "routetable")
}

func TestRouteShape(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "simple parameter", path: "/api/agents/{id}", want: "/api/agents/{}"},
		{name: "wildcard matcher", path: "/api/files/{resource:.*}", want: "/api/files/{}"},
		{name: "nested brace matcher", path: "/items/{id:[0-9]{4}}", want: "/items/{}"},
		{name: "nested brace matcher with suffix", path: "/items/{id:[0-9]{2,4}}/detail", want: "/items/{}/detail"},
		{name: "trailing slash", path: "/api/agents/{id}/", want: "/api/agents/{}/"},
		{name: "double trailing slash", path: "/api/items//", want: "/api/items//"},
		{name: "root path", path: "/", want: "/"},
		{name: "empty path", path: "", want: "/"},
		{name: "catch-all wildcard", path: "/*", want: "/*"},
		{name: "literal colon segment", path: "/api/:health", want: "/api/:health"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := repolint.RouteShape(test.path); got != test.want {
				t.Fatalf("RouteShape(%q) = %q, want %q", test.path, got, test.want)
			}
		})
	}
}

func TestHandlerComment(t *testing.T) {
	analysistest.Run(t, routesTestData(), repolint.HandlerComment,
		brokerInternal+"/adapters/http/routing", brokerInternal+"/adapters/http/handlers/admin", brokerInternal+"/app")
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
	if len(names) != len(analyzers) || !names["builderwiring"] || !names["errortext"] || !names["handlercomment"] || !names["idconversion"] || !names["mustparseid"] ||
		!names["portbypass"] || !names["routingwiring"] || !names["sqlprojection"] || !names["testcanfail"] {
		t.Fatalf("BuildAnalyzers() returned %d analyzers named %v", len(analyzers), names)
	}
}
