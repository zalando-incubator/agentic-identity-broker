// Package postgresimage reads the PostgreSQL image reference pinned in
// build/docker/Dockerfile.postgres, so every PostgreSQL test container uses the same image.
package postgresimage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Reference returns the digest-pinned image reference from the FROM line of
// build/docker/Dockerfile.postgres.
func Reference() (string, error) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("locate postgresimage source file")
	}
	path := filepath.Join(filepath.Dir(source), "..", "..", "build", "docker", "Dockerfile.postgres")
	data, err := os.ReadFile(path) // #nosec G304 -- fixed repository-owned path.
	if err != nil {
		return "", fmt.Errorf("read PostgreSQL image pin: %w", err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if ref, found := strings.CutPrefix(strings.TrimSpace(line), "FROM "); found {
			return strings.TrimSpace(ref), nil
		}
	}
	return "", fmt.Errorf("%s has no FROM line", path)
}
