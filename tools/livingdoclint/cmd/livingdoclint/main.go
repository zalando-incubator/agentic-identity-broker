// Command livingdoclint runs the livingdoclint analyzer outside golangci-lint,
// for example: go run ./cmd/livingdoclint ./... from the repository root module.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoclint"
)

func main() {
	singlechecker.Main(livingdoclint.Analyzer)
}
