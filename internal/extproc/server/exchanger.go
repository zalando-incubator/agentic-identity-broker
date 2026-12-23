// Package server — exchanger.go implements RFC 8693 token exchange with
// in-memory caching, singleflight deduplication, and background client
// assertion refresh. It is safe for concurrent use.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
	"golang.org/x/sync/singleflight"

	"github.com/sony/gobreaker/v2"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	extprocconfig "github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/httpclient"
)

// tokenCacheKey uniquely identifies a cached token by subject + resource.
// Using a struct as a map key avoids separator-injection attacks.
type tokenCacheKey struct {
	subjectToken string
	resourceURI  string
}

// ErrAssertionExpired is returned by Exchange when the stored client assertion
// has expired and the background refresh has not yet succeeded.
// Callers should surface this as a 503 Service Unavailable to signal a transient
// infrastructure failure rather than a client error.
var ErrAssertionExpired = errors.New("client assertion expired")

// reAuthCooldownTTL is the minimum interval between broker calls for the same
// token+resource key when the broker returns a re-auth error. It prevents tight
// retry loops from hammering the broker during an active re-auth flow while
// remaining short enough that a completed re-auth is observable on the next
// attempt (re-auth flows take longer than 5 s in practice).
const reAuthCooldownTTL = 5 * time.Second

// cachedToken holds either an exchanged access token or a re-auth rate-limit
// entry. reAuthErr and accessToken are mutually exclusive: when reAuthErr is
// set the entry acts as a short-lived rate-limit, not a long-lived cache.
//
// Success entries are served from cache until expiresAt with no intermediate
// broker probe; expiresAt keeps a safety margin before the reported token expiry
// (see computeTTL). grantedPermissionSets is cached alongside the access token as the
// same token-bound snapshot, so it inherits the same TTL and stale-window bounds.
// staleUntil is an immutable upper bound set at population time
// (min(issueTime + lifetime + reAuthCooldownTTL, issueTime + cache.max_ttl)) allowing
// the token to be served during a brief outage, including the safety margin. When
// the lifetime reaches cache.max_ttl (the common case where expires_in exceeds the
// cap), the token is never served past the configured maximum. Because it is fixed
// at token creation it cannot be extended by repeated transient failures.
type cachedToken struct {
	handle                *tokenResultHandle
	accessToken           string
	grantedPermissionSets map[string][]string
	principal             string
	agentID               string
	subjectCategory       string
	reAuthErr             error
	expiresAt             time.Time
	staleUntil            time.Time
}

// isExpired reports whether the cached entry has expired.
func (c *cachedToken) isExpired() bool {
	return time.Now().After(c.expiresAt)
}

type tokenExchangeResponse struct {
	AccessToken           string              `json:"access_token"`
	TokenType             string              `json:"token_type"`
	ExpiresIn             *int                `json:"expires_in"`
	GrantedPermissionSets map[string][]string `json:"granted_permission_sets,omitempty"`
	Principal             string              `json:"principal,omitempty"`
	AgentID               string              `json:"agent_id,omitempty"`
	SubjectCategory       string              `json:"subject_category,omitempty"`
}

func cloneGrantedPermissionSets(src map[string][]string) map[string][]string {
	if src == nil {
		return nil
	}
	dst := make(map[string][]string, len(src))
	for permissionSetID, serviceIDs := range src {
		dst[permissionSetID] = append([]string(nil), serviceIDs...)
	}
	return dst
}

// brokerErrorBody is the JSON shape returned by the broker on non-200 responses.
type brokerErrorBody struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
	ErrorURI    string `json:"error_uri,omitempty"`
	Scope       string `json:"scope,omitempty"`
	// SubjectCategory is "agent" only on an agent-subject denial.
	SubjectCategory string `json:"subject_category,omitempty"`
}

// BrokerExchangeError is returned by Exchange when the broker responds with a non-200 status
// and a parseable RFC 8693 error body. ErrorURI carries the broker's recovery URL
// (RFC 6749 §5.2). Callers turn a non-transient error with a non-empty ErrorURI into
// the HTTP 403 insufficient_scope challenge (reauthChallengeResponse).
type BrokerExchangeError struct {
	StatusCode  int
	Code        string
	Description string
	ErrorURI    string
	// Scope is the broker's Virtual Service Scope for the resolved service, if any.
	Scope string
	// SubjectCategory is "agent" when the broker refused the agent-subject path.
	SubjectCategory string
}

// isAgentSubjectDenial reports a broker refusal of the agent-subject path: access_denied without
// a consent link and with subject_category agent. Other denials without error_uri keep their
// existing 500 mapping.
func (e *BrokerExchangeError) isAgentSubjectDenial() bool {
	return e.Code == "access_denied" && e.ErrorURI == "" && e.SubjectCategory == agentSubjectCategory
}

func (e *BrokerExchangeError) Error() string {
	m := e.Metadata()
	return fmt.Sprintf("broker exchange failed: %s (status=%d, code=%s)", m.Kind(), m.StatusCode(), m.OAuthCode())
}

// Metadata returns a bounded copy; raw protocol fields are not telemetry.
func (e *BrokerExchangeError) Metadata() ErrorMetadata {
	kind := responseErrorKind(e.StatusCode)
	if e.StatusCode == http.StatusTooManyRequests && e.ErrorURI != "" {
		kind = KindRejected
	}
	return NewErrorMetadata(OperationExchange, kind, DependencyBroker, e.StatusCode, e.Code)
}

func (e *BrokerExchangeError) Diagnostic() Diagnostic {
	return diagnosticForMetadata(e.Metadata(), e)
}

// assertionState is the atomically-swapped snapshot of the client assertion.
// Storing all fields together ensures readers always observe a consistent snapshot.
type assertionState struct {
	value     string
	issuedAt  time.Time
	expiresAt time.Time
}

// TokenExchanger implements the Exchanger interface.
// It manages a token cache, singleflight group, circuit breaker, and HTTP
// client for outbound calls to the identity broker and the upstream OAuth2 server.
type TokenExchanger struct {
	cfg    *extprocconfig.Config
	client *http.Client
	logger *slog.Logger

	// assertion holds the current client assertion (id_token or access_token).
	// Written only by the background refresh goroutine; read atomically by Exchange callers.
	// Reading a slightly stale but still-valid assertion is acceptable and avoids locking.
	assertion atomic.Pointer[assertionState]

	// cache holds exchanged tokens keyed by subject+resource.
	cacheMu sync.RWMutex
	cache   map[tokenCacheKey]*cachedToken

	// sfGroup deduplicates concurrent cache refresh calls for the same key.
	sfGroup singleflight.Group

	// cb protects outbound token exchange calls with a circuit breaker
	// to prevent thundering herd when the identity broker recovers.
	cb *gobreaker.CircuitBreaker[ExchangeResult]

	// stopCh signals the background goroutine to stop.
	stopCh chan struct{}
}

// NewTokenExchanger creates a new TokenExchanger and performs a startup
// client_credentials grant to obtain the initial client assertion.
// Returns an error if the startup assertion grant fails (fail-fast per FR-006).
func NewTokenExchanger(cfg *extprocconfig.Config, logger *slog.Logger) (*TokenExchanger, error) {
	if cfg == nil {
		return nil, NewOperationError(NewErrorMetadata(OperationConfiguration, KindConfiguration, DependencyLocal, 0, ""), errors.New("config must not be nil"))
	}

	httpClient, err := httpclient.New(cfg, cfg.OAuth2.ExchangeTimeout)
	if err != nil {
		return nil, NewOperationError(NewErrorMetadata(OperationConfiguration, KindConfiguration, DependencyLocal, 0, ""), err)
	}

	te := &TokenExchanger{
		cfg:    cfg,
		client: httpClient,
		logger: logger,
		cache:  make(map[tokenCacheKey]*cachedToken),
		stopCh: make(chan struct{}),
	}

	// Only create the circuit breaker when enabled (default: true).
	if cfg.CircuitBreaker.Enabled {
		te.cb = newGobreakerCB(cfg, logger)
	} else {
		logger.Info("circuit breaker disabled by configuration")
	}

	// Fail-fast: acquire initial client assertion at startup.
	if err := te.refreshClientAssertion(); err != nil {
		return nil, err
	}

	// Start background eviction goroutine.
	go te.runEviction()

	return te, nil
}

// isAssertionExpired reports whether the current client assertion is absent or past its expiry.
// Used by Exchange fast paths to skip the cache when ErrAssertionExpired would be returned anyway.
func (te *TokenExchanger) isAssertionExpired() bool {
	s := te.assertion.Load()
	if s == nil || s.value == "" {
		return true
	}
	return !s.expiresAt.IsZero() && time.Now().After(s.expiresAt)
}

// Exchange exchanges subjectToken for a downstream token scoped to resourceURI.
// ctx is used for trace propagation and deadline enforcement.
// Results are cached; concurrent requests for the same key are deduplicated via singleflight.
func (te *TokenExchanger) Exchange(ctx context.Context, subjectToken, resourceURI string) (ExchangeResult, error) {
	return te.exchange(ctx, subjectToken, resourceURI, true)
}

func (te *TokenExchanger) exchange(ctx context.Context, subjectToken, resourceURI string, allowStale bool) (ExchangeResult, error) {
	key := tokenCacheKey{subjectToken: subjectToken, resourceURI: resourceURI}
	logger := loggerFromContext(ctx, te.logger)

	// Fast path: cache hit before expiry.
	// Skip entirely on assertion expiry so ErrAssertionExpired reaches callers immediately,
	// even when a cached re-auth or success entry is present.
	te.cacheMu.RLock()
	if entry, ok := te.cache[key]; ok && !entry.isExpired() && !te.isAssertionExpired() && (allowStale || entry.reAuthErr != nil) {
		te.cacheMu.RUnlock()
		if entry.reAuthErr != nil {
			return ExchangeResult{}, entry.reAuthErr
		}
		return entry.result(), nil
	}
	te.cacheMu.RUnlock()

	// Slow path: singleflight-deduplicated exchange.
	// Use DoChan to allow each caller to respect their own cancellation,
	// not just block on the first caller's context.
	sfKey := subjectToken + "\x00" + resourceURI
	flight := func() (any, error) {
		// Re-check cache inside singleflight to handle races.
		if value, hit, err := te.cachedFlightOutcome(key, allowStale); hit {
			return value, err
		}

		// Detach from the leader's cancellation so a cancelled leader does not abort
		// the shared exchange for concurrent followers. Per-caller cancellation is
		// handled by awaitResult's select. http.Client.Timeout provides a hard upper bound.
		exchangeCtx := context.WithoutCancel(ctx)

		// doExchangeAndCache performs the exchange and caches re-auth or success results.
		// All errors (including transient 5xx) are propagated so gobreaker tracks them
		// correctly. The flight captures the stale-token candidate for a transient failure
		// AFTER Execute() returns, keeping failure accounting accurate.
		doExchangeAndCache := func() (ExchangeResult, error) {
			result, window, err := te.doExchange(exchangeCtx, subjectToken, resourceURI)
			if err != nil {
				var brokerErr *BrokerExchangeError
				if errors.As(err, &brokerErr) && !isTransientBrokerError(err) {
					te.cacheMu.Lock()
					switch {
					case brokerErr.ErrorURI != "":
						te.cache[key] = &cachedToken{
							reAuthErr: err,
							expiresAt: time.Now().Add(reAuthCooldownTTL),
						}
					case brokerErr.Code == "access_denied":
						// The broker refused this access, so a later transient failure must not
						// fall back to the cached token. Other rejections, such as a refused
						// gateway assertion, keep the entry.
						delete(te.cache, key)
					}
					te.cacheMu.Unlock()
				}
				return ExchangeResult{}, err
			}

			if window.lifetime <= 0 {
				// A fresh success entry can exist here only when a binding retry bypassed it;
				// that competing result must survive (ADR 048 §10).
				te.cacheMu.Lock()
				if entry := te.cache[key]; entry == nil || entry.reAuthErr != nil || entry.isExpired() {
					delete(te.cache, key)
				}
				te.cacheMu.Unlock()
				return result, nil
			}

			cachedPermSets := cloneGrantedPermissionSets(result.GrantedPermissionSets)
			te.cacheMu.Lock()
			now := time.Now()
			staleUntil := now.Add(window.lifetime + reAuthCooldownTTL)
			if maxAbs := now.Add(te.cfg.Cache.MaxTTL); maxAbs.Before(staleUntil) {
				staleUntil = maxAbs
			}
			te.cache[key] = &cachedToken{
				handle:                result.handle,
				accessToken:           result.Token,
				grantedPermissionSets: cachedPermSets,
				principal:             result.Principal,
				agentID:               result.AgentID,
				subjectCategory:       result.SubjectCategory,
				expiresAt:             now.Add(window.fresh),
				staleUntil:            staleUntil,
			}
			te.cacheMu.Unlock()
			result.GrantedPermissionSets = cloneGrantedPermissionSets(cachedPermSets)
			return result, nil
		}

		if te.cb == nil {
			result, err := doExchangeAndCache()
			if err != nil {
				return te.staleCandidate(key, err), err
			}
			return result, nil
		}

		// Circuit breaker: wrap doExchangeAndCache so gobreaker tracks 5xx failures.
		// Each caller decides after shared delivery whether it accepts the stale candidate.
		result, execErr := te.cb.Execute(doExchangeAndCache)
		if execErr != nil {
			if errors.Is(execErr, gobreaker.ErrOpenState) || errors.Is(execErr, gobreaker.ErrTooManyRequests) {
				execErr = NewOperationError(NewErrorMetadata(OperationExchange, KindCircuitOpen, DependencyBroker, 0, ""), errors.Join(ErrCircuitOpen, execErr))
			}
			return te.staleCandidate(key, execErr), execErr
		}
		return result, nil
	}

	// Wait for result while respecting this caller's context cancellation.
	// This allows each caller to abandon long-running singleflight groups
	// if their own deadline is exceeded, even if other callers are still waiting.
	// A caller without stale reuse (the binding retry) needs a broker exchange, so it does not
	// accept a joined flight that only read a cached success and waits for the next flight.
	var res singleflight.Result
	for {
		var err error
		res, err = awaitResult(ctx, te.sfGroup.DoChan(sfKey, flight))
		if err != nil {
			return ExchangeResult{}, NewOperationError(NewErrorMetadata(OperationExchange, KindCallerCanceled, DependencyLocal, 0, ""), err)
		}
		cached, cacheOnly := res.Val.(cachedSuccess)
		if !cacheOnly {
			break
		}
		res.Val = cached.result
		if allowStale {
			break
		}
	}
	// The candidate was captured by the failed flight, so a later flight cannot remove it.
	// A binding retry (no stale reuse) receives the original error.
	if res.Err != nil && allowStale && isTransientBrokerError(res.Err) && !te.isAssertionExpired() {
		if candidate, ok := res.Val.(staleFallback); ok && time.Now().Before(candidate.entry.staleUntil) {
			res.Val = candidate.entry.result()
			res.Err = nil
		}
	}
	if res.Shared {
		diagnostic := SuccessDiagnostic(ExchangeUnknown)
		if res.Err != nil {
			diagnostic = diagnosticFromError(ctx, res.Err)
		}
		logDiagnostic(ctx, logger, slog.LevelDebug, "singleflight: exchange result shared across concurrent callers", diagnostic)
	}
	if res.Err != nil {
		return ExchangeResult{}, res.Err
	}
	return res.Val.(ExchangeResult), nil //nolint:forcetypeassert // a flight result without an error holds this type
}

// cachedSuccess marks a flight result read from the cache rather than exchanged.
type cachedSuccess struct {
	result ExchangeResult
}

// staleFallback is a snapshot of the cached token a failed flight delivers alongside its
// transient error. Callers still check the snapshot's original staleUntil deadline.
type staleFallback struct {
	entry cachedToken
}

// staleCandidate captures the stale-eligible cached token for a transient flight failure.
func (te *TokenExchanger) staleCandidate(key tokenCacheKey, err error) any {
	if !isTransientBrokerError(err) {
		return nil
	}
	te.cacheMu.RLock()
	defer te.cacheMu.RUnlock()
	entry, ok := te.cache[key]
	if !ok || entry.accessToken == "" || !time.Now().Before(entry.staleUntil) {
		return nil
	}
	return staleFallback{entry: *entry}
}

// cachedFlightOutcome returns the cached outcome a flight delivers without a broker call.
func (te *TokenExchanger) cachedFlightOutcome(key tokenCacheKey, allowStale bool) (any, bool, error) {
	te.cacheMu.RLock()
	defer te.cacheMu.RUnlock()
	entry, ok := te.cache[key]
	if !ok || entry.isExpired() || te.isAssertionExpired() || (!allowStale && entry.reAuthErr == nil) {
		return nil, false, nil
	}
	if entry.reAuthErr != nil {
		return ExchangeResult{}, true, entry.reAuthErr
	}
	return cachedSuccess{result: entry.result()}, true, nil
}

// isTransientBrokerError reports whether err represents a transient infrastructure
// failure — a 5xx response, 429 throttling, or network error — rather than an
// authoritative rejection from the broker.
// Only transient errors should fall back to serving a stale cached token;
// authoritative responses (invalid_token, access_denied, 429 with error_uri, etc.)
// must be propagated so that revoked access is not silently extended.
// A 429 with a non-empty ErrorURI carries an explicit re-auth signal and must be
// treated as authoritative so the caller can surface the recovery URL.
// ErrAssertionExpired is NOT transient: the service cannot re-authenticate on its
// own and the client must receive the 503 signal.
func isTransientBrokerError(err error) bool {
	if errors.Is(err, ErrAssertionExpired) {
		return false
	}
	var brokerErr *BrokerExchangeError
	if errors.As(err, &brokerErr) {
		if brokerErr.StatusCode == 429 {
			return brokerErr.ErrorURI == ""
		}
		return brokerErr.StatusCode >= 500
	}
	return true // network errors — transient
}

// awaitResult waits for the singleflight result while respecting ctx cancellation.
// When both ctx.Done() and resChan fire simultaneously, the post-receive ctx.Err()
// check ensures cancellation wins deterministically.
func awaitResult(ctx context.Context, resChan <-chan singleflight.Result) (singleflight.Result, error) {
	select {
	case <-ctx.Done():
		return singleflight.Result{}, ctx.Err()
	case res := <-resChan:
		if err := ctx.Err(); err != nil {
			return singleflight.Result{}, err
		}
		return res, nil
	}
}

// Shutdown signals the background goroutine to stop and releases resources.
func (te *TokenExchanger) Shutdown() {
	close(te.stopCh)
}

// ClientAssertion returns the current valid assertion for approval API calls.
func (te *TokenExchanger) ClientAssertion() (string, error) {
	assertion := te.assertion.Load()
	if assertion == nil || assertion.value == "" || (!assertion.expiresAt.IsZero() && time.Now().After(assertion.expiresAt)) {
		return "", NewOperationError(NewErrorMetadata(OperationAssertionRefresh, KindAssertionExpired, DependencyLocal, 0, ""), ErrAssertionExpired)
	}
	return assertion.value, nil
}

func (te *TokenExchanger) doExchange(ctx context.Context, subjectToken, resourceURI string) (ExchangeResult, tokenLifetimes, error) {
	logger := loggerFromContext(ctx, te.logger)
	assertion, err := te.ClientAssertion()
	if err != nil {
		return ExchangeResult{}, tokenLifetimes{}, err
	}
	exchangeCtx, cancel := context.WithTimeout(ctx, te.cfg.OAuth2.ExchangeTimeout)
	defer cancel()
	form := url.Values{
		"grant_type":            {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":         {subjectToken},
		"subject_token_type":    {"urn:ietf:params:oauth:token-type:access_token"},
		"resource":              {resourceURI},
		"client_assertion":      {assertion},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"},
	}
	req, err := http.NewRequestWithContext(exchangeCtx, http.MethodPost, te.cfg.OAuth2.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(NewErrorMetadata(OperationExchange, KindConfiguration, DependencyLocal, 0, ""), err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := te.client.Do(req)
	if err != nil {
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(NewErrorMetadata(OperationExchange, KindUnavailable, DependencyBroker, 0, ""), err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		kind := KindInvalidResponse
		if resp.StatusCode != http.StatusOK {
			kind = responseErrorKind(resp.StatusCode)
		}
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(NewErrorMetadata(OperationExchange, kind, DependencyBroker, resp.StatusCode, ""), err)
	}
	if resp.StatusCode != http.StatusOK {
		var errBody brokerErrorBody
		_ = json.Unmarshal(body, &errBody)
		brokerErr := &BrokerExchangeError{StatusCode: resp.StatusCode, Code: errBody.Code, Description: errBody.Description, ErrorURI: errBody.ErrorURI, Scope: errBody.Scope,
			SubjectCategory: errBody.SubjectCategory}
		logOperationError(ctx, logger, slog.LevelWarn, "token exchange returned broker error", brokerErr.Metadata(), brokerErr.Diagnostic())
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(brokerErr.Metadata(), brokerErr)
	}
	var response tokenExchangeResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(NewErrorMetadata(OperationExchange, KindInvalidResponse, DependencyBroker, resp.StatusCode, ""), err)
	}
	if response.AccessToken == "" {
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(NewErrorMetadata(OperationExchange, KindInvalidResponse, DependencyBroker, resp.StatusCode, ""), errors.New("token exchange response missing access_token"))
	}
	if !validSubjectCategory(response.SubjectCategory) {
		return ExchangeResult{}, tokenLifetimes{}, NewOperationError(NewErrorMetadata(OperationExchange, KindInvalidResponse, DependencyBroker, resp.StatusCode, ""), errors.New("token exchange response has an invalid subject_category"))
	}
	return ExchangeResult{handle: &tokenResultHandle{}, Token: response.AccessToken, GrantedPermissionSets: cloneGrantedPermissionSets(response.GrantedPermissionSets),
		Principal: response.Principal, AgentID: response.AgentID, SubjectCategory: response.SubjectCategory}, te.computeTTL(response.ExpiresIn), nil
}

// minExpiryMargin is the smallest safety margin kept between serving a cached token and the
// expiry the broker reported for it.
const minExpiryMargin = 10 * time.Second

// tokenLifetimes is the cache window of an exchanged token.
// fresh is how long the token is served from cache without asking the broker again. lifetime
// is how long the token is known to stay valid and bounds the stale fallback window.
type tokenLifetimes struct {
	fresh    time.Duration
	lifetime time.Duration
}

// computeTTL uses default_ttl only for unknown expiry. Known lifetimes keep a fresh-cache
// margin, capped at half their lifetime for short-lived tokens. The outage fallback is
// separate and can serve past the reported expiry.
func (te *TokenExchanger) computeTTL(expiresIn *int) tokenLifetimes {
	if expiresIn == nil {
		ttl := min(te.cfg.Cache.DefaultTTL, te.cfg.Cache.MaxTTL)
		return tokenLifetimes{fresh: ttl, lifetime: ttl}
	}
	if *expiresIn <= 0 {
		return tokenLifetimes{}
	}
	lifetime := time.Duration(*expiresIn) * time.Second
	fresh := lifetime - max(minExpiryMargin, lifetime/10)
	fresh = max(fresh, lifetime/2)
	return tokenLifetimes{
		fresh:    min(fresh, te.cfg.Cache.MaxTTL),
		lifetime: min(lifetime, te.cfg.Cache.MaxTTL),
	}
}

// refreshClientAssertion obtains a new client assertion (id_token or access_token based on config)
// via the client_credentials grant using golang.org/x/oauth2/clientcredentials.
// Thread-safe: may be called from the background refresh goroutine.
func (te *TokenExchanger) refreshClientAssertion() (resultErr error) {
	ctx, span := otel.Tracer("extproc").Start(context.Background(), "extproc.client_assertion.refresh",
		trace.WithSpanKind(trace.SpanKindInternal))
	defer func() {
		metadata := NewErrorMetadata(OperationAssertionRefresh, KindNone, DependencyOAuthProvider, 0, "")
		diagnostic := SuccessDiagnostic(ExchangeUnknown)
		if resultErr != nil {
			// This operation owns its deadline; it has no canceling exchange caller.
			metadata = metadataFromError(context.Background(), resultErr)
			diagnostic = diagnosticFromError(context.Background(), resultErr)
			span.SetStatus(codes.Error, "client assertion refresh failed")
			span.SetAttributes(attribute.String("error.type", string(metadata.Kind())))
			logOperationError(ctx, te.logger, slog.LevelError, "client assertion refresh failed", metadata, diagnostic)
		}
		span.SetAttributes(
			attribute.String("token_exchange.operation", string(metadata.Operation())),
			attribute.String("token_exchange.dependency", string(metadata.Dependency())),
			attribute.Int("http.response.status_code", metadata.StatusCode()),
			attribute.String("token_exchange.oauth_error_code", metadata.OAuthCode()))
		attrs := diagnostic.metricAttributes()
		n := len(attrs)
		if diagnostic.Outcome() == OutcomeSuccess {
			n = 4
		}
		span.SetAttributes(attrs[:n]...)
		span.End()
	}()
	endpoint := te.cfg.OAuth2.ClientCredentialsEndpoint
	if endpoint == "" {
		endpoint = te.cfg.OAuth2.Issuer + "/oauth/token"
	}

	ctx, cancel := context.WithTimeout(ctx, te.cfg.OAuth2.ExchangeTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, te.client)

	conf := &clientcredentials.Config{
		ClientID:     te.cfg.OAuth2.ClientID,
		ClientSecret: te.cfg.OAuth2.ClientSecret,
		TokenURL:     endpoint,
		Scopes:       clientCredentialsScopes(te.cfg.OAuth2.ClientCredentialsScopes),
		AuthStyle:    oauth2.AuthStyleInParams,
	}

	token, err := conf.Token(ctx)
	if err != nil {
		return NewOperationError(assertionErrorMetadata(err), err)
	}

	var assertion string
	switch te.cfg.OAuth2.ClientAssertionType {
	case "id_token":
		idToken, ok := token.Extra("id_token").(string)
		if !ok || idToken == "" {
			return NewOperationError(NewErrorMetadata(OperationAssertionRefresh, KindInvalidResponse, DependencyOAuthProvider, http.StatusOK, ""), errors.New("client credentials response missing id_token"))
		}
		assertion = idToken
	case "access_token":
		if token.AccessToken == "" {
			return NewOperationError(NewErrorMetadata(OperationAssertionRefresh, KindInvalidResponse, DependencyOAuthProvider, http.StatusOK, ""), errors.New("client credentials response missing access_token"))
		}
		assertion = token.AccessToken
	default:
		return NewOperationError(NewErrorMetadata(OperationAssertionRefresh, KindConfiguration, DependencyLocal, 0, ""), errors.New("invalid client assertion type"))
	}

	te.assertion.Store(&assertionState{value: assertion, issuedAt: time.Now(), expiresAt: token.Expiry})

	logDiagnostic(ctx, te.logger, slog.LevelDebug, "client assertion refreshed", SuccessDiagnostic(ExchangeUnknown))
	return nil
}

// runEviction runs two independent background tasks until Shutdown() is called:
//   - Cache eviction: fires every DefaultTTL/2 (per spec, floor 1s) to sweep expired entries.
//   - Assertion refresh: fires every min(DefaultTTL/2, 30s) (floor 1s) to proactively renew
//     the client assertion before expiry, independent of the eviction cadence.
func (te *TokenExchanger) runEviction() {
	evictInterval := max(te.cfg.Cache.DefaultTTL/2, time.Second)
	assertionInterval := min(max(te.cfg.Cache.DefaultTTL/2, time.Second), 30*time.Second)

	evictTicker := time.NewTicker(evictInterval)
	assertionTicker := time.NewTicker(assertionInterval)
	defer evictTicker.Stop()
	defer assertionTicker.Stop()

	for {
		select {
		case <-evictTicker.C:
			te.evictExpired()
		case <-assertionTicker.C:
			te.maybeRefreshAssertion()
		case <-te.stopCh:
			return
		}
	}
}

// evictExpired removes expired entries from the cache.
// Entries that are expired but still within their stale window are kept until the
// stale window passes so serveStaleOrErr can continue serving them.
func (te *TokenExchanger) evictExpired() {
	te.cacheMu.Lock()
	defer te.cacheMu.Unlock()
	now := time.Now()
	for key, entry := range te.cache {
		if entry.isExpired() && (entry.staleUntil.IsZero() || entry.staleUntil.Before(now)) {
			delete(te.cache, key)
		}
	}
}

// maybeRefreshAssertion refreshes the client assertion proactively.
// It triggers when the remaining lifetime is less than the larger of:
//   - 20% of the total token lifetime (exp − iat), or
//   - 30 seconds (hard floor to ensure refresh before imminent expiry).
func (te *TokenExchanger) maybeRefreshAssertion() {
	s := te.assertion.Load()
	if s == nil || s.expiresAt.IsZero() {
		return
	}

	lifetime := s.expiresAt.Sub(s.issuedAt)
	if s.issuedAt.IsZero() || lifetime <= 0 {
		// Fall back to hard floor when lifetime is unknown.
		lifetime = 0
	}
	threshold := max(lifetime/5, 30*time.Second) // 20% of lifetime, floor 30s

	if remaining := time.Until(s.expiresAt); remaining < threshold {
		_ = te.refreshClientAssertion() // The refresh operation records bounded failure metadata.
	}
}

// clientCredentialsScopes returns the OAuth2 scopes for the client_credentials grant.
// When no scopes are configured, or when all configured entries are blank after trimming,
// it falls back to ["openid"] to obtain an id_token.
func clientCredentialsScopes(configured []string) []string {
	filtered := make([]string, 0, len(configured))
	for _, s := range configured {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			filtered = append(filtered, trimmed)
		}
	}
	if len(filtered) == 0 {
		return []string{"openid"}
	}
	return filtered
}
