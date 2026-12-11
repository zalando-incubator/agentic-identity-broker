package bootstrap

import (
	"fmt"
	"os"
	"os/exec"
)

func CanAccessContainerRuntime() error {
	if err := exec.Command("docker", "ps").Run(); err == nil {
		return nil
	}
	return fmt.Errorf("docker is not accessible")
}

// DisableReaperForRemoteDocker turns off the testcontainers reaper when DOCKER_HOST names a remote
// runtime, unless TESTCONTAINERS_RYUK_DISABLED is already set. testcontainers reads this setting
// once per process, so every container-backed scenario calls this before it starts a container;
// otherwise the reaper setting depends on which scenario the randomized order runs first.
func DisableReaperForRemoteDocker() error {
	if os.Getenv("DOCKER_HOST") == "" || os.Getenv("TESTCONTAINERS_RYUK_DISABLED") != "" {
		return nil
	}
	if err := os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true"); err != nil {
		return fmt.Errorf("set TESTCONTAINERS_RYUK_DISABLED: %w", err)
	}
	return nil
}
