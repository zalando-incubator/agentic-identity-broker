package sqlprojection

import "testing"

func TestQuery(t *testing.T) {
	const query = `SELECT * FROM agents` // want `wildcard projection "SELECT \*"`
	if query == "" {
		t.Fatal("empty query")
	}
}
