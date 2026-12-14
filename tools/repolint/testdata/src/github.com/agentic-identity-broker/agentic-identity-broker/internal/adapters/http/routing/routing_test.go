package routing

import (
	"net/http"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/handlers"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func TestSetup(t *testing.T) {
	h := &app.Handlers{Agents: &handlers.Handler{}}
	if h.Agents == nil {
		t.Fatal("no handler")
	}
	Setup(http.NewServeMux(), app.NewBuilder(), ports.Config{})
}
