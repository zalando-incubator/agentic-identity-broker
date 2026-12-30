package integration

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

const helmTestPostgresURL = "postgres://broker:broker@db.example.com:5432/broker"

// runHelmTemplate supplies a PostgreSQL URL through broker.extraEnv unless the arguments select
// a storage source themselves.
func runHelmTemplate(t *testing.T, extraArgs ...string) (string, error) {
	t.Helper()
	for _, arg := range extraArgs {
		if strings.HasPrefix(arg, "postgresql.external.enabled=") ||
			strings.HasPrefix(arg, "postgresql.operator.enabled=") ||
			strings.HasPrefix(arg, "broker.extraEnv") {
			return runHelmTemplateWithoutStorage(t, extraArgs...)
		}
	}
	return runHelmTemplateWithoutStorage(t, append([]string{
		"--set", "broker.extraEnv[0].name=IDENTITY_BROKER_STORAGE_POSTGRES_URL",
		"--set", "broker.extraEnv[0].value=" + helmTestPostgresURL,
	}, extraArgs...)...)
}

func runHelmTemplateWithoutStorage(t *testing.T, extraArgs ...string) (string, error) {
	t.Helper()
	helm, err := exec.LookPath("helm")
	if err != nil {
		if os.Getenv("REQUIRE_HELM") != "" {
			t.Fatalf("Helm is required for the deployment contract: %v", err)
		}
		t.Skipf("Skipping Helm rendering tests: %v", err)
	}
	chartPath, err := filepath.Abs("../../charts/agentic-identity-broker")
	require.NoError(t, err)
	args := []string{
		"template", "broker", chartPath,
		"--set", "broker.oauth2AuthorizationServer.mode=proxy",
		"--set", "broker.oauth2AuthorizationServer.proxy.upstreamIssuerUri=https://idp.example.com",
		"--set", "broker.oauth2AuthorizationServer.proxy.upstreamAuthorizeEndpoint=https://idp.example.com/oauth2/authorize",
		"--set", "broker.oauth2AuthorizationServer.proxy.upstreamTokenEndpoint=https://idp.example.com/oauth2/token",
	}
	output, err := exec.Command(helm, append(args, extraArgs...)...).CombinedOutput()
	return string(output), err
}

func renderHelmTemplate(t *testing.T, extraArgs ...string) string {
	t.Helper()
	output, err := runHelmTemplate(t, extraArgs...)
	require.NoError(t, err, output)
	return output
}

type credentialHelmMount struct {
	Name        string `yaml:"name"`
	MountPath   string `yaml:"mountPath"`
	ReadOnly    bool   `yaml:"readOnly"`
	SubPath     string `yaml:"subPath"`
	SubPathExpr string `yaml:"subPathExpr"`
}

type credentialHelmVolume struct {
	Name   string `yaml:"name"`
	Secret *struct {
		SecretName  string `yaml:"secretName"`
		DefaultMode int    `yaml:"defaultMode"`
	} `yaml:"secret"`
	ConfigMap *struct {
		Name string `yaml:"name"`
	} `yaml:"configMap"`
	EmptyDir *struct{} `yaml:"emptyDir"`
}

type credentialHelmSecurity struct {
	RunAsNonRoot *bool  `yaml:"runAsNonRoot"`
	RunAsUser    *int64 `yaml:"runAsUser"`
	RunAsGroup   *int64 `yaml:"runAsGroup"`
	FSGroup      *int64 `yaml:"fsGroup"`
}

type credentialHelmPod struct {
	SecurityContext credentialHelmSecurity `yaml:"securityContext"`
	Containers      []struct {
		SecurityContext credentialHelmSecurity `yaml:"securityContext"`
		VolumeMounts    []credentialHelmMount  `yaml:"volumeMounts"`
		Env             []struct {
			Name      string `yaml:"name"`
			Value     string `yaml:"value"`
			ValueFrom *struct {
				SecretKeyRef *struct {
					Name string `yaml:"name"`
					Key  string `yaml:"key"`
				} `yaml:"secretKeyRef"`
			} `yaml:"valueFrom"`
		} `yaml:"env"`
	} `yaml:"containers"`
	Volumes []credentialHelmVolume `yaml:"volumes"`
}

type credentialHelmObject struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Data       map[string]string `yaml:"data"`
	StringData map[string]string `yaml:"stringData"`
	Spec       struct {
		Template struct {
			Spec credentialHelmPod `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func credentialHelmConfiguration(t *testing.T, output string) (map[string]any, credentialHelmPod, map[string]credentialHelmObject) {
	t.Helper()
	decoder := yaml.NewDecoder(strings.NewReader(output))
	configMaps := map[string]credentialHelmObject{}
	secrets := map[string]credentialHelmObject{}
	var pod credentialHelmPod
	deployments := 0
	for {
		var object credentialHelmObject
		err := decoder.Decode(&object)
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		switch object.Kind {
		case "ConfigMap":
			configMaps[object.Metadata.Name] = object
		case "Secret":
			secrets[object.Metadata.Name] = object
		case "Deployment":
			require.Equal(t, "apps/v1", object.APIVersion)
			pod = object.Spec.Template.Spec
			deployments++
		}
	}
	require.Equal(t, 1, deployments)
	require.Len(t, pod.Containers, 1)
	configMapName := ""
	for _, volume := range pod.Volumes {
		if volume.Name == "config" {
			require.NotNil(t, volume.ConfigMap)
			configMapName = volume.ConfigMap.Name
		}
	}
	require.NotEmpty(t, configMapName)
	configMap, ok := configMaps[configMapName]
	require.True(t, ok, "the Deployment must reference the rendered broker ConfigMap")
	require.Equal(t, "v1", configMap.APIVersion)
	require.NotEmpty(t, configMap.Data["config.yaml"])
	var configuration map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(configMap.Data["config.yaml"]), &configuration))
	return configuration, pod, secrets
}

func credentialHelmValuesFile(t *testing.T, values map[string]any) string {
	t.Helper()
	encoded, err := json.Marshal(values)
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "values.yaml")
	require.NoError(t, os.WriteFile(path, encoded, 0o600))
	return path
}

func requireCredentialHelmMounts(t *testing.T, pod credentialHelmPod, credentialMount credentialHelmMount) credentialHelmVolume {
	t.Helper()
	require.NotNil(t, pod.SecurityContext.RunAsNonRoot)
	require.True(t, *pod.SecurityContext.RunAsNonRoot)
	require.NotNil(t, pod.SecurityContext.RunAsUser)
	require.Positive(t, *pod.SecurityContext.RunAsUser)
	require.NotNil(t, pod.SecurityContext.RunAsGroup)
	require.Positive(t, *pod.SecurityContext.RunAsGroup)
	require.NotNil(t, pod.SecurityContext.FSGroup)
	require.Positive(t, *pod.SecurityContext.FSGroup)
	container := pod.Containers[0]
	require.NotNil(t, container.SecurityContext.RunAsNonRoot)
	require.True(t, *container.SecurityContext.RunAsNonRoot)
	require.NotNil(t, container.SecurityContext.RunAsUser)
	require.Positive(t, *container.SecurityContext.RunAsUser)
	mounts := map[string]credentialHelmMount{}
	for _, mount := range container.VolumeMounts {
		require.NotContains(t, mounts, mount.Name, "each mount name must be unique")
		mounts[mount.Name] = mount
	}
	require.Len(t, mounts, 3)
	require.Equal(t, credentialMount, mounts[credentialMount.Name])
	require.Equal(t, credentialHelmMount{Name: "config", MountPath: "/app/config.yaml", ReadOnly: true, SubPath: "config.yaml"}, mounts["config"])
	require.Equal(t, credentialHelmMount{Name: "tmp", MountPath: "/tmp"}, mounts["tmp"])
	volumes := map[string]credentialHelmVolume{}
	for _, volume := range pod.Volumes {
		require.NotContains(t, volumes, volume.Name, "each volume name must be unique")
		volumes[volume.Name] = volume
	}
	require.Len(t, volumes, 3)
	require.NotNil(t, volumes[credentialMount.Name].Secret)
	require.Equal(t, "agentic-platform-credentials", volumes[credentialMount.Name].Secret.SecretName)
	require.NotNil(t, volumes["config"].ConfigMap)
	require.NotNil(t, volumes["tmp"].EmptyDir)
	return volumes[credentialMount.Name]
}

// US7-S1 rendering contract; the corresponding E2E journey applies paired configuration over HTTP.
func TestHelmCredentialFilesDefaultsOmitBinding(t *testing.T) {
	for _, values := range []map[string]any{nil, {"broker": map[string]any{"thirdPartyOauth2": map[string]any{"credentialFiles": map[string]any{}}}}} {
		var args []string
		if values != nil {
			args = []string{"-f", credentialHelmValuesFile(t, values)}
		}
		configuration, pod, _ := credentialHelmConfiguration(t, renderHelmTemplate(t, args...))
		thirdParty, ok := configuration["third_party_oauth2"].(map[string]any)
		require.True(t, ok)
		require.NotContains(t, thirdParty, "credential_files")
		for _, volume := range pod.Volumes {
			require.NotEqual(t, "credentials", volume.Name)
		}
	}
}

// US7-S1 preserves existing mounts for single and multiple bindings.
func TestHelmCredentialFilesPairsAndExistingMounts(t *testing.T) {
	bindings := map[string]any{
		"zalando-platform":    map[string]any{"client_id_file": "/meta/credentials/employee-client-id", "client_secret_file": "/meta/credentials/employee-client-secret"},
		"GitHub-Prod":         map[string]any{"client_id_file": "/run/secrets/github-id", "client_secret_file": "/run/secrets/github-secret"},
		"com.example.service": map[string]any{"client_id_file": "/run/secrets/example-id", "client_secret_file": "/run/secrets/example-secret"},
	}
	for _, pairs := range []map[string]any{{"zalando-platform": bindings["zalando-platform"]}, bindings} {
		values := map[string]any{"broker": map[string]any{
			"thirdPartyOauth2":  map[string]any{"credentialFiles": pairs},
			"extraVolumes":      []map[string]any{{"name": "credentials", "secret": map[string]any{"secretName": "agentic-platform-credentials"}}},
			"extraVolumeMounts": []map[string]any{{"name": "credentials", "mountPath": "/meta/credentials", "readOnly": true}},
		}}
		configuration, pod, _ := credentialHelmConfiguration(t, renderHelmTemplate(t, "-f", credentialHelmValuesFile(t, values)))
		thirdParty, ok := configuration["third_party_oauth2"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, pairs, thirdParty["credential_files"])
		requireCredentialHelmMounts(t, pod, credentialHelmMount{Name: "credentials", MountPath: "/meta/credentials", ReadOnly: true})
	}
}

// US7-S3 rendering contract; explicit filesystem registration remains in the HTTP E2E journey.
func TestHelmCredentialFilesTargetDeployment(t *testing.T) {
	configuration, pod, secrets := credentialHelmConfiguration(t, renderHelmTemplate(t,
		"-f", "../e2e/fixtures/oauth2-secret-file-values.yaml",
		"--set", "migration.enabled=false",
		"--set-string", "broker.thirdPartyOauth2.jweSigningKeyBase64="+testJWESigningKey,
		"--set-string", "broker.encryption.memory.rawKey="+testEncryptionKey,
	))
	thirdParty, ok := configuration["third_party_oauth2"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, map[string]any{
		"zalando-platform": map[string]any{
			"client_id_file":     "/meta/credentials/employee-client-id",
			"client_secret_file": "/meta/credentials/employee-client-secret",
		},
	}, thirdParty["credential_files"])
	volume := requireCredentialHelmMounts(t, pod, credentialHelmMount{
		Name: "agentic-platform-credentials", MountPath: "/meta/credentials", ReadOnly: true,
	})
	require.Equal(t, 0o444, volume.Secret.DefaultMode, "mounted files must be readable by the non-root broker")
	environment := map[string]string{}
	for _, variable := range pod.Containers[0].Env {
		require.NotContains(t, environment, variable.Name)
		if variable.ValueFrom == nil {
			environment[variable.Name] = variable.Value
			continue
		}
		require.NotNil(t, variable.ValueFrom.SecretKeyRef)
		reference := variable.ValueFrom.SecretKeyRef
		secret, found := secrets[reference.Name]
		require.True(t, found, "the synthetic chart must supply every broker environment Secret")
		value, found := secret.StringData[reference.Key]
		require.True(t, found, "the rendered environment key must exist in its Secret")
		environment[variable.Name] = value
	}
	require.Equal(t, map[string]string{
		"IDENTITY_BROKER_JWE_SIGNING_KEY":           testJWESigningKey,
		"IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY": testEncryptionKey,
		"IDENTITY_BROKER_STORAGE_POSTGRES_URL":      helmTestPostgresURL,
	}, environment)
}

func TestHelmCredentialFilesRejectInvalidPairShapes(t *testing.T) {
	validPair := map[string]any{"client_id_file": "/run/identity", "client_secret_file": "/run/credential"}
	cases := []struct {
		name     string
		bindings any
	}{
		{"mapping array", []any{validPair}},
		{"mapping scalar", "not-a-mapping"},
		{"pair scalar", map[string]any{"service": "/run/credential"}},
		{"pair array", map[string]any{"service": []string{"/run/identity", "/run/credential"}}},
		{"missing client ID", map[string]any{"service": map[string]any{"client_secret_file": "/run/credential"}}},
		{"missing secret", map[string]any{"service": map[string]any{"client_id_file": "/run/identity"}}},
		{"numeric client ID path", map[string]any{"service": map[string]any{"client_id_file": 1, "client_secret_file": "/run/credential"}}},
		{"boolean secret path", map[string]any{"service": map[string]any{"client_id_file": "/run/identity", "client_secret_file": false}}},
		{"null client ID path", map[string]any{"service": map[string]any{"client_id_file": nil, "client_secret_file": "/run/credential"}}},
		{"empty secret path", map[string]any{"service": map[string]any{"client_id_file": "/run/identity", "client_secret_file": ""}}},
		{"invalid canonical spelling", map[string]any{"invalid canonical ID": validPair}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := map[string]any{"broker": map[string]any{"thirdPartyOauth2": map[string]any{"credentialFiles": testCase.bindings}}}
			_, err := runHelmTemplate(t, "-f", credentialHelmValuesFile(t, values))
			require.Error(t, err, "invalid credential pair must stop rendering")
		})
	}
}

func TestHelmTemplate_DCRClientName(t *testing.T) {
	t.Run("default omits optional client_name", func(t *testing.T) {
		output := renderHelmTemplate(t)
		require.NotContains(t, output, "client_name:")
	})

	t.Run("configured name is quoted in the rendered broker configuration", func(t *testing.T) {
		output := renderHelmTemplate(t, "--set-string", "broker.thirdPartyOauth2.clientName=Example Platform: 01")
		require.Contains(t, output, `client_name: "Example Platform: 01"`)
	})

	t.Run("schema rejects a non-string name", func(t *testing.T) {
		output, err := runHelmTemplate(t, "--set", "broker.thirdPartyOauth2.clientName=true")
		require.Error(t, err, output)
		require.Contains(t, output, "clientName")
		require.Contains(t, output, "string")
	})
}

func agentSubjectHelmRule() map[string]any {
	return map[string]any{
		"name": "self-agent",
		"roles": map[string]any{
			"client_assertion": map[string]any{"expected_audience": "https://broker.example.com/impersonation", "principal_expression": "client_assertion.sub"},
			"actor":            map[string]any{"expected_audience": "https://broker.example.com/impersonation", "principal_expression": "actor_token.sub"},
			"subject":          map[string]any{"verification": "jwks", "expected_audience": "https://broker.example.com/impersonation", "principal_expression": "subject_token.sub"},
		},
		"trusted_issuers": []any{map[string]any{
			"issuer_uri": "https://idp.example.com", "jwks_uri": "https://idp.example.com/jwks.json",
			"allowed_algorithms": []string{"ES256"}, "signs_roles": []string{"client_assertion", "actor", "subject"},
		}},
		"authorization": map[string]any{"type": "cel", "cel": map[string]any{"expression": "subject_token.sub == request.agent_id"}},
	}
}

func TestHelmAgentSubjectCategories(t *testing.T) {
	cases := []struct {
		name    string
		value   any
		omitted bool
		valid   bool
	}{
		{"omitted", nil, true, true},
		{"human", []string{"human"}, false, true},
		{"agent", []string{"agent"}, false, true},
		{"dual", []string{"human", "agent"}, false, true},
		{"reversed dual", []string{"agent", "human"}, false, true},
		{"empty", []string{}, false, false},
		{"unknown", []string{"machine"}, false, false},
		{"case", []string{"Human"}, false, false},
		{"null", nil, false, false},
		{"scalar", "human", false, false},
		{"mapping", map[string]any{"human": true}, false, false},
		{"non-string", []any{"agent", 1}, false, false},
		{"null entry", []any{nil}, false, false},
		{"duplicate", []string{"human", "human"}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rule := agentSubjectHelmRule()
			if !tc.omitted {
				rule["allowed_subject_categories"] = tc.value
			}
			values := map[string]any{"broker": map[string]any{"oauth2AuthorizationServer": map[string]any{
				"impersonation": map[string]any{"audience_prefix": "https://broker.example.com/impersonation", "rules": []any{rule}},
			}}}
			output, err := runHelmTemplate(t, "-f", credentialHelmValuesFile(t, values))
			if !tc.valid {
				require.Error(t, err, output)
				require.Contains(t, output, "allowed_subject_categories")
				return
			}
			require.NoError(t, err, output)
			configuration, _, _ := credentialHelmConfiguration(t, output)
			oauth := configuration["oauth2_authorization_server"].(map[string]any)
			impersonation := oauth["impersonation"].(map[string]any)
			rendered := impersonation["rules"].([]any)[0].(map[string]any)
			encoded, err := yaml.Marshal(rule)
			require.NoError(t, err)
			var expected map[string]any
			require.NoError(t, yaml.Unmarshal(encoded, &expected))
			require.Equal(t, expected, rendered, "the impersonation subtree must render verbatim")
		})
	}
}

func TestHelmImpersonationCombinedAuthorization(t *testing.T) {
	render := func(t *testing.T, authorization map[string]any) (string, error) {
		t.Helper()
		rule := agentSubjectHelmRule()
		rule["authorization"] = authorization
		return runHelmTemplate(t, "-f", credentialHelmValuesFile(t, map[string]any{"broker": map[string]any{"oauth2AuthorizationServer": map[string]any{
			"impersonation": map[string]any{
				"audience_prefix": "https://broker.example.com/impersonation", "rules": []any{rule},
				"opa": map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}},
			},
		}}}))
	}
	cel := map[string]any{"expression": "client_assertion.sub == 'gateway'"}
	for name, authorization := range map[string]map[string]any{
		"both blocks":        {"type": "cel+opa", "cel": cel, "opa": map[string]any{"package": "company.impersonation", "decision": "result", "evaluation_timeout": "50ms"}},
		"OPA defaults":       {"type": "cel+opa", "cel": cel},
		"CEL rule as before": {"type": "cel", "cel": cel},
		"OPA rule as before": {"type": "opa", "opa": map[string]any{"package": "company.impersonation"}},
	} {
		t.Run(name, func(t *testing.T) {
			output, err := render(t, authorization)
			require.NoError(t, err, output)
			configuration, _, _ := credentialHelmConfiguration(t, output)
			impersonation := configuration["oauth2_authorization_server"].(map[string]any)["impersonation"].(map[string]any)
			require.Equal(t, authorization, impersonation["rules"].([]any)[0].(map[string]any)["authorization"], "the chart adds no value")
		})
	}
	for name, authorization := range map[string]map[string]any{
		"without CEL":               {"type": "cel+opa", "opa": map[string]any{}},
		"empty expression":          {"type": "cel+opa", "cel": map[string]any{"expression": ""}},
		"whitespace expression":     {"type": "cel+opa", "cel": map[string]any{"expression": " \t"}},
		"policy source in a rule":   {"type": "cel+opa", "cel": cel, "opa": map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}}},
		"reversed type":             {"type": "opa+cel", "cel": cel},
		"CEL rule with OPA block":   {"type": "cel", "cel": cel, "opa": map[string]any{}},
		"OPA rule with a CEL block": {"type": "opa", "cel": cel},
	} {
		t.Run(name, func(t *testing.T) {
			output, err := render(t, authorization)
			require.Error(t, err, output)
			require.Contains(t, output, "authorization")
		})
	}
}

func TestHelmAgentSubjectExpression(t *testing.T) {
	const expression = "has(subject_token.sub) && has(subject_token.agent_id) && subject_token.sub == subject_token.agent_id"
	cases := []struct {
		name    string
		value   any
		omitted bool
		valid   bool
	}{
		{"omitted", nil, true, true},
		{"empty", "", false, true},
		{"guarded expression", expression, false, true},
		{"replacing expression", "false", false, true},
		{"boolean", false, false, false},
		{"number", 1, false, false},
		{"array", []string{"false"}, false, false},
		{"mapping", map[string]any{"expression": "false"}, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claimExtraction := map[string]any{}
			if !tc.omitted {
				claimExtraction["agentSubjectExpression"] = tc.value
			}
			values := map[string]any{"broker": map[string]any{"tokenExchange": map[string]any{"claimExtraction": claimExtraction}}}
			output, err := runHelmTemplate(t, "-f", credentialHelmValuesFile(t, values))
			if !tc.valid {
				require.Error(t, err, output)
				require.Contains(t, output, "agentSubjectExpression")
				return
			}
			require.NoError(t, err, output)
			configuration, _, _ := credentialHelmConfiguration(t, output)
			extraction := configuration["token_exchange"].(map[string]any)["claim_extraction"].(map[string]any)
			if tc.omitted || tc.value == "" {
				require.NotContains(t, extraction, "agent_subject_expression")
			} else {
				require.Equal(t, tc.value, extraction["agent_subject_expression"])
			}
		})
	}
}

// sessionSweepArgs enables the chart-managed sweep with a literal operator header, the
// minimum identity the chart accepts, in the "identity" namespace with an admin public URL.
func sessionSweepArgs(extra ...string) []string {
	args := []string{
		"--namespace", "identity",
		"--set-string", "broker.server.admin.publicUrl=https://broker-admin.example.test",
		"--set", "sessionSweep.enabled=true",
		"--set-string", "sessionSweep.headers.X-Operator=session-sweep",
	}
	return append(args, extra...)
}

func TestHelmTemplate_SessionSweep(t *testing.T) {
	// US1-S1 from specs/053-session-auto-refresh/spec.md
	t.Run("renders no sweep resources when disabled", func(t *testing.T) {
		output := renderHelmTemplate(t,
			"--set-string", "sessionSweep.headers.X-Operator=session-sweep",
			"--set-string", "sessionSweep.schedule=*/5 * * * *",
		)
		require.NotContains(t, output, "kind: CronJob")
		require.NotContains(t, output, "session-sweep")
	})

	// US1-S2 from specs/053-session-auto-refresh/spec.md
	t.Run("renders an hourly Forbid CronJob targeting the admin Service with the public-URL Host and PT2H", func(t *testing.T) {
		output := renderHelmTemplate(t, sessionSweepArgs("--show-only", "templates/cronjob-session-sweep.yaml")...)
		for _, want := range []string{
			"kind: CronJob",
			"name: broker-agentic-identity-broker-session-sweep",
			`schedule: "0 * * * *"`,
			"concurrencyPolicy: Forbid",
			"startingDeadlineSeconds: 3600",
			"backoffLimit: 0",
			"activeDeadlineSeconds: 2100",
			"automountServiceAccountToken: false",
			"readOnlyRootFilesystem: true",
			`url = "http://broker-agentic-identity-broker.identity.svc:14000/api/sessions/sweep"`,
			`header = "Host: broker-admin.example.test"`,
			`header = "X-Operator: session-sweep"`,
			`data = "{\"lookahead_duration\":\"PT2H\",\"dry_run\":false}"`,
			"max-time = 1800",
		} {
			require.Contains(t, output, want)
		}
	})

	// US1-S12 from specs/053-session-auto-refresh/spec.md
	t.Run("allows the configured number of job retries", func(t *testing.T) {
		output := renderHelmTemplate(t, sessionSweepArgs(
			"--show-only", "templates/cronjob-session-sweep.yaml",
			"--set", "sessionSweep.backoffLimit=1",
		)...)
		require.Contains(t, output, "backoffLimit: 1\n")
	})

	t.Run("keeps the session-sweep suffix when the fullname is long", func(t *testing.T) {
		fullname := strings.Repeat("a", 52)
		output := renderHelmTemplate(t, sessionSweepArgs(
			"--show-only", "templates/serviceaccount-session-sweep.yaml",
			"--set", "fullnameOverride="+fullname,
		)...)
		require.Contains(t, output, "name: "+fullname[:38]+"-session-sweep\n")
	})

	// US1-S10 from specs/053-session-auto-refresh/spec.md
	t.Run("keeps the job pod out of the broker Service and PDB selectors", func(t *testing.T) {
		output := renderHelmTemplate(t, sessionSweepArgs(
			"--show-only", "templates/cronjob-session-sweep.yaml",
			"--set-string", `commonLabels.app\.kubernetes\.io/name=agentic-identity-broker`,
			"--set-string", `sessionSweep.podLabels.app\.kubernetes\.io/name=agentic-identity-broker`,
			"--set-string", `sessionSweep.podLabels.app\.kubernetes\.io/component=api`,
		)...)
		_, podTemplate, found := strings.Cut(output, "jobTemplate:")
		require.True(t, found, "rendered CronJob has no jobTemplate")
		require.NotContains(t, podTemplate, "app.kubernetes.io/name:")
		require.Contains(t, podTemplate, "app.kubernetes.io/component: session-sweep")
		require.NotContains(t, podTemplate, "app.kubernetes.io/component: api")
	})

	// US1-S5 from specs/053-session-auto-refresh/spec.md (render-time part)
	t.Run("reads file headers through curl config variables and never renders their value", func(t *testing.T) {
		output := renderHelmTemplate(t, sessionSweepArgs(
			"--show-only", "templates/cronjob-session-sweep.yaml",
			"--set-string", "sessionSweep.headersFromFile.Authorization.path=/var/run/secrets/session-sweep/token",
			"--set-string", "sessionSweep.headersFromFile.Authorization.prefix=Bearer ",
		)...)
		require.Contains(t, output, `variable = "header_0@/var/run/secrets/session-sweep/token"`)
		require.Contains(t, output, `expand-header = "Authorization: Bearer {{header_0:trim:json}}"`)
		require.NotContains(t, output, "cat ")
	})

	// US1-S7 and US1-S11 from specs/053-session-auto-refresh/spec.md
	t.Run("fails to render with an invalid sweep configuration", func(t *testing.T) {
		tests := []struct {
			name    string
			args    []string
			wantErr string
		}{
			{"no identity", []string{"--namespace", "identity", "--set", "sessionSweep.enabled=true"},
				"sessionSweep.enabled requires an identity for the admin API"},
			{"timeout not below the deadline", sessionSweepArgs("--set", "sessionSweep.timeoutSeconds=60", "--set", "sessionSweep.activeDeadlineSeconds=60"),
				"sessionSweep.timeoutSeconds (60) must be shorter than sessionSweep.activeDeadlineSeconds (60)"},
			{"unpaired TLS certificate", sessionSweepArgs("--set-string", "sessionSweep.tls.certFile=/var/run/secrets/session-sweep/tls.crt"),
				"sessionSweep.tls.certFile and sessionSweep.tls.keyFile must be set together"},
			{"non-ISO lookahead", sessionSweepArgs("--set-string", "sessionSweep.lookaheadDuration=2h"),
				"lookaheadDuration"},
			{"zero lookahead", sessionSweepArgs("--set-string", "sessionSweep.lookaheadDuration=PT0S"),
				"lookaheadDuration"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				output, err := runHelmTemplate(t, tt.args...)
				require.Error(t, err, output)
				require.Contains(t, output, tt.wantErr)
			})
		}
	})
}

func TestHelmDomainEventsConfiguration(t *testing.T) {
	cases := []struct {
		name         string
		enabled      bool
		writeTimeout string
		period       string
		interval     string
		batchSize    int
	}{
		{"defaults", false, "1s", "2160h", "1h", 1000},
		{"inclusive lower bounds", true, "100ms", "24h", "1s", 1},
		{"inclusive upper bounds", true, "10s", "8760h", "24h", 10000},
		{"fractional durations", true, "0.75s", "24.5h", "1.5s", 42},
		{"compound durations while disabled", false, "1s250ms", "24h30m", "1h30m", 250},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var args []string
			if tc.name != "defaults" {
				values := map[string]any{"broker": map[string]any{"domainEvents": map[string]any{
					"enabled": tc.enabled, "writeTimeout": tc.writeTimeout,
					"retention": map[string]any{"period": tc.period, "interval": tc.interval, "batchSize": tc.batchSize},
				}}}
				args = []string{"-f", credentialHelmValuesFile(t, values)}
			}
			configuration, _, _ := credentialHelmConfiguration(t, renderHelmTemplate(t, args...))
			require.Equal(t, map[string]any{
				"enabled": tc.enabled, "write_timeout": tc.writeTimeout,
				"retention": map[string]any{"period": tc.period, "interval": tc.interval, "batch_size": tc.batchSize},
			}, configuration["domain_events"])
		})
	}
}

func TestHelmDomainEventsAbsentFromLegacyValues(t *testing.T) {
	// A pre-ledger release reused on upgrade has no domainEvents defaults.
	output := renderHelmTemplate(t, "--set", "broker.domainEvents=null")
	configuration, _, _ := credentialHelmConfiguration(t, output)
	require.NotContains(t, configuration, "domain_events")
}

func TestHelmDomainEventsRejectInvalidValues(t *testing.T) {
	cases := []struct {
		name      string
		field     string
		value     any
		retention bool
	}{
		{"enabled string", "enabled", "true", false},
		{"write timeout number", "writeTimeout", 1, false},
		{"write timeout boolean", "writeTimeout", true, false},
		{"enabled null", "enabled", nil, false},
		{"write timeout null", "writeTimeout", nil, false},
		{"period number", "period", 2160, true},
		{"period null", "period", nil, true},
		{"interval boolean", "interval", false, true},
		{"interval null", "interval", nil, true},
		{"batch size string", "batchSize", "1000", true},
		{"batch size fraction", "batchSize", 1.5, true},
		{"batch size null", "batchSize", nil, true},
		{"batch size below minimum", "batchSize", 0, true},
		{"batch size above maximum", "batchSize", 10001, true},
	}
	for _, tc := range cases {
		for _, enabled := range []bool{false, true} {
			name := "disabled/" + tc.name
			if enabled {
				name = "enabled/" + tc.name
			}
			t.Run(name, func(t *testing.T) {
				domainEvents := map[string]any{"enabled": enabled}
				if tc.retention {
					domainEvents["retention"] = map[string]any{tc.field: tc.value}
				} else {
					domainEvents[tc.field] = tc.value
				}
				values := map[string]any{"broker": map[string]any{"domainEvents": domainEvents}}
				output, err := runHelmTemplate(t, "-f", credentialHelmValuesFile(t, values))
				require.Error(t, err, output)
				require.Contains(t, output, tc.field)
			})
		}
	}
}

func TestHelmDomainEventsRetainsExistingResources(t *testing.T) {
	resources := make([]map[string]bool, 0, 2)
	for _, enabled := range []string{"false", "true"} {
		output := renderHelmTemplate(t, "--set", "broker.domainEvents.enabled="+enabled)
		credentialHelmConfiguration(t, output)
		decoder := yaml.NewDecoder(strings.NewReader(output))
		names := map[string]bool{}
		for {
			var object credentialHelmObject
			err := decoder.Decode(&object)
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err)
			names[object.Kind+"/"+object.Metadata.Name] = true
		}
		resources = append(resources, names)
	}
	require.Equal(t, resources[0], resources[1], "ledger retention must run in the existing broker Deployment without new resources")
}

func TestHelmDomainEventsRevokeRuntimeUpdate(t *testing.T) {
	output := renderHelmTemplate(t, "--show-only", "templates/configmap-grants.yaml",
		"--set", "storage.type=postgres", "--set", "migration.enabled=true", "--set", "migration.grants.enabled=true")
	var configMap credentialHelmObject
	require.NoError(t, yaml.Unmarshal([]byte(output), &configMap))
	grants := configMap.Data["grants.sql"]
	grant := strings.Index(grants, "GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %I")
	require.GreaterOrEqual(t, grant, 0)
	revoke := strings.Index(grants, "REVOKE UPDATE ON TABLE public.domain_events FROM %I', :'broker_user'")
	require.Greater(t, revoke, grant, "revoke ledger UPDATE after the runtime role receives table grants")
}

func tokenExchangeHelmAuthorization(t *testing.T, authorization map[string]any, brokerValues map[string]any) (map[string]any, credentialHelmPod) {
	t.Helper()
	brokerValues["tokenExchange"] = map[string]any{"authorization": authorization}
	values := credentialHelmValuesFile(t, map[string]any{"broker": brokerValues})
	configuration, pod, _ := credentialHelmConfiguration(t, renderHelmTemplate(t, "-f", values))
	exchange, ok := configuration["token_exchange"].(map[string]any)
	require.True(t, ok)
	policy, ok := exchange["authorization"].(map[string]any)
	require.True(t, ok)
	return policy, pod
}

func TestHelmTokenExchangeAuthorizationRendering(t *testing.T) {
	t.Run("CEL defaults and overrides", func(t *testing.T) {
		policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{}, map[string]any{})
		require.Equal(t, map[string]any{"type": "cel", "cel": map[string]any{"expression": "true", "evaluation_timeout": "100ms"}}, policy)
		policy, _ = tokenExchangeHelmAuthorization(t, map[string]any{"cel": map[string]any{"expression": "false", "evaluationTimeout": "50ms"}}, map[string]any{})
		require.Equal(t, map[string]any{"expression": "false", "evaluation_timeout": "50ms"}, policy["cel"])
		require.NotContains(t, policy, "opa")
		policy, _ = tokenExchangeHelmAuthorization(t, map[string]any{"cel": map[string]any{"expression": ""}}, map[string]any{})
		require.IsType(t, "", policy["cel"].(map[string]any)["expression"])
		require.Empty(t, policy["cel"].(map[string]any)["expression"], "an explicit CEL expression must not be overwritten by a chart default")
	})
	for _, source := range []struct{ value, key, path string }{
		{"configFile", "config_file", "/etc/broker/opa/bootstrap.yaml"},
		{"path", "path", "/etc/broker/opa/bundle"},
	} {
		t.Run(source.value, func(t *testing.T) {
			policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{
				"type": "opa", "opa": map[string]any{"policy": map[string]any{source.value: source.path}},
			}, map[string]any{})
			require.Equal(t, map[string]any{"type": "opa", "opa": map[string]any{"policy": map[string]any{source.key: source.path}}}, policy, "OPA defaults must remain absent until use; no conflicting CEL defaults")
		})
	}
	t.Run("explicit settings and existing mounts", func(t *testing.T) {
		policy, pod := tokenExchangeHelmAuthorization(t, map[string]any{
			"type": "opa", "cel": map[string]any{"expression": "", "evaluationTimeout": "0s"},
			"opa": map[string]any{"policy": map[string]any{"configFile": "/etc/opa/bootstrap.yaml"}, "startupTimeout": "0s", "package": "custom.exchange", "decision": "permit", "evaluationTimeout": "0s"},
		}, map[string]any{
			"extraVolumes":      []any{map[string]any{"name": "opa", "secret": map[string]any{"secretName": "agentic-platform-credentials"}}},
			"extraVolumeMounts": []any{map[string]any{"name": "opa", "mountPath": "/etc/opa", "readOnly": true}},
		})
		require.Equal(t, map[string]any{"policy": map[string]any{"config_file": "/etc/opa/bootstrap.yaml"}, "startup_timeout": "0s", "package": "custom.exchange", "decision": "permit", "evaluation_timeout": "0s"}, policy["opa"])
		require.NotContains(t, policy, "cel")
		requireCredentialHelmMounts(t, pod, credentialHelmMount{Name: "opa", MountPath: "/etc/opa", ReadOnly: true})
	})
	t.Run("nondefault OPA settings", func(t *testing.T) {
		policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{"type": "opa", "opa": map[string]any{
			"policy": map[string]any{"path": "/etc/opa/bundle", "configFile": ""}, "startupTimeout": "1m30s", "evaluationTimeout": "0.5s", "package": "custom.exchange", "decision": "permit",
		}}, map[string]any{})
		require.Equal(t, map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}, "startup_timeout": "1m30s", "evaluation_timeout": "0.5s", "package": "custom.exchange", "decision": "permit"}, policy["opa"])
	})
	t.Run("empty active duration strings select broker defaults", func(t *testing.T) {
		policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{"type": "opa", "opa": map[string]any{
			"policy": map[string]any{"path": "/etc/opa/bundle"}, "startupTimeout": "", "evaluationTimeout": "",
		}}, map[string]any{})
		require.Equal(t, map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}}, policy["opa"], "an empty duration must not render as a value the broker rejects")
	})
	t.Run("claim extraction timeout", func(t *testing.T) {
		values := credentialHelmValuesFile(t, map[string]any{"broker": map[string]any{"tokenExchange": map[string]any{
			"claimExtraction": map[string]any{"evaluationTimeout": "500ms"},
			"authorization":   map[string]any{"type": "opa", "opa": map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}}},
		}}})
		configuration, _, _ := credentialHelmConfiguration(t, renderHelmTemplate(t, "-f", values))
		extraction := configuration["token_exchange"].(map[string]any)["claim_extraction"].(map[string]any)
		require.Equal(t, "500ms", extraction["evaluation_timeout"])
		policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{"type": "opa", "opa": map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}}}, map[string]any{})
		require.NotContains(t, policy, "cel")
		configuration, _, _ = credentialHelmConfiguration(t, renderHelmTemplate(t, "-f", credentialHelmValuesFile(t, map[string]any{})))
		require.NotContains(t, configuration["token_exchange"].(map[string]any)["claim_extraction"], "evaluation_timeout", "an unset timeout must not render")
	})
	t.Run("empty inactive duration strings", func(t *testing.T) {
		policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{"opa": map[string]any{"startupTimeout": "", "evaluationTimeout": ""}}, map[string]any{})
		require.NotContains(t, policy, "opa")
	})
	t.Run("empty inactive OPA", func(t *testing.T) {
		policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{"opa": map[string]any{"policy": map[string]any{"path": "", "configFile": ""}, "startupTimeout": "0s", "evaluationTimeout": "0s", "package": "", "decision": ""}}, map[string]any{})
		require.NotContains(t, policy, "opa")
	})
}

func TestHelmTokenExchangeCombinedAuthorizationRendering(t *testing.T) {
	bundle := map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}}
	policy, _ := tokenExchangeHelmAuthorization(t, map[string]any{
		"type": "cel+opa", "cel": map[string]any{"expression": "client_assertion.sub == 'gateway'"}, "opa": bundle,
	}, map[string]any{})
	require.Equal(t, map[string]any{
		"type": "cel+opa",
		"cel":  map[string]any{"expression": "client_assertion.sub == 'gateway'", "evaluation_timeout": "100ms"},
		"opa":  bundle,
	}, policy, "unset OPA values stay absent")

	policy, _ = tokenExchangeHelmAuthorization(t, map[string]any{
		"type": "cel+opa", "cel": map[string]any{"expression": "false", "evaluationTimeout": "50ms"},
		"opa": map[string]any{"policy": map[string]any{"configFile": "/etc/opa/bootstrap.yaml"}, "startupTimeout": "1m", "package": "custom.exchange", "decision": "permit", "evaluationTimeout": "0.5s"},
	}, map[string]any{})
	require.Equal(t, map[string]any{
		"type": "cel+opa",
		"cel":  map[string]any{"expression": "false", "evaluation_timeout": "50ms"},
		"opa": map[string]any{"policy": map[string]any{"config_file": "/etc/opa/bootstrap.yaml"}, "startup_timeout": "1m", "package": "custom.exchange", "decision": "permit",
			"evaluation_timeout": "0.5s"},
	}, policy)

	output := renderHelmTemplate(t, "--skip-schema-validation", "-f", credentialHelmValuesFile(t, map[string]any{"broker": map[string]any{"tokenExchange": map[string]any{
		"authorization": map[string]any{"type": "cel+opa", "opa": bundle},
	}}}))
	configuration, _, _ := credentialHelmConfiguration(t, output)
	rendered := configuration["token_exchange"].(map[string]any)["authorization"].(map[string]any)
	require.NotContains(t, rendered["cel"], "expression", "the chart never supplies the CEL stage of cel+opa")
}

func TestHelmTokenExchangeAuthorizationRejectsInvalidValues(t *testing.T) {
	bundle := map[string]any{"policy": map[string]any{"path": "/etc/opa/bundle"}}
	cases := map[string]map[string]any{
		"combined without CEL":                  {"type": "cel+opa", "opa": bundle},
		"combined with an empty expression":     {"type": "cel+opa", "cel": map[string]any{"expression": ""}, "opa": bundle},
		"combined with a whitespace expression": {"type": "cel+opa", "cel": map[string]any{"expression": " \t"}, "opa": bundle},
		"combined without a policy source":      {"type": "cel+opa", "cel": map[string]any{"expression": "true"}},
		"combined with an empty policy source":  {"type": "cel+opa", "cel": map[string]any{"expression": "true"}, "opa": map[string]any{"policy": map[string]any{"path": ""}}},
		"combined with both sources":            {"type": "cel+opa", "cel": map[string]any{"expression": "true"}, "opa": map[string]any{"policy": map[string]any{"configFile": "/a", "path": "/b"}}},
		"combined with an unknown key":          {"type": "cel+opa", "cel": map[string]any{"expression": "true"}, "opa": map[string]any{"policy": bundle["policy"], "policyUrl": ""}},
		"reversed combined type":                {"type": "opa+cel", "cel": map[string]any{"expression": "true"}, "opa": bundle},
		"unknown engine":                        {"type": "rego"},
		"missing source":                        {"type": "opa"},
		"both sources":                          {"type": "opa", "opa": map[string]any{"policy": map[string]any{"configFile": "/a", "path": "/b"}}},
		"relative source":                       {"type": "opa", "opa": map[string]any{"policy": map[string]any{"path": "relative"}}},
		"inactive OPA":                          {"opa": map[string]any{"package": "custom.policy"}},
		"CEL expression with OPA":               {"type": "opa", "cel": map[string]any{"expression": "true"}},
		"CEL timeout with OPA":                  {"type": "opa", "cel": map[string]any{"evaluationTimeout": "100ms"}},
	}
	for _, key := range []string{"policyUrl", "policyPath", "policy_url", "policy_path", "unknown"} {
		for _, engine := range []string{"cel", "opa"} {
			cases[engine+" rejects "+key] = map[string]any{"type": engine, "opa": map[string]any{key: ""}}
		}
	}
	cases["unknown policy key"] = map[string]any{"type": "opa", "opa": map[string]any{"policy": map[string]any{"unknown": ""}}}
	for name, setting := range map[string]map[string]any{
		"invalid package":     {"package": "data.invalid"},
		"invalid decision":    {"decision": "nested.result"},
		"negative duration":   {"evaluationTimeout": "-1s"},
		"wrong duration type": {"startupTimeout": 30},
		"wrong path type":     {"policy": map[string]any{"path": 123}},
	} {
		if _, ok := setting["policy"]; !ok {
			setting["policy"] = map[string]any{"path": "/etc/opa/bundle"}
		}
		cases[name] = map[string]any{"type": "opa", "opa": setting}
	}
	for name, timeout := range map[string]any{"negative claim extraction timeout": "-1s", "claim extraction timeout type": 30} {
		t.Run(name, func(t *testing.T) {
			values := credentialHelmValuesFile(t, map[string]any{"broker": map[string]any{"tokenExchange": map[string]any{"claimExtraction": map[string]any{"evaluationTimeout": timeout}}}})
			output, err := runHelmTemplate(t, "-f", values)
			require.Error(t, err, "invalid claim-extraction timeout must fail Helm validation")
			require.Contains(t, output, "evaluationTimeout")
		})
	}
	for name, authorization := range cases {
		t.Run(name, func(t *testing.T) {
			values := credentialHelmValuesFile(t, map[string]any{"broker": map[string]any{"tokenExchange": map[string]any{"authorization": authorization}}})
			output, err := runHelmTemplate(t, "-f", values)
			require.Error(t, err, "invalid token-exchange authorization must fail Helm validation")
			require.Contains(t, output, "authorization")
		})
	}
}

func TestHelmStorageRejectsMemoryType(t *testing.T) {
	output, err := runHelmTemplate(t, "--set", "storage.type=memory")
	require.Error(t, err, "Helm chart schema must reject storage.type=memory")
	require.Contains(t, output, "/storage/type")
}

func TestHelmStorageRejectsConflictingPostgresModes(t *testing.T) {
	output, err := runHelmTemplate(t,
		"--set", "postgresql.external.enabled=true",
		"--set", "postgresql.operator.enabled=true",
		"--set", "postgresql.operator.teamId=test-team",
	)
	require.Error(t, err, "Helm chart must reject enabling both external and operator PostgreSQL")
	require.Contains(t, output, "postgresql")
}

func TestHelmStorageRequiresPostgresSource(t *testing.T) {
	output, err := runHelmTemplateWithoutStorage(t)
	require.Error(t, err, "Helm chart must reject a release without a PostgreSQL connection")
	require.Contains(t, output, "IDENTITY_BROKER_STORAGE_POSTGRES_URL")
	require.Contains(t, output, "postgresql.external.enabled")

	output, err = runHelmTemplateWithoutStorage(t, "--set", "broker.extraEnv[0].name=UNRELATED", "--set", "broker.extraEnv[0].value=x")
	require.Error(t, err, "an unrelated extraEnv entry is not a PostgreSQL connection")
	require.Contains(t, output, "IDENTITY_BROKER_STORAGE_POSTGRES_URL")
}

func TestHelmStorageAcceptsExtraEnvSecretURL(t *testing.T) {
	_, pod, _ := credentialHelmConfiguration(t, renderHelmTemplate(t,
		"--set", "broker.extraEnv[0].name=IDENTITY_BROKER_STORAGE_POSTGRES_URL",
		"--set", "broker.extraEnv[0].valueFrom.secretKeyRef.name=broker-db-url",
		"--set", "broker.extraEnv[0].valueFrom.secretKeyRef.key=url",
	))
	var found bool
	for _, container := range pod.Containers {
		for _, env := range container.Env {
			if env.Name == "IDENTITY_BROKER_STORAGE_POSTGRES_URL" {
				found = true
				require.NotNil(t, env.ValueFrom)
				require.NotNil(t, env.ValueFrom.SecretKeyRef)
				require.Equal(t, "broker-db-url", env.ValueFrom.SecretKeyRef.Name)
			}
		}
	}
	require.True(t, found, "the broker container must receive the extraEnv PostgreSQL URL")
}

func TestHelmStorageDefaultsToPostgres(t *testing.T) {
	configuration, _, _ := credentialHelmConfiguration(t, renderHelmTemplate(t))
	storageCfg, ok := configuration["storage"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "postgres", storageCfg["backend"])
}

func TestHelmStoragePostgresModesRenderExpectedResources(t *testing.T) {
	parseKinds := func(t *testing.T, output string) map[string]credentialHelmObject {
		t.Helper()
		objects := map[string]credentialHelmObject{}
		decoder := yaml.NewDecoder(strings.NewReader(output))
		for {
			var obj credentialHelmObject
			err := decoder.Decode(&obj)
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err)
			if obj.Kind != "" {
				objects[obj.Kind+"/"+obj.Metadata.Name] = obj
			}
		}
		return objects
	}

	hasEnv := func(pod credentialHelmPod, name string) (bool, string) {
		for _, container := range pod.Containers {
			for _, env := range container.Env {
				if env.Name == name {
					if env.ValueFrom != nil && env.ValueFrom.SecretKeyRef != nil {
						return true, env.ValueFrom.SecretKeyRef.Name
					}
					return true, env.Value
				}
			}
		}
		return false, ""
	}

	t.Run("extraEnv URL omits chart postgres secrets and migration job", func(t *testing.T) {
		output := renderHelmTemplate(t)
		_, pod, _ := credentialHelmConfiguration(t, output)
		objects := parseKinds(t, output)

		hasURL, urlVal := hasEnv(pod, "IDENTITY_BROKER_STORAGE_POSTGRES_URL")
		require.True(t, hasURL)
		require.Equal(t, helmTestPostgresURL, urlVal, "only the extraEnv URL reaches the broker")
		hasUser, _ := hasEnv(pod, "DB_USERNAME")
		require.False(t, hasUser, "extraEnv mode must not inject DB_USERNAME")
		require.NotContains(t, objects, "Job/broker-agentic-identity-broker-migrate")
		require.NotContains(t, objects, "ServiceAccount/broker-agentic-identity-broker-migrate")
		for key := range objects {
			require.False(t, strings.HasPrefix(key, "postgresql/"), "extraEnv mode must not render postgresql CR: %s", key)
		}
	})

	t.Run("external postgres renders broker secret refs and migration job", func(t *testing.T) {
		output := renderHelmTemplate(t,
			"--set", "postgresql.external.enabled=true",
			"--set", "postgresql.external.host=db.internal",
			"--set", "postgresql.external.database=broker",
			"--set", "postgresql.external.brokerSecretName=ext-broker-creds",
			"--set", "postgresql.external.migrationSecretName=ext-migrate-creds",
		)
		_, pod, _ := credentialHelmConfiguration(t, output)
		objects := parseKinds(t, output)

		hasURL, urlVal := hasEnv(pod, "IDENTITY_BROKER_STORAGE_POSTGRES_URL")
		require.True(t, hasURL)
		require.Contains(t, urlVal, "db.internal")
		hasUser, userSecret := hasEnv(pod, "DB_USERNAME")
		require.True(t, hasUser)
		require.Equal(t, "ext-broker-creds", userSecret)
		hasPass, passSecret := hasEnv(pod, "DB_PASSWORD")
		require.True(t, hasPass)
		require.Equal(t, "ext-broker-creds", passSecret)
		require.Contains(t, objects, "Job/broker-agentic-identity-broker-migrate")
		require.Contains(t, objects, "ServiceAccount/broker-agentic-identity-broker-migrate")
		for key := range objects {
			require.False(t, strings.HasPrefix(key, "postgresql/"), "external mode must not render postgresql CR: %s", key)
		}
	})

	t.Run("operator postgres renders postgresql CR, secret refs, and migration job", func(t *testing.T) {
		output := renderHelmTemplate(t,
			"--set", "postgresql.operator.enabled=true",
			"--set", "postgresql.operator.teamId=identity",
		)
		_, pod, _ := credentialHelmConfiguration(t, output)
		objects := parseKinds(t, output)

		hasURL, _ := hasEnv(pod, "IDENTITY_BROKER_STORAGE_POSTGRES_URL")
		require.True(t, hasURL)
		hasUser, userSecret := hasEnv(pod, "DB_USERNAME")
		require.True(t, hasUser)
		require.Contains(t, userSecret, "identity-broker-agentic-identity-broker")
		require.Contains(t, objects, "Job/broker-agentic-identity-broker-migrate")
		require.Contains(t, objects, "ServiceAccount/broker-agentic-identity-broker-migrate")
		require.Contains(t, objects, "postgresql/identity-broker-agentic-identity-broker")
	})
}

func TestHelmMigrationJobPodLabels(t *testing.T) {
	t.Run("keeps the job pod out of the broker Deployment, Service and PDB selectors", func(t *testing.T) {
		output := renderHelmTemplate(t,
			"--show-only", "templates/job-migrate.yaml",
			"--set", "postgresql.operator.enabled=true",
			"--set", "postgresql.operator.teamId=identity",
			"--set-string", "commonLabels.team=identity",
			"--set-string", `commonLabels.app\.kubernetes\.io/name=agentic-identity-broker`,
		)
		var job struct {
			Spec struct {
				Template struct {
					Metadata struct {
						Labels map[string]string `yaml:"labels"`
					} `yaml:"metadata"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(output), &job))
		labels := job.Spec.Template.Metadata.Labels

		require.NotContains(t, labels, "app.kubernetes.io/name")
		require.Equal(t, "migration", labels["app.kubernetes.io/component"])
		require.Equal(t, "broker", labels["app.kubernetes.io/instance"])
		require.Equal(t, "identity", labels["team"], "commonLabels still reach the job pod")
	})
}

func TestHelmGracefulTermination(t *testing.T) {
	type podSpec struct {
		TerminationGracePeriodSeconds int `yaml:"terminationGracePeriodSeconds"`
		Containers                    []struct {
			Lifecycle *struct {
				PreStop struct {
					Sleep struct {
						Seconds int `yaml:"seconds"`
					} `yaml:"sleep"`
				} `yaml:"preStop"`
			} `yaml:"lifecycle"`
		} `yaml:"containers"`
	}
	render := func(t *testing.T, args ...string) podSpec {
		t.Helper()
		output := renderHelmTemplate(t, append([]string{"--show-only", "templates/deployment.yaml"}, args...)...)
		var deployment struct {
			Spec struct {
				Template struct {
					Spec podSpec `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(output), &deployment))
		require.Len(t, deployment.Spec.Template.Spec.Containers, 1)
		return deployment.Spec.Template.Spec
	}

	t.Run("default grace period covers the preStop sleep and the shutdown timeout", func(t *testing.T) {
		pod := render(t)
		require.NotNil(t, pod.Containers[0].Lifecycle)
		require.Equal(t, 20, pod.Containers[0].Lifecycle.PreStop.Sleep.Seconds)
		require.Equal(t, 50, pod.TerminationGracePeriodSeconds, "20s sleep plus the default 30s server.shutdown.timeout")
	})

	t.Run("zero sleep omits the hook", func(t *testing.T) {
		pod := render(t, "--set", "preStopSleepSeconds=0", "--set", "terminationGracePeriodSeconds=30")
		require.Nil(t, pod.Containers[0].Lifecycle)
		require.Equal(t, 30, pod.TerminationGracePeriodSeconds)
	})

	t.Run("rejects a grace period shorter than the sleep plus the shutdown timeout", func(t *testing.T) {
		args := []string{"--set", "broker.server.shutdown.timeout=1m30s", "--set"}
		output, err := runHelmTemplate(t, append(args, "terminationGracePeriodSeconds=109")...)
		require.Error(t, err, output)
		require.Contains(t, output, "terminationGracePeriodSeconds (109) must be at least 110")

		require.Equal(t, 110, render(t, append(args, "terminationGracePeriodSeconds=110")...).TerminationGracePeriodSeconds)
	})
}
