// Command repolint runs the repolint analyzers outside golangci-lint. From the repository root:
//
//	(cd tools/repolint && go build -o ../../bin/repolint ./cmd/repolint)
//	go vet -vettool="$PWD/bin/repolint" ./...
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
