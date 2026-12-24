package logging

import (
	"context"
	"log/slog"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

func TestPrincipalStrings(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	p := id.Principal("someone")
	if p.IsZero() {
		t.Fatal("the principal is empty")
	}
	logger.InfoContext(context.Background(), "grant revoked", slog.Any("principal", p))
	logger.InfoContext(context.Background(), "grant revoked", slog.String("principal", "someone")) // want gocritic `slog\.String under a reserved principal key`
	logger.InfoContext(context.Background(), "grant revoked", slog.String("owner", p.String()))    // want gocritic `principal logged as a string`
	logger.InfoContext(context.Background(), "grant revoked", slog.String("owner", string(p)))     // want gocritic `principal logged as a string`
	var definition domainevent.Definition
	logger.InfoContext(context.Background(), "grant revoked", "outcome", definition)
}
