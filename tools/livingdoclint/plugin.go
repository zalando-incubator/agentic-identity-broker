// Package livingdoclint checks that living-documentation facts are the values
// that tests assert. See .agents/skills/living-docs/SKILL.md.
//
// It is loaded into golangci-lint as a module plugin (.custom-gcl.yml).
package livingdoclint

import (
	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register.Plugin("livingdoclint", New)
}

type plugin struct{}

// New builds the golangci-lint plugin. It has no settings.
func New(any) (register.LinterPlugin, error) {
	return plugin{}, nil
}

func (plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return []*analysis.Analyzer{Analyzer}, nil
}

func (plugin) GetLoadMode() string {
	return register.LoadModeTypesInfo
}
