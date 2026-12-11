package errortext

import (
	"errors"
	"testing"
)

func TestFixturesAreNotChecked(t *testing.T) {
	if errors.New("EOF").Error() != "EOF" {
		t.Fatal("text")
	}
}
