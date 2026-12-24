// Package config implements the configuration loading adapter.
package config

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/configutil"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/tokenexchange"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	mapstructure "github.com/go-viper/mapstructure/v2"
	"github.com/joho/godotenv"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var tokenExchangeAuthorizationKeys = []string{"type", "opa.policy.config_file", "opa.policy.path", "opa.startup_timeout", "opa.package", "opa.decision", "opa.evaluation_timeout"}

const tokenExchangeOPAEnvPrefix = "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_OPA_"

// rejectUnknownTokenExchangeOPAEnv applies the closed OPA key set to environment names, so a
// misspelled variable fails startup instead of selecting a default. It reports the name only.
func rejectUnknownTokenExchangeOPAEnv() error {
	var unknown []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(name, tokenExchangeOPAEnvPrefix) {
			continue
		}
		relative := strings.ToLower(strings.TrimPrefix(name, "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_"))
		if !slices.ContainsFunc(tokenExchangeAuthorizationKeys, func(key string) bool {
			return strings.ReplaceAll(key, ".", "_") == relative
		}) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	return fmt.Errorf("token_exchange.authorization.opa: unsupported environment variable %s", strings.Join(unknown, ", "))
}

var ledgerEnvPaths = map[string]string{
	"IDENTITY_BROKER_DOMAIN_EVENTS_ENABLED":              configutil.Key("domain_events", "enabled"),
	"IDENTITY_BROKER_DOMAIN_EVENTS_WRITE_TIMEOUT":        configutil.Key("domain_events", "write_timeout"),
	"IDENTITY_BROKER_DOMAIN_EVENTS_RETENTION_PERIOD":     configutil.Key("domain_events", "retention", "period"),
	"IDENTITY_BROKER_DOMAIN_EVENTS_RETENTION_INTERVAL":   configutil.Key("domain_events", "retention", "interval"),
	"IDENTITY_BROKER_DOMAIN_EVENTS_RETENTION_BATCH_SIZE": configutil.Key("domain_events", "retention", "batch_size"),
}

// Loader implements the ConfigPort interface using Viper, Cobra, and godotenv.
// Each Loader instance has its own Viper instance for proper isolation.
type Loader struct {
	v       *viper.Viper
	sources []ports.ConfigSource
	cmd     *cobra.Command
}

// NewLoader creates a new configuration loader with instance-scoped Viper.
// This prevents test conflicts from global Viper state.
func NewLoader() *Loader {
	return &Loader{
		v:       configutil.NewViper(),
		sources: make([]ports.ConfigSource, 0),
	}
}

// SetCommand sets the Cobra command for CLI flag binding.
// Must be called before GetConfig if CLI flags should be used.
func (l *Loader) SetCommand(cmd *cobra.Command) {
	l.cmd = cmd
}

// GetConfig returns the fully loaded and validated configuration.
// Implements ports.ConfigPort interface.
func (l *Loader) GetConfig(ctx context.Context) (*ports.Config, error) {
	// Phase 1: Set defaults
	l.setDefaults()

	// Phase 2: Load .env files
	if err := l.loadEnvFiles(); err != nil {
		return nil, err
	}
	if err := rejectUnknownTokenExchangeOPAEnv(); err != nil {
		return nil, err
	}

	credentialFiles, credentialSource, err := l.credentialFilesJSONOverride()
	if err != nil {
		return nil, err
	}

	// Phase 3: Load YAML (User Story 2)
	yamlCredentialFiles, err := l.loadYAML(credentialSource != "")
	if err != nil {
		return nil, err
	}
	if credentialSource == "" {
		credentialFiles = yamlCredentialFiles
	}

	if value, present := os.LookupEnv("IDENTITY_BROKER_TOKEN_EXCHANGE_CLAIM_EXTRACTION_AGENT_SUBJECT_EXPRESSION"); present && value == "" {
		l.v.Set(configutil.Key("token_exchange", "claim_extraction", "agent_subject_expression"), "")
	}

	// Phase 4: Expand environment variables (User Story 2)
	if err := l.expandEnvVars(); err != nil {
		return nil, err
	}

	// Phase 5: Bind CLI flags (User Story 3)
	if err := l.bindFlags(); err != nil {
		return nil, err
	}

	// Unmarshal to Config struct
	cfg, err := unmarshalConfig(l.v)
	if err != nil {
		return nil, err
	}
	cfg.ThirdPartyOAuth2.CredentialFiles = credentialFiles

	// Phase 6: Validate configuration (User Story 4)
	if cfg.Encryption.AWSKMS != nil && cfg.Encryption.AWSKMS.DisableSSL && os.Getenv("GO_ENV") != "development" {
		return nil, formatValidationError(
			"encryption.aws_kms.disable_ssl", "true",
			"false unless GO_ENV is explicitly set to development for AWS emulator testing", nil,
		)
	}
	if cfg.Security.SkipCIMDSSRFValidation && os.Getenv("GO_ENV") != "development" {
		return nil, formatValidationError(
			"security.skip_cimd_ssrf_validation", "true",
			"false unless GO_ENV is explicitly set to development for local CIMD mock testing", nil,
		)
	}
	if err := Validate(&cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

// GetSources returns metadata about all configuration sources used.
// Implements ports.ConfigPort interface.
func (l *Loader) GetSources() []ports.ConfigSource {
	return l.sources
}

// Reload reloads configuration from all sources.
// NOT IMPLEMENTED in initial scope (no hot-reloading).
func (l *Loader) Reload(ctx context.Context) error {
	return fmt.Errorf("reload not implemented in initial scope")
}

// setDefaults sets default configuration values.
// Records source metadata for audit logging.
func (l *Loader) setDefaults() {
	// Log configuration defaults
	l.v.SetDefault(configutil.Key("log", "level"), string(config.LogLevelInfo))
	l.v.SetDefault(configutil.Key("log", "format"), string(config.LogFormatText))

	// Server configuration defaults
	serverDefaults := ports.DefaultServerConfig()
	l.v.SetDefault(configutil.Key("server", "enduser", "port"), serverDefaults.EndUser.Port)
	l.v.SetDefault(configutil.Key("server", "enduser", "bind"), serverDefaults.EndUser.Bind)
	l.v.SetDefault(configutil.Key("server", "enduser", "public_url"), serverDefaults.EndUser.PublicURL)
	// No default for principal_header_name — must be explicitly configured to avoid trust boundary exposure
	l.v.SetDefault(configutil.Key("server", "admin", "port"), serverDefaults.Admin.Port)
	l.v.SetDefault(configutil.Key("server", "admin", "bind"), serverDefaults.Admin.Bind)
	l.v.SetDefault(configutil.Key("server", "admin", "public_url"), serverDefaults.Admin.PublicURL)
	// No default for principal_header_name — must be explicitly configured to avoid trust boundary exposure
	l.v.SetDefault(configutil.Key("server", "shutdown", "timeout"), serverDefaults.Shutdown.Timeout)

	// Storage configuration defaults
	l.v.SetDefault(configutil.Key("storage", "backend"), "postgres")
	l.v.SetDefault(configutil.Key("storage", "timeouts", "read"), "5s")
	l.v.SetDefault(configutil.Key("storage", "timeouts", "write"), "10s")

	l.v.SetDefault(configutil.Key("domain_events", "enabled"), false)
	l.v.SetDefault(configutil.Key("domain_events", "write_timeout"), "1s")
	l.v.SetDefault(configutil.Key("domain_events", "retention", "period"), "2160h")
	l.v.SetDefault(configutil.Key("domain_events", "retention", "interval"), "1h")
	l.v.SetDefault(configutil.Key("domain_events", "retention", "batch_size"), 1000)

	requestContextDefaults := ports.DefaultRequestContextConfig()
	l.v.SetDefault(configutil.Key("request_context", "trusted_proxy", "enabled"), requestContextDefaults.TrustedProxy.Enabled)
	l.v.SetDefault(configutil.Key("request_context", "trusted_proxy", "forwarded_header"), requestContextDefaults.TrustedProxy.ForwardedHeader)
	l.v.SetDefault(configutil.Key("request_context", "trace", "response_enabled"), requestContextDefaults.Trace.ResponseEnabled)

	// Bind environment variables explicitly
	// This ensures env vars override YAML config (proper precedence)
	// Note: BindEnv errors are not critical - viper will continue with defaults
	_ = l.v.BindEnv(configutil.Key("log", "level"), "IDENTITY_BROKER_LOG_LEVEL")
	_ = l.v.BindEnv(configutil.Key("log", "format"), "IDENTITY_BROKER_LOG_FORMAT")
	_ = l.v.BindEnv(configutil.Key("server", "enduser", "port"), "IDENTITY_BROKER_SERVER_ENDUSER_PORT")
	_ = l.v.BindEnv(configutil.Key("server", "enduser", "bind"), "IDENTITY_BROKER_SERVER_ENDUSER_BIND")
	_ = l.v.BindEnv(configutil.Key("server", "enduser", "public_url"), "IDENTITY_BROKER_SERVER_ENDUSER_PUBLIC_URL")
	_ = l.v.BindEnv(configutil.Key("server", "enduser", "authentication", "preauth", "principal_header_name"), "IDENTITY_BROKER_SERVER_ENDUSER_AUTHENTICATION_PREAUTH_PRINCIPAL_HEADER_NAME")
	_ = l.v.BindEnv(configutil.Key("server", "admin", "port"), "IDENTITY_BROKER_SERVER_ADMIN_PORT")
	_ = l.v.BindEnv(configutil.Key("server", "admin", "bind"), "IDENTITY_BROKER_SERVER_ADMIN_BIND")
	_ = l.v.BindEnv(configutil.Key("server", "admin", "public_url"), "IDENTITY_BROKER_SERVER_ADMIN_PUBLIC_URL")
	_ = l.v.BindEnv(configutil.Key("server", "admin", "authentication", "preauth", "principal_header_name"), "IDENTITY_BROKER_SERVER_ADMIN_AUTHENTICATION_PREAUTH_PRINCIPAL_HEADER_NAME")
	_ = l.v.BindEnv(configutil.Key("server", "shutdown", "timeout"), "IDENTITY_BROKER_SERVER_SHUTDOWN_TIMEOUT")
	// CORS configuration (list values are best set via YAML; these env vars cover single-origin scenarios)
	_ = l.v.BindEnv(configutil.Key("server", "enduser", "cors", "max_age"), "IDENTITY_BROKER_SERVER_ENDUSER_CORS_MAX_AGE")
	_ = l.v.BindEnv(configutil.Key("server", "admin", "cors", "max_age"), "IDENTITY_BROKER_SERVER_ADMIN_CORS_MAX_AGE")
	_ = l.v.BindEnv(configutil.Key("storage", "backend"), "IDENTITY_BROKER_STORAGE_BACKEND")
	_ = l.v.BindEnv(configutil.Key("storage", "postgres", "connection_url"), "IDENTITY_BROKER_STORAGE_POSTGRES_URL")
	for env, path := range ledgerEnvPaths {
		_ = l.v.BindEnv(path, env)
	}
	_ = l.v.BindEnv(configutil.Key("request_context", "trusted_proxy", "enabled"), "IDENTITY_BROKER_REQUEST_CONTEXT_TRUSTED_PROXY_ENABLED")
	_ = l.v.BindEnv(configutil.Key("request_context", "trusted_proxy", "forwarded_header"), "IDENTITY_BROKER_REQUEST_CONTEXT_TRUSTED_PROXY_FORWARDED_HEADER")
	_ = l.v.BindEnv(configutil.Key("request_context", "trace", "response_enabled"), "IDENTITY_BROKER_REQUEST_CONTEXT_TRACE_RESPONSE_ENABLED")
	_ = l.v.BindEnv(configutil.Key("third_party_oauth2", "client_name"), "IDENTITY_BROKER_THIRD_PARTY_OAUTH2_CLIENT_NAME")
	_ = l.v.BindEnv(configutil.Key("third_party_oauth2", "jwe_signing_key"), "IDENTITY_BROKER_JWE_SIGNING_KEY")
	_ = l.v.BindEnv(configutil.Key("third_party_oauth2", "state_token_ttl"), "IDENTITY_BROKER_STATE_TOKEN_TTL")
	_ = l.v.BindEnv(configutil.Key("third_party_oauth2", "pkce_verifier_length"), "IDENTITY_BROKER_PKCE_VERIFIER_LENGTH")
	_ = l.v.BindEnv(configutil.Key("third_party_oauth2", "credential_files"), credentialFilesEnvKey)
	// Bind encryption configuration to environment variables
	// AWS KMS backend - KMS key and DynamoDB cache configuration
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "key_arn"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_KEY_ARN")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "dynamodb_table_name"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_DYNAMODB_TABLE_NAME")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "branch_key_ttl"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_BRANCH_KEY_TTL")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "dynamodb_region"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_DYNAMODB_REGION")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "dynamodb_timeout"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_DYNAMODB_TIMEOUT")
	// AWS SDK configuration (region, endpoints, credentials, role assumption)
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "region"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_REGION")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "kms_endpoint"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_ENDPOINT")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "dynamodb_endpoint"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_DYNAMODB_ENDPOINT")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "profile"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_PROFILE")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "access_key_id"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_ACCESS_KEY_ID")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "secret_access_key"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_SECRET_ACCESS_KEY")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "assume_role_arn"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_ASSUME_ROLE_ARN")
	_ = l.v.BindEnv(configutil.Key("encryption", "aws_kms", "disable_ssl"), "IDENTITY_BROKER_ENCRYPTION_AWS_KMS_DISABLE_SSL")
	// Memory backend
	_ = l.v.BindEnv(configutil.Key("encryption", "memory", "raw_key"), "IDENTITY_BROKER_ENCRYPTION_MEMORY_RAW_KEY")

	// Set OAuth2 configuration defaults
	l.v.SetDefault(configutil.Key("third_party_oauth2", "state_token_ttl"), "10m")
	l.v.SetDefault(configutil.Key("third_party_oauth2", "pkce_verifier_length"), 32)
	l.v.SetDefault(configutil.Key("third_party_oauth2", "credential_files"), "{}")

	// Note: No encryption configuration defaults set here to avoid creating
	// both backend structs. Defaults are handled in the adapter factory functions.

	// Set security configuration defaults
	l.v.SetDefault(configutil.Key("security", "skip_thirdparty_https_validation"), false)
	_ = l.v.BindEnv(configutil.Key("security", "trust_material_dir"), "IDENTITY_BROKER_SECURITY_TRUST_MATERIAL_DIR")

	// Approval configuration defaults
	l.v.SetDefault(configutil.Key("approvals", "pending_ttl"), "10m")
	l.v.SetDefault(configutil.Key("approvals", "sync_coalesce_window"), "1s")
	l.v.SetDefault(configutil.Key("approvals", "rate_limit", "max_pending_per_pair"), 50)
	l.v.SetDefault(configutil.Key("approvals", "rate_limit", "max_requests_per_minute"), 10)
	_ = l.v.BindEnv(configutil.Key("approvals", "pending_ttl"), "APPROVAL_PENDING_TTL")
	_ = l.v.BindEnv(configutil.Key("approvals", "sync_coalesce_window"), "APPROVAL_SYNC_COALESCE_WINDOW")
	_ = l.v.BindEnv(configutil.Key("approvals", "rate_limit", "max_pending_per_pair"), "APPROVAL_RATE_LIMIT_MAX_PENDING")
	_ = l.v.BindEnv(configutil.Key("approvals", "rate_limit", "max_requests_per_minute"), "APPROVAL_RATE_LIMIT_REQUESTS_PER_MINUTE")

	// Token refresh configuration defaults
	l.v.SetDefault(configutil.Key("token_refresh", "lookahead_duration"), "5m")
	l.v.SetDefault(configutil.Key("token_refresh", "exchange_wait"), "3s")
	l.v.SetDefault(configutil.Key("token_refresh", "background_workers"), 10)
	l.v.SetDefault(configutil.Key("token_refresh", "sweep", "default_page_size"), 100)
	l.v.SetDefault(configutil.Key("token_refresh", "sweep", "keep_alive_interval"), "24h")
	l.v.SetDefault(configutil.Key("token_refresh", "health_metrics", "enabled"), true)
	l.v.SetDefault(configutil.Key("token_refresh", "health_metrics", "query_timeout"), "5s")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "lookahead_duration"), "IDENTITY_BROKER_TOKEN_REFRESH_LOOKAHEAD_DURATION")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "exchange_wait"), "IDENTITY_BROKER_TOKEN_REFRESH_EXCHANGE_WAIT")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "background_workers"), "IDENTITY_BROKER_TOKEN_REFRESH_BACKGROUND_WORKERS")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "sweep", "default_page_size"), "IDENTITY_BROKER_TOKEN_REFRESH_SWEEP_DEFAULT_PAGE_SIZE")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "sweep", "keep_alive_interval"), "IDENTITY_BROKER_TOKEN_REFRESH_SWEEP_KEEP_ALIVE_INTERVAL")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "health_metrics", "enabled"), "IDENTITY_BROKER_TOKEN_REFRESH_HEALTH_METRICS_ENABLED")
	_ = l.v.BindEnv(configutil.Key("token_refresh", "health_metrics", "query_timeout"), "IDENTITY_BROKER_TOKEN_REFRESH_HEALTH_METRICS_QUERY_TIMEOUT")

	// Telemetry configuration defaults
	telDefaults := ports.DefaultTelemetryConfig()
	l.v.SetDefault(configutil.Key("telemetry", "enabled"), telDefaults.Enabled)
	l.v.SetDefault(configutil.Key("telemetry", "service_name"), telDefaults.ServiceName)
	l.v.SetDefault(configutil.Key("telemetry", "traces", "enabled"), telDefaults.Traces.Enabled)
	l.v.SetDefault(configutil.Key("telemetry", "traces", "sampling_rate"), telDefaults.Traces.SamplingRate)
	l.v.SetDefault(configutil.Key("telemetry", "traces", "propagators"), telDefaults.Traces.Propagators)
	l.v.SetDefault(configutil.Key("telemetry", "metrics", "enabled"), telDefaults.Metrics.Enabled)
	l.v.SetDefault(configutil.Key("telemetry", "metrics", "export_interval"), telDefaults.Metrics.ExportInterval)
	l.v.SetDefault(configutil.Key("telemetry", "logs", "enabled"), telDefaults.Logs.Enabled)
	l.v.SetDefault(configutil.Key("telemetry", "exporter", "protocol"), telDefaults.Exporter.Protocol)
	l.v.SetDefault(configutil.Key("telemetry", "exporter", "timeout"), telDefaults.Exporter.Timeout)
	l.v.SetDefault(configutil.Key("telemetry", "exporter", "insecure"), telDefaults.Exporter.Insecure)
	l.v.SetDefault(configutil.Key("telemetry", "exporter", "compression"), telDefaults.Exporter.Compression)

	// Bind telemetry env vars
	_ = l.v.BindEnv(configutil.Key("telemetry", "enabled"), "IDENTITY_BROKER_TELEMETRY_ENABLED")
	_ = l.v.BindEnv(configutil.Key("telemetry", "service_name"), "IDENTITY_BROKER_TELEMETRY_SERVICE_NAME")
	_ = l.v.BindEnv(configutil.Key("telemetry", "traces", "enabled"), "IDENTITY_BROKER_TELEMETRY_TRACES_ENABLED")
	_ = l.v.BindEnv(configutil.Key("telemetry", "traces", "sampling_rate"), "IDENTITY_BROKER_TELEMETRY_TRACES_SAMPLING_RATE")
	_ = l.v.BindEnv(configutil.Key("telemetry", "metrics", "enabled"), "IDENTITY_BROKER_TELEMETRY_METRICS_ENABLED")
	_ = l.v.BindEnv(configutil.Key("telemetry", "metrics", "export_interval"), "IDENTITY_BROKER_TELEMETRY_METRICS_EXPORT_INTERVAL")
	_ = l.v.BindEnv(configutil.Key("telemetry", "logs", "enabled"), "IDENTITY_BROKER_TELEMETRY_LOGS_ENABLED")
	_ = l.v.BindEnv(configutil.Key("telemetry", "exporter", "protocol"), "IDENTITY_BROKER_TELEMETRY_EXPORTER_PROTOCOL")
	_ = l.v.BindEnv(configutil.Key("telemetry", "exporter", "endpoint"), "IDENTITY_BROKER_TELEMETRY_EXPORTER_ENDPOINT")
	_ = l.v.BindEnv(configutil.Key("telemetry", "exporter", "timeout"), "IDENTITY_BROKER_TELEMETRY_EXPORTER_TIMEOUT")
	_ = l.v.BindEnv(configutil.Key("telemetry", "exporter", "insecure"), "IDENTITY_BROKER_TELEMETRY_EXPORTER_INSECURE")
	_ = l.v.BindEnv(configutil.Key("telemetry", "exporter", "compression"), "IDENTITY_BROKER_TELEMETRY_EXPORTER_COMPRESSION")

	// Bind OAuth2 authorization server env vars
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "mode"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_MODE", "IDENTITY_BROKER_OAUTH2_MODE")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "proxy", "upstream_issuer_uri"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_PROXY_UPSTREAM_ISSUER_URI")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "proxy", "upstream_authorize_endpoint"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_PROXY_UPSTREAM_AUTHORIZE_ENDPOINT")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "proxy", "upstream_token_endpoint"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_PROXY_UPSTREAM_TOKEN_ENDPOINT")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "proxy", "upstream_timeout"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_PROXY_UPSTREAM_TIMEOUT")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "supported_scopes"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_SUPPORTED_SCOPES")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "local", "refresh_token_ttl"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_LOCAL_REFRESH_TOKEN_TTL")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "local", "token_ttl"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_LOCAL_TOKEN_TTL")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "local", "token_claims_expression"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_LOCAL_TOKEN_CLAIMS_EXPRESSION")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "local", "signing_keys", "bootstrap_timeout"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_LOCAL_SIGNING_KEYS_BOOTSTRAP_TIMEOUT")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "local", "client_secret_hashing", "max_concurrent"), "IDENTITY_BROKER_OAUTH2_AUTH_SERVER_LOCAL_CLIENT_SECRET_HASHING_MAX_CONCURRENT")

	// Set CIMD configuration defaults
	cimdDefaults := ports.DefaultCIMDConfig()
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "enabled"), cimdDefaults.Enabled)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "fetch_timeout"), cimdDefaults.FetchTimeout)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "max_response_bytes"), cimdDefaults.MaxResponseBytes)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "cache", "max_ttl"), cimdDefaults.Cache.MaxTTL)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "cache", "min_ttl"), cimdDefaults.Cache.MinTTL)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "cache", "max_entries"), cimdDefaults.Cache.MaxEntries)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_cache_ttl"), cimdDefaults.ClientAuthentication.KeySetCacheTTL)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_min_refetch_interval"), cimdDefaults.ClientAuthentication.KeySetMinRefetchInterval)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_max_bytes"), cimdDefaults.ClientAuthentication.KeySetMaxBytes)
	l.v.SetDefault(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_fetch_timeout"), cimdDefaults.ClientAuthentication.KeySetFetchTimeout)

	// Bind CIMD env vars
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "enabled"), "IDENTITY_BROKER_CIMD_ENABLED")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "fetch_timeout"), "IDENTITY_BROKER_CIMD_FETCH_TIMEOUT")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "max_response_bytes"), "IDENTITY_BROKER_CIMD_MAX_RESPONSE_BYTES")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "cache", "max_ttl"), "IDENTITY_BROKER_CIMD_CACHE_MAX_TTL")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "cache", "min_ttl"), "IDENTITY_BROKER_CIMD_CACHE_MIN_TTL")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "cache", "max_entries"), "IDENTITY_BROKER_CIMD_CACHE_MAX_ENTRIES")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_cache_ttl"), "IDENTITY_BROKER_CIMD_CLIENT_AUTHENTICATION_KEY_SET_CACHE_TTL")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_min_refetch_interval"), "IDENTITY_BROKER_CIMD_CLIENT_AUTHENTICATION_KEY_SET_MIN_REFETCH_INTERVAL")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_max_bytes"), "IDENTITY_BROKER_CIMD_CLIENT_AUTHENTICATION_KEY_SET_MAX_BYTES")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "client_authentication", "key_set_fetch_timeout"), "IDENTITY_BROKER_CIMD_CLIENT_AUTHENTICATION_KEY_SET_FETCH_TIMEOUT")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "ssrf", "extra_blocked_cidrs"), "IDENTITY_BROKER_CIMD_SSRF_EXTRA_BLOCKED_CIDRS")
	_ = l.v.BindEnv(configutil.Key("oauth2_authorization_server", "cimd", "client_name_blocklist"), "IDENTITY_BROKER_CIMD_CLIENT_NAME_BLOCKLIST")

	// Set token exchange configuration defaults
	// expected_audience defaults to the well-known "token-exchange-broker" value.
	// Operators can override it to match whatever audience their JWTs carry.
	l.v.SetDefault(configutil.Key("token_exchange", "expected_audience"), tokenexchange.DefaultBrokerAudience)
	for _, relative := range tokenExchangeAuthorizationKeys {
		_ = l.v.BindEnv(configutil.Key(strings.Split("token_exchange.authorization."+relative, ".")...), "IDENTITY_BROKER_TOKEN_EXCHANGE_AUTHORIZATION_"+strings.ToUpper(strings.ReplaceAll(relative, ".", "_")))
	}
	_ = l.v.BindEnv(configutil.Key("token_exchange", "expected_audience"), "IDENTITY_BROKER_TOKEN_EXCHANGE_EXPECTED_AUDIENCE")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "claim_extraction", "agent_subject_expression"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLAIM_EXTRACTION_AGENT_SUBJECT_EXPRESSION")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "claim_extraction", "evaluation_timeout"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLAIM_EXTRACTION_EVALUATION_TIMEOUT")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "issuer_uri"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_ISSUER_URI")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "expected_audience"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_EXPECTED_AUDIENCE")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "jwks_uri"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_JWKS_URI")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "jwks"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_JWKS")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "jwks_file"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_JWKS_FILE")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "jwks_min_refresh"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_JWKS_MIN_REFRESH")
	_ = l.v.BindEnv(configutil.Key("token_exchange", "client_assertion", "jwks_max_refresh"), "IDENTITY_BROKER_TOKEN_EXCHANGE_CLIENT_ASSERTION_JWKS_MAX_REFRESH")

	// Record defaults source
	l.sources = append(l.sources, ports.ConfigSource{
		Type:       ports.SourceTypeDefault,
		Path:       "defaults",
		Precedence: 0,
		LoadedAt:   time.Now(),
		Keys: []string{
			"log.level", "log.format",
			"server.enduser.port", "server.enduser.bind", "server.enduser.public_url",
			"server.admin.port", "server.admin.bind", "server.admin.public_url",
			"server.shutdown.timeout",
			"storage.backend", "storage.timeouts.read", "storage.timeouts.write",
			"domain_events.enabled", "domain_events.write_timeout",
			"domain_events.retention.period", "domain_events.retention.interval", "domain_events.retention.batch_size",
			"request_context.trusted_proxy.enabled",
			"request_context.trusted_proxy.forwarded_header",
			"request_context.trace.response_enabled",
			"third_party_oauth2.state_token_ttl", "third_party_oauth2.pkce_verifier_length",
			credentialFilesConfigKey,
			"security.skip_thirdparty_https_validation",
			"token_refresh.lookahead_duration", "token_refresh.exchange_wait", "token_refresh.background_workers", "token_refresh.sweep.default_page_size",
			"token_refresh.sweep.keep_alive_interval",
			"token_refresh.health_metrics.enabled", "token_refresh.health_metrics.query_timeout",
			"telemetry.enabled", "telemetry.service_name",
			"telemetry.traces.enabled", "telemetry.traces.sampling_rate", "telemetry.traces.propagators",
			"telemetry.metrics.enabled", "telemetry.metrics.export_interval",
			"telemetry.exporter.protocol", "telemetry.exporter.timeout", "telemetry.exporter.insecure",
			"telemetry.logs.enabled",
			"telemetry.exporter.compression",
			"token_exchange.expected_audience",
		},
	})
}

// loadEnvFiles loads .env files in correct precedence order.
// Order: .env → .env.local → .env.{environment} → .env.{environment}.local
// Records source metadata for each loaded file.
func (l *Loader) loadEnvFiles() error {
	// Determine environment
	env := os.Getenv("GO_ENV")
	if env == "" {
		env = "development"
	}

	// Define .env file loading order
	envFiles := []string{
		".env",
		".env.local",
		fmt.Sprintf(".env.%s", env),
		fmt.Sprintf(".env.%s.local", env),
	}

	// Load each .env file if it exists
	for _, filename := range envFiles {
		if err := l.loadEnvFile(filename); err != nil {
			// Continue if file doesn't exist
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
	}

	return nil
}

// loadEnvFile loads a single .env file and records source metadata.
func (l *Loader) loadEnvFile(filename string) error {
	// Get absolute path
	absPath, err := filepath.Abs(filename)
	if err != nil {
		return &config.ConfigError{
			Field:    "env_file",
			Value:    filename,
			Expected: "valid file path",
			Err:      err,
		}
	}

	// Check if file exists
	if _, err := os.Stat(absPath); err != nil { // #nosec G703 -- env file names are local operator configuration paths.
		return err
	}

	// Load .env file
	envMap, err := godotenv.Read(absPath)
	if err != nil {
		return &config.ConfigError{
			Field:    "env_file",
			Value:    absPath,
			Expected: "valid .env file format",
			Err:      err,
		}
	}

	// Set environment variables in both Viper and OS environment
	// OS environment is needed for os.Expand() when expanding ${VAR} references
	keys := make([]string, 0, len(envMap))
	for key, value := range envMap {
		// Set in OS environment (needed for os.Expand() in expandEnvVars phase)
		_ = os.Setenv(key, value)
		if path, bound := ledgerEnvPaths[key]; bound {
			// The environment binding supplies this value at its canonical path.
			keys = append(keys, strings.ReplaceAll(path, configutil.Delimiter, "."))
			continue
		}

		// Strip IDENTITY_BROKER_ prefix and convert to Viper format
		viperKey := key
		if after, ok := strings.CutPrefix(strings.ToUpper(key), "IDENTITY_BROKER_"); ok {
			viperKey = after
		}
		// Keep underscore-separated segments as structural Viper paths.
		if key == credentialFilesEnvKey {
			viperKey = configutil.Key("third_party_oauth2", "credential_files")
		} else {
			viperKey = configutil.Key(strings.Split(strings.ToLower(viperKey), "_")...)
		}
		l.v.Set(viperKey, value)
		keys = append(keys, strings.ReplaceAll(viperKey, configutil.Delimiter, "."))
	}

	// Record source metadata
	l.sources = append(l.sources, ports.ConfigSource{
		Type:       ports.SourceTypeEnvFile,
		Path:       absPath,
		Precedence: 1,
		LoadedAt:   time.Now(),
		Keys:       keys,
	})

	return nil
}

// loadYAML loads configuration from a YAML file.
// File path is determined by --config flag or IDENTITY_BROKER_CONFIG_PATH env var.
// If neither is set, looks for config.yaml in the current directory.
// Records source metadata for audit logging.
func (l *Loader) loadYAML(skipCredentialFiles bool) (map[string]ports.CredentialFileBinding, error) {
	// Determine config file path
	configPath := os.Getenv("IDENTITY_BROKER_CONFIG_PATH")
	if l.cmd != nil && l.cmd.Flags().Changed("config") {
		configPath, _ = l.cmd.Flags().GetString("config")
	}
	if configPath == "" {
		configPath = "config.yaml"
	}

	// Check if file exists
	if _, err := os.Stat(configPath); os.IsNotExist(err) { // #nosec G703 -- config path is local operator configuration, not an HTTP input.
		// Config file is optional
		return nil, nil
	}

	// Get absolute path
	absPath, err := filepath.Abs(configPath)
	if err != nil {
		return nil, &config.ConfigError{
			Field:    "config_file",
			Value:    configPath,
			Expected: "valid file path",
			Err:      err,
		}
	}

	// Set config file in Viper
	l.v.SetConfigFile(absPath)

	// Read the selected file once, retaining its original credential key spelling.
	data, err := os.ReadFile(absPath) // #nosec G703 G304 -- the path is local operator configuration.
	if err != nil {
		// Check for specific error types
		if os.IsPermission(err) {
			return nil, &config.ConfigError{
				Field:    "config_file",
				Value:    absPath,
				Expected: "readable file with proper permissions",
				Source:   "yaml",
				Err:      err,
			}
		}
		return nil, &config.ConfigError{
			Field:    "config_file",
			Value:    absPath,
			Expected: "valid YAML syntax",
			Source:   "yaml",
			Err:      err,
		}
	}

	var credentialFiles map[string]ports.CredentialFileBinding
	if !skipCredentialFiles {
		credentialFiles, err = l.decodeCredentialFilesYAML(data)
		if err != nil {
			return nil, err
		}
	}
	if err := l.v.ReadConfig(bytes.NewReader(data)); err != nil {
		return nil, &config.ConfigError{
			Field:    "config_file",
			Value:    absPath,
			Expected: "valid YAML syntax",
			Source:   "yaml",
			Err:      err,
		}
	}

	if err := validateTokenExchangeOPAKeys(l.v.Get(configutil.Key("token_exchange", "authorization", "opa")), false); err != nil {
		return nil, err
	}

	// Get all keys from the config file
	keys := l.v.AllKeys()
	for i, key := range keys {
		keys[i] = strings.ReplaceAll(key, configutil.Delimiter, ".")
	}

	// Record source metadata
	l.sources = append(l.sources, ports.ConfigSource{
		Type:       ports.SourceTypeYAML,
		Path:       absPath,
		Precedence: 2,
		LoadedAt:   time.Now(),
		Keys:       keys,
	})

	return credentialFiles, nil
}

// expandEnvVars expands environment variable references in configuration values.
// Supports ${VAR_NAME} syntax with circular reference detection.
// Validates against command injection patterns.
func (l *Loader) expandEnvVars() error {
	// Get all configuration keys
	allKeys := l.v.AllKeys()
	credentialFilesKey := configutil.Key("third_party_oauth2", "credential_files")
	credentialFilesPrefix := credentialFilesKey + configutil.Delimiter

	for _, key := range allKeys {
		if key == credentialFilesKey || strings.HasPrefix(key, credentialFilesPrefix) {
			continue
		}
		// Explicit ledger flags are bound after expansion and already carry typed values.
		if l.cmd != nil && strings.HasPrefix(key, "domain_events"+configutil.Delimiter) &&
			l.cmd.Flags().Changed(strings.ReplaceAll(key, configutil.Delimiter, ".")) {
			continue
		}
		value := l.v.GetString(key)
		if value == "" {
			continue
		}

		// Check if value contains environment variable reference
		if !strings.Contains(value, "${") {
			continue
		}

		reported := value
		if isInlineKeySetKey(key) {
			reported = inlineKeySetRedacted
		}

		// Validate against command injection patterns
		if err := l.validateSecurePattern(value); err != nil {
			return &config.ConfigError{
				Field:    key,
				Value:    reported,
				Expected: "environment variable reference without command injection patterns",
				Source:   "yaml",
				Err:      err,
			}
		}

		// Expand environment variables with circular detection
		expanded, err := l.expandWithCircularCheck(value, make(map[string]bool), 0)
		if err != nil {
			return &config.ConfigError{
				Field:    key,
				Value:    reported,
				Expected: "resolvable environment variable reference",
				Source:   "yaml",
				Err:      err,
			}
		}

		// Update value in Viper
		l.v.Set(key, expanded)
	}

	return nil
}

// isInlineKeySetKey reports whether key holds an inline JWK Set, which configuration errors never echo.
func isInlineKeySetKey(key string) bool {
	return strings.HasSuffix(key, configutil.Delimiter+"jwks")
}

// expandWithCircularCheck expands environment variables with circular reference detection.
// maxDepth limits recursion to prevent infinite loops.
// visited tracks variables seen in the current expansion chain.
func (l *Loader) expandWithCircularCheck(value string, visited map[string]bool, depth int) (string, error) {
	const maxDepth = 10

	// Check recursion depth
	if depth >= maxDepth {
		return "", fmt.Errorf("environment variable expansion exceeded maximum depth of %d", maxDepth)
	}

	// Track expansion errors
	var expansionErrors []string

	// Expand ${VAR} patterns
	result := os.Expand(value, func(varName string) string {
		// Parse variable name and default value
		// Supports ${VAR:default} syntax
		actualVarName := varName
		defaultValue := ""
		if before, after, found := strings.Cut(varName, ":"); found {
			actualVarName = before
			defaultValue = after
		}

		// Check for circular reference
		if visited[actualVarName] {
			// Build circular chain for error message
			chain := []string{}
			for v := range visited {
				chain = append(chain, v)
			}
			chain = append(chain, actualVarName)
			expansionErrors = append(expansionErrors, fmt.Sprintf("CIRCULAR:%s→%s", strings.Join(chain, "→"), actualVarName))
			return ""
		}

		// Get environment variable value
		varValue, exists := os.LookupEnv(actualVarName)
		if !exists {
			// Use default value if provided
			if defaultValue != "" {
				return defaultValue
			}
			expansionErrors = append(expansionErrors, fmt.Sprintf("UNDEFINED:%s", actualVarName))
			return ""
		}

		// Check if variable value contains more references
		if strings.Contains(varValue, "${") {
			// Mark variable as visited
			newVisited := make(map[string]bool, len(visited))
			maps.Copy(newVisited, visited)
			newVisited[actualVarName] = true

			// Recursively expand
			expanded, err := l.expandWithCircularCheck(varValue, newVisited, depth+1)
			if err != nil {
				expansionErrors = append(expansionErrors, fmt.Sprintf("NESTED:%v", err))
				return ""
			}
			return expanded
		}

		return varValue
	})

	// Check for expansion errors
	if len(expansionErrors) > 0 {
		for _, errMsg := range expansionErrors {
			if chain, ok := strings.CutPrefix(errMsg, "CIRCULAR:"); ok {
				return "", fmt.Errorf("circular reference detected: %s", chain)
			}
			if varName, ok := strings.CutPrefix(errMsg, "UNDEFINED:"); ok {
				return "", fmt.Errorf("environment variable '%s' is not set", varName)
			}
			if nested, ok := strings.CutPrefix(errMsg, "NESTED:"); ok {
				return "", fmt.Errorf("nested expansion error: %s", nested)
			}
		}
	}

	return result, nil
}

// validateSecurePattern validates that configuration values don't contain
// command injection patterns like $(command) or backticks.
func (l *Loader) validateSecurePattern(value string) error {
	// Reject command substitution patterns
	if strings.Contains(value, "$(") || strings.Contains(value, "`") {
		return fmt.Errorf("command substitution patterns $(command) and backticks are not allowed")
	}

	// Check for shell metacharacters that could indicate injection attempts
	dangerousChars := []string{";", "|", "&", ">", "<", "\n", "\r"}
	for _, char := range dangerousChars {
		if strings.Contains(value, char) {
			return fmt.Errorf("potentially dangerous shell metacharacter '%s' detected", char)
		}
	}

	return nil
}

func unmarshalConfig(v *viper.Viper) (ports.Config, error) {
	// Viper's decode input omits empty maps and nulls; reject removed keys before that projection.
	if err := validateTokenExchangeOPAKeys(v.Get(configutil.Key("token_exchange", "authorization", "opa")), false); err != nil {
		return ports.Config{}, err
	}
	var cfg ports.Config
	if err := v.Unmarshal(&cfg, func(c *mapstructure.DecoderConfig) {
		c.DecodeHook = mapstructure.ComposeDecodeHookFunc(rejectTokenExchangeOPAKeysHook(), rejectNumericDurationHook(), rejectNonSequenceSubjectCategoriesHook(), rejectUnsupportedRuleOPAKeysHook(), c.DecodeHook)
		c.DecodeNil = true
	}); err != nil {
		if keyErr, path := findUnsupportedRuleOPAKey(err, ""); keyErr != nil {
			return ports.Config{}, &config.ConfigError{
				Field:    impersonationRuleField(v, path) + ".authorization.opa." + keyErr.key,
				Expected: "unset; engine settings belong under oauth2_authorization_server.impersonation.opa",
				Err:      err,
			}
		}
		return ports.Config{}, &config.ConfigError{
			Expected: "valid configuration structure",
			Err:      err,
		}
	}
	return cfg, nil
}

func rejectTokenExchangeOPAKeysHook() mapstructure.DecodeHookFuncType {
	configType := reflect.TypeOf(ports.TokenExchangeOPAConfig{})
	return func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if to == configType {
			if err := validateTokenExchangeOPAKeys(data, true); err != nil {
				return nil, err
			}
		}
		return data, nil
	}
}

func validateTokenExchangeOPAKeys(raw any, checkValues bool) error {
	const base = "token_exchange.authorization.opa"
	if raw == nil {
		return nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		if !checkValues {
			return nil
		}
		return fmt.Errorf("%s: must be an object", base)
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := values[key]
		switch key {
		case "policy_url", "policy_path":
			return fmt.Errorf("%s.%s: removed placeholder; use opa.policy.config_file or opa.policy.path", base, key)
		case "policy":
			if value == nil {
				continue
			}
			policy, valid := value.(map[string]any)
			if !valid {
				if !checkValues {
					continue
				}
				return fmt.Errorf("%s.policy: must be an object", base)
			}
			policyKeys := make([]string, 0, len(policy))
			for name := range policy {
				policyKeys = append(policyKeys, name)
			}
			sort.Strings(policyKeys)
			for _, name := range policyKeys {
				if name != "config_file" && name != "path" {
					return fmt.Errorf("%s.policy.%s: unsupported key", base, name)
				}
				if checkValues && policy[name] != nil {
					if _, valid := policy[name].(string); !valid {
						return fmt.Errorf("%s.policy.%s: must be a string", base, name)
					}
				}
			}
		case "startup_timeout", "evaluation_timeout":
			if !checkValues {
				continue
			}
			switch duration := value.(type) {
			case time.Duration:
			case string:
				if _, err := time.ParseDuration(duration); err != nil {
					return fmt.Errorf("%s.%s: must be a duration string", base, key)
				}
			default:
				return fmt.Errorf("%s.%s: must be a duration string", base, key)
			}
		case "package", "decision":
			if checkValues && value != nil {
				if _, valid := value.(string); !valid {
					return fmt.Errorf("%s.%s: must be a string", base, key)
				}
			}
		default:
			return fmt.Errorf("%s.%s: unsupported key", base, key)
		}
	}
	return nil
}

// rejectNonSequenceSubjectCategoriesHook rejects explicit null, scalars, maps and non-string
// entries for allowed_subject_categories; omission keeps the human-only default.
func rejectNonSequenceSubjectCategoriesHook() mapstructure.DecodeHookFuncType {
	listType := reflect.TypeOf(ports.SubjectCategoryList(nil))

	return func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if to != listType {
			return data, nil
		}
		values, ok := data.([]any)
		if !ok || values == nil {
			return nil, fmt.Errorf("allowed_subject_categories must be a sequence of strings; omit it for the human-only default")
		}
		for _, value := range values {
			if _, ok := value.(string); !ok {
				return nil, fmt.Errorf("allowed_subject_categories must be a sequence of strings; omit it for the human-only default")
			}
		}
		return data, nil
	}
}

// unsupportedRuleOPAKeyError names a key under a rule's authorization.opa other than package,
// decision, and evaluation_timeout.
type unsupportedRuleOPAKeyError struct{ key string }

func (e *unsupportedRuleOPAKeyError) Error() string {
	return "unsupported key " + e.key + "; engine settings belong under impersonation.opa"
}

// rejectUnsupportedRuleOPAKeysHook rejects every key of a rule's authorization.opa block other
// than the three decision keys, before the typed decode would drop it.
func rejectUnsupportedRuleOPAKeysHook() mapstructure.DecodeHookFuncType {
	decisionType := reflect.TypeOf(ports.ImpersonationRuleOPADecision{})
	return func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if to != decisionType {
			return data, nil
		}
		values, ok := data.(map[string]any)
		if !ok {
			return data, nil
		}
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			switch key {
			case "package", "decision", "evaluation_timeout":
			default:
				return nil, &unsupportedRuleOPAKeyError{key: key}
			}
		}
		return data, nil
	}
}

var impersonationRuleIndex = regexp.MustCompile(`oauth2_authorization_server\.impersonation\.rules\[(\d+)\]`)

// findUnsupportedRuleOPAKey returns the first unsupported rule OPA key in err and the name of the
// innermost decode error that wraps it, so that its rule is named even when other rules failed too.
func findUnsupportedRuleOPAKey(err error, path string) (*unsupportedRuleOPAKeyError, string) {
	switch wrapped := err.(type) { //nolint:errorlint // each wrapping level is examined to keep the name of the innermost decode error
	case *unsupportedRuleOPAKeyError:
		return wrapped, path
	case *mapstructure.DecodeError:
		return findUnsupportedRuleOPAKey(wrapped.Unwrap(), wrapped.Name())
	case interface{ Unwrap() []error }:
		for _, inner := range wrapped.Unwrap() {
			if keyErr, found := findUnsupportedRuleOPAKey(inner, path); keyErr != nil {
				return keyErr, found
			}
		}
	case interface{ Unwrap() error }:
		return findUnsupportedRuleOPAKey(wrapped.Unwrap(), path)
	}
	return nil, ""
}

// impersonationRuleField returns the indexed "rules[<i>] (<name>)" field of the decode error.
func impersonationRuleField(v *viper.Viper, decodeErr string) string {
	const base = "oauth2_authorization_server.impersonation.rules"
	match := impersonationRuleIndex.FindStringSubmatch(decodeErr)
	if match == nil {
		return base
	}
	index, err := strconv.Atoi(match[1])
	if err != nil {
		return base
	}
	field := fmt.Sprintf("%s[%d]", base, index)
	value := reflect.ValueOf(v.Get(configutil.Key("oauth2_authorization_server", "impersonation", "rules")))
	if value.Kind() == reflect.Slice && index < value.Len() {
		item := reflect.ValueOf(value.Index(index).Interface())
		if item.Kind() == reflect.Map {
			if name := item.MapIndex(reflect.ValueOf("name")); name.IsValid() {
				if text, ok := name.Interface().(string); ok {
					field += " (" + text + ")"
				}
			}
		}
	}
	return field
}

func rejectNumericDurationHook() mapstructure.DecodeHookFuncType {
	durationType := reflect.TypeOf(time.Duration(0))

	return func(from reflect.Type, to reflect.Type, data any) (any, error) {
		if from == nil || to != durationType {
			return data, nil
		}
		if from == durationType || from.Kind() == reflect.String {
			return data, nil
		}

		switch from.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
			return nil, fmt.Errorf("duration values must use Go duration strings like '30s' or '500ms', not bare numbers")
		default:
			return data, nil
		}
	}
}

// bindFlags binds Cobra command flags to Viper configuration.
// CLI flags have the highest precedence and override all other sources.
func (l *Loader) bindFlags() error {
	if l.cmd == nil {
		// No command set, skip flag binding
		return nil
	}

	// Track which keys came from CLI flags
	cliKeys := make([]string, 0)

	// Bind log.level flag
	if l.cmd.Flags().Changed("log-level") {
		logLevel, _ := l.cmd.Flags().GetString("log-level")
		l.v.Set(configutil.Key("log", "level"), logLevel)
		cliKeys = append(cliKeys, "log.level")
	}

	// Bind log.format flag
	if l.cmd.Flags().Changed("log-format") {
		logFormat, _ := l.cmd.Flags().GetString("log-format")
		l.v.Set(configutil.Key("log", "format"), logFormat)
		cliKeys = append(cliKeys, "log.format")
	}

	// Bind server.enduser.port flag
	if l.cmd.Flags().Changed("server.enduser.port") {
		port, _ := l.cmd.Flags().GetInt("server.enduser.port")
		l.v.Set(configutil.Key("server", "enduser", "port"), port)
		cliKeys = append(cliKeys, "server.enduser.port")
	}

	// Bind server.enduser.bind flag
	if l.cmd.Flags().Changed("server.enduser.bind") {
		bind, _ := l.cmd.Flags().GetString("server.enduser.bind")
		l.v.Set(configutil.Key("server", "enduser", "bind"), bind)
		cliKeys = append(cliKeys, "server.enduser.bind")
	}

	// Bind server.admin.port flag
	if l.cmd.Flags().Changed("server.admin.port") {
		port, _ := l.cmd.Flags().GetInt("server.admin.port")
		l.v.Set(configutil.Key("server", "admin", "port"), port)
		cliKeys = append(cliKeys, "server.admin.port")
	}

	// Bind server.admin.bind flag
	if l.cmd.Flags().Changed("server.admin.bind") {
		bind, _ := l.cmd.Flags().GetString("server.admin.bind")
		l.v.Set(configutil.Key("server", "admin", "bind"), bind)
		cliKeys = append(cliKeys, "server.admin.bind")
	}

	// Bind server.shutdown.timeout flag
	if l.cmd.Flags().Changed("server.shutdown.timeout") {
		timeout, _ := l.cmd.Flags().GetDuration("server.shutdown.timeout")
		l.v.Set(configutil.Key("server", "shutdown", "timeout"), timeout)
		cliKeys = append(cliKeys, "server.shutdown.timeout")
	}

	// Bind request_context.trusted_proxy.enabled flag
	if l.cmd.Flags().Changed("request_context.trusted_proxy.enabled") {
		enabled, _ := l.cmd.Flags().GetBool("request_context.trusted_proxy.enabled")
		l.v.Set(configutil.Key("request_context", "trusted_proxy", "enabled"), enabled)
		cliKeys = append(cliKeys, "request_context.trusted_proxy.enabled")
	}

	// Bind request_context.trusted_proxy.forwarded_header flag
	if l.cmd.Flags().Changed("request_context.trusted_proxy.forwarded_header") {
		header, _ := l.cmd.Flags().GetString("request_context.trusted_proxy.forwarded_header")
		l.v.Set(configutil.Key("request_context", "trusted_proxy", "forwarded_header"), header)
		cliKeys = append(cliKeys, "request_context.trusted_proxy.forwarded_header")
	}

	// Bind request_context.trace.response_enabled flag
	if l.cmd.Flags().Changed("request_context.trace.response_enabled") {
		enabled, _ := l.cmd.Flags().GetBool("request_context.trace.response_enabled")
		l.v.Set(configutil.Key("request_context", "trace", "response_enabled"), enabled)
		cliKeys = append(cliKeys, "request_context.trace.response_enabled")
	}

	for _, relative := range tokenExchangeAuthorizationKeys {
		name := "token_exchange.authorization." + relative
		if flag := l.cmd.Flags().Lookup(name); flag != nil && flag.Changed {
			l.v.Set(configutil.Key(strings.Split(name, ".")...), flag.Value.String())
			cliKeys = append(cliKeys, name)
		}
	}

	// Bind token refresh flags, including explicitly supplied zero values for validation.
	if l.cmd.Flags().Changed("token_refresh.lookahead_duration") {
		lookahead, _ := l.cmd.Flags().GetDuration("token_refresh.lookahead_duration")
		l.v.Set(configutil.Key("token_refresh", "lookahead_duration"), lookahead)
		cliKeys = append(cliKeys, "token_refresh.lookahead_duration")
	}
	if l.cmd.Flags().Changed("token_refresh.exchange_wait") {
		wait, _ := l.cmd.Flags().GetDuration("token_refresh.exchange_wait")
		l.v.Set(configutil.Key("token_refresh", "exchange_wait"), wait)
		cliKeys = append(cliKeys, "token_refresh.exchange_wait")
	}
	if l.cmd.Flags().Changed("token_refresh.background_workers") {
		workers, _ := l.cmd.Flags().GetInt("token_refresh.background_workers")
		l.v.Set(configutil.Key("token_refresh", "background_workers"), workers)
		cliKeys = append(cliKeys, "token_refresh.background_workers")
	}
	if l.cmd.Flags().Changed("token_refresh.sweep.default_page_size") {
		pageSize, _ := l.cmd.Flags().GetInt("token_refresh.sweep.default_page_size")
		l.v.Set(configutil.Key("token_refresh", "sweep", "default_page_size"), pageSize)
		cliKeys = append(cliKeys, "token_refresh.sweep.default_page_size")
	}
	if l.cmd.Flags().Changed("token_refresh.sweep.keep_alive_interval") {
		keepAlive, _ := l.cmd.Flags().GetDuration("token_refresh.sweep.keep_alive_interval")
		l.v.Set(configutil.Key("token_refresh", "sweep", "keep_alive_interval"), keepAlive)
		cliKeys = append(cliKeys, "token_refresh.sweep.keep_alive_interval")
	}
	if l.cmd.Flags().Changed("token_refresh.health_metrics.enabled") {
		enabled, _ := l.cmd.Flags().GetBool("token_refresh.health_metrics.enabled")
		l.v.Set(configutil.Key("token_refresh", "health_metrics", "enabled"), enabled)
		cliKeys = append(cliKeys, "token_refresh.health_metrics.enabled")
	}
	if l.cmd.Flags().Changed("token_refresh.health_metrics.query_timeout") {
		queryTimeout, _ := l.cmd.Flags().GetDuration("token_refresh.health_metrics.query_timeout")
		l.v.Set(configutil.Key("token_refresh", "health_metrics", "query_timeout"), queryTimeout)
		cliKeys = append(cliKeys, "token_refresh.health_metrics.query_timeout")
	}

	if l.cmd.Flags().Changed("domain_events.enabled") {
		enabled, _ := l.cmd.Flags().GetBool("domain_events.enabled")
		l.v.Set(configutil.Key("domain_events", "enabled"), enabled)
		cliKeys = append(cliKeys, "domain_events.enabled")
	}
	if l.cmd.Flags().Changed("domain_events.write_timeout") {
		timeout, _ := l.cmd.Flags().GetDuration("domain_events.write_timeout")
		l.v.Set(configutil.Key("domain_events", "write_timeout"), timeout)
		cliKeys = append(cliKeys, "domain_events.write_timeout")
	}
	if l.cmd.Flags().Changed("domain_events.retention.period") {
		period, _ := l.cmd.Flags().GetDuration("domain_events.retention.period")
		l.v.Set(configutil.Key("domain_events", "retention", "period"), period)
		cliKeys = append(cliKeys, "domain_events.retention.period")
	}
	if l.cmd.Flags().Changed("domain_events.retention.interval") {
		interval, _ := l.cmd.Flags().GetDuration("domain_events.retention.interval")
		l.v.Set(configutil.Key("domain_events", "retention", "interval"), interval)
		cliKeys = append(cliKeys, "domain_events.retention.interval")
	}
	if l.cmd.Flags().Changed("domain_events.retention.batch_size") {
		batchSize, _ := l.cmd.Flags().GetInt("domain_events.retention.batch_size")
		l.v.Set(configutil.Key("domain_events", "retention", "batch_size"), batchSize)
		cliKeys = append(cliKeys, "domain_events.retention.batch_size")
	}

	// Bind third_party_oauth2.client_name flag
	if l.cmd.Flags().Changed("third_party_oauth2.client_name") {
		clientName, _ := l.cmd.Flags().GetString("third_party_oauth2.client_name")
		l.v.Set(configutil.Key("third_party_oauth2", "client_name"), clientName)
		cliKeys = append(cliKeys, "third_party_oauth2.client_name")
	}

	if flag := l.cmd.Flags().Lookup(credentialFilesConfigKey); flag != nil {
		if err := l.v.BindPFlag(configutil.Key("third_party_oauth2", "credential_files"), flag); err != nil {
			return credentialFilesConfigError("cli", "a bindable JSON object string flag")
		}
		if flag.Changed {
			cliKeys = append(cliKeys, credentialFilesConfigKey)
		}
	}

	if l.cmd.Flags().Changed("token_exchange.claim_extraction.agent_subject_expression") {
		expression, _ := l.cmd.Flags().GetString("token_exchange.claim_extraction.agent_subject_expression")
		l.v.Set(configutil.Key("token_exchange", "claim_extraction", "agent_subject_expression"), expression)
		cliKeys = append(cliKeys, "token_exchange.claim_extraction.agent_subject_expression")
	}
	if flag := l.cmd.Flags().Lookup("token_exchange.claim_extraction.evaluation_timeout"); flag != nil && flag.Changed {
		l.v.Set(configutil.Key("token_exchange", "claim_extraction", "evaluation_timeout"), flag.Value.String())
		cliKeys = append(cliKeys, "token_exchange.claim_extraction.evaluation_timeout")
	}

	// Record CLI source if any flags were set
	if len(cliKeys) > 0 {
		l.sources = append(l.sources, ports.ConfigSource{
			Type:       ports.SourceTypeCLI,
			Path:       "cli",
			Precedence: 3,
			LoadedAt:   time.Now(),
			Keys:       cliKeys,
		})
	}

	return nil
}
