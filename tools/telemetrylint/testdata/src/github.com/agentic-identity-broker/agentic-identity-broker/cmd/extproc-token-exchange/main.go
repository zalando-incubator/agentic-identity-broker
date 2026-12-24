// Command extproc-token-exchange stands for the ExtProc binary, which must not import id.Principal
// (LOGGING.md section 5.1, rule 10) and logs the raw principal under a reserved key.
package main

import (
	"context"
	"log/slog"
)

func main() {
	logPrincipal(context.Background(), slog.New(slog.DiscardHandler), "someone")
}

func logPrincipal(ctx context.Context, logger *slog.Logger, principal string) {
	logger.InfoContext(ctx, "approval required", "principal", principal)
}
