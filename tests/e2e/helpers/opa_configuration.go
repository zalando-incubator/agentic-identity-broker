package helpers

import (
	"context"
	"fmt"
	"os"

	brokerconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

// LoadBrokerConfigOverlay keeps new configuration keys on the YAML path through the production
// loader, rather than silently dropping them in an older typed test configuration.
func LoadBrokerConfigOverlay(ctx context.Context, path string, base map[string]any, overlay string) (*ports.Config, error) {
	encoded, err := yaml.Marshal(base)
	if err != nil {
		return nil, fmt.Errorf("encode broker configuration: %w", err)
	}
	var document, overrides map[string]any
	if err = yaml.Unmarshal(encoded, &document); err != nil {
		return nil, err
	}
	if err = yaml.Unmarshal([]byte(overlay), &overrides); err != nil {
		return nil, err
	}
	mergeBrokerConfig(document, overrides)
	encoded, err = yaml.Marshal(document)
	if err != nil {
		return nil, err
	}
	if err = os.WriteFile(path, encoded, 0o600); err != nil {
		return nil, err
	}
	command := &cobra.Command{Use: "opa-e2e"}
	command.Flags().String("config", "", "broker configuration")
	if err = command.Flags().Set("config", path); err != nil {
		return nil, err
	}
	loader := brokerconfig.NewLoader()
	loader.SetCommand(command)
	return loader.GetConfig(ctx)
}

func mergeBrokerConfig(destination, source map[string]any) {
	for key, value := range source {
		nested, nestedOK := value.(map[string]any)
		existing, existingOK := destination[key].(map[string]any)
		if nestedOK && existingOK {
			mergeBrokerConfig(existing, nested)
		} else {
			destination[key] = value
		}
	}
}

// OPAManagedBootstrap uses the same service layout for either independent OPA engine.
func OPAManagedBootstrap(server *OPABundleServer, names ...string) map[string]any {
	bundles := map[string]any{}
	for _, name := range names {
		bundles[name] = map[string]any{"service": "governance", "resource": server.Resource(name), "polling": map[string]any{"min_delay_seconds": 1, "max_delay_seconds": 1}}
	}
	return map[string]any{"services": map[string]any{"governance": map[string]any{"url": server.URL()}}, "bundles": bundles}
}
