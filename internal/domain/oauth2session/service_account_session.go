package oauth2session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	domainencryption "github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/encryption"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// Exchange-time conditions of a service-account token. The token exchange maps the first four
// to agent-subject denials and the others to server errors.
var (
	// ErrServiceAccountGone means the linked account no longer exists for the service.
	ErrServiceAccountGone = errors.New("linked service account is gone")
	// ErrServiceAccountCeilingExceeded means the effective scopes are not within the full account's ceiling.
	ErrServiceAccountCeilingExceeded = errors.New("effective scopes exceed the service account ceiling")
	// ErrServiceAccountKindUnsupported means no ceiling grammar or token source exists for the account's kind.
	ErrServiceAccountKindUnsupported = errors.New("service account kind is unsupported")
	// ErrServiceAccountNotReady means the account's status is not ready, such as an expired stored JWT.
	ErrServiceAccountNotReady = errors.New("service account is not ready")
	// ErrServiceAccountDecryption means the account's credential could not be decrypted or decoded.
	ErrServiceAccountDecryption = errors.New("service account credential cannot be decrypted")
	// ErrServiceAccountUnavailable means the account could not be read.
	ErrServiceAccountUnavailable = errors.New("service account cannot be read")
)

// ServiceAccountReader reads one service account with its encrypted credential.
type ServiceAccountReader interface {
	Get(ctx context.Context, serviceID id.ServiceID, accountID id.ServiceAccountID) (*model.ServiceAccount, error)
}

// ServiceAccountTokenRequest names what the agent-subject decision authorized: the agent, the
// service, the linked account and the effective scopes.
type ServiceAccountTokenRequest struct {
	AgentID         id.AgentID
	ServiceID       id.ServiceID
	AccountID       id.ServiceAccountID
	EffectiveScopes []string
}

// ServiceAccountTokenResult is the token handed out for an agent-subject exchange.
type ServiceAccountTokenResult struct {
	Token ServiceAccountToken
	// SessionID is zero for a token without a stated lifetime, which is not stored.
	SessionID   id.SessionID
	AccountKind model.ServiceAccountKind
	// Narrowing is the account's narrowing. It tells a token the provider issued from a stored JWT.
	Narrowing model.Narrowing
	// ExcessScopes are the scopes the token carries beyond the effective scopes, sorted.
	ExcessScopes []string
}

// ServiceAccountSessionService obtains and caches the tokens of linked service accounts in
// agent-kind sessions (Service Account Sessions). It never reads or writes human state. A session
// is a cache: the agent-subject decision runs before every call, and this service re-checks the
// ceiling and the status on the full account before it considers a session.
type ServiceAccountSessionService struct {
	sessions  ports.ServiceAccountSessionRepository
	accounts  ServiceAccountReader
	links     ports.AgentServiceAccountLinkLoader
	encryptor ports.EncryptionPort
	sources   map[model.ServiceAccountKind]TokenSource
	outcomes  ports.ServiceAccountLastTokenRequestRepository
	now       func() time.Time
	logger    *slog.Logger
	flights   singleflight.Group
}

// NewServiceAccountSessionService creates the service.
func NewServiceAccountSessionService(
	sessions ports.ServiceAccountSessionRepository,
	accounts ServiceAccountReader,
	links ports.AgentServiceAccountLinkLoader,
	encryptor ports.EncryptionPort,
	sources map[model.ServiceAccountKind]TokenSource,
	outcomes ports.ServiceAccountLastTokenRequestRepository,
	now func() time.Time,
	logger *slog.Logger,
) (*ServiceAccountSessionService, error) {
	switch {
	case sessions == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: sessions must not be nil")
	case accounts == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: accounts must not be nil")
	case links == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: links must not be nil")
	case encryptor == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: encryptor must not be nil")
	case outcomes == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: outcomes must not be nil")
	case now == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: now must not be nil")
	case logger == nil:
		return nil, errors.New("oauth2session.NewServiceAccountSessionService: logger must not be nil")
	}
	return &ServiceAccountSessionService{
		sessions:  sessions,
		accounts:  accounts,
		links:     links,
		encryptor: encryptor,
		sources:   sources,
		outcomes:  outcomes,
		now:       now,
		logger:    logger,
	}, nil
}

// ServiceAccountToken returns a token of the linked account for an authorized agent-subject
// exchange. It reads the full account while the agent links it and its version stays unchanged,
// repeats the ceiling check on it and refuses an account that is not ready before any session is
// read. It then reuses the session or obtains a
// token from the source of the account's kind and replaces the session in place. Concurrent
// requests share one source call only when they checked the same account, version and scopes.
func (s *ServiceAccountSessionService) ServiceAccountToken(ctx context.Context, req ServiceAccountTokenRequest) (_ *ServiceAccountTokenResult, err error) {
	ctx, span := otel.Tracer("oauth2session").Start(ctx, "oauth2session.service_account_token", trace.WithSpanKind(trace.SpanKindInternal))
	defer func() {
		if err != nil && !isServiceAccountDenial(err) && (ctx.Err() == nil || !errors.Is(err, ctx.Err())) {
			span.SetAttributes(attribute.String("error.type", serviceAccountErrorType(err)))
			span.SetStatus(codes.Error, "service-account token failed")
		}
		span.End()
	}()

	account, err := s.readLinkedAccount(ctx, req)
	if err != nil {
		return nil, err
	}
	missing, err := account.CeilingContains(req.EffectiveScopes)
	if err != nil {
		return nil, ErrServiceAccountKindUnsupported
	}
	if len(missing) > 0 {
		return nil, ErrServiceAccountCeilingExceeded
	}
	if status, _ := account.StatusAt(s.now()); status != model.ServiceAccountStatusReady {
		return nil, ErrServiceAccountNotReady
	}
	source, ok := s.sources[account.Kind]
	if !ok || source == nil {
		return nil, ErrServiceAccountKindUnsupported
	}

	scopes := sortedUnique(req.EffectiveScopes)
	origin := trace.SpanContextFromContext(ctx)
	flight := s.flights.DoChan(serviceAccountFlightKey(req, account), func() (any, error) {
		return s.acquire(context.WithoutCancel(ctx), origin, req, account, source, scopes)
	})
	var outcome singleflight.Result
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case outcome = <-flight:
	}
	if outcome.Err != nil {
		return nil, outcome.Err
	}
	shared, ok := outcome.Val.(*ServiceAccountTokenResult)
	if !ok {
		return nil, errors.New("service-account token flight returned no result")
	}
	if s.expired(shared.Token.ExpiresAt) {
		return nil, ExpiredServiceAccountToken(shared.Narrowing)
	}
	result := *shared
	result.Token.Scopes = slices.Clone(shared.Token.Scopes)
	result.ExcessScopes = slices.Clone(shared.ExcessScopes)
	return &result, nil
}

// acquire runs the shared acquisition of one flight. It outlives a caller that stops waiting, so
// it has its own root span, linked to the request span that started it.
func (s *ServiceAccountSessionService) acquire(ctx context.Context, origin trace.SpanContext, req ServiceAccountTokenRequest, account *model.ServiceAccount,
	source TokenSource, scopes []string) (_ *ServiceAccountTokenResult, err error) {
	options := []trace.SpanStartOption{trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindInternal)}
	if origin.IsValid() {
		options = append(options, trace.WithLinks(trace.Link{SpanContext: origin}))
	}
	ctx, span := otel.Tracer("oauth2session").Start(ctx, "oauth2session.service_account_acquire", options...)
	defer func() {
		if err != nil && !isServiceAccountDenial(err) {
			span.SetAttributes(attribute.String("error.type", serviceAccountErrorType(err)))
			span.SetStatus(codes.Error, "service-account acquisition failed")
		}
		span.End()
	}()
	result, obtained, err := s.obtain(ctx, req, account, source, scopes)
	s.recordTokenRequest(ctx, account, obtained, err)
	return result, err
}

// recordOutcomeTimeout bounds the diagnostic write, because the obtained token waits for it.
const recordOutcomeTimeout = time.Second

// recordTokenRequest records the outcome of a token request for diagnosis. It never changes the
// result of the acquisition. A reused session, a stored JWT and a broker storage failure are no
// outcome of a token request.
func (s *ServiceAccountSessionService) recordTokenRequest(ctx context.Context, account *model.ServiceAccount, obtained bool, outcome error) {
	if account.Narrowing() == model.NarrowingNone {
		return
	}
	at := s.now().UTC()
	ctx, cancel := context.WithTimeout(ctx, recordOutcomeTimeout)
	defer cancel()
	var err error
	if class, failed := tokenRequestFailureClass(outcome); failed {
		err = s.outcomes.RecordTokenFailure(ctx, account.ServiceID, account.ID, account.Version, at, class)
	} else if outcome == nil && obtained {
		err = s.outcomes.RecordTokenSuccess(ctx, account.ServiceID, account.ID, account.Version, at)
	}
	if err == nil {
		return
	}
	kind := storage.ErrorKindUnknown
	var storageErr *storage.StorageError
	if errors.As(err, &storageErr) {
		kind = storageErr.Kind
	}
	s.logger.WarnContext(ctx, "service-account last token request not recorded",
		slog.String("event", "session.service_account.last_token_request_not_recorded"),
		slog.String("service_id", account.ServiceID.String()),
		slog.String("service_account_id", account.ID.String()),
		slog.String("error_kind", string(kind)),
	)
}

// tokenRequestFailureClass maps the error of an acquisition to the class shown on the status
// resource. It reports false when the error is not a failed token request.
func tokenRequestFailureClass(err error) (model.TokenRequestFailureClass, bool) {
	if errors.Is(err, ErrServiceAccountDecryption) {
		return model.TokenRequestCredentialUnreadable, true
	}
	var operationErr *OperationError
	if !errors.As(err, &operationErr) || operationErr.Metadata().Operation() != OperationServiceAccountToken {
		return "", false
	}
	if operationErr.Metadata().Dependency() == DependencySigning {
		return model.TokenRequestSigningFailed, true
	}
	switch operationErr.Metadata().Detail() {
	case DetailProviderUnavailable:
		return model.TokenRequestProviderUnavailable, true
	case DetailProviderClientRejected:
		return model.TokenRequestProviderClientRejected, true
	case DetailProviderRejected:
		return model.TokenRequestProviderRejected, true
	case DetailProviderResponseInvalid:
		return model.TokenRequestProviderResponseInvalid, true
	case DetailConfiguration:
		return model.TokenRequestConfiguration, true
	default:
		return "", false
	}
}

// obtain reuses the session or obtains a token under the session lock. It reports whether the
// source returned the token.
func (s *ServiceAccountSessionService) obtain(ctx context.Context, req ServiceAccountTokenRequest, account *model.ServiceAccount,
	source TokenSource, scopes []string) (*ServiceAccountTokenResult, bool, error) {
	reuse := sessionReuseRule(account.Narrowing())
	current, err := s.sessions.FindByAgentAndService(ctx, req.AgentID, req.ServiceID)
	if err != nil && !errors.Is(err, ports.ErrNotFound) {
		return nil, false, NewOperationError(NewErrorMetadata(OperationSessionLookup, DetailRepositoryUnavailable), err)
	}
	if err == nil && current.Reusable(account.ID, account.Version, scopes, reuse, s.now()) {
		result, err := s.fromSession(ctx, current, account, scopes)
		return result, false, err
	}

	var obtained *ServiceAccountToken
	cached, replaced := false, false
	stored, err := s.sessions.WithLockedServiceAccountSession(ctx, req.AgentID, req.ServiceID,
		func(ctx context.Context, locked *storage.UserSession) (*storage.UserSession, error) {
			if locked != nil && locked.Reusable(account.ID, account.Version, scopes, reuse, s.now()) {
				return nil, nil
			}
			if newerAccountVersion(locked, account) {
				// A request that read the account later already cached its newer version.
				return nil, fmt.Errorf("%w: a newer version of the account is cached", ErrServiceAccountUnavailable)
			}
			// An acquisition that read the account before a relink never caches it in the slot
			// that the successor account now uses.
			if err := s.requireLinked(ctx, req); err != nil {
				return nil, err
			}
			token, err := source.Token(ctx, account, scopes)
			if err != nil {
				return nil, err
			}
			if s.expired(token.ExpiresAt) {
				return nil, ExpiredServiceAccountToken(account.Narrowing())
			}
			token.Scopes = boundedScopes(token.Scopes, account.Scopes)
			obtained = token
			if token.ExpiresAt == nil && !reuse.WithoutExpiry {
				return nil, nil
			}
			session, err := s.newSession(ctx, req, account, scopes, token)
			if err != nil {
				return nil, err
			}
			cached, replaced = true, locked != nil
			return session, nil
		})
	if err != nil {
		var operationErr *OperationError
		if errors.As(err, &operationErr) || isServiceAccountDenial(err) || errors.Is(err, ErrServiceAccountDecryption) ||
			errors.Is(err, ErrServiceAccountUnavailable) {
			return nil, false, err
		}
		return nil, false, NewOperationError(NewErrorMetadata(OperationSessionLookup, DetailPersistenceFailed), err)
	}
	if obtained == nil {
		result, err := s.fromSession(ctx, stored, account, scopes)
		return result, false, err
	}
	result := &ServiceAccountTokenResult{
		Token:        *obtained,
		AccountKind:  account.Kind,
		Narrowing:    account.Narrowing(),
		ExcessScopes: excessScopes(obtained.Scopes, scopes),
	}
	record := []slog.Attr{
		slog.String("event", "session.service_account.obtained"),
		slog.String("subject_category", string(id.SubjectCategoryAgent)),
		slog.String("agent_id", req.AgentID.String()),
		slog.String("service_id", req.ServiceID.String()),
		slog.String("service_account_id", account.ID.String()),
		slog.String("service_account_kind", string(account.Kind)),
		slog.Bool("replaced", replaced),
		slog.String("triggered_by", "on_demand"),
	}
	if cached {
		result.SessionID = stored.ID
		record = append(record, slog.String("session_id", stored.ID.String()))
	}
	s.logger.LogAttrs(ctx, slog.LevelInfo, "service-account session obtained", record...)
	return result, true, nil
}

// ExpiredServiceAccountToken returns the error for a token that expired before release. An expired
// stored JWT makes its account not ready; a token that the provider issued only ran out on the way,
// and a retry obtains a new one.
func ExpiredServiceAccountToken(narrowing model.Narrowing) error {
	if narrowing == model.NarrowingNone {
		return ErrServiceAccountNotReady
	}
	return NewOperationError(NewErrorMetadata(OperationServiceAccountToken, DetailRefreshedTokenExpired), ErrRefreshedTokenExpired)
}

// providerTokenMargin is the remaining lifetime a cached provider token must exceed, so that a
// token handed out stays valid long enough to be used.
const providerTokenMargin = 60 * time.Second

// sessionReuseRule serves a stored JWT until its stated expiry, and without limit when it states
// none. A token that the provider issued is renewed before it expires, and one without a stated
// lifetime is never reused.
func sessionReuseRule(narrowing model.Narrowing) storage.SessionReuseRule {
	if narrowing == model.NarrowingNone {
		return storage.SessionReuseRule{WithoutExpiry: true}
	}
	return storage.SessionReuseRule{Margin: providerTokenMargin}
}

// newerAccountVersion reports whether the cached session came from a later version of the same
// account than the one this request read, so replacing it would cache a superseded credential.
func newerAccountVersion(locked *storage.UserSession, account *model.ServiceAccount) bool {
	return locked != nil && locked.ServiceAccountID != nil && *locked.ServiceAccountID == account.ID &&
		locked.ServiceAccountVersion != nil && *locked.ServiceAccountVersion > account.Version
}

// readLinkedAccount reads the full account, re-reads the agent's link, and reads the account's
// version once more. An unchanged version means the credential read first was current the whole
// time, including while the link was checked, so it is never one that the agent was not linked to
// or that was rotated meanwhile. A rotation in between restarts the reads once; an account that
// keeps changing fails closed.
func (s *ServiceAccountSessionService) readLinkedAccount(ctx context.Context, req ServiceAccountTokenRequest) (*model.ServiceAccount, error) {
	for range 2 {
		account, err := s.getAccount(ctx, req)
		if err != nil {
			return nil, err
		}
		if err := s.requireLinked(ctx, req); err != nil {
			return nil, err
		}
		current, err := s.getAccount(ctx, req)
		if err != nil {
			return nil, err
		}
		if current.Version == account.Version {
			return account, nil
		}
	}
	return nil, fmt.Errorf("%w: the account changed while it was read", ErrServiceAccountUnavailable)
}

func (s *ServiceAccountSessionService) getAccount(ctx context.Context, req ServiceAccountTokenRequest) (*model.ServiceAccount, error) {
	account, err := s.accounts.Get(ctx, req.ServiceID, req.AccountID)
	if errors.Is(err, ports.ErrNotFound) {
		return nil, ErrServiceAccountGone
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrServiceAccountUnavailable, err)
	}
	return account, nil
}

// requireLinked re-reads the agent's link after the full account was read, so the credential is
// handed out only while the agent still links the account that the decision checked.
func (s *ServiceAccountSessionService) requireLinked(ctx context.Context, req ServiceAccountTokenRequest) error {
	agent := &storage.Agent{ID: req.AgentID}
	if err := s.links.LoadServiceAccountLinks(ctx, []*storage.Agent{agent}); err != nil {
		return fmt.Errorf("%w: %w", ErrServiceAccountUnavailable, err)
	}
	if !agent.LinksAccount(req.ServiceID, req.AccountID) {
		return ErrServiceAccountGone
	}
	return nil
}

// expired reports whether a token of known expiry has expired; a token of unknown expiry has not.
func (s *ServiceAccountSessionService) expired(expiresAt *time.Time) bool {
	return expiresAt != nil && !s.now().Before(*expiresAt)
}

// newSession encrypts the token under the service's context and builds the agent-kind session.
func (s *ServiceAccountSessionService) newSession(ctx context.Context, req ServiceAccountTokenRequest, account *model.ServiceAccount,
	scopes []string, token *ServiceAccountToken) (*storage.UserSession, error) {
	plaintext, err := token.AccessToken.GetPlaintext()
	if err != nil || plaintext == "" {
		return nil, NewOperationError(NewErrorMetadata(OperationSessionLookup, DetailEncryptionFailed), errors.New("token source returned no token"))
	}
	ciphertext, err := s.encryptor.Encrypt(ctx, []byte(plaintext), domainencryption.NewServiceBranchKeySubject(req.ServiceID).EncryptionContext())
	if err != nil {
		return nil, NewOperationError(NewErrorMetadata(OperationSessionLookup, DetailEncryptionFailed), err)
	}
	now := s.now().UTC()
	accountID, version := account.ID, account.Version
	return &storage.UserSession{
		ID:                    id.NewSessionID(),
		PrincipalKind:         id.PrincipalKindAgent,
		Principal:             id.NewPrincipal(req.AgentID.String()),
		ServiceID:             req.ServiceID,
		EncryptedAccessToken:  ciphertext,
		TokenType:             token.TokenType,
		AccessTokenExpiresAt:  token.ExpiresAt,
		Scope:                 sortedUnique(token.Scopes),
		EncryptionContext:     storage.EncryptionContext{ServiceID: req.ServiceID},
		InitiatedAt:           now,
		CreatedAt:             now,
		UpdatedAt:             now,
		ServiceAccountID:      &accountID,
		ServiceAccountVersion: &version,
		RequestedScopes:       slices.Clone(scopes),
	}, nil
}

// fromSession decrypts a reusable session's token.
func (s *ServiceAccountSessionService) fromSession(ctx context.Context, session *storage.UserSession, account *model.ServiceAccount, scopes []string) (*ServiceAccountTokenResult, error) {
	plaintext, err := s.encryptor.Decrypt(ctx, session.EncryptedAccessToken, domainencryption.NewServiceBranchKeySubject(session.ServiceID).EncryptionContext())
	if err != nil {
		return nil, NewOperationError(NewErrorMetadata(OperationSessionLookup, DetailDecryptionFailed), err)
	}
	return &ServiceAccountTokenResult{
		Token: ServiceAccountToken{
			AccessToken: model.NewPlaintextSecret(string(plaintext)),
			TokenType:   session.TokenType,
			ExpiresAt:   session.AccessTokenExpiresAt,
			Scopes:      slices.Clone(session.Scope),
		},
		SessionID:    session.ID,
		AccountKind:  account.Kind,
		Narrowing:    account.Narrowing(),
		ExcessScopes: excessScopes(session.Scope, scopes),
	}, nil
}

// serviceAccountFlightKey starts with the principal kind, so agent flights never share a key with
// human ones, and holds the account, its version and the effective scopes that the request
// checked, so a request never receives a token its own checks did not cover.
func serviceAccountFlightKey(req ServiceAccountTokenRequest, account *model.ServiceAccount) string {
	return strings.Join([]string{string(id.PrincipalKindAgent), req.AgentID.String(), req.ServiceID.String(), account.ID.String(),
		strconv.FormatInt(account.Version, 10), encodedScopes(req.EffectiveScopes)}, "|")
}

// encodedScopes encodes the sorted, de-duplicated scopes as a JSON array, so no two distinct
// scope sets share an encoding.
func encodedScopes(scopes []string) string {
	encoded, err := json.Marshal(sortedUnique(scopes))
	if err != nil {
		panic(fmt.Sprintf("oauth2session: encoding a string slice cannot fail: %v", err))
	}
	return string(encoded)
}

// serviceAccountErrorType names an infrastructure failure of a service-account token for the
// span's error.type; refusals are outcomes and set no error.
func serviceAccountErrorType(err error) string {
	var operationErr *OperationError
	switch {
	case errors.Is(err, ErrServiceAccountUnavailable):
		return "account_repository_unavailable"
	case errors.Is(err, ErrServiceAccountDecryption):
		return "account_decryption_failed"
	case errors.As(err, &operationErr):
		return string(operationErr.Metadata().Detail())
	default:
		return "internal_unclassified"
	}
}

func isServiceAccountDenial(err error) bool {
	return errors.Is(err, ErrServiceAccountGone) || errors.Is(err, ErrServiceAccountCeilingExceeded) ||
		errors.Is(err, ErrServiceAccountKindUnsupported) || errors.Is(err, ErrServiceAccountNotReady)
}

func sortedUnique(scopes []string) []string {
	sorted := slices.Clone(scopes)
	slices.Sort(sorted)
	sorted = slices.Compact(sorted)
	if sorted == nil {
		return []string{}
	}
	return sorted
}

// scopeOutsideCeiling stands for every carried scope that the ceiling does not list. It holds
// spaces, so it is never a scope value.
const scopeOutsideCeiling = "(outside ceiling)"

// boundedScopes returns the carried scopes that the ceiling lists, and one scopeOutsideCeiling for
// all others. Those are untrusted text of the provider, which is neither stored nor logged.
func boundedScopes(carried, ceiling []string) []string {
	bounded := make([]string, 0, len(carried))
	for _, scope := range carried {
		if !slices.Contains(ceiling, scope) {
			scope = scopeOutsideCeiling
		}
		bounded = append(bounded, scope)
	}
	return sortedUnique(bounded)
}

// excessScopes returns the scopes carried beyond the effective scopes, sorted.
func excessScopes(carried, effective []string) []string {
	var excess []string
	for _, scope := range sortedUnique(carried) {
		if !slices.Contains(effective, scope) {
			excess = append(excess, scope)
		}
	}
	return excess
}
