package activity

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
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
	assert.Equal(t, "rendered:Alice@example.com", reader.queries[0].StoredPrincipal)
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
			require.NotErrorIs(t, err, ErrUnavailable)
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
		require.NotErrorIs(t, err, typed)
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

func limitOf(n int) *int { return &n }

// descendingRecords returns n eligible records, newest first, one microsecond apart.
func descendingRecords(n int) []ports.DomainEventOwnerRecord {
	records := make([]ports.DomainEventOwnerRecord, n)
	for i := range records {
		records[i] = storedRecord(visibleDefinition.Name(), testInstant.Add(-time.Duration(i)*time.Microsecond), map[string]any{})
	}
	return records
}

// pagingReader answers as the storage port does: records before the position, at most Limit.
func pagingReader(all []ports.DomainEventOwnerRecord) *readerDouble {
	return &readerDouble{list: func(query ports.DomainEventOwnerQuery) ([]ports.DomainEventOwnerRecord, error) {
		start := 0
		if query.Before != nil {
			start = len(all)
			for i, record := range all {
				if record.OccurredAt.Before(query.Before.OccurredAt) ||
					(record.OccurredAt.Equal(query.Before.OccurredAt) && string(record.ID[:]) < string(query.Before.ID[:])) {
					start = i
					break
				}
			}
		}
		end := min(start+query.Limit, len(all))
		return all[start:end], nil
	}}
}

func TestListLimit(t *testing.T) {
	for name, test := range map[string]struct {
		limit     *int
		wantLimit int
	}{
		"absent limit means 50": {wantLimit: 51},
		"smallest limit":        {limit: limitOf(1), wantLimit: 2},
		"limit of 50":           {limit: limitOf(50), wantLimit: 51},
		"largest limit":         {limit: limitOf(100), wantLimit: 101},
	} {
		t.Run(name, func(t *testing.T) {
			reader := &readerDouble{}
			service := newTestService(t, reader, &policyDouble{}, true)

			_, err := service.List(t.Context(), ListRequest{Principal: alice, Limit: test.limit})

			require.NoError(t, err)
			require.Len(t, reader.queries, 1)
			assert.Equal(t, test.wantLimit, reader.queries[0].Limit, "the port reads one record more than the limit")
		})
	}
}

func TestListRejectsALimitOutOfRange(t *testing.T) {
	for _, limit := range []int{0, -1, 101, 1000, math.MaxInt, math.MinInt} {
		for name, cursor := range map[string]string{"without cursor": "", "with a valid cursor": exampleCursor, "with an invalid cursor": "not-a-cursor"} {
			t.Run(fmt.Sprintf("%d %s", limit, name), func(t *testing.T) {
				reader, policy := &readerDouble{}, &policyDouble{}
				service := newTestService(t, reader, policy, true)

				page, err := service.List(t.Context(), ListRequest{Principal: alice, Limit: &limit, Cursor: cursor})

				require.ErrorIs(t, err, ErrInvalidLimit, "a limit out of range is rejected, not clamped")
				require.NotErrorIs(t, err, ErrInvalidCursor)
				assert.Equal(t, Page{}, page)
				assert.Empty(t, reader.queries)
			})
		}
	}
}

func TestListRejectsACursorThatDoesNotParse(t *testing.T) {
	for name, cursor := range map[string]string{
		"not a cursor":         "not-a-cursor",
		"padded cursor":        exampleCursor + "==",
		"cursor with a space":  " " + exampleCursor,
		"truncated cursor":     exampleCursor[:33],
		"unknown version":      rawCursor(2, testInstant.UnixMicro(), examplePosition.ID),
		"negative instant":     rawCursor(1, -1, examplePosition.ID),
		"non-canonical cursor": exampleCursor[:33] + "h",
		"standard base64":      "AQAGYaP8SMlAAaI2RK5IeyyNPk9aa3yN+/",
	} {
		t.Run(name, func(t *testing.T) {
			reader := &readerDouble{list: returning(storedRecord(visibleDefinition.Name(), testInstant, nil))}
			service := newTestService(t, reader, &policyDouble{}, true)

			page, err := service.List(t.Context(), ListRequest{Principal: alice, Cursor: cursor})

			require.ErrorIs(t, err, ErrInvalidCursor)
			assert.Equal(t, Page{}, page, "an invalid cursor never gives the first page")
			assert.Empty(t, reader.queries)
		})
	}

	t.Run("also when no event is eligible", func(t *testing.T) {
		reader := &readerDouble{}
		service, err := newService(reader, &policyDouble{}, testSupportedEvents(), nil, true)
		require.NoError(t, err)

		_, err = service.List(t.Context(), ListRequest{Principal: alice, Cursor: "not-a-cursor"})
		require.ErrorIs(t, err, ErrInvalidCursor)
		_, err = service.List(t.Context(), ListRequest{Principal: alice, Limit: limitOf(0)})
		require.ErrorIs(t, err, ErrInvalidLimit)
		page, err := service.List(t.Context(), ListRequest{Principal: alice, Limit: limitOf(7), Cursor: exampleCursor})
		require.NoError(t, err)
		assert.Equal(t, Page{Entries: []Entry{}}, page)
		assert.Empty(t, reader.queries)
	})
}

func TestListSendsThePositionOfTheCursor(t *testing.T) {
	reader := &readerDouble{}
	service := newTestService(t, reader, &policyDouble{}, true)

	_, err := service.List(t.Context(), ListRequest{Principal: alice, Limit: limitOf(7), Cursor: exampleCursor})

	require.NoError(t, err)
	require.Len(t, reader.queries, 1)
	query := reader.queries[0]
	require.NotNil(t, query.Before)
	assert.True(t, examplePosition.OccurredAt.Equal(query.Before.OccurredAt))
	assert.True(t, query.Before.OccurredAt.Truncate(time.Microsecond).Equal(query.Before.OccurredAt))
	assert.Equal(t, examplePosition.ID, query.Before.ID)
	assert.Equal(t, 8, query.Limit)
	assert.Equal(t, "rendered:Alice@example.com", query.StoredPrincipal, "the cursor holds no principal")
	assert.Equal(t, []string{secondDefinition.Name(), visibleDefinition.Name()}, query.Events, "the cursor holds no eligibility")
}

func TestListSetsNextCursorExactlyWhenAFurtherRecordExists(t *testing.T) {
	for name, test := range map[string]struct {
		stored      int
		limit       int
		wantEntries int
		wantCursor  bool
	}{
		"fewer records than the limit":    {stored: 2, limit: 3, wantEntries: 2},
		"as many records as the limit":    {stored: 3, limit: 3, wantEntries: 3},
		"one record more than the limit":  {stored: 4, limit: 3, wantEntries: 3, wantCursor: true},
		"many records more":               {stored: 40, limit: 3, wantEntries: 3, wantCursor: true},
		"no record":                       {stored: 0, limit: 3},
		"limit of one with two records":   {stored: 2, limit: 1, wantEntries: 1, wantCursor: true},
		"limit of one with one record":    {stored: 1, limit: 1, wantEntries: 1},
		"largest limit with 101 records":  {stored: 101, limit: 100, wantEntries: 100, wantCursor: true},
		"largest limit with 100 records":  {stored: 100, limit: 100, wantEntries: 100},
		"default limit with 51 records":   {stored: 51, wantEntries: 50, wantCursor: true},
		"default limit with 50 records":   {stored: 50, wantEntries: 50},
		"a port that ignores the limit":   {stored: 9, limit: 3, wantEntries: 3, wantCursor: true},
		"default limit and a longer list": {stored: 120, wantEntries: 50, wantCursor: true},
	} {
		t.Run(name, func(t *testing.T) {
			all := descendingRecords(test.stored)
			reader := pagingReader(all)
			if name == "a port that ignores the limit" {
				reader = &readerDouble{list: returning(all...)}
			}
			service := newTestService(t, reader, &policyDouble{}, true)
			request := ListRequest{Principal: alice}
			if test.limit != 0 {
				request.Limit = &test.limit
			}

			page, err := service.List(t.Context(), request)

			require.NoError(t, err)
			require.NotNil(t, page.Entries)
			require.Len(t, page.Entries, test.wantEntries, "never more than the limit")
			for i, entry := range page.Entries {
				assert.Equal(t, all[i].ID, entry.ID)
			}
			if !test.wantCursor {
				assert.Empty(t, page.NextCursor)
				return
			}
			last := all[test.wantEntries-1]
			assert.Equal(t, position{OccurredAt: last.OccurredAt, ID: last.ID}.encode(), page.NextCursor,
				"the cursor is the stored position of the last returned entry")
		})
	}
}

func TestListFollowsTheCursorToTheEnd(t *testing.T) {
	all := descendingRecords(7)
	all[3].OccurredAt, all[4].OccurredAt = all[2].OccurredAt, all[2].OccurredAt
	slices.SortFunc(all[2:5], func(a, b ports.DomainEventOwnerRecord) int { return strings.Compare(string(b.ID[:]), string(a.ID[:])) })
	reader := pagingReader(all)
	service := newTestService(t, reader, &policyDouble{}, true)

	var seen []id.DomainEventID
	cursor := ""
	for _, limit := range []int{3, 1, 2, 5} {
		page, err := service.List(t.Context(), ListRequest{Principal: alice, Limit: &limit, Cursor: cursor})
		require.NoError(t, err)
		require.LessOrEqual(t, len(page.Entries), limit)
		for _, entry := range page.Entries {
			seen = append(seen, entry.ID)
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}

	want := make([]id.DomainEventID, len(all))
	for i, record := range all {
		want[i] = record.ID
	}
	assert.Equal(t, want, seen, "each entry one time, newest first, with a limit that changes between pages")
	assert.Empty(t, cursor)
}

func TestListWithACursorPastTheOldestEntryIsEmpty(t *testing.T) {
	all := descendingRecords(3)
	oldest := all[len(all)-1]
	reader := pagingReader(all)
	service := newTestService(t, reader, &policyDouble{}, true)

	page, err := service.List(t.Context(), ListRequest{Principal: alice, Cursor: position{OccurredAt: oldest.OccurredAt, ID: oldest.ID}.encode()})

	require.NoError(t, err)
	require.NotNil(t, page.Entries)
	assert.Empty(t, page.Entries)
	assert.Empty(t, page.NextCursor)
	require.Len(t, reader.queries, 1)
}

func TestListChecksAvailabilityAndPrincipalBeforePagingInput(t *testing.T) {
	unavailable := newTestService(t, &readerDouble{}, &policyDouble{}, false)
	_, err := unavailable.List(t.Context(), ListRequest{Principal: alice, Limit: limitOf(0), Cursor: "not-a-cursor"})
	require.ErrorIs(t, err, ErrUnavailable)

	available := newTestService(t, &readerDouble{}, &policyDouble{}, true)
	_, err = available.List(t.Context(), ListRequest{Limit: limitOf(0), Cursor: "not-a-cursor"})
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrInvalidLimit)
	require.NotErrorIs(t, err, ErrInvalidCursor)
}
