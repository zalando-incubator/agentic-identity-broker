package id

import "testing"

func TestMustParseAgentIDPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("MustParseAgentID did not panic")
		}
	}()
	MustParseAgentID("not-a-uuid")
}
