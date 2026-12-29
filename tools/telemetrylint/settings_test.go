package telemetrylint_test

import (
	"testing"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/telemetrylint"
)

func TestCustomSettings(t *testing.T) {
	analyzer, err := telemetrylint.NewAnalyzer(telemetrylint.Settings{
		Scopes:                     []string{"billing"},
		PrincipalKeyExemptPackages: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, root+"custom")
}

func TestCustomLogSettings(t *testing.T) {
	analyzer, err := telemetrylint.NewAnalyzer(telemetrylint.Settings{
		PrincipalLogKeys: []string{"owner"},
		DomainEventType:  root + "customlog.Fact",
	})
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzer, root+"customlog")
}

func TestPrincipalLogExemptPackages(t *testing.T) {
	t.Run("custom exemption", func(t *testing.T) {
		analyzer, err := telemetrylint.NewAnalyzer(telemetrylint.Settings{PrincipalLogExemptPackages: []string{"/internal/principallog$"}})
		if err != nil {
			t.Fatal(err)
		}
		dir, cleanup, err := analysistest.WriteFiles(map[string]string{
			"example.com/internal/principallog/principallog.go": "package principallog\n\nimport (\n\t\"context\"\n\t\"log/slog\"\n)\n\n" +
				"func exempt(ctx context.Context, logger *slog.Logger, raw string) {\n\tlogger.InfoContext(ctx, \"exempt\", \"principal\", raw)\n}\n",
			"example.com/internal/extproc/extproc.go": "package extproc\n\nimport (\n\t\"context\"\n\t\"log/slog\"\n)\n\n" +
				"func checked(ctx context.Context, logger *slog.Logger, raw string) {\n" +
				"\tlogger.InfoContext(ctx, \"checked\", \"principal\", raw) // want `principal-log: key \"principal\" is reserved for principals`\n}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		analysistest.Run(t, dir, analyzer, "example.com/internal/principallog", "example.com/internal/extproc")
	})

	t.Run("empty slice disables defaults", func(t *testing.T) {
		analyzer, err := telemetrylint.NewAnalyzer(telemetrylint.Settings{PrincipalLogExemptPackages: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		dir, cleanup, err := analysistest.WriteFiles(map[string]string{
			"example.com/internal/extproc/extproc.go": "package extproc\n\nimport (\n\t\"context\"\n\t\"log/slog\"\n)\n\n" +
				"func checked(ctx context.Context, logger *slog.Logger, raw string) {\n" +
				"\tlogger.InfoContext(ctx, \"checked\", \"principal\", raw) // want `principal-log: key \"principal\" is reserved for principals`\n}\n",
			"example.com/cmd/extproc-token-exchange/main.go": "package main\n\nimport (\n\t\"context\"\n\t\"log/slog\"\n)\n\n" +
				"func checked(ctx context.Context, logger *slog.Logger, raw string) {\n" +
				"\tlogger.InfoContext(ctx, \"checked\", \"principal\", raw) // want `principal-log: key \"principal\" is reserved for principals`\n}\n",
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		analysistest.Run(t, dir, analyzer, "example.com/internal/extproc", "example.com/cmd/extproc-token-exchange")
	})
}

func TestInvalidSettings(t *testing.T) {
	for name, settings := range map[string]telemetrylint.Settings{
		"scope not snake_case":       {Scopes: []string{"Billing"}},
		"principal not qualified":    {PrincipalType: "Principal"},
		"credential not qualified":   {CredentialTypes: []string{"example.com/model."}},
		"exempt pattern invalid":     {PrincipalKeyExemptPackages: []string{"("}},
		"log key empty":              {PrincipalLogKeys: []string{""}},
		"log exempt invalid":         {PrincipalLogExemptPackages: []string{"("}},
		"event type not qualified":   {DomainEventType: "Definition"},
		"event type trailing space":  {DomainEventType: "example.com/events.Definition "},
		"event type invalid ident":   {DomainEventType: "example.com/events.123Def"},
		"event type keyword":         {DomainEventType: "example.com/events.type"},
		"event type path whitespace": {DomainEventType: "example.com/my events.Definition"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := telemetrylint.NewAnalyzer(settings); err == nil {
				t.Fatal("NewAnalyzer accepted invalid settings")
			}
		})
	}
}

func TestPlugin(t *testing.T) {
	newPlugin, err := register.GetPlugin("telemetrylint")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newPlugin(map[string]any{"unknown": true}); err == nil {
		t.Fatal("plugin accepted an unknown setting")
	}
	plugin, err := newPlugin(map[string]any{"scopes": []string{"storage"}})
	if err != nil {
		t.Fatal(err)
	}
	if plugin.GetLoadMode() != register.LoadModeTypesInfo {
		t.Fatalf("load mode = %q, want %q", plugin.GetLoadMode(), register.LoadModeTypesInfo)
	}
	analyzers, err := plugin.BuildAnalyzers()
	if err != nil || len(analyzers) != 1 || analyzers[0].Name != "telemetrylint" {
		t.Fatalf("BuildAnalyzers() = %v, %v", analyzers, err)
	}
}
