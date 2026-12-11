package quality

import "testing"

func TestAgentQuery(t *testing.T) {
	query := `INSERT INTO agents (id) VALUES ($1) RETURNING *` // want repolint `^sqlprojection: SQL statement has the wildcard projection "RETURNING \*"`
	if query == ListAgents {
		t.Fatal("unexpected query")
	}
}
