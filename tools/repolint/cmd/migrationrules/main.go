// Command migrationrules checks the files in migrations/ with repolint.CheckMigrations. From the
// repository root:
//
//	(cd tools/repolint && go run ./cmd/migrationrules -root ../..)
//
// Exit codes: 0 when the migrations comply, 1 on a violation, 2 on a usage or read error.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/repolint"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	findings, err := repolint.CheckMigrations(os.DirFS(filepath.Join(*root, "migrations")))
	if err != nil {
		fmt.Fprintln(os.Stderr, "migrationrules:", err)
		os.Exit(2)
	}
	for _, finding := range findings {
		fmt.Println(finding)
	}
	if len(findings) > 0 {
		fmt.Fprintln(os.Stderr, "migrationrules: the migrations do not comply with the rules.")
		os.Exit(1)
	}
}
