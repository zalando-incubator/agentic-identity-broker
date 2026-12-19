package oauth2session_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type sweepSessionStore struct {
	mu       sync.Mutex
	sessions []*storage.UserSession
	deletes  int
	listErr  error
	// replaceBeforeDelete simulates an exchange that replaced the session after it was listed.
	replaceBeforeDelete map[id.SessionID]bool
}

func (s *sweepSessionStore) ListServiceAccountSessions(_ context.Context, after id.SessionID, limit int) ([]*storage.UserSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listErr != nil {
		return nil, s.listErr
	}
	sorted := slices.Clone(s.sessions)
	slices.SortFunc(sorted, func(a, b *storage.UserSession) int { return strings.Compare(a.ID.String(), b.ID.String()) })
	var page []*storage.UserSession
	for _, session := range sorted {
		if strings.Compare(session.ID.String(), after.String()) > 0 && len(page) < limit {
			copied := *session
			copied.EncryptedAccessToken = nil
			page = append(page, &copied)
		}
	}
	return page, nil
}

func (s *sweepSessionStore) DeleteUnchanged(_ context.Context, sessionID id.SessionID, updatedAt time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deletes++
	for i, session := range s.sessions {
		if session.ID != sessionID {
			continue
		}
		if s.replaceBeforeDelete[sessionID] || !session.UpdatedAt.Equal(updatedAt) {
			return false, nil
		}
		s.sessions = append(s.sessions[:i], s.sessions[i+1:]...)
		return true, nil
	}
	return false, nil
}

func (s *sweepSessionStore) remaining() []id.SessionID {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []id.SessionID
	for _, session := range s.sessions {
		ids = append(ids, session.ID)
	}
	return ids
}

type sweepGrantReader struct {
	grants map[id.AgentID]*storage.UserGrant
	err    error
}

func (r sweepGrantReader) Get(_ context.Context, agentID id.AgentID) (*storage.UserGrant, error) {
	if r.err != nil {
		return nil, r.err
	}
	grant, ok := r.grants[agentID]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return grant, nil
}

type sweepLinkLoader struct {
	links map[id.AgentID]map[id.ServiceID]id.ServiceAccountID
	err   error
}

func (l sweepLinkLoader) LoadServiceAccountLinks(_ context.Context, agents []*storage.Agent) error {
	if l.err != nil {
		return l.err
	}
	for _, agent := range agents {
		agent.ServiceAccountLinks = l.links[agent.ID]
	}
	return nil
}

type serviceAccountSweepCase struct {
	store   *sweepSessionStore
	grants  sweepGrantReader
	links   sweepLinkLoader
	now     time.Time
	service id.ServiceID
	account id.ServiceAccountID
}

func newServiceAccountSweepCase() *serviceAccountSweepCase {
	return &serviceAccountSweepCase{
		store:   &sweepSessionStore{replaceBeforeDelete: map[id.SessionID]bool{}},
		grants:  sweepGrantReader{grants: map[id.AgentID]*storage.UserGrant{}},
		links:   sweepLinkLoader{links: map[id.AgentID]map[id.ServiceID]id.ServiceAccountID{}},
		now:     time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC),
		service: id.NewServiceID(),
		account: id.NewServiceAccountID(),
	}
}

// agent adds an agent with a service-account session; grant and link state are set by the caller.
func (c *serviceAccountSweepCase) agent(grant bool, validUntil *time.Time, linked id.ServiceAccountID) (id.AgentID, id.SessionID) {
	agentID := id.NewAgentID()
	if grant {
		c.grants.grants[agentID] = &storage.UserGrant{ID: id.NewGrantID(), Version: 1, PrincipalKind: id.PrincipalKindAgent,
			Principal: id.NewPrincipal(agentID.String()), AgentID: agentID, ValidUntil: validUntil}
	}
	if !linked.IsZero() {
		c.links.links[agentID] = map[id.ServiceID]id.ServiceAccountID{c.service: linked}
	}
	account, version := c.account, int64(1)
	session := &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindAgent, Principal: id.NewPrincipal(agentID.String()),
		ServiceID: c.service, ServiceAccountID: &account, ServiceAccountVersion: &version, UpdatedAt: c.now.Add(-time.Minute)}
	c.store.sessions = append(c.store.sessions, session)
	return agentID, session.ID
}

func (c *serviceAccountSweepCase) sweeper(f *sweepFixture) *oauth2session.SessionSweepService {
	return f.sweeper().WithServiceAccountSessions(c.store, c.grants, c.links, func() time.Time { return c.now })
}

func TestSessionSweepRemovesServiceAccountSessionsWithoutGrantOrLink(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	previous := otel.GetMeterProvider()
	otel.SetMeterProvider(meterProvider)
	t.Cleanup(func() { otel.SetMeterProvider(previous); _ = meterProvider.Shutdown(context.Background()) })

	f := newSweepFixture(t)
	c := newServiceAccountSweepCase()
	expired := c.now
	future := c.now.Add(time.Hour)
	missingAgent, missing := c.agent(false, nil, c.account)
	_, expiredGrant := c.agent(true, &expired, c.account)
	_, unlinked := c.agent(true, nil, id.ServiceAccountID{})
	_, relinked := c.agent(true, &future, id.NewServiceAccountID())
	_, kept := c.agent(true, &future, c.account)

	result, err := c.sweeper(f).Sweep(context.Background(), oauth2session.SweepRequest{PageSize: 2})
	require.NoError(t, err)
	assert.Equal(t, 4, result.ServiceAccountSessionsRemoved)
	assert.Zero(t, result.TotalEvaluated, "service-account sessions are never refresh candidates")
	assert.Equal(t, []id.SessionID{kept}, c.store.remaining())
	assert.Equal(t, int64(4), sweepMetrics(t, reader)["oauth2session.sweep.service_account_sessions_removed"])

	reasons := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(f.logs.String()), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		if record["event"] != "session.service_account.removed" {
			continue
		}
		assert.Equal(t, "service-account session removed", record["msg"])
		assert.Equal(t, "sweep", record["triggered_by"])
		assert.Equal(t, c.service.String(), record["service_id"])
		assert.Equal(t, c.account.String(), record["service_account_id"])
		assert.Equal(t, "agent", record["subject_category"])
		assert.NotContains(t, record, "principal")
		reasons[record["session_id"].(string)] = record["reason"].(string)
		if record["session_id"] == missing.String() {
			assert.Equal(t, missingAgent.String(), record["agent_id"])
		}
	}
	assert.Equal(t, map[string]string{missing.String(): "grant_missing", expiredGrant.String(): "grant_expired",
		unlinked.String(): "link_changed", relinked.String(): "link_changed"}, reasons)
}

func TestSessionSweepKeepsServiceAccountSessionsOfAStaleGrant(t *testing.T) {
	f := newSweepFixture(t)
	c := newServiceAccountSweepCase()
	agentID, kept := c.agent(true, nil, c.account)
	// A stale grant still exists; the next exchange refuses it, and the sweep removes nothing.
	c.grants.grants[agentID].GrantedPermissionSets = []storage.GrantedPermissionSetEntry{{PermissionSetID: id.NewPermissionSetID()}}
	result, err := c.sweeper(f).Sweep(context.Background(), oauth2session.SweepRequest{})
	require.NoError(t, err)
	assert.Zero(t, result.ServiceAccountSessionsRemoved)
	assert.Equal(t, []id.SessionID{kept}, c.store.remaining())
}

func TestSessionSweepDryRunCountsServiceAccountSessionsWithoutRemoving(t *testing.T) {
	f := newSweepFixture(t)
	c := newServiceAccountSweepCase()
	_, gone := c.agent(false, nil, c.account)
	result, err := c.sweeper(f).Sweep(context.Background(), oauth2session.SweepRequest{DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, 1, result.ServiceAccountSessionsRemoved)
	assert.Zero(t, c.store.deletes)
	assert.Equal(t, []id.SessionID{gone}, c.store.remaining())
	assert.NotContains(t, f.logs.String(), "session.service_account.removed", "a dry run writes no removal record")
}

func TestSessionSweepDoesNotCountADeleteLostToAReplacement(t *testing.T) {
	f := newSweepFixture(t)
	c := newServiceAccountSweepCase()
	_, replaced := c.agent(false, nil, c.account)
	c.store.replaceBeforeDelete[replaced] = true
	result, err := c.sweeper(f).Sweep(context.Background(), oauth2session.SweepRequest{})
	require.NoError(t, err)
	assert.Zero(t, result.ServiceAccountSessionsRemoved)
	assert.Equal(t, 1, c.store.deletes)
	assert.NotContains(t, f.logs.String(), "session.service_account.removed")
}

// restoredGrantReader reports the grant missing on its first read and present afterwards, as when
// an administrator restores the grant while the sweep pages.
type restoredGrantReader struct {
	grant *storage.UserGrant
	reads atomic.Int32
}

func (r *restoredGrantReader) Get(context.Context, id.AgentID) (*storage.UserGrant, error) {
	if r.reads.Add(1) == 1 {
		return nil, ports.ErrNotFound
	}
	return r.grant, nil
}

func TestSessionSweepRereadsGrantAndLinkForEveryPage(t *testing.T) {
	f := newSweepFixture(t)
	c := newServiceAccountSweepCase()
	agentID, firstSession := c.agent(true, nil, c.account)
	otherService := id.NewServiceID()
	c.links.links[agentID][otherService] = c.account
	account, version := c.account, int64(1)
	second := &storage.UserSession{ID: id.NewSessionID(), PrincipalKind: id.PrincipalKindAgent, Principal: id.NewPrincipal(agentID.String()),
		ServiceID: otherService, ServiceAccountID: &account, ServiceAccountVersion: &version, UpdatedAt: c.now}
	c.store.sessions = append(c.store.sessions, second)
	first, later := firstSession, second.ID
	if strings.Compare(later.String(), first.String()) < 0 {
		first, later = later, first
	}
	grants := &restoredGrantReader{grant: c.grants.grants[agentID]}

	result, err := f.sweeper().WithServiceAccountSessions(c.store, grants, c.links, func() time.Time { return c.now }).
		Sweep(context.Background(), oauth2session.SweepRequest{PageSize: 1})
	require.NoError(t, err)
	assert.Equal(t, 1, result.ServiceAccountSessionsRemoved, "only the session judged before the grant was restored is removed")
	assert.Equal(t, []id.SessionID{later}, c.store.remaining())
	assert.Equal(t, int32(2), grants.reads.Load(), "the later page reads the grant again")
	assert.NotEqual(t, first, later)
}

func TestSessionSweepServiceAccountPassFailsClosedOnReadFailures(t *testing.T) {
	failure := errors.New("connection refused")
	for name, breakStep := range map[string]func(*serviceAccountSweepCase){
		"session listing": func(c *serviceAccountSweepCase) { c.store.listErr = failure },
		"agent grant":     func(c *serviceAccountSweepCase) { c.grants.err = failure },
		"account links":   func(c *serviceAccountSweepCase) { c.links.err = failure },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSweepFixture(t)
			c := newServiceAccountSweepCase()
			_, kept := c.agent(true, nil, c.account)
			breakStep(c)
			_, err := c.sweeper(f).Sweep(context.Background(), oauth2session.SweepRequest{})
			var operationErr *oauth2session.OperationError
			require.ErrorAs(t, err, &operationErr)
			assert.Equal(t, oauth2session.DetailRepositoryUnavailable, operationErr.Metadata().Detail())
			assert.Equal(t, []id.SessionID{kept}, c.store.remaining(), "a read failure removes nothing")
		})
	}
}

func TestSessionSweepWithoutServiceAccountWiringKeepsTheHumanPass(t *testing.T) {
	f := newSweepFixture(t)
	result, err := f.sweeper().Sweep(context.Background(), oauth2session.SweepRequest{})
	require.NoError(t, err)
	assert.Zero(t, result.ServiceAccountSessionsRemoved)
}
