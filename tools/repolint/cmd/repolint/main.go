// Command repolint runs the repolint analyzers outside golangci-lint. From the repository root:
//
//	(cd tools/repolint && go build -o ../../bin/repolint ./cmd/repolint)
//	go vet -vettool="$PWD/bin/repolint" ./...
//
// It applies no .golangci.yml exclusions and no //nolint directives, so it also reports findings
// that `just lint` excludes or suppresses on purpose. `just lint` is the gate. Unlike golangci-lint,
// it does not print the analyzer name; the source file at the end of each message names the rule.
//
// go vet type-checks with the selected toolchain. The standalone form (bin/repolint ./...) loads
// the dependencies from source and needs the go.mod toolchain first on PATH: an older go binary
// that switches toolchains reports an old language version for the standard library.
package main

import (
	"golang.org/x/tools/go/analysis/multichecker"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/repolint"
)

func main() {
	multichecker.Main(repolint.Analyzers()...)
}
