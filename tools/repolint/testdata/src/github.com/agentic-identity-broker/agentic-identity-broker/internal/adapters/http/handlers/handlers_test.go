package handlers

import (
	"context"
	"testing"
)

func TestServe(t *testing.T) {
	h := &Handler{}
	if h.Agents != nil {
		_, _ = h.Agents.Get(context.Background(), "a")
	}
}
