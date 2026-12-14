package testcanfail

import "testing"

type Servant interface{ Serve() }

type Server struct{}

func (Server) Serve() {}

// TestHelper is in a file that is not a test file, so it is not a test.
func TestHelper(t *testing.T) {}
