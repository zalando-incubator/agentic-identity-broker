package approval

import (
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/approval/toolpattern"
)

type Identity struct {
	Principal string
	AgentID   string
}

func (i Identity) Valid() bool {
	return i.Principal != "" && i.AgentID != ""
}

type Record struct {
	ID            string            `json:"id"`
	ToolName      string            `json:"tool_name"`
	ArgumentsHash string            `json:"arguments_hash"`
	ToolPattern   string            `json:"tool_pattern"`
	ParamsPattern map[string]string `json:"params_pattern"`
	// ReviewedArgumentNames has the name of each argument that the person saw.
	ReviewedArgumentNames []string   `json:"reviewed_argument_names"`
	Status                string     `json:"status"`
	Persistence           *string    `json:"persistence"`
	Consumed              bool       `json:"consumed"`
	AgentSessionID        *string    `json:"agent_session_id"`
	ApprovedAt            *time.Time `json:"approved_at"`
	reserved              bool
}

type pairKey struct {
	principal string
	agentID   string
}

type pairEntry struct {
	records  []Record
	lastSeen time.Time
	syncedAt time.Time
}

type Cache struct {
	mu           sync.RWMutex
	pairs        map[pairKey]*pairEntry
	sessions     map[string]time.Time
	etag         string
	version      int64
	lastSync     time.Time
	createdAt    time.Time
	idleTTL      time.Duration
	maxStaleness time.Duration
	logger       *slog.Logger
	now          func() time.Time
	// principalReads has the time of the last accepted broker read of each principal. A pair
	// without records has no entry in pairs, so its freshness comes from here.
	principalReads map[string]time.Time
	// evicted has the pairs that left the cache because no call used them. Their absence does not
	// show that the broker has no records for them.
	evicted map[pairKey]struct{}
}

func NewCache(idleTTL, maxStaleness time.Duration, logger *slog.Logger) *Cache {
	if logger == nil {
		panic("approval.NewCache: logger must not be nil")
	}
	now := time.Now()
	return &Cache{
		pairs:        make(map[pairKey]*pairEntry),
		sessions:     make(map[string]time.Time),
		createdAt:    now,
		idleTTL:      idleTTL,
		maxStaleness: maxStaleness,
		logger:       logger,

		now:            time.Now,
		principalReads: make(map[string]time.Time),
		evicted:        make(map[pairKey]struct{}),
	}
}

func (c *Cache) freshLocked(entry *pairEntry, now time.Time) bool {
	freshest := c.lastSync
	if entry.syncedAt.After(freshest) {
		freshest = entry.syncedAt
	}
	return !freshest.IsZero() && now.Sub(freshest) <= c.maxStaleness
}

func (c *Cache) RecordSession(sessionID string) {
	if sessionID == "" {
		return
	}
	now := c.now()
	c.mu.Lock()
	c.evictIdleLocked(now)
	c.sessions[sessionID] = now
	c.mu.Unlock()
}

func (c *Cache) ActiveSessions() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	sessions := make([]string, 0, len(c.sessions))
	for id := range c.sessions {
		sessions = append(sessions, id)
	}
	sort.Strings(sessions)
	return sessions
}

func (c *Cache) ETag() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.etag
}

func (c *Cache) MarkSynced() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if version, valid := parseSyncVersion(c.etag); valid && version < c.version {
		return
	}
	c.lastSync = c.now()
}

func (c *Cache) SyncAgeSeconds() int64 {
	c.mu.RLock()
	lastSync := c.lastSync
	createdAt := c.createdAt
	c.mu.RUnlock()
	if lastSync.IsZero() {
		lastSync = createdAt
	}
	return int64(c.now().Sub(lastSync) / time.Second)
}

type Pair struct {
	Identity  Identity `json:"-"`
	Approvals []Record `json:"approvals"`
}

// Replace atomically installs the full unfiltered broker snapshot. Records or
// pairs omitted by the broker are removed, preventing revoked approvals from
// surviving a successful sync response.
func (c *Cache) Replace(pairs []Pair, etag string) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.acceptVersionLocked(etag) {
		return
	}

	replacement := make(map[pairKey]*pairEntry, len(pairs))
	for _, pair := range pairs {
		if !pair.Identity.Valid() {
			continue
		}
		key := pairKey{principal: pair.Identity.Principal, agentID: pair.Identity.AgentID}
		replacement[key] = c.snapshotEntry(pair.Approvals, c.pairs[key], now)
	}
	c.pairs = replacement
	c.evicted = make(map[pairKey]struct{})
	c.etag = etag
	c.lastSync = now
}

// ReplaceForPrincipal atomically installs the snapshot returned from a
// principal-filtered authoritative read. It refreshes sync times only for
// returned entries and leaves every other principal's state, global last sync,
// and long-poll ETag unchanged.
func (c *Cache) ReplaceForPrincipal(principal string, pairs []Pair, etag string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if principal == "" {
		return true
	}
	if !c.acceptVersionLocked(etag) {
		return false
	}

	now := c.now()
	replacement := make(map[pairKey]*pairEntry, len(pairs))
	for _, pair := range pairs {
		if !pair.Identity.Valid() || pair.Identity.Principal != principal {
			continue
		}
		key := pairKey{principal: pair.Identity.Principal, agentID: pair.Identity.AgentID}
		replacement[key] = c.snapshotEntry(pair.Approvals, c.pairs[key], now)
	}
	for key := range c.pairs {
		if key.principal == principal {
			delete(c.pairs, key)
		}
	}
	for key := range c.evicted {
		if key.principal == principal {
			delete(c.evicted, key)
		}
	}
	for key, entry := range replacement {
		c.pairs[key] = entry
	}
	c.principalReads[principal] = now
	return true
}

func (c *Cache) acceptVersionLocked(etag string) bool {
	if version, valid := parseSyncVersion(etag); valid {
		if version < c.version {
			return false
		}
		c.version = version
	}
	return true
}

func parseSyncVersion(etag string) (int64, bool) {
	etag = strings.TrimSpace(etag)
	if strings.HasPrefix(etag, "W/") {
		etag = strings.TrimSpace(strings.TrimPrefix(etag, "W/"))
	}
	etag = strings.Trim(strings.TrimSpace(etag), `"`)
	etag = strings.TrimPrefix(etag, "v")
	version, err := strconv.ParseInt(etag, 10, 64)
	return version, err == nil
}

func (c *Cache) snapshotEntry(records []Record, current *pairEntry, now time.Time) *pairEntry {
	lastSeen := now
	var previous []Record
	if current != nil {
		lastSeen = current.lastSeen
		previous = current.records
	}
	if lastSeen.IsZero() {
		lastSeen = now
	}
	return &pairEntry{records: c.snapshotRecords(records, previous), lastSeen: lastSeen, syncedAt: now}
}

func (c *Cache) snapshotRecords(records, previous []Record) []Record {
	if len(records) == 0 {
		return nil
	}

	snapshot := make([]Record, len(records))
	for i, record := range records {
		snapshot[i] = cloneRecord(record)
		if snapshot[i].Status == "approved" && snapshot[i].ApprovedAt == nil {
			c.logger.Warn("approval broker record missing approved_at", "approval_id", snapshot[i].ID)
		}
		for _, old := range previous {
			if snapshot[i].ID == "" || old.ID != snapshot[i].ID {
				continue
			}
			snapshot[i].Consumed = snapshot[i].Consumed || old.Consumed
			snapshot[i].reserved = !snapshot[i].Consumed && old.reserved
			break
		}
	}
	return snapshot
}

func cloneRecord(record Record) Record {
	clone := record
	clone.ParamsPattern = cloneStringMap(record.ParamsPattern)
	clone.ReviewedArgumentNames = slices.Clone(record.ReviewedArgumentNames)
	if record.Persistence != nil {
		persistence := *record.Persistence
		clone.Persistence = &persistence
	}
	if record.AgentSessionID != nil {
		agentSessionID := *record.AgentSessionID
		clone.AgentSessionID = &agentSessionID
	}
	if record.ApprovedAt != nil {
		approvedAt := *record.ApprovedAt
		clone.ApprovedAt = &approvedAt
	}
	return clone
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	clone := make(map[string]string, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}

func (c *Cache) Match(identity Identity, sessionID, tool string, arguments map[string]any) (Record, bool) {
	return c.match(identity, sessionID, tool, arguments, true)
}

// Peek returns the record that Match would return and reserves no approval.
func (c *Cache) Peek(identity Identity, sessionID, tool string, arguments map[string]any) (Record, bool) {
	return c.match(identity, sessionID, tool, arguments, false)
}

func (c *Cache) match(identity Identity, sessionID, tool string, arguments map[string]any, reserve bool) (Record, bool) {
	if !identity.Valid() {
		return Record{}, false
	}

	key := pairKey{principal: identity.Principal, agentID: identity.AgentID}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evictIdleLocked(now)

	entry := c.pairs[key]
	if entry == nil {
		return Record{}, false
	}
	if !c.freshLocked(entry, now) {
		entry.lastSeen = now
		return Record{}, false
	}
	entry.lastSeen = now

	if denial := entry.permanentDenial(tool); denial != nil {
		return *denial, true
	}

	candidates := make([]candidate, 0, len(entry.records))
	indices := make([]int, 0, len(entry.records))
	for i := range entry.records {
		record := &entry.records[i]
		if !record.matchable(sessionID) || !record.reviewed(arguments) {
			continue
		}
		candidates = append(candidates, candidate{
			id:            record.ID,
			toolPattern:   record.ToolPattern,
			paramsPattern: record.ParamsPattern,
			decidedAt:     *record.ApprovedAt,
		})
		indices = append(indices, i)
	}

	best := selectBest(candidates, tool, arguments)
	if best < 0 {
		return Record{}, false
	}

	record := &entry.records[indices[best]]
	if reserve && *record.Persistence == "once" {
		record.reserved = true
	}
	return *record, true
}

func (e *pairEntry) permanentDenial(tool string) *Record {
	for i := range e.records {
		record := &e.records[i]
		if record.ID != "" && record.Status == "denied" && record.Persistence != nil && *record.Persistence == "permanent" && record.ToolName == tool {
			return record
		}
	}
	return nil
}

// Denial is the result of a lookup of a denial that applies to a call.
type Denial int

const (
	// DenialUnknown means that the state is stale and holds no permanent denial.
	DenialUnknown Denial = iota
	// DenialAbsent means that fresh state holds no denial for the call.
	DenialAbsent
	// DenialOfCall means that fresh state holds a denial of the identical call that is not
	// permanent. The broker keeps a revoked permanent decision in the same form.
	DenialOfCall
	// DenialPermanent means that the state holds a permanent denial. It applies also in stale state.
	DenialPermanent
)

// Denial looks for a denial that applies to the call and changes nothing.
func (c *Cache) Denial(identity Identity, tool string, arguments map[string]any) Denial {
	key := pairKey{principal: identity.Principal, agentID: identity.AgentID}
	now := c.now()
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry := c.pairs[key]
	if entry == nil {
		if _, evicted := c.evicted[key]; evicted || !identity.Valid() {
			return DenialUnknown
		}
		entry = &pairEntry{syncedAt: c.principalReads[identity.Principal]}
	}
	if entry.permanentDenial(tool) != nil {
		return DenialPermanent
	}
	if !c.freshLocked(entry, now) {
		return DenialUnknown
	}
	if entry.holdsCall("denied", tool, arguments) {
		return DenialOfCall
	}
	return DenialAbsent
}

// holdsCall reports whether a record with the status belongs to the identical call.
func (e *pairEntry) holdsCall(status, tool string, arguments map[string]any) bool {
	if arguments == nil {
		arguments = map[string]any{}
	}
	hash := toolpattern.ArgumentsHash(arguments)
	return slices.ContainsFunc(e.records, func(record Record) bool {
		return record.Status == status && record.ToolName == tool && record.ArgumentsHash == hash
	})
}

// HasPending reports whether fresh state holds a pending approval of the same call. A pending
// approval never lets a call proceed.
func (c *Cache) HasPending(identity Identity, tool string, arguments map[string]any) bool {
	now := c.now()
	c.mu.RLock()
	defer c.mu.RUnlock()

	entry := c.pairs[pairKey{principal: identity.Principal, agentID: identity.AgentID}]
	return entry != nil && c.freshLocked(entry, now) && entry.holdsCall("pending", tool, arguments)
}

// reviewed reports whether the person saw each argument name of the call. A server can add an
// argument to a tool after the approval. A constrained argument is always one that the person saw.
func (r Record) reviewed(arguments map[string]any) bool {
	for name := range arguments {
		if _, constrained := r.ParamsPattern[name]; !constrained && !slices.Contains(r.ReviewedArgumentNames, name) {
			return false
		}
	}
	return true
}

func (r Record) matchable(sessionID string) bool {
	if r.ID == "" || r.ToolPattern == "" || r.Status != "approved" || r.Consumed || r.reserved || r.ApprovedAt == nil || r.Persistence == nil {
		return false
	}
	switch *r.Persistence {
	case "permanent", "once":
		return true
	case "session":
		return r.AgentSessionID != nil && *r.AgentSessionID == sessionID
	default:
		return false
	}
}

func (c *Cache) ConfirmConsumed(identity Identity, approvalID string) {
	c.setReservation(identity, approvalID, true)
}

func (c *Cache) Release(identity Identity, approvalID string) {
	c.setReservation(identity, approvalID, false)
}

func (c *Cache) setReservation(identity Identity, approvalID string, consumed bool) {
	if !identity.Valid() || approvalID == "" {
		return
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	entry := c.pairs[pairKey{principal: identity.Principal, agentID: identity.AgentID}]
	if entry == nil {
		return
	}
	for i := range entry.records {
		if entry.records[i].ID != approvalID {
			continue
		}
		entry.records[i].reserved = false
		if consumed {
			entry.records[i].Consumed = true
		}
		return
	}
}

func (c *Cache) EvictIdle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.evictIdleLocked(c.now())
}

func (c *Cache) evictIdleLocked(now time.Time) {
	for sessionID, lastSeen := range c.sessions {
		if now.Sub(lastSeen) <= c.idleTTL {
			continue
		}
		delete(c.sessions, sessionID)
		for _, entry := range c.pairs {
			entry.records = filterSessionRecords(entry.records, sessionID)
		}
	}
	for key, entry := range c.pairs {
		if now.Sub(entry.lastSeen) > c.idleTTL {
			delete(c.pairs, key)
			c.evicted[key] = struct{}{}
		}
	}
	for principal, read := range c.principalReads {
		if now.Sub(read) > c.maxStaleness {
			delete(c.principalReads, principal)
		}
	}
}

func filterSessionRecords(records []Record, sessionID string) []Record {
	filtered := records[:0]
	for _, record := range records {
		if record.Persistence != nil && *record.Persistence == "session" && record.AgentSessionID != nil && *record.AgentSessionID == sessionID {
			continue
		}
		filtered = append(filtered, record)
	}
	return filtered
}
