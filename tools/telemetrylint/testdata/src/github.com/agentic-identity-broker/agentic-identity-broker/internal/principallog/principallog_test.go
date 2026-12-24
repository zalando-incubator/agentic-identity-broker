package principallog

import (
	"context"
	"log/slog"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestSkipped(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	p := id.Principal("someone")
	logger.InfoContext(context.Background(), "test", "principal", "raw")
	logger.InfoContext(context.Background(), "test", "owner", p.String())
}
