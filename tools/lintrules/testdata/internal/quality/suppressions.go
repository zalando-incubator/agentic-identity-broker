// Package quality holds deliberate violations of the code-quality linters that .golangci.yml
// enables for issue #653.
package quality

import "os"

func Suppressions(name string) error {
	os.Remove(name)        //nolint // want nolintlint `should mention specific linter`
	return os.Remove(name) //nolint:errcheck // want nolintlint `is unused for linter "errcheck"`
}

func Unexplained(name string) {
	/* // want nolintlint `should provide explanation` */ os.Remove(name) //nolint:errcheck
}
