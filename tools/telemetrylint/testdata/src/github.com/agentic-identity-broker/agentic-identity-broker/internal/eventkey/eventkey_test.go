package eventkey

import (
	"context"
	"log/slog"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
)

func TestSkipped(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	var definition domainevent.Definition
	logger.InfoContext(context.Background(), "test", "action", definition)
	logger.InfoContext(context.Background(), "test", slog.Group("details", "event", definition))
}
