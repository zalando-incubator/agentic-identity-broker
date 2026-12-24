package assessment

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testServer = "google-drive-mcp"

func lookupDescription(store *Store, partition Partition, server, name string) string {
	definition, status := store.lookup(partition, server, name)
	if status != "" {
		return string(status)
	}
	return *definition.description
}

func TestStore_ListingsReplaceAndMerge(t *testing.T) {
	store, partition := NewStore(), testPartition("alice@example.com")
	store.apply(partition, testServer, parseTools(t, tool("a", "first"), tool("b", "first")))
	store.apply(partition, "wiki", parseTools(t, tool("a", "wiki")))

	page := parseTools(t, tool("b", "second"), tool("c", "second"))
	page.complete = false
	store.apply(partition, testServer, page)
	assert.Equal(t, "first", lookupDescription(store, partition, testServer, "a"))
	assert.Equal(t, "second", lookupDescription(store, partition, testServer, "b"))
	assert.Equal(t, "second", lookupDescription(store, partition, testServer, "c"))

	store.apply(partition, testServer, parseTools(t, tool("a", "third")))
	assert.Equal(t, "third", lookupDescription(store, partition, testServer, "a"))
	assert.Equal(t, string(StatusDefinitionMissing), lookupDescription(store, partition, testServer, "b"))
	assert.Equal(t, "wiki", lookupDescription(store, partition, "wiki", "a"))
	assert.Equal(t, 2, store.Len())
}

func TestStore_APageRemovesTheDefinitionOfAToolItCannotUse(t *testing.T) {
	for name, tools := range map[string][]string{
		"two definitions":           {tool("a", "second"), tool("a", "third")},
		"three definitions":         {tool("a", "second"), tool("a", "third"), tool("a", "fourth")},
		"invalid description":       {`{"name":"a","description":5}`},
		"invalid schema":            {`{"name":"a","inputSchema":[]}`},
		"invalid annotations":       {`{"name":"a","annotations":"x"}`},
		"two annotations":           {`{"name":"a","annotations":{"readOnlyHint":false,"readOnlyHint":true}}`},
		"nested duplicate":          {`{"name":"a","inputSchema":{"properties":{"to":{"type":"string"},"to":{"type":"object"}}}}`},
		"duplicate in a list":       {`{"name":"a","inputSchema":{"anyOf":[{"type":"string","type":"object"}]}}`},
		"invalid UTF-8":             {"{\"name\":\"a\",\"description\":\"\xff\"}"},
		"invalid UTF-8 in a schema": {"{\"name\":\"a\",\"inputSchema\":{\"title\":\"\xff\"}}"},
		"valid then invalid":        {tool("a", "second"), `{"name":"a","inputSchema":[]}`},
		"invalid then valid":        {`{"name":"a","inputSchema":[]}`, tool("a", "second")},
	} {
		t.Run(name, func(t *testing.T) {
			store, partition := NewStore(), testPartition("alice@example.com")
			store.apply(partition, testServer, parseTools(t, tool("a", "first"), tool("b", "first")))
			store.apply(partition, "wiki", parseTools(t, tool("a", "wiki")))

			page := parseTools(t, tools...)
			page.complete = false
			store.apply(partition, testServer, page)
			assert.Equal(t, string(StatusDefinitionMissing), lookupDescription(store, partition, testServer, "a"))
			assert.Equal(t, "first", lookupDescription(store, partition, testServer, "b"))
			assert.Equal(t, "wiki", lookupDescription(store, partition, "wiki", "a"))
			assert.Equal(t, 2, store.Len())
		})
	}
}

func TestStore_RemoveAffectsOneServerInOnePartition(t *testing.T) {
	store := NewStore()
	alice, bob := testPartition("alice@example.com"), testPartition("bob@example.com")
	for _, partition := range []Partition{alice, bob} {
		store.apply(partition, testServer, parseTools(t, tool("a", "drive")))
		store.apply(partition, "wiki", parseTools(t, tool("a", "wiki")))
	}
	store.remove(alice, testServer)
	assert.Equal(t, string(StatusDefinitionMissing), lookupDescription(store, alice, testServer, "a"))
	assert.Equal(t, "wiki", lookupDescription(store, alice, "wiki", "a"))
	assert.Equal(t, "drive", lookupDescription(store, bob, testServer, "a"))
}

func TestStore_WithoutAPartitionStoresNothing(t *testing.T) {
	store := NewStore()
	store.apply("", testServer, parseTools(t, tool("a", "first")))
	assert.Zero(t, store.Len())
	assert.Equal(t, string(StatusDefinitionMissing), lookupDescription(store, "", testServer, "a"))
}

func TestStore_LimitsTheNumberOfDefinitionsOfAllPartitions(t *testing.T) {
	store := NewStore()
	alice, bob := testPartition("alice@example.com"), testPartition("bob@example.com")
	tools := make([]string, maxStoredDefinitions-1)
	for index := range tools {
		tools[index] = fmt.Sprintf(`{"name":"t%d","description":"alice"}`, index)
	}
	store.apply(alice, testServer, parseTools(t, tools...))
	store.apply(bob, testServer, parseTools(t, tool("t0", "bob"), tool("t1", "bob")))
	assert.Equal(t, maxStoredDefinitions, store.Len())
	assert.Equal(t, string(StatusDefinitionMissing), lookupDescription(store, alice, testServer, "t0"))
	assert.Equal(t, "alice", lookupDescription(store, alice, testServer, "t1"))
	assert.Equal(t, "bob", lookupDescription(store, bob, testServer, "t0"))
	assert.Equal(t, "bob", lookupDescription(store, bob, testServer, "t1"))

	page := parseTools(t, tool("t1", "alice again"))
	page.complete = false
	store.apply(alice, testServer, page)
	page = parseTools(t, tool("t2", "bob"))
	page.complete = false
	store.apply(bob, testServer, page)
	assert.Equal(t, "alice again", lookupDescription(store, alice, testServer, "t1"))
	assert.Equal(t, string(StatusDefinitionMissing), lookupDescription(store, alice, testServer, "t2"))
}

func TestStore_KeepsAMarkerForALargeDefinition(t *testing.T) {
	sized := func(size int) string {
		overhead := len(`{"name":"large","description":""}`)
		return fmt.Sprintf(`{"name":"large","description":%q}`, strings.Repeat("a", size-overhead))
	}
	store, partition := NewStore(), testPartition("alice@example.com")
	store.apply(partition, testServer, parseTools(t, sized(maxDefinitionBytes)))
	definition, status := store.lookup(partition, testServer, "large")
	require.Empty(t, status)
	canonical, err := definition.canonical()
	require.NoError(t, err)
	assert.Len(t, canonical, maxDefinitionBytes)

	store.apply(partition, testServer, parseTools(t, sized(maxDefinitionBytes+1)))
	_, status = store.lookup(partition, testServer, "large")
	assert.Equal(t, StatusContextTooLarge, status)
	assert.Equal(t, 1, store.Len())
}

func TestNewPartition(t *testing.T) {
	base := func() PartitionSource {
		return PartitionSource{
			SubjectCategory: "human", Principal: "alice@example.com", AgentID: "agent-1", ResourceURI: "https://gateway.example.com/drive", ExchangeID: "1",
			Grant: &GrantRevision{ID: "grant-1", UpdatedAt: "2026-12-01T10:00:00Z", CapabilityIDs: []string{"cap-1", "cap-2"}, Scopes: []string{"read", "write"}},
		}
	}
	reference := NewPartition(base())
	require.NotEmpty(t, reference)

	equal := map[string]func(*PartitionSource){
		"order and duplicates": func(s *PartitionSource) {
			s.Grant.CapabilityIDs = []string{"cap-2", "cap-1", "cap-2"}
			s.Grant.Scopes = []string{"write", "read", "read"}
		},
		"different exchange with one grant": func(s *PartitionSource) { s.ExchangeID = "2" },
		"same instant":                      func(s *PartitionSource) { s.Grant.UpdatedAt = "2026-12-01T11:00:00+01:00" },
		"absent category means human":       func(s *PartitionSource) { s.SubjectCategory = "" },
	}
	for name, mutate := range equal {
		t.Run(name, func(t *testing.T) {
			source := base()
			mutate(&source)
			assert.Equal(t, reference, NewPartition(source))
		})
	}

	different := map[string]func(*PartitionSource){
		"principal":    func(s *PartitionSource) { s.Principal = "bob@example.com" },
		"agent":        func(s *PartitionSource) { s.AgentID = "agent-2" },
		"resource":     func(s *PartitionSource) { s.ResourceURI = "https://gateway.example.com/wiki" },
		"grant":        func(s *PartitionSource) { s.Grant.ID = "grant-2" },
		"update time":  func(s *PartitionSource) { s.Grant.UpdatedAt = "2026-12-01T10:00:01Z" },
		"capabilities": func(s *PartitionSource) { s.Grant.CapabilityIDs = []string{"cap-1", "cap-3"} },
		"scopes":       func(s *PartitionSource) { s.Grant.Scopes = []string{"read"} },
		"no grant":     func(s *PartitionSource) { s.Grant = nil },
	}
	for name, mutate := range different {
		t.Run("different "+name, func(t *testing.T) {
			source := base()
			mutate(&source)
			partition := NewPartition(source)
			require.NotEmpty(t, partition)
			assert.NotEqual(t, reference, partition)
		})
	}

	absent := map[string]func(*PartitionSource){
		"principal":           func(s *PartitionSource) { s.Principal = "" },
		"agent":               func(s *PartitionSource) { s.AgentID = "" },
		"resource":            func(s *PartitionSource) { s.ResourceURI = "" },
		"grant ID":            func(s *PartitionSource) { s.Grant.ID = "" },
		"exchange identifier": func(s *PartitionSource) { s.Grant, s.ExchangeID = nil, "" },
	}
	for name, mutate := range absent {
		t.Run("no partition without "+name, func(t *testing.T) {
			source := base()
			mutate(&source)
			assert.Empty(t, NewPartition(source))
		})
	}

	first, second := base(), base()
	first.Grant, second.Grant, second.ExchangeID = nil, nil, "2"
	assert.NotEqual(t, NewPartition(first), NewPartition(second), "two exchange results with equal values")

	agent := base()
	agent.SubjectCategory, agent.Principal, agent.Grant.UpdatedAt, agent.Grant.Version = "agent", "", "", 1
	newer := base()
	newer.SubjectCategory, newer.Principal, newer.Grant.UpdatedAt, newer.Grant.Version = "agent", "", "", 2
	require.NotEmpty(t, NewPartition(agent))
	assert.NotEqual(t, NewPartition(agent), NewPartition(newer), "two versions of an agent grant")
}

func TestPartition_IsNotInTheContext(t *testing.T) {
	partition := testPartition("alice@example.com")
	document, err := buildContext(testConfig("").Authorization.Assessment.Organization, testServer, parseTools(t, shareFileTool).definitions[0], shareArguments(), 16384)
	require.NoError(t, err)
	assert.NotContains(t, string(document), string(partition))
	assert.NotContains(t, string(document), "alice@example.com")
	assert.True(t, json.Valid(document))
}
