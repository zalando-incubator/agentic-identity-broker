// Command prefetch fills the embedded PostgreSQL cache. `just postgres-prefetch` runs it.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgrestest"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := postgrestest.Prefetch(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "postgres-prefetch:", err)
		os.Exit(1)
	}
}
