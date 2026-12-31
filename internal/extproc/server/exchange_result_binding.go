package server

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/grantcontext"
)

// ExchangeResultBinding identifies the permit that first claims an exchange result, not exchange provenance.
type ExchangeResultBinding struct {
	// SubjectCategory, GrantID and GrantVersion bind an agent subject's result to its Grant
	// Revision; Principal is empty for an agent subject.
	SubjectCategory string
	Principal       string
	AgentID         string
	Scopes          []string
	GrantUpdatedAt  time.Time
	GrantID         string
	GrantVersion    int64
}

func (ExchangeResultBinding) String() string         { return "exchange result binding [redacted]" }
func (b ExchangeResultBinding) GoString() string     { return b.String() }
func (b ExchangeResultBinding) LogValue() slog.Value { return slog.StringValue(b.String()) }

// ErrExchangeResultBindingConflict means the exchange identity or final result binding is incompatible.
var ErrExchangeResultBindingConflict = errors.New("exchange result binding unavailable")

type tokenResultHandle struct {
	mu      sync.Mutex
	binding *ExchangeResultBinding
	id      string
}

var exchangeResultCount atomic.Uint64

// identifier returns a value that no other exchange result of this process has. It is empty if
// the result has no handle.
func (h *tokenResultHandle) identifier() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.id == "" {
		h.id = strconv.FormatUint(exchangeResultCount.Add(1), 10)
	}
	return h.id
}

func (b ExchangeResultBinding) normalized() ExchangeResultBinding {
	b.Scopes = slices.Clone(b.Scopes)
	slices.Sort(b.Scopes)
	b.Scopes = slices.Compact(b.Scopes)
	return b
}

func (h *tokenResultHandle) bindOnce(binding ExchangeResultBinding) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.binding == nil {
		copy := binding.normalized()
		h.binding = &copy
	}
	return sameSubjectCategory(h.binding.SubjectCategory, binding.SubjectCategory) && h.binding.Principal == binding.Principal &&
		h.binding.AgentID == binding.AgentID && slices.Equal(h.binding.Scopes, binding.Scopes) &&
		h.binding.GrantUpdatedAt.Equal(binding.GrantUpdatedAt) && h.binding.GrantID == binding.GrantID &&
		h.binding.GrantVersion == binding.GrantVersion
}

func (te *TokenExchanger) ExchangeBound(ctx context.Context, subjectToken, resourceURI string, observed *ExchangeResult, binding ExchangeResultBinding) (ExchangeResult, error) {
	if err := ctx.Err(); err != nil {
		return ExchangeResult{}, NewOperationError(NewErrorMetadata(OperationExchange, KindCallerCanceled, DependencyLocal, 0, ""), err)
	}
	if _, err := te.ClientAssertion(); err != nil {
		return ExchangeResult{}, err
	}
	binding = binding.normalized()
	var result ExchangeResult
	if observed == nil {
		var err error
		result, err = te.Exchange(ctx, subjectToken, resourceURI)
		if err != nil {
			return ExchangeResult{}, err
		}
	} else {
		result = *observed
	}
	if !result.matchesIdentity(binding) {
		return ExchangeResult{}, ErrExchangeResultBindingConflict
	}
	if result.handle.bindOnce(binding) {
		return result, nil
	}
	logger := loggerFromContext(ctx, te.logger).With(slog.String("grant_context_binding", "mismatch"))
	logDiagnostic(ctx, logger, slog.LevelDebug, "exchange result binding mismatch", SuccessDiagnostic(ExchangeUnknown))

	key := tokenCacheKey{subjectToken: subjectToken, resourceURI: resourceURI}
	te.cacheMu.Lock()
	var replacement *cachedToken
	if entry := te.cache[key]; entry != nil {
		if entry.handle == result.handle {
			delete(te.cache, key)
		} else if !entry.isExpired() && entry.reAuthErr == nil {
			replacement = entry
		}
	}
	te.cacheMu.Unlock()
	if replacement != nil && replacement.result().matchesIdentity(binding) && replacement.handle.bindOnce(binding) {
		return replacement.result(), nil
	}

	// Retry once without stale fallback or incompatible success-cache reuse. Cooldown survives.
	result, err := te.exchange(ctx, subjectToken, resourceURI, false)
	if err != nil {
		return ExchangeResult{}, err
	}
	if !result.matchesIdentity(binding) || !result.handle.bindOnce(binding) {
		return ExchangeResult{}, ErrExchangeResultBindingConflict
	}
	return result, nil
}

// matchesIdentity checks the exchange response against the permit before a result is claimed:
// agent and subject category always, and the principal, which is empty for an agent.
func (r ExchangeResult) matchesIdentity(binding ExchangeResultBinding) bool {
	return sameSubjectCategory(r.SubjectCategory, binding.SubjectCategory) && r.Principal == binding.Principal && r.AgentID == binding.AgentID
}

// sameSubjectCategory compares two broker-stated categories. A broker older than End-User API
// 3.1.0 states none and only ever answers for a human, so an absent category equals human during a
// rolling upgrade; an agent category always has to match exactly.
func sameSubjectCategory(a, b string) bool {
	if a == "" {
		a = grantcontext.SubjectCategoryHuman
	}
	if b == "" {
		b = grantcontext.SubjectCategoryHuman
	}
	return a == b
}

func (c *cachedToken) result() ExchangeResult {
	return ExchangeResult{handle: c.handle, Token: c.accessToken, GrantedPermissionSets: cloneGrantedPermissionSets(c.grantedPermissionSets),
		Principal: c.principal, AgentID: c.agentID, SubjectCategory: c.subjectCategory}
}
