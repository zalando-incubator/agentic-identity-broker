package assessment

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

const (
	maxStoredDefinitions = 10_000
	maxDefinitionBytes   = config.AssessmentToolDefinitionMaxBytes

	subjectCategoryHuman = "human"
	subjectCategoryAgent = "agent"
)

// Partition separates the tool definitions of different authorizations. A server can list
// different definitions for each user or grant. The empty partition stores and finds nothing.
type Partition string

// GrantRevision has the values of a delegation permit that select a partition.
type GrantRevision struct {
	ID            string
	UpdatedAt     string
	Version       int64
	CapabilityIDs []string
	Scopes        []string
}

// PartitionSource has the values of one token exchange, with its permit if grant context is enabled.
type PartitionSource struct {
	SubjectCategory string
	Principal       string
	AgentID         string
	ResourceURI     string
	// ExchangeID identifies the exchange result. It selects the partition only without a permit.
	ExchangeID string
	Grant      *GrantRevision
}

// NewPartition returns the partition of source, or the empty partition if a value is missing.
func NewPartition(source PartitionSource) Partition {
	category := source.SubjectCategory
	if category == "" {
		category = subjectCategoryHuman
	}
	if source.AgentID == "" || source.ResourceURI == "" || (source.Principal == "" && category != subjectCategoryAgent) {
		return ""
	}
	key := map[string]any{
		"subject_category": category,
		"principal":        source.Principal,
		"agent_id":         source.AgentID,
		"resource_uri":     source.ResourceURI,
	}
	switch {
	case source.Grant != nil && source.Grant.ID != "":
		updatedAt := source.Grant.UpdatedAt
		if instant, err := time.Parse(time.RFC3339Nano, updatedAt); err == nil {
			updatedAt = instant.UTC().Format(time.RFC3339Nano)
		}
		key["grant_id"] = source.Grant.ID
		key["grant_updated_at"] = updatedAt
		key["grant_version"] = source.Grant.Version
		key["capability_ids"] = sortedSet(source.Grant.CapabilityIDs)
		key["scopes"] = sortedSet(source.Grant.Scopes)
	case source.Grant == nil && source.ExchangeID != "":
		key["exchange_id"] = source.ExchangeID
	default:
		return ""
	}
	canonical, err := canonicalJSON(key)
	if err != nil {
		return ""
	}
	digest := sha256.Sum256(canonical)
	return Partition(hex.EncodeToString(digest[:]))
}

func sortedSet(values []string) []string {
	sorted := append([]string{}, values...)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

type serverKey struct {
	partition Partition
	server    string
}

type storedDefinition struct {
	key        serverKey
	definition toolDefinition
	// tooLarge marks a definition that ExtProc does not keep because of its size.
	tooLarge bool
}

// Store keeps the latest known tool definitions in memory. It is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	servers map[serverKey]map[string]*list.Element
	// age has the definitions in the sequence of their listing time, the oldest first.
	age *list.List
}

func NewStore() *Store {
	return &Store{servers: make(map[serverKey]map[string]*list.Element), age: list.New()}
}

// Len returns the number of definitions of all partitions.
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.age.Len()
}

func (s *Store) apply(partition Partition, server string, parsed listing) {
	if partition == "" || server == "" {
		return
	}
	entries := make([]storedDefinition, 0, len(parsed.definitions))
	key := serverKey{partition: partition, server: server}
	for _, definition := range parsed.definitions {
		entry := storedDefinition{key: key, definition: definition}
		if canonical, err := definition.canonical(); err != nil || len(canonical) > maxDefinitionBytes {
			entry.definition, entry.tooLarge = toolDefinition{name: definition.name}, true
		}
		entries = append(entries, entry)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if parsed.complete {
		s.removeServerLocked(key)
	}
	for _, name := range parsed.rejected {
		s.removeLocked(s.servers[key][name])
	}
	for _, entry := range entries {
		s.removeLocked(s.servers[key][entry.definition.name])
		if s.age.Len() >= maxStoredDefinitions {
			s.removeLocked(s.age.Front())
		}
		if s.servers[key] == nil {
			s.servers[key] = make(map[string]*list.Element)
		}
		s.servers[key][entry.definition.name] = s.age.PushBack(entry)
	}
}

func (s *Store) remove(partition Partition, server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removeServerLocked(serverKey{partition: partition, server: server})
}

func (s *Store) removeServerLocked(key serverKey) {
	for _, element := range s.servers[key] {
		s.age.Remove(element)
	}
	delete(s.servers, key)
}

func (s *Store) removeLocked(element *list.Element) {
	if element == nil {
		return
	}
	entry, _ := s.age.Remove(element).(storedDefinition)
	tools := s.servers[entry.key]
	delete(tools, entry.definition.name)
	if len(tools) == 0 {
		delete(s.servers, entry.key)
	}
}

// lookup returns the definition, or the status of a call to a tool without a usable definition.
func (s *Store) lookup(partition Partition, server, tool string) (toolDefinition, Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	element := s.servers[serverKey{partition: partition, server: server}][tool]
	if element == nil {
		return toolDefinition{}, StatusDefinitionMissing
	}
	entry, _ := element.Value.(storedDefinition)
	if entry.tooLarge {
		return toolDefinition{}, StatusContextTooLarge
	}
	return entry.definition, ""
}
