// Package jwtauth provides the JWT authenticator adapter using lestrrat-go/jwx v4.
// This package implements the domain JWTAuthenticator port for signed JWT verification
// (JWKS mode) with JWKS caching, temporal validation, and CEL-based claim extraction.
package jwtauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jwx-go/jwkfetch/v4"
	"github.com/lestrrat-go/httprc/v3"
	"github.com/lestrrat-go/jwx/v4/jwk"
	"github.com/lestrrat-go/jwx/v4/jws"
	"github.com/lestrrat-go/jwx/v4/jwt"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/jwtauth"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/security"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	// DefaultJWKSMinRefreshInterval is the default minimum JWKS cache refresh interval.
	DefaultJWKSMinRefreshInterval = 5 * time.Minute

	// DefaultJWKSMaxRefreshInterval is the default maximum JWKS cache refresh interval.
	DefaultJWKSMaxRefreshInterval = 15 * time.Minute
)

// JWXAuthenticatorConfig holds the configuration needed to create a JWXAuthenticator.
type JWXAuthenticatorConfig struct {
	// JWTConfig is the JWT configuration from the application config.
	JWTConfig *ports.JWTConfig

	// CELEvaluator is the domain CEL evaluator for claim extraction.
	CELEvaluator *jwtauth.CELEvaluator

	// HTTPClient is the HTTP client used for JWKS fetching.
	// If nil, http.DefaultClient is used.
	HTTPClient *http.Client

	// Logger is the structured logger for authentication events.
	Logger *slog.Logger

	// KeySet, when set, supplies the verification keys instead of JWTConfig.JWKSURI.
	// The authenticator then skips its own key fetching and does not own the key set's lifecycle.
	KeySet ports.JWKSPort
}

// JWXAuthenticator implements the domain JWTAuthenticator port using lestrrat-go/jwx v4.
// It handles:
//   - JWKS-based signature verification with auto-refresh caching
//   - Bearer prefix stripping for Authorization header
//   - Temporal validation (exp enforcement, aud/iss optional checks)
//   - CEL-based claim extraction via the domain CELEvaluator
//   - Error classification into domain sentinel errors
type JWXAuthenticator struct {
	config       *ports.JWTConfig
	celEvaluator *jwtauth.CELEvaluator
	jwksCache    *jwkfetch.Cache
	jwksURL      string
	keySet       ports.JWKSPort
	logger       *slog.Logger
}

// NewJWXAuthenticator creates a new JWX-based JWT authenticator.
// It initializes the JWKS cache (for "jwks" verification mode) and validates configuration.
func NewJWXAuthenticator(cfg JWXAuthenticatorConfig) (*JWXAuthenticator, error) {
	if cfg.Logger == nil {
		return nil, fmt.Errorf("logger is required")
	}
	if cfg.JWTConfig == nil {
		return nil, fmt.Errorf("JWTConfig is required")
	}
	if cfg.CELEvaluator == nil {
		return nil, fmt.Errorf("CELEvaluator is required")
	}

	auth := &JWXAuthenticator{
		config:       cfg.JWTConfig,
		celEvaluator: cfg.CELEvaluator,
		jwksURL:      cfg.JWTConfig.JWKSURI,
		logger:       cfg.Logger,
	}

	signed := cfg.JWTConfig.Verification == "jwks" || cfg.JWTConfig.Verification == ""
	if signed && cfg.KeySet != nil {
		auth.keySet = cfg.KeySet
		return auth, nil
	}

	// Initialize JWKS cache for signed verification mode
	if signed {
		httpClient := cfg.HTTPClient
		if httpClient == nil {
			httpClient = http.DefaultClient
		}

		cache, err := jwkfetch.NewCache(
			context.Background(),
			httprc.NewClient(),
			jwkfetch.WithHTTPClient(httpClient),
			jwkfetch.WithParseOptions(jwk.WithStrictKeySetParsing(true)),
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create JWKS cache: %w", err)
		}

		err = cache.Register(
			context.Background(),
			cfg.JWTConfig.JWKSURI,
			jwkfetch.WithMinInterval(DefaultJWKSMinRefreshInterval),
			jwkfetch.WithMaxInterval(DefaultJWKSMaxRefreshInterval),
			jwkfetch.WithWaitReady(false),
		)
		if err != nil {
			return nil, errors.Join(
				fmt.Errorf("failed to register JWKS URL: %w", err),
				cache.Shutdown(context.Background()),
			)
		}

		// Force an initial refresh with a 30-second timeout so startup fails fast
		// if the JWKS endpoint is unreachable (fail-closed per spec FR-004).
		initCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err = cache.Refresh(initCtx, cfg.JWTConfig.JWKSURI); err != nil {
			return nil, errors.Join(
				fmt.Errorf("failed to fetch JWKS on startup from %s (verify URL is reachable and returns valid JWKS): %w", cfg.JWTConfig.JWKSURI, err),
				cache.Shutdown(context.Background()),
			)
		}

		auth.jwksCache = cache
	}

	return auth, nil
}

// Shutdown stops the JWKS cache refresh worker.
func (a *JWXAuthenticator) Shutdown(ctx context.Context) error {
	if a.jwksCache == nil {
		return nil
	}
	return a.jwksCache.Shutdown(ctx)
}

// Authenticate implements jwtauth.JWTAuthenticator.
// It parses the raw JWT string, verifies signature (JWKS mode), validates temporal claims,
// and extracts principal + profile via CEL expressions.
// All validation failures are logged as structured audit events (FR-020/SR-005).
func (a *JWXAuthenticator) Authenticate(ctx context.Context, rawJWT string) (*jwtauth.AuthResult, error) {
	// Strip Bearer prefix for Authorization header
	tokenStr := a.stripBearerPrefix(rawJWT)

	// Reject empty tokens early
	if strings.TrimSpace(tokenStr) == "" {
		a.logger.WarnContext(ctx, "jwt authentication failed: malformed token",
			"reason", "empty_token",
			"jwt_header", a.config.HeaderName,
		)
		return nil, jwtauth.ErrMalformedToken
	}

	// Parse and verify the JWT
	token, err := a.parseAndVerify(ctx, tokenStr)
	if err != nil {
		a.logValidationFailure(ctx, err)
		return nil, err
	}

	// Validate temporal claims
	if err := a.validateClaims(token); err != nil {
		a.logValidationFailure(ctx, err)
		return nil, err
	}

	// Extract claims map for CEL evaluation
	claimsMap, err := a.extractClaimsMap(token)
	if err != nil {
		a.logger.WarnContext(ctx, "jwt authentication failed: claim extraction error",
			"error", err.Error(),
		)
		return nil, fmt.Errorf("%w: %v", jwtauth.ErrClaimExtraction, err)
	}

	// Use CEL evaluator to extract principal and profile attributes
	result, err := a.celEvaluator.ExtractClaims(ctx, claimsMap)
	if err != nil {
		a.logger.WarnContext(ctx, "jwt authentication failed: cel claim extraction error",
			"error", err.Error(),
		)
		return nil, err
	}

	a.logger.InfoContext(ctx, "jwt authentication successful",
		"principal", result.Principal,
		"has_display_name", result.DisplayName != nil,
		"has_email", result.Email != nil,
		"has_picture_url", result.PictureURL != nil,
	)

	return result, nil
}

// stripBearerPrefix removes the "Bearer " prefix from the token string
// when the configured header is "Authorization" (case-insensitive).
func (a *JWXAuthenticator) stripBearerPrefix(rawJWT string) string {
	if strings.EqualFold(a.config.HeaderName, "Authorization") {
		if strings.HasPrefix(rawJWT, "Bearer ") {
			return strings.TrimPrefix(rawJWT, "Bearer ")
		}
		if strings.HasPrefix(rawJWT, "bearer ") {
			return strings.TrimPrefix(rawJWT, "bearer ")
		}
	}
	return rawJWT
}

// logJWKSFetchFailure logs the fetch failure once. The jwx cause names the full JWKS URL,
// so it is neither logged nor returned.
func (a *JWXAuthenticator) logJWKSFetchFailure(ctx context.Context, err error) {
	a.logger.ErrorContext(ctx, "failed to fetch jwks",
		"url", security.RedactURL(a.jwksURL),
		"error_kind", security.ClassifyOutboundError(err))
}

// parseAndVerify parses the JWT and verifies its signature using JWKS.
func (a *JWXAuthenticator) parseAndVerify(ctx context.Context, tokenStr string) (jwt.Token, error) {
	if a.keySet != nil {
		keySet, err := a.keySet.GetKeySet(ctx)
		if err != nil {
			a.logger.ErrorContext(ctx, "local jwt pre-authentication key set unavailable", "error", err)
			return nil, fmt.Errorf("%w: %v", jwtauth.ErrJWKSUnavailable, err)
		}
		return a.verifyWithKeySet(tokenStr, keySet)
	}

	if a.jwksCache != nil {
		// JWKS verification mode: ensure cache is ready, then fetch keyset
		if !a.jwksCache.Ready(ctx, a.jwksURL) {
			if _, err := a.jwksCache.Refresh(ctx, a.jwksURL); err != nil {
				a.logJWKSFetchFailure(ctx, err)
				return nil, fmt.Errorf("%w: JWKS fetch failed", jwtauth.ErrJWKSUnavailable)
			}
		}

		keySet, err := a.jwksCache.Lookup(ctx, a.jwksURL)
		if err != nil {
			a.logJWKSFetchFailure(ctx, err)
			return nil, fmt.Errorf("%w: JWKS fetch failed", jwtauth.ErrJWKSUnavailable)
		}

		return a.verifyWithKeySet(tokenStr, keySet)
	}

	// Unsigned mode: parse without verification
	token, err := jwt.Parse([]byte(tokenStr),
		jwt.WithVerify(false),
		jwt.WithValidate(false),
	)
	if err != nil {
		return nil, a.classifyParseError(err)
	}
	return token, nil
}

// verifyWithKeySet verifies the JWT signature against keySet, with the same options for remote
// and local key sets.
func (a *JWXAuthenticator) verifyWithKeySet(tokenStr string, keySet jwk.Set) (jwt.Token, error) {
	token, err := jwt.Parse([]byte(tokenStr),
		jwt.WithKeySet(keySet, jws.WithInferAlgorithmFromKey(true)),
		jwt.WithValidate(false), // We do our own validation below
	)
	if err != nil {
		return nil, a.classifyParseError(err)
	}
	return token, nil
}

// validateClaims validates the expiration claim (exp) and optional aud/iss claims.
// When verification is "none", exp is validated only if present in the token.
// When verification is "jwks" (or the default), exp must be present.
func (a *JWXAuthenticator) validateClaims(token jwt.Token) error {
	exp, hasExp := token.Expiration()

	// In "none" mode, exp is optional — only validate if the claim is present.
	// In signed ("jwks") mode, exp is mandatory.
	if !hasExp || exp.IsZero() {
		if a.config.Verification != "none" {
			return jwtauth.ErrMissingExpiry
		}
		// none mode + no exp: skip expiry check
	} else if time.Now().After(exp) {
		// exp is present and the token has expired — reject regardless of mode
		return jwtauth.ErrTokenExpired
	}

	// Validate audience if configured
	if a.config.ExpectedAudience != "" {
		audiences, _ := token.Audience()
		if !slices.Contains(audiences, a.config.ExpectedAudience) {
			return jwtauth.ErrAudienceMismatch
		}
	}

	// Validate issuer if configured
	if a.config.ExpectedIssuer != "" {
		iss, _ := token.Issuer()
		if iss != a.config.ExpectedIssuer {
			return jwtauth.ErrIssuerMismatch
		}
	}

	return nil
}

// extractClaimsMap converts a jwt.Token into a map[string]interface{} for CEL evaluation.
// Follows the pattern from internal/domain/tokenexchange/service.go jwtToClaims().
func (a *JWXAuthenticator) extractClaimsMap(token jwt.Token) (map[string]interface{}, error) {
	claims := make(map[string]interface{})

	// Standard claims
	if sub, ok := token.Subject(); ok && sub != "" {
		claims["sub"] = sub
	}
	if iss, ok := token.Issuer(); ok && iss != "" {
		claims["iss"] = iss
	}
	if aud, ok := token.Audience(); ok && len(aud) > 0 {
		claims["aud"] = aud
	}
	if exp, ok := token.Expiration(); ok && !exp.IsZero() {
		claims["exp"] = exp.Unix()
	}
	if iat, ok := token.IssuedAt(); ok && !iat.IsZero() {
		claims["iat"] = iat.Unix()
	}
	if nbf, ok := token.NotBefore(); ok && !nbf.IsZero() {
		claims["nbf"] = nbf.Unix()
	}
	if jti, ok := token.JwtID(); ok && jti != "" {
		claims["jti"] = jti
	}

	for key, value := range token.Claims() {
		if _, exists := claims[key]; !exists {
			claims[key] = value
		}
	}

	return claims, nil
}

// classifyParseError maps jwx parsing errors to domain sentinel errors. jws.Verify wraps
// jws.ParseError for structurally invalid tokens (including undecodable compact JWS segments
// such as a non-base64url signature), which are malformed tokens rather than signature failures.
func (a *JWXAuthenticator) classifyParseError(err error) error {
	if errors.Is(err, jws.VerifyError()) && !errors.Is(err, jws.ParseError()) {
		return fmt.Errorf("%w: %v", jwtauth.ErrInvalidSignature, err)
	}
	return fmt.Errorf("%w: %v", jwtauth.ErrMalformedToken, err)
}

// logValidationFailure logs a structured audit event for JWT validation failures.
// Per FR-020/SR-005: all authentication failures are logged with structured context
// for security monitoring and incident response.
func (a *JWXAuthenticator) logValidationFailure(ctx context.Context, err error) {
	reason := "unknown"
	switch {
	case errors.Is(err, jwtauth.ErrJWKSUnavailable):
		reason = "jwks_unavailable"
	case errors.Is(err, jwtauth.ErrInvalidSignature):
		reason = "invalid_signature"
	case errors.Is(err, jwtauth.ErrTokenExpired):
		reason = "token_expired"
	case errors.Is(err, jwtauth.ErrAudienceMismatch):
		reason = "audience_mismatch"
	case errors.Is(err, jwtauth.ErrIssuerMismatch):
		reason = "issuer_mismatch"
	case errors.Is(err, jwtauth.ErrMissingExpiry):
		reason = "missing_expiry"
	case errors.Is(err, jwtauth.ErrMalformedToken):
		reason = "malformed_token"
	case errors.Is(err, jwtauth.ErrClaimExtraction):
		reason = "claim_extraction"
	}

	a.logger.WarnContext(ctx, "jwt authentication failed",
		"reason", reason,
		"error", err.Error(),
		"jwt_header", a.config.HeaderName,
		"verification_mode", a.config.Verification,
	)
}
