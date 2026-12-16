// Package activity serves a user the domain events that the user owns.
package activity

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/domainevent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

const (
	defaultLimit = 50
	maxLimit     = 100
)

var (
	ErrUnavailable   = errors.New("activity is not available")
	ErrInvalidLimit  = errors.New("limit is out of range")
	ErrInvalidCursor = errors.New("cursor is not valid")
)

// Entry is the owner-facing view of one domain event occurrence.
type Entry struct {
	ID         id.DomainEventID
	Event      string
	OccurredAt time.Time
	Attributes map[string]any
}

// Page is one bounded part of a user's activity, newest first.
type Page struct {
	Entries    []Entry
	NextCursor string
}

// ListRequest selects one page. The principal comes from the authenticated request only.
type ListRequest struct {
	Principal id.Principal
	Limit     *int
	Cursor    string
}

type Service struct {
	reader      ports.DomainEventOwnerReader
	policy      ports.PrincipalPolicy
	projections map[string]projection
	eligible    []string
	available   bool
}

// NewService fixes the eligible events for the life of the process. enabled states whether the
// ledger stores events.
func NewService(
	reader ports.DomainEventOwnerReader,
	policy ports.PrincipalPolicy,
	definitions []domainevent.Definition,
	enabled bool,
) (*Service, error) {
	return newService(reader, policy, supportedEvents, definitions, enabled)
}

func newService(
	reader ports.DomainEventOwnerReader,
	policy ports.PrincipalPolicy,
	supported map[string]projection,
	definitions []domainevent.Definition,
	enabled bool,
) (*Service, error) {
	if reader == nil {
		return nil, errors.New("domain event owner reader is required")
	}
	if policy == nil {
		return nil, errors.New("principal policy is required")
	}
	service := &Service{
		reader:      reader,
		policy:      policy,
		projections: make(map[string]projection),
		// A stored principal identifies its owner only under an owner-matchable policy.
		available: enabled && policy.OwnerMatchable(),
	}
	for _, definition := range definitions {
		project := supported[definition.Name()]
		if project == nil || !definition.OwnerVisible() {
			continue
		}
		service.projections[definition.Name()] = project
	}
	for event := range service.projections {
		service.eligible = append(service.eligible, event)
	}
	slices.Sort(service.eligible)
	return service, nil
}

// Available reports whether this deployment offers activity.
func (s *Service) Available() bool {
	return s.available
}

// List returns one page of the entries of the principal of the request, newest first.
func (s *Service) List(ctx context.Context, request ListRequest) (Page, error) {
	if !s.available {
		return Page{}, ErrUnavailable
	}
	if request.Principal.IsZero() {
		return Page{}, errors.New("principal is required")
	}
	limit := defaultLimit
	if request.Limit != nil {
		limit = *request.Limit
	}
	if limit < 1 || limit > maxLimit {
		return Page{}, ErrInvalidLimit
	}
	var before *ports.DomainEventPosition
	if request.Cursor != "" {
		parsed, ok := parseCursor(request.Cursor)
		if !ok {
			return Page{}, ErrInvalidCursor
		}
		before = &ports.DomainEventPosition{OccurredAt: parsed.OccurredAt, ID: parsed.ID}
	}
	if len(s.eligible) == 0 {
		return Page{Entries: []Entry{}}, nil
	}
	// One record more than the limit shows whether a further page exists.
	records, err := s.reader.ListByPrincipal(ctx, ports.DomainEventOwnerQuery{
		StoredPrincipal: s.policy.Render(request.Principal),
		Events:          slices.Clone(s.eligible),
		Before:          before,
		Limit:           limit + 1,
	})
	if err != nil {
		return Page{}, err
	}
	further := len(records) > limit
	if further {
		records = records[:limit]
	}
	page := Page{Entries: make([]Entry, 0, len(records))}
	for _, record := range records {
		project, eligible := s.projections[record.Event]
		if !eligible {
			return Page{}, errors.New("storage returned an event that is not eligible")
		}
		attributes := project(record.Attributes)
		if attributes == nil {
			attributes = map[string]any{}
		}
		page.Entries = append(page.Entries, Entry{ID: record.ID, Event: record.Event, OccurredAt: record.OccurredAt, Attributes: attributes})
	}
	if further {
		last := records[len(records)-1]
		page.NextCursor = position{OccurredAt: last.OccurredAt, ID: last.ID}.encode()
	}
	return page, nil
}
