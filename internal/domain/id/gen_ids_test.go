package id

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeneratedIDsAreCurrent(t *testing.T) {
	const generated = "uuid_ids_gen.go"
	generator, err := filepath.Abs("gen_ids.go")
	require.NoError(t, err)
	// The generator is not part of the package. This read makes the test cache depend on it.
	_, err = os.ReadFile(generator)
	require.NoError(t, err)

	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "go", "run", generator)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)

	want, err := os.ReadFile(filepath.Join(dir, generated))
	require.NoError(t, err)
	got, err := os.ReadFile(generated)
	require.NoError(t, err)
	if !bytes.Equal(want, got) {
		t.Fatalf("%s is not the output of gen_ids.go. Do not edit it by hand: run `go generate ./internal/domain/id/` and commit the result (internal/domain/id/AGENTS.md, Code Generation)", generated)
	}
}
