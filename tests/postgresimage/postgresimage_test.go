package postgresimage_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/postgresimage"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestReferenceMatchesHelmPostgresMajorVersion(t *testing.T) {
	ref, err := postgresimage.Reference()
	require.NoError(t, err)
	match := regexp.MustCompile(`^postgres:(\d+)-alpine@sha256:[0-9a-f]{64}$`).FindStringSubmatch(ref)
	require.NotNil(t, match, "PostgreSQL test image must be an alpine tag pinned by digest: %q", ref)
	major := match[1]

	data, err := os.ReadFile("../../charts/agentic-identity-broker/values.yaml")
	require.NoError(t, err)
	var values struct {
		PostgreSQL struct {
			Operator struct {
				Version string `yaml:"version"`
			} `yaml:"operator"`
		} `yaml:"postgresql"`
		Migration struct {
			Grants struct {
				Image string `yaml:"image"`
			} `yaml:"grants"`
		} `yaml:"migration"`
	}
	require.NoError(t, yaml.Unmarshal(data, &values))
	require.Equal(t, values.PostgreSQL.Operator.Version, major,
		"tests must run the PostgreSQL major version that the Helm chart deploys")
	require.True(t, strings.HasPrefix(values.Migration.Grants.Image, "postgres:"+major+"-"),
		"the Helm grants client image %q must match PostgreSQL %s", values.Migration.Grants.Image, major)
}
