package activity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// The emitting package owns this definition. This package must not import it, so the test binary
// declares it for the tests of NewService.
var grantRevokedDefinition = domainevent.MustDefine("consent.grant.revoked", domainevent.OwnerVisible())

var (
	visibleDefinition     = domainevent.MustDefine("test.activity.visible", domainevent.OwnerVisible())
	secondDefinition      = domainevent.MustDefine("test.activity.second", domainevent.OwnerVisible())
	hiddenDefinition      = domainevent.MustDefine("test.activity.hidden")
	unsupportedDefinition = domainevent.MustDefine("test.activity.unsupported", domainevent.OwnerVisible())
)

const undefinedEvent = "test.activity.undefined"

type readerDouble struct {
	queries []ports.DomainEventOwnerQuery
	list    func(ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error)
}

func (r *readerDouble) ListByPrincipal(_ context.Context, query ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) {
	r.queries = append(r.queries, query)
	if r.list == nil {
		return nil, nil
	}
	return r.list(query)
}

func returning(records ...ports.DomainEventOwnerRecord) func(ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) {
	return func(ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) { return records, nil }
}

type policyDouble struct {
	notOwnerMatchable bool
	rendered          []id.Principal
}

func (p *policyDouble) Render(principal id.Principal) string {
	p.rendered = append(p.rendered, principal)
	return "rendered:" + principal.String()
}

func (p *policyDouble) OwnerMatchable() bool { return !p.notOwnerMatchable }

// markingProjection shows which projection built the attributes of an entry.
func markingProjection(mark string) projection {
	return func(stored map[string]any) map[string]any {
		return map[string]any{"projected_by": mark, "stored_keys": len(stored)}
	}
}

func testSupportedEvents() map[string]projection {
	return map[string]projection{
		visibleDefinition.Name(): markingProjection("visible"),
		secondDefinition.Name():  markingProjection("second"),
		hiddenDefinition.Name():  markingProjection("hidden"),
		undefinedEvent:           markingProjection("undefined"),
	}
}

func testDefinitions() []domainevent.Definition {
	return []domainevent.Definition{visibleDefinition, secondDefinition, hiddenDefinition, unsupportedDefinition}
}

func newTestService(t *testing.T, reader *readerDouble, policy *policyDouble, enabled bool) *Service {
	t.Helper()
	service, err := newService(reader, policy, testSupportedEvents(), testDefinitions(), enabled)
	require.NoError(t, err)
	return service
}

func storedRecord(event string, occurredAt time.Time, attributes map[string]any) ports.DomainEventOwnerRecord {
	return ports.DomainEventOwnerRecord{ID: id.NewDomainEventID(), Event: event, OccurredAt: occurredAt, Attributes: attributes}
}

var (
	alice        = id.NewPrincipal("Alice@example.com")
	testInstant  = time.Date(2026, time.December, 2, 10, 20, 0, 456000000, time.UTC)
	errTestStore = errors.New("storage failed")
)

func TestNewServiceRequiresItsPorts(t *testing.T) {
	service, err := NewService(nil, &policyDouble{}, nil, true)
	require.Error(t, err)
	assert.Nil(t, service)

	service, err = NewService(&readerDouble{}, nil, nil, true)
	require.Error(t, err)
	assert.Nil(t, service)
}

func TestNewServiceServesGrantRevocations(t *testing.T) {
	stored := storedRecord("consent.grant.revoked", testInstant, storedGrantRevoked(t))
	reader := &readerDouble{list: returning(stored)}
	service, err := NewService(reader, &policyDouble{}, []domainevent.Definition{grantRevokedDefinition, visibleDefinition}, true)
	require.NoError(t, err)
	require.True(t, service.Available())

	page, err := service.List(t.Context(), ListRequest{Principal: alice})

	require.NoError(t, err)
	require.Len(t, reader.queries, 1)
	assert.Equal(t, []string{"consent.grant.revoked"}, reader.queries[0].Events)
	require.Len(t, page.Entries, 1)
	assert.Equal(t, Entry{ID: stored.ID, Event: "consent.grant.revoked", OccurredAt: testInstant, Attributes: projectedGrantRevoked()}, page.Entries[0])
}

func TestNewServiceWithoutTheDefinitionHasNoEligibleEvent(t *testing.T) {
	for name, definitions := range map[string][]domainevent.Definition{
		"no definition":           nil,
		"other definitions only":  {visibleDefinition, hiddenDefinition, unsupportedDefinition},
		"empty list of the build": {},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &readerDouble{list: returning(storedRecord("consent.grant.revoked", testInstant, nil))}
			service, err := NewService(reader, &policyDouble{}, definitions, true)
			require.NoError(t, err)
			require.True(t, service.Available(), "availability does not depend on eligibility")

			page, err := service.List(t.Context(), ListRequest{Principal: alice})

			require.NoError(t, err)
			require.NotNil(t, page.Entries)
			assert.Empty(t, page.Entries)
			assert.Empty(t, page.NextCursor)
			assert.Empty(t, reader.queries, "no eligible identifier means no storage call")
		})
	}
}

func TestListSendsTheRenderedPrincipalAndEligibleEvents(t *testing.T) {
	reader, policy := &readerDouble{}, &policyDouble{}
	service := newTestService(t, reader, policy, true)

	page, err := service.List(t.Context(), ListRequest{Principal: alice})

	require.NoError(t, err)
	require.NotNil(t, page.Entries)
	assert.Empty(t, page.Entries)
	assert.Empty(t, page.NextCursor)
	assert.Equal(t, []id.Principal{alice}, policy.rendered, "the principal is rendered one time for each request")
	require.Len(t, reader.queries, 1, "one storage call for each request")
	assert.Equal(t, "rendered:Alice@example.com", reader.queries[0].Principal)
	assert.Equal(t, []string{secondDefinition.Name(), visibleDefinition.Name()}, reader.queries[0].Events,
		"a supported identifier is eligible only with an owner-visible definition")
	assert.Nil(t, reader.queries[0].Before)
}

func TestEligibilityNeedsSupportDefinitionAndOwnerVisibility(t *testing.T) {
	for name, test := range map[string]struct {
		supported   map[string]projection
		definitions []domainevent.Definition
		want        []string
	}{
		"supported, defined, owner-visible": {
			supported:   map[string]projection{visibleDefinition.Name(): markingProjection("visible")},
			definitions: []domainevent.Definition{visibleDefinition},
			want:        []string{visibleDefinition.Name()},
		},
		"supported without a definition": {
			supported:   map[string]projection{undefinedEvent: markingProjection("undefined")},
			definitions: []domainevent.Definition{visibleDefinition, hiddenDefinition},
		},
		"definition that is not owner-visible": {
			supported:   map[string]projection{hiddenDefinition.Name(): markingProjection("hidden")},
			definitions: []domainevent.Definition{hiddenDefinition},
		},
		"owner-visible definition that is not supported": {
			supported:   map[string]projection{},
			definitions: []domainevent.Definition{unsupportedDefinition, visibleDefinition},
		},
		"supported identifier without a projection": {
			supported:   map[string]projection{visibleDefinition.Name(): nil},
			definitions: []domainevent.Definition{visibleDefinition},
		},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &readerDouble{}
			service, err := newService(reader, &policyDouble{}, test.supported, test.definitions, true)
			require.NoError(t, err)

			_, err = service.List(t.Context(), ListRequest{Principal: alice})

			require.NoError(t, err)
			if test.want == nil {
				assert.Empty(t, reader.queries)
				return
			}
			require.Len(t, reader.queries, 1)
			assert.Equal(t, test.want, reader.queries[0].Events)
		})
	}
}

func TestEligibilityIsFixedAtConstruction(t *testing.T) {
	supported := testSupportedEvents()
	definitions := testDefinitions()
	reader := &readerDouble{}
	service, err := newService(reader, &policyDouble{}, supported, definitions, true)
	require.NoError(t, err)

	delete(supported, visibleDefinition.Name())
	definitions[1] = hiddenDefinition
	_, err = service.List(t.Context(), ListRequest{Principal: alice})
	require.NoError(t, err)
	require.Len(t, reader.queries, 1)
	reader.queries[0].Events[0] = "changed"
	_, err = service.List(t.Context(), ListRequest{Principal: alice})
	require.NoError(t, err)

	require.Len(t, reader.queries, 2)
	assert.Equal(t, []string{secondDefinition.Name(), visibleDefinition.Name()}, reader.queries[1].Events)
}

func TestListProjectsEachRecord(t *testing.T) {
	newest := storedRecord(visibleDefinition.Name(), testInstant.Add(time.Hour), map[string]any{"a": 1, "b": 2})
	middle := storedRecord(secondDefinition.Name(), testInstant, map[string]any{"a": 1})
	oldest := storedRecord(visibleDefinition.Name(), testInstant, map[string]any{})
	reader := &readerDouble{list: returning(newest, middle, oldest)}
	service := newTestService(t, reader, &policyDouble{}, true)

	page, err := service.List(t.Context(), ListRequest{Principal: alice})

	require.NoError(t, err)
	assert.Equal(t, []Entry{
		{ID: newest.ID, Event: visibleDefinition.Name(), OccurredAt: newest.OccurredAt, Attributes: map[string]any{"projected_by": "visible", "stored_keys": 2}},
		{ID: middle.ID, Event: secondDefinition.Name(), OccurredAt: middle.OccurredAt, Attributes: map[string]any{"projected_by": "second", "stored_keys": 1}},
		{ID: oldest.ID, Event: visibleDefinition.Name(), OccurredAt: oldest.OccurredAt, Attributes: map[string]any{"projected_by": "visible", "stored_keys": 0}},
	}, page.Entries, "storage order is kept, and each event uses its own projection")
	assert.Empty(t, page.NextCursor)
}

func TestListNeverReturnsNilAttributes(t *testing.T) {
	supported := map[string]projection{visibleDefinition.Name(): func(map[string]any) map[string]any { return nil }}
	reader := &readerDouble{list: returning(storedRecord(visibleDefinition.Name(), testInstant, nil))}
	service, err := newService(reader, &policyDouble{}, supported, testDefinitions(), true)
	require.NoError(t, err)

	page, err := service.List(t.Context(), ListRequest{Principal: alice})

	require.NoError(t, err)
	require.Len(t, page.Entries, 1)
	require.NotNil(t, page.Entries[0].Attributes)
	assert.Empty(t, page.Entries[0].Attributes)
}

func TestListRejectsARecordThatIsNotEligible(t *testing.T) {
	for _, event := range []string{hiddenDefinition.Name(), undefinedEvent, unsupportedDefinition.Name(), "consent.grant.revoked", ""} {
		t.Run(event, func(t *testing.T) {
			reader := &readerDouble{list: returning(
				storedRecord(visibleDefinition.Name(), testInstant, nil),
				storedRecord(event, testInstant, map[string]any{"agent_id": testAgentID}),
			)}
			service := newTestService(t, reader, &policyDouble{}, true)

			page, err := service.List(t.Context(), ListRequest{Principal: alice})

			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrUnavailable)
			assert.Equal(t, Page{}, page, "no partial page")
		})
	}
}

func TestListRequiresAPrincipal(t *testing.T) {
	reader, policy := &readerDouble{}, &policyDouble{}
	service := newTestService(t, reader, policy, true)

	page, err := service.List(t.Context(), ListRequest{})

	require.Error(t, err)
	for _, typed := range []error{ErrUnavailable, ErrInvalidLimit, ErrInvalidCursor} {
		assert.NotErrorIs(t, err, typed)
	}
	assert.Equal(t, Page{}, page)
	assert.Empty(t, reader.queries)
	assert.Empty(t, policy.rendered)
}

func TestListReturnsAStorageErrorUnchanged(t *testing.T) {
	reader := &readerDouble{list: func(ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) {
		return []ports.DomainEventOwnerRecord{storedRecord(visibleDefinition.Name(), testInstant, nil)}, errTestStore
	}}
	service := newTestService(t, reader, &policyDouble{}, true)

	page, err := service.List(t.Context(), ListRequest{Principal: alice})

	assert.Same(t, errTestStore, err)
	assert.Equal(t, Page{}, page, "no partial page")
}

func TestListPassesTheRequestContext(t *testing.T) {
	type key struct{}
	var seen any
	reader := &contextReader{see: func(ctx context.Context) { seen = ctx.Value(key{}) }}
	service, err := newService(reader, &policyDouble{}, testSupportedEvents(), testDefinitions(), true)
	require.NoError(t, err)

	_, err = service.List(context.WithValue(t.Context(), key{}, "request"), ListRequest{Principal: alice})

	require.NoError(t, err)
	assert.Equal(t, "request", seen)
}

type contextReader struct{ see func(context.Context) }

func (r *contextReader) ListByPrincipal(ctx context.Context, _ ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) {
	r.see(ctx)
	return nil, nil
}

func TestUnavailableBeforeAnyRead(t *testing.T) {
	for name, test := range map[string]struct {
		notOwnerMatchable bool
		enabled           bool
	}{
		"policy that is not owner-matchable":     {notOwnerMatchable: true, enabled: true},
		"disabled ledger":                        {enabled: false},
		"disabled ledger and unmatchable policy": {notOwnerMatchable: true},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &readerDouble{list: returning(storedRecord(visibleDefinition.Name(), testInstant, nil))}
			policy := &policyDouble{notOwnerMatchable: test.notOwnerMatchable}
			service := newTestService(t, reader, policy, test.enabled)

			assert.False(t, service.Available())
			for requestName, request := range map[string]ListRequest{
				"valid request":     {Principal: alice},
				"without principal": {},
			} {
				page, err := service.List(t.Context(), request)
				require.ErrorIs(t, err, ErrUnavailable, requestName)
				assert.Equal(t, Page{}, page, requestName)
			}
			assert.Empty(t, reader.queries, "no read while activity is unavailable")
			assert.Empty(t, policy.rendered, "no principal is rendered while activity is unavailable")
		})
	}

	available := newTestService(t, &readerDouble{}, &policyDouble{}, true)
	assert.True(t, available.Available())
}
