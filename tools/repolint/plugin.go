// Package repolint checks repository rules for architecture and code quality that need type
// information and are not part of a coding standard. AGENTS.md files do not repeat these rules, so each
// analyzer documents its own. tools/telemetrylint checks the logging and OpenTelemetry standards.
//
// It is loaded into golangci-lint as a module plugin (.custom-gcl.yml) and enabled as repolint in
// .golangci.yml. golangci-lint reports each issue under the plugin name and starts its message with
// the analyzer name, which identifies the rule. The analyzers do not repeat it in the message.
package repolint

import (
	"fmt"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register.Plugin("repolint", New)
}

type plugin struct{}

// New builds the golangci-lint plugin. The analyzers take no settings.
func New(raw any) (register.LinterPlugin, error) {
	if _, err := register.DecodeSettings[struct{}](raw); err != nil {
		return nil, fmt.Errorf("repolint settings: %w", err)
	}
	return plugin{}, nil
}

func (plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return Analyzers(), nil
}

func (plugin) GetLoadMode() string {
	return register.LoadModeTypesInfo
}

// Analyzers returns one analyzer for each rule family. RouteTable is not in the list: it reports
// no diagnostics. HandlerComment requires it, and cmd/openapiroutes runs it.
func Analyzers() []*analysis.Analyzer {
	return []*analysis.Analyzer{BuilderWiring, ErrorText, HandlerComment, IDConversion, MustParseID, PortBypass, RoutingWiring, SQLProjection, TestCanFail}
}
