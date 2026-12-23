// Package main is the entry point for the Agentic Identity Broker application.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sort"
	"syscall"
	"time"

	httpAdapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/http/routing"
	storageAdapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/app"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
)

var rootCmd = &cobra.Command{
	Use:   "agentic-identity-broker",
	Short: "Agentic Identity Broker - Secure identity management for AI agents",
	Long: `Agentic Identity Broker provides secure identity management,
authentication, and authorization for AI agents and autonomous systems.`,
	RunE: run,
}

// Execute runs the root command.
func Execute() error {
	return rootCmd.Execute()
}

var newStorageAdapter = func(cfg *ports.StorageConfig, logger *slog.Logger) (app.Storage, error) {
	return storageAdapter.NewAdapter(cfg, logger)
}

// run is the main execution function for the application.
func run(cmd *cobra.Command, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Create configuration loader
	loader := config.NewLoader()
	loader.SetCommand(cmd)

	// Load configuration
	cfg, err := loader.GetConfig(ctx)
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}

	// Emit audit log
	emitAuditLog(loader)

	// Display startup summary
	displayStartupSummary(loader, cfg)

	// Initialize logger
	logger := initializeLogger(cfg.Log)
	slog.SetDefault(logger)
	logger.Info("agentic identity broker starting",
		"log_level", cfg.Log.Level,
		"log_format", cfg.Log.Format)

	// Initialize storage adapter
	storage, err := newStorageAdapter(&cfg.Storage, logger)
	if err != nil {
		return fmt.Errorf("failed to create storage adapter: %w", err)
	}

	// Build application with all dependencies using builder pattern
	// Constitution Principle VI: Domain depends on ports, not adapters
	// Constitution Principle VII: Configuration-Driven Design
	application, err := app.NewBuilder().
		WithConfig(cfg).
		WithStorage(storage).
		WithLogger(logger).
		Build()
	if err != nil {
		return fmt.Errorf("failed to build application: %w", err)
	}
	defer func() {
		// Release background workers on startup failures as well as normal shutdown.
		if application.Shutdown != nil {
			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.Server.Shutdown.Timeout)
			defer shutdownCancel()
			if err := application.Shutdown(shutdownCtx); err != nil {
				logger.Error("application shutdown error", "error", err)
			}
		}
	}()

	// Create route setup function for admin server
	adminRouteSetup := func(r chi.Router) {
		routing.SetupAdminRoutes(r, application.AdminHandlers, routing.AdminRouteConfig{
			CORS:      cfg.Server.Admin.CORS,
			PublicURL: cfg.Server.Admin.PublicURL,
		})
	}

	// Create route setup function for enduser server
	enduserRouteSetup := func(r chi.Router) {
		routing.SetupEnduserRoutes(r, application.EnduserHandlers, routing.EnduserRouteConfig{
			Authentication:               cfg.Server.EndUser.Authentication,
			JWTAuthenticator:             application.EnduserJWTAuthenticator,
			ApprovalRequestAuthenticator: application.ApprovalRequestAuthenticator,
			Logger:                       application.Logger,
			CORS:                         cfg.Server.EndUser.CORS,
			Telemetry:                    cfg.Telemetry,
		})
	}

	// Create server instances with route setup functions
	adminServer := httpAdapter.NewServer(
		httpAdapter.ServerConfig{
			Port:             cfg.Server.Admin.Port,
			Bind:             cfg.Server.Admin.Bind,
			PublicURL:        cfg.Server.Admin.PublicURL,
			Name:             "admin",
			Telemetry:        cfg.Telemetry,
			RequestContext:   &cfg.RequestContext,
			Authentication:   cfg.Server.Admin.Authentication,
			JWTAuthenticator: application.AdminJWTAuthenticator,
		},
		adminRouteSetup,
		application.Logger,
	)

	enduserServer := httpAdapter.NewServer(
		httpAdapter.ServerConfig{
			Port:             cfg.Server.EndUser.Port,
			Bind:             cfg.Server.EndUser.Bind,
			PublicURL:        cfg.Server.EndUser.PublicURL,
			Name:             "enduser",
			Telemetry:        cfg.Telemetry,
			RequestContext:   &cfg.RequestContext,
			Authentication:   cfg.Server.EndUser.Authentication,
			JWTAuthenticator: application.EnduserJWTAuthenticator,
			HealthComponents: application.EnduserHealthComponents,
			Ready:            application.EnduserReady,
		},
		enduserRouteSetup,
		application.Logger,
	)

	// Setup signal handling for graceful shutdown
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Start servers with atomic startup pattern (both must bind, or neither runs)
	// ADR 004-dual-server-isolation.md compliance
	logger.Info("starting dual-port http servers",
		"enduser_port", cfg.Server.EndUser.Port,
		"admin_port", cfg.Server.Admin.Port)

	// Use errgroup for concurrent startup with automatic context cancellation
	g := new(errgroup.Group)

	// Phase 1: Concurrent Listen (bind to ports)
	logger.Debug("phase 1: concurrent port binding")

	// Use channels to safely communicate listener values from goroutines
	enduserListenerCh := make(chan net.Listener, 1)
	adminListenerCh := make(chan net.Listener, 1)

	// Bind end-user server
	g.Go(func() error {
		logger.Debug("binding end-user server")
		listener, err := enduserServer.Listen()
		if err != nil {
			logger.Error("end-user server bind failed", "error", err)
			return fmt.Errorf("enduser server bind failed: %w", err)
		}
		enduserListenerCh <- listener
		logger.Info("end-user server bound successfully")
		return nil
	})

	// Bind admin server
	g.Go(func() error {
		logger.Debug("binding admin server")
		listener, err := adminServer.Listen()
		if err != nil {
			logger.Error("admin server bind failed", "error", err)
			return fmt.Errorf("admin server bind failed: %w", err)
		}
		adminListenerCh <- listener
		logger.Info("admin server bound successfully")
		return nil
	})

	// Wait for both binds to complete
	if err := g.Wait(); err != nil {
		select {
		case listener := <-enduserListenerCh:
			_ = listener.Close()
		case listener := <-adminListenerCh:
			_ = listener.Close()
		default:
		}
		logger.Error("atomic startup failed during bind phase", "error", err)
		return err
	}

	// Receive listeners from channels (guaranteed to be safe after g.Wait())
	enduserListener := <-enduserListenerCh
	adminListener := <-adminListenerCh

	logger.Info("phase 1 complete: both servers bound successfully")

	// Phase 2: Concurrent Serve (start accepting connections)
	logger.Debug("phase 2: starting http servers")

	g, ctx = errgroup.WithContext(sigCtx)

	// Serve end-user server
	g.Go(func() error {
		logger.Info("starting end-user server")
		if err := enduserServer.Serve(ctx, enduserListener); err != nil {
			logger.Error("end-user server failed", "error", err)
			return fmt.Errorf("enduser server failed: %w", err)
		}
		return nil
	})

	// Serve admin server
	g.Go(func() error {
		logger.Info("starting admin server")
		if err := adminServer.Serve(ctx, adminListener); err != nil {
			logger.Error("admin server failed", "error", err)
			return fmt.Errorf("admin server failed: %w", err)
		}
		return nil
	})

	// Startup work that must not delay the liveness probe: /ready stays at starting until it is
	// done, and a failure stops both servers.
	g.Go(func() error {
		// A cancelled wait is a shutdown, not a startup failure.
		if err := application.AwaitStartup(ctx); err != nil && ctx.Err() == nil {
			logger.Error("startup failed", "error", err)
			return fmt.Errorf("startup failed: %w", err)
		}
		return nil
	})

	// Start approval sync subscriber if configured (PostgreSQL LISTEN/NOTIFY)
	if application.ApprovalSyncSubscriber != nil {
		g.Go(func() error {
			logger.Info("starting approval sync subscriber")
			if err := application.ApprovalSyncSubscriber.Listen(ctx); err != nil && ctx.Err() == nil {
				logger.Error("approval sync subscriber failed", "error", err)
				return fmt.Errorf("approval sync subscriber failed: %w", err)
			}
			return nil
		})
	}

	// Wait for either signal or server error
	var startErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		startErr = g.Wait()
	}()

	// Wait for a signal, or for a startup or server failure that cancels the group context.
	<-ctx.Done()
	if sigCtx.Err() != nil {
		logger.Info("shutdown signal received, initiating graceful shutdown")
	} else {
		logger.Info("startup or server failure, initiating graceful shutdown")
	}

	// Create context with shutdown timeout
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.Server.Shutdown.Timeout)
	defer shutdownCancel()

	// Shutdown both servers concurrently
	shutdownGroup := &errgroup.Group{}
	shutdownGroup.Go(func() error {
		return enduserServer.Shutdown(shutdownCtx, cfg.Server.Shutdown.Timeout)
	})
	shutdownGroup.Go(func() error {
		return adminServer.Shutdown(shutdownCtx, cfg.Server.Shutdown.Timeout)
	})

	if err := shutdownGroup.Wait(); err != nil {
		logger.Error("shutdown error", "error", err)
		return fmt.Errorf("shutdown error: %w", err)
	}

	// Wait for servers to finish
	<-done
	if startErr != nil && !errors.Is(startErr, context.Canceled) {
		logger.Error("server error", "error", startErr)
		return fmt.Errorf("server error: %w", startErr)
	}

	logger.Info("servers shut down successfully")
	return nil
}

// initializeLogger creates a structured logger based on configuration.
func initializeLogger(logCfg ports.LogConfig) *slog.Logger {
	var level slog.Level
	switch logCfg.Level {
	case ports.LogLevelDebug:
		level = slog.LevelDebug
	case ports.LogLevelInfo:
		level = slog.LevelInfo
	case ports.LogLevelWarn:
		level = slog.LevelWarn
	case ports.LogLevelError:
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	var handler slog.Handler
	if logCfg.Format == ports.LogFormatJSON {
		handler = slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	} else {
		handler = slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level})
	}

	return slog.New(handler)
}

// displayStartupSummary shows configuration details at startup.
// Displays all keys, values (redacted if sensitive), and sources.
func displayStartupSummary(loader *config.Loader, cfg interface{}) {
	fmt.Println("=== Configuration Summary ===")

	// Get all sources
	sources := loader.GetSources()

	// Build a map of keys to their source for display
	keyToSource := make(map[string]string)
	for _, source := range sources {
		for _, key := range source.Keys {
			// Higher precedence wins (last one in the slice)
			keyToSource[key] = formatSource(source)
		}
	}

	// Display configuration values
	if c, ok := cfg.(*ports.Config); ok {
		displayConfigValue("log.level", string(c.Log.Level), keyToSource["log.level"])
		displayConfigValue("log.format", string(c.Log.Format), keyToSource["log.format"])
		displayConfigValue("server.enduser.port", fmt.Sprintf("%d", c.Server.EndUser.Port), keyToSource["server.enduser.port"])
		displayConfigValue("server.enduser.bind", c.Server.EndUser.Bind, keyToSource["server.enduser.bind"])
		displayConfigValue("server.admin.port", fmt.Sprintf("%d", c.Server.Admin.Port), keyToSource["server.admin.port"])
		displayConfigValue("server.admin.bind", c.Server.Admin.Bind, keyToSource["server.admin.bind"])
		displayConfigValue("server.shutdown.timeout", c.Server.Shutdown.Timeout.String(), keyToSource["server.shutdown.timeout"])
		displayConfigValue("security.skip_cimd_ssrf_validation", fmt.Sprintf("%t", c.Security.SkipCIMDSSRFValidation), keyToSource["security.skip_cimd_ssrf_validation"])
	}

	fmt.Println("\n=== Configuration Sources ===")
	for _, source := range sources {
		fmt.Printf("  [%d] %s: %s (loaded at %s)\n",
			source.Precedence,
			source.Type,
			source.Path,
			source.LoadedAt.Format(time.RFC3339))
	}
	fmt.Println()
}

// displayConfigValue displays a single configuration value with redaction and source.
func displayConfigValue(key string, value string, source string) {
	displayValue := config.Redact(key, value)
	if source == "" {
		source = "default"
	}
	fmt.Printf("  %s: %v [source: %s]\n", key, displayValue, source)
}

// formatSource formats a ConfigSource for display.
func formatSource(source ports.ConfigSource) string {
	switch source.Type {
	case ports.SourceTypeDefault:
		return "default"
	case ports.SourceTypeEnvFile:
		return fmt.Sprintf("env (%s)", source.Path)
	case ports.SourceTypeYAML:
		return fmt.Sprintf("yaml (%s)", source.Path)
	case ports.SourceTypeCLI:
		return "cli"
	default:
		return string(source.Type)
	}
}

// emitAuditLog outputs a structured JSON audit log to stdout.
// Includes all configuration sources, keys loaded, and redacted keys.
func emitAuditLog(loader *config.Loader) {
	sources := loader.GetSources()

	// Build audit log structure
	sourceEntries := make([]map[string]interface{}, 0, len(sources))
	auditLog := map[string]interface{}{
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"event":     "configuration_loaded",
	}

	// Collect all keys and identify redacted ones
	allKeys := make(map[string]bool)
	redactedKeys := make([]string, 0)

	for _, source := range sources {
		sourceData := map[string]interface{}{
			"type":       source.Type,
			"path":       source.Path,
			"precedence": source.Precedence,
			"loaded_at":  source.LoadedAt.Format(time.RFC3339),
			"keys":       source.Keys,
		}
		sourceEntries = append(sourceEntries, sourceData)

		// Track all keys
		for _, key := range source.Keys {
			allKeys[key] = true
			if config.IsSensitive(key) {
				redactedKeys = append(redactedKeys, key)
			}
		}
	}

	// Convert keys map to sorted slice
	keysSlice := make([]string, 0, len(allKeys))
	for key := range allKeys {
		keysSlice = append(keysSlice, key)
	}
	sort.Strings(keysSlice)
	sort.Strings(redactedKeys)

	auditLog["sources"] = sourceEntries
	auditLog["keys"] = keysSlice
	auditLog["redacted_keys"] = redactedKeys

	// Output as JSON
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(auditLog); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to emit audit log: %v\n", err)
	}
}

func init() {
	// Configuration file path flag
	rootCmd.PersistentFlags().StringP("config", "c", "", "config file path (overrides IDENTITY_BROKER_CONFIG_PATH)")

	// Logging configuration flags
	rootCmd.PersistentFlags().String("log-level", "", "log level: debug, info, warn, error")
	rootCmd.PersistentFlags().String("log-format", "", "log format: text, json")

	// Server configuration flags
	rootCmd.PersistentFlags().Int("server.enduser.port", 0, "end-user server port (default: 8000)")
	rootCmd.PersistentFlags().String("server.enduser.bind", "", "end-user server bind address (default: ::)")
	rootCmd.PersistentFlags().Int("server.admin.port", 0, "admin server port (default: 14000)")
	rootCmd.PersistentFlags().String("server.admin.bind", "", "admin server bind address (default: ::)")
	rootCmd.PersistentFlags().Duration("server.shutdown.timeout", 0, "graceful shutdown timeout (default: 30s)")

	// Token refresh configuration flags
	rootCmd.PersistentFlags().Duration("token_refresh.lookahead_duration", 0, "refresh lookahead duration (default: 5m)")
	rootCmd.PersistentFlags().Duration("token_refresh.exchange_wait", 0, "longest wait for a near-expiry refresh during token exchange; 0 refreshes in the background (default: 3s)")
	rootCmd.PersistentFlags().Int("token_refresh.background_workers", 0, "maximum concurrent background refreshes (default: 10)")
	rootCmd.PersistentFlags().Int("token_refresh.sweep.default_page_size", 0, "default session sweep page size (default: 100)")
	rootCmd.PersistentFlags().Duration("token_refresh.sweep.keep_alive_interval", 0, "session sweep keep-alive interval for access tokens shorter than the lookahead (default: 24h)")
	rootCmd.PersistentFlags().String("third_party_oauth2.credential_files", "{}", "JSON object mapping exact service canonical IDs to client_id_file and client_secret_file absolute paths")
	rootCmd.PersistentFlags().Bool("token_refresh.health_metrics.enabled", false, "publish the oauth2session.sessions gauge when telemetry metrics are enabled (default: true)")
	rootCmd.PersistentFlags().Duration("token_refresh.health_metrics.query_timeout", 0, "session health count query timeout (default: 5s)")

	// Domain event ledger configuration flags
	rootCmd.PersistentFlags().Bool("domain_events.enabled", false, "store typed domain events, run retention, and serve the activity API (default: false)")
	rootCmd.PersistentFlags().Duration("domain_events.write_timeout", 0, "ledger append timeout, 100ms to 10s (default: 1s)")
	rootCmd.PersistentFlags().Duration("domain_events.retention.period", 0, "ledger retention period, 24h to 8760h (default: 2160h)")
	rootCmd.PersistentFlags().Duration("domain_events.retention.interval", 0, "ledger retention interval, 1s to 24h (default: 1h)")
	rootCmd.PersistentFlags().Int("domain_events.retention.batch_size", 0, "ledger retention batch size, 1 to 10000 (default: 1000)")

	// Third-party OAuth2 client registration configuration
	rootCmd.PersistentFlags().String("third_party_oauth2.client_name", "", "broker or platform name for dynamic client registration and hosted CIMD documents")
	for _, name := range []string{"type", "opa.policy.config_file", "opa.policy.path", "opa.package", "opa.decision"} {
		rootCmd.PersistentFlags().String("token_exchange.authorization."+name, "", "token-exchange caller-policy setting (defaults apply at use)")
	}
	for _, name := range []string{"startup_timeout", "evaluation_timeout"} {
		rootCmd.PersistentFlags().String("token_exchange.authorization.opa."+name, "", "token-exchange OPA duration (zero selects the bounded default)")
	}
	rootCmd.PersistentFlags().String("token_exchange.claim_extraction.evaluation_timeout", "", "claim-extraction CEL timeout, 10ms to 5s (zero uses the CEL authorization timeout, else 100ms)")
	rootCmd.PersistentFlags().String("token_exchange.claim_extraction.agent_subject_expression", "", "replacing CEL agent-subject detector; must reference subject_token.sub (empty uses guarded sub == agent_id)")

	// Request security-context configuration flags
	rootCmd.PersistentFlags().Bool("request_context.trusted_proxy.enabled", false, "trust configured forwarded header for client IP derivation")
	rootCmd.PersistentFlags().String("request_context.trusted_proxy.forwarded_header", "", "forwarded header name for client IP derivation")
	rootCmd.PersistentFlags().Bool("request_context.trace.response_enabled", true, "emit traceresponse header on HTTP responses")
}
