//go:build integration

package postgres

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/agents"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

type grantConcurrencyFixture struct {
	adapter  *Adapter
	agent    *storage.Agent
	group    *storage.CapabilityGroup
	accounts []*model.ServiceAccount
	request  []storage.GrantedPermissionSetEntry
}

func newGrantConcurrencyFixture(t *testing.T) *grantConcurrencyFixture {
	t.Helper()
	adapter, cleanup := setupMigratedAdapter(t)
	t.Cleanup(cleanup)
	f := &grantConcurrencyFixture{adapter: adapter}
	f.accounts = []*model.ServiceAccount{newLinkTestAccount(t, adapter), newLinkTestAccount(t, adapter)}
	f.group = &storage.CapabilityGroup{Name: "concurrent grant", Description: "concurrent grant", Capabilities: []storage.Capability{{
		CanonicalID: "concurrent-read", Name: "read", Description: "read both services",
		ServiceScopes: []storage.CapabilityServiceScope{{ServiceID: f.accounts[0].ServiceID, Scopes: []string{"read"}}, {ServiceID: f.accounts[1].ServiceID, Scopes: []string{"read"}}},
	}}}
	ctx := context.Background()
	require.NoError(t, NewCapabilityRepository(adapter).Create(ctx, f.group))
	set := &storage.PermissionSet{ID: id.NewPermissionSetID(), CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(), Name: "concurrent grant", Description: "concurrent grant", Capabilities: []storage.CapabilityEntry{{CapabilityID: f.group.Capabilities[0].ID, RequirementType: storage.RequirementTypeMandatory}}}
	require.NoError(t, NewPermissionSetRepository(adapter).Create(ctx, set))
	f.agent = newLinkTestAgent(t, adapter, "concurrent grant")
	f.agent.PermissionSets = []storage.AgentPermissionSetEntry{{PermissionSetID: set.ID, RequirementType: storage.RequirementTypeOptional}}
	f.agent.ServiceAccountLinks = map[id.ServiceID]id.ServiceAccountID{}
	for _, account := range f.accounts {
		f.agent.ServiceAccountLinks[account.ServiceID] = account.ID
	}
	require.NoError(t, NewAgentRepository(adapter).Create(ctx, f.agent))
	f.request = []storage.GrantedPermissionSetEntry{{PermissionSetID: set.ID, GrantedCapabilityIDs: []id.CapabilityID{f.group.Capabilities[0].ID}}}
	return f
}

func (f *grantConcurrencyFixture) service(grants ports.AgentGrantRepository, ceilings ports.ServiceAccountCeilingReader) *consent.AgentGrantService {
	return consent.NewAgentGrantService(grants, NewAgentGrantAgentReader(NewAgentRepository(f.adapter)), slog.New(slog.DiscardHandler)).WithDefinitions(NewPermissionSetRepository(f.adapter), NewCapabilityRepository(f.adapter), ceilings, NewCapabilityModelLock(f.adapter))
}

type gatedGrantCeilings struct {
	ports.ServiceAccountCeilingReader
	entered chan struct{}
	resume  chan struct{}
	calls   int
	widths  []int
}

func (r *gatedGrantCeilings) GetCeilings(ctx context.Context, links map[id.ServiceID]id.ServiceAccountID) ([]model.ServiceAccount, error) {
	r.calls++
	r.widths = append(r.widths, len(links))
	if r.entered != nil && r.calls == 1 {
		close(r.entered)
		select {
		case <-r.resume:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.ServiceAccountCeilingReader.GetCeilings(ctx, links)
}

func awaitGrantSignal(t *testing.T, ctx context.Context, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func awaitGrantResult(t *testing.T, ctx context.Context, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		t.Fatal(ctx.Err())
		return ctx.Err()
	}
}

func waitGrantAdvisoryBlock(t *testing.T, adapter *Adapter, ctx context.Context, done <-chan error) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		require.NoError(t, adapter.db.GetContext(ctx, &blocked, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event = 'advisory')`))
		if blocked {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("operation completed without waiting for shared lock: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
	}
}

type gatedGrantDefinitionLock struct {
	ports.CapabilityModelWriteLock
	entered chan struct{}
	resume  chan struct{}
}

func (l gatedGrantDefinitionLock) WithLock(ctx context.Context, fn func(context.Context) error) error {
	return l.CapabilityModelWriteLock.WithLock(ctx, func(ctx context.Context) error {
		close(l.entered)
		select {
		case <-l.resume:
			return fn(ctx)
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// No explicit service requirements are used by these fixtures; fail on unexpected use.
type emptyGrantServiceRequirements struct{}

func (emptyGrantServiceRequirements) ValidateServiceRequirements(_ context.Context, requirements []storage.ServiceRequirement) error {
	if len(requirements) != 0 {
		return errors.New("unexpected service requirements in grant concurrency fixture")
	}
	return nil
}

func (emptyGrantServiceRequirements) ValidateServiceRequirement(context.Context, storage.ServiceRequirement) error {
	return nil
}

func (emptyGrantServiceRequirements) ResolveExistingServiceID(context.Context, string) (id.ServiceID, error) {
	return id.ServiceID{}, errors.New("not used")
}

func TestAgentGrantConcurrency_SharedDefinitionLock(t *testing.T) {
	for _, mutation := range []string{"agent declaration", "account link", "capability scopes"} {
		for _, grantFirst := range []bool{false, true} {
			name := "mutation first"
			if grantFirst {
				name = "grant first"
			}
			t.Run(mutation+"/"+name, func(t *testing.T) {
				f := newGrantConcurrencyFixture(t)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				ceilings := &gatedGrantCeilings{ServiceAccountCeilingReader: NewServiceAccountRepository(f.adapter)}
				service := f.service(NewAgentGrantRepository(f.adapter), ceilings)
				other := newLinkTestAgent(t, f.adapter, "replacement declaration")
				entered, resume := make(chan struct{}), make(chan struct{})
				release := sync.OnceFunc(func() { close(resume) })
				defer release()
				var mutationLock ports.CapabilityModelWriteLock = NewCapabilityModelLock(f.adapter)
				if !grantFirst {
					mutationLock = gatedGrantDefinitionLock{CapabilityModelWriteLock: mutationLock, entered: entered, resume: resume}
				}
				logger := slog.New(slog.DiscardHandler)
				agentService := agents.NewService(NewAgentRepository(f.adapter), emptyGrantServiceRequirements{}, logger, false, NewPermissionSetRepository(f.adapter)).WithCapabilities(NewCapabilityRepository(f.adapter)).WithServiceAccounts(NewServiceAccountRepository(f.adapter)).WithServiceAccountLinks(NewAgentRepository(f.adapter)).WithWriteLock(mutationLock)
				capabilityService := capability.NewService(NewCapabilityRepository(f.adapter), NewCapabilityRepository(f.adapter), NewUserGrantRepository(f.adapter), NewPostgresThirdpartyOAuth2ProviderRepository(f.adapter), logger).WithWriteLock(mutationLock)
				mutate := func(ctx context.Context) error {
					switch mutation {
					case "agent declaration":
						f.agent.PermissionSets = other.PermissionSets
						return agentService.Update(ctx, f.agent.ID, f.agent, agents.UpdateInput{})
					case "account link":
						f.agent.ServiceAccountLinks = nil
						return agentService.Update(ctx, f.agent.ID, f.agent, agents.UpdateInput{})
					default:
						f.group.Capabilities[0].ServiceScopes[0].Scopes = []string{"read", "write"}
						return capabilityService.Update(ctx, f.group)
					}
				}
				grantDone, mutationDone := make(chan error, 1), make(chan error, 1)
				replace := func() { _, _, err := service.Replace(ctx, f.agent.ID.String(), f.request, nil, nil); grantDone <- err }
				if grantFirst {
					ceilings.entered, ceilings.resume = entered, resume
					go replace()
					awaitGrantSignal(t, ctx, entered)
					go func() { mutationDone <- mutate(ctx) }()
					waitGrantAdvisoryBlock(t, f.adapter, ctx, mutationDone)
					// The grant is still inside validation, so the competing writer cannot have run.
					select {
					case err := <-mutationDone:
						t.Fatalf("mutation escaped shared lock: %v", err)
					default:
					}
					release()
					require.NoError(t, awaitGrantResult(t, ctx, grantDone))
					require.NoError(t, awaitGrantResult(t, ctx, mutationDone))
					saved, err := NewAgentGrantRepository(f.adapter).Get(ctx, f.agent.ID)
					require.NoError(t, err)
					assert.Equal(t, f.request, saved.GrantedPermissionSets, "later definition tightening must not veto or rewrite a saved grant")
				} else {
					go func() { mutationDone <- mutate(ctx) }()
					awaitGrantSignal(t, ctx, entered)
					go replace()
					waitGrantAdvisoryBlock(t, f.adapter, ctx, grantDone)
					release()
					require.NoError(t, awaitGrantResult(t, ctx, mutationDone))
					var validation *consent.AgentGrantValidationError
					require.ErrorAs(t, awaitGrantResult(t, ctx, grantDone), &validation)
					switch mutation {
					case "agent declaration":
						assert.Equal(t, consent.AgentGrantUndeclaredPermissionSet, validation.Reason)
					case "account link":
						assert.Equal(t, consent.AgentGrantMissingAccountLink, validation.Reason)
					default:
						assert.Equal(t, consent.AgentGrantCeilingExceeded, validation.Reason)
					}
					_, err := NewAgentGrantRepository(f.adapter).Get(ctx, f.agent.ID)
					require.ErrorIs(t, err, ports.ErrNotFound)
				}
			})
		}
	}
}

type gatedGrantSave struct {
	ports.AgentGrantRepository
	entered   chan struct{}
	resume    chan struct{}
	calls     int
	conflicts int
}

func (r *gatedGrantSave) Save(ctx context.Context, grant *storage.UserGrant, expected *storage.GrantRevision) (bool, error) {
	r.calls++
	if r.calls == 1 {
		close(r.entered)
		select {
		case <-r.resume:
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	created, err := r.AgentGrantRepository.Save(ctx, grant, expected)
	if err != nil {
		r.conflicts++
	}
	return created, err
}

func TestAgentGrantConcurrency_DeleteRecreateFreshRetry(t *testing.T) {
	for _, scenario := range []string{"fresh retry", "tightened ceiling", "explicit precondition"} {
		t.Run(scenario, func(t *testing.T) {
			f := newGrantConcurrencyFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			repo := NewAgentGrantRepository(f.adapter)
			initial, created, err := f.service(repo, NewServiceAccountRepository(f.adapter)).Replace(ctx, f.agent.ID.String(), f.request, nil, nil)
			require.NoError(t, err)
			require.True(t, created)
			entered, resume := make(chan struct{}), make(chan struct{})
			gated := &gatedGrantSave{AgentGrantRepository: repo, entered: entered, resume: resume}
			ceilings := &gatedGrantCeilings{ServiceAccountCeilingReader: NewServiceAccountRepository(f.adapter)}
			service := f.service(gated, ceilings)
			expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
			var expected *storage.GrantRevision
			if scenario == "explicit precondition" {
				expected = &storage.GrantRevision{GrantID: initial.Grant.ID, Version: initial.Grant.Version}
			}
			done := make(chan error, 1)
			go func() {
				_, _, err := service.Replace(ctx, f.agent.ID.String(), f.request, &expiry, expected)
				done <- err
			}()
			awaitGrantSignal(t, ctx, entered)
			deleted, err := repo.Delete(ctx, f.agent.ID, nil)
			require.NoError(t, err, "delete must remain unlocked while Replace holds the shared definition lock")
			replacement := deleted.Copy()
			_, err = repo.Save(ctx, replacement, nil)
			require.NoError(t, err)
			require.NotEqual(t, deleted.ID, replacement.ID)
			require.EqualValues(t, 1, replacement.Version)
			if scenario == "tightened ceiling" {
				account := f.accounts[0]
				account.Scopes = []string{"denied"}
				require.NoError(t, NewServiceAccountRepository(f.adapter).Update(ctx, account, nil))
			}
			close(resume)
			err = awaitGrantResult(t, ctx, done)
			stored, readErr := repo.Get(ctx, f.agent.ID)
			require.NoError(t, readErr)
			assert.Equal(t, replacement.ID, stored.ID)
			assert.Equal(t, 1, gated.conflicts, "the real repository must reject the old incarnation before any retry")
			switch scenario {
			case "fresh retry":
				require.NoError(t, err)
				assert.Equal(t, 2, gated.calls)
				assert.Equal(t, 2, ceilings.calls)
				assert.EqualValues(t, 2, stored.Version)
				assert.Equal(t, &expiry, stored.ValidUntil)
			case "tightened ceiling":
				var validation *consent.AgentGrantValidationError
				require.ErrorAs(t, err, &validation)
				assert.Equal(t, consent.AgentGrantCeilingExceeded, validation.Reason)
				assert.Equal(t, 2, ceilings.calls, "retry must repeat ceiling validation, not just retry Save")
				assert.Equal(t, replacement, stored)
			default:
				require.ErrorIs(t, err, ports.ErrAgentGrantVersionMismatch)
				assert.Equal(t, 1, ceilings.calls)
				assert.Equal(t, replacement, stored)
			}
		})
	}
}

func TestAgentGrantConcurrency_ComposedCeilingSnapshot(t *testing.T) {
	for _, coherent := range []bool{false, true} {
		name := "impossible passing pair"
		if coherent {
			name = "coherent snapshot then tightening"
		}
		t.Run(name, func(t *testing.T) {
			f := newGrantConcurrencyFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if !coherent {
				_, err := f.adapter.db.ExecContext(ctx, `UPDATE service_accounts SET scopes = '["denied"]'::jsonb WHERE id = $1`, f.accounts[1].ID)
				require.NoError(t, err)
			}
			_, err := f.adapter.db.ExecContext(ctx, `ALTER TABLE service_accounts RENAME TO ceiling_accounts;
 CREATE FUNCTION gate_grant_ceiling(value jsonb) RETURNS jsonb LANGUAGE plpgsql VOLATILE AS $$
 BEGIN
 PERFORM pg_advisory_lock(746063);
 PERFORM pg_advisory_unlock(746063);
 RETURN value;
 END; $$;
 CREATE VIEW service_accounts AS SELECT id, service_id, kind, gate_grant_ceiling(scopes) AS scopes FROM ceiling_accounts ORDER BY id`)
			require.NoError(t, err)
			blocker, err := f.adapter.db.Connx(ctx)
			require.NoError(t, err)
			defer func() { require.NoError(t, blocker.Close()) }()
			_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_lock(746063)`)
			require.NoError(t, err)
			defer func() {
				_, unlockErr := blocker.ExecContext(context.Background(), `SELECT pg_advisory_unlock(746063)`)
				require.NoError(t, unlockErr)
			}()
			var blockerPID int
			require.NoError(t, blocker.GetContext(ctx, &blockerPID, `SELECT pg_backend_pid()`))
			ceilings := &gatedGrantCeilings{ServiceAccountCeilingReader: NewServiceAccountRepository(f.adapter)}
			service := f.service(NewAgentGrantRepository(f.adapter), ceilings)
			done := make(chan error, 1)
			go func() {
				_, _, err := service.Replace(ctx, f.agent.ID.String(), f.request, nil, nil)
				done <- err
			}()
			waitAccountLinkBlock(t, f.adapter, ctx, blockerPID, done)
			// Swap atomically: independent passing reads would describe a pair that never existed.
			_, err = f.adapter.db.ExecContext(ctx, `UPDATE ceiling_accounts SET scopes = CASE WHEN id = $1 THEN '["denied"]'::jsonb ELSE '["read"]'::jsonb END WHERE id IN ($1, $2)`, f.accounts[0].ID, f.accounts[1].ID)
			require.NoError(t, err, "ceiling tightening must not wait for the grant's capability-model lock")
			_, err = blocker.ExecContext(ctx, `SELECT pg_advisory_unlock(746063)`)
			require.NoError(t, err)
			err = awaitGrantResult(t, ctx, done)
			saved, readErr := NewAgentGrantRepository(f.adapter).Get(ctx, f.agent.ID)
			if coherent {
				require.NoError(t, err, "a coherent validation point permits later tightening before Save")
				require.NoError(t, readErr)
				assert.Equal(t, f.request, saved.GrantedPermissionSets)
				// The next write must revalidate even identical selections.
				_, _, err = service.Replace(ctx, f.agent.ID.String(), f.request, nil, nil)
			} else {
				require.ErrorIs(t, readErr, ports.ErrNotFound)
			}
			var validation *consent.AgentGrantValidationError
			require.ErrorAs(t, err, &validation)
			assert.Equal(t, consent.AgentGrantCeilingExceeded, validation.Reason)
			if coherent {
				assert.Contains(t, validation.Message, f.accounts[0].ServiceID.String())
				assert.Equal(t, []int{2, 2}, ceilings.widths)
				after, err := NewAgentGrantRepository(f.adapter).Get(ctx, f.agent.ID)
				require.NoError(t, err)
				assert.Equal(t, saved, after, "failed revalidation must leave the advisory grant unchanged")
			} else {
				assert.Contains(t, validation.Message, f.accounts[1].ServiceID.String(), "the refusal must use the original statement snapshot")
				assert.Equal(t, []int{2}, ceilings.widths, "all linked ceilings must be validated in one call")
			}
		})
	}
}
