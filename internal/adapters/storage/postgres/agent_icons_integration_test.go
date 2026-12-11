//go:build integration

package postgres

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const agentIconOriginal = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\r\n<!-- original -->\n<svg xmlns=\"http://www.w3.org/2000/svg\"><text>café 東京 &amp; 星</text></svg>\n"
const agentIconReplacement = "\n<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 16 16\"><text>替換 🗺</text></svg>\r\n"

func newIconTestAgent(t *testing.T, adapter *Adapter, name string) *storage.Agent {
	t.Helper()
	metadata, err := model.NewObjectMetadata(map[string]string{"team": "atlas"}, map[string]string{"note": "untouched"})
	require.NoError(t, err)
	agent := &storage.Agent{
		CanonicalID: ptr.To(name), ExternalID: ptr.To(id.ExternalID(name)), DisplayName: name, Description: "Research assistant",
		IconSVG: ptr.To(agentIconOriginal), GovernanceURL: ptr.To("https://example.test/governance"),
		UserDocumentationURL: ptr.To("https://example.test/docs"), AgentInterfaceURL: ptr.To("https://example.test/ui"),
		RedirectURIs: []string{"https://example.test/callback"}, AllowedScopes: []string{"read"},
		ServiceRequirements: []storage.ServiceRequirement{}, ObjectMetadata: metadata,
		CreatedAt: time.Date(2020, 1, 2, 3, 4, 5, 123000, time.UTC), UpdatedAt: time.Date(2021, 2, 3, 4, 5, 6, 456000, time.UTC),
	}
	attachTestPermissionSet(t, adapter, agent)
	return agent
}

func assertAgentIconReads(t *testing.T, repo *AgentRepository, expected *storage.Agent) {
	t.Helper()
	ctx := context.Background()
	type agentLookup struct {
		name string
		get  func() (*storage.Agent, error)
	}
	lookups := []agentLookup{
		{"ID", func() (*storage.Agent, error) { return repo.Get(ctx, expected.ID) }},
		{"external ID", func() (*storage.Agent, error) { return repo.GetByExternalID(ctx, *expected.ExternalID) }},
		{"canonical ID", func() (*storage.Agent, error) { return repo.GetByCanonicalID(ctx, *expected.CanonicalID) }},
	}
	if expected.ClientID != nil {
		lookups = append(lookups, agentLookup{"client ID", func() (*storage.Agent, error) { return repo.GetByClientID(ctx, *expected.ClientID) }})
	}
	for _, uri := range expected.ClientURIs {
		lookups = append(lookups, agentLookup{"client URI", func() (*storage.Agent, error) {
			return repo.GetByClientURI(ctx, strings.ReplaceAll(uri, "*", "worker"))
		}})
	}
	check := func(t *testing.T, actual *storage.Agent) {
		t.Helper()
		require.NotNil(t, actual)
		assert.Equal(t, expected.ID, actual.ID)
		assert.Equal(t, expected.IconSVG, actual.IconSVG)
		assert.Equal(t, expected.ClientID, actual.ClientID)
		assert.Equal(t, expected.ExternalID, actual.ExternalID)
		assert.Equal(t, expected.DisplayName, actual.DisplayName)
		assert.Equal(t, expected.Description, actual.Description)
		assert.Equal(t, expected.GovernanceURL, actual.GovernanceURL)
		assert.Equal(t, expected.UserDocumentationURL, actual.UserDocumentationURL)
		assert.Equal(t, expected.AgentInterfaceURL, actual.AgentInterfaceURL)
		assert.Equal(t, expected.PermissionSets, actual.PermissionSets)
		assert.Equal(t, expected.ServiceRequirements, actual.ServiceRequirements)
		assert.Equal(t, expected.RedirectURIs, actual.RedirectURIs)
		assert.Equal(t, expected.AllowedScopes, actual.AllowedScopes)
		assert.ElementsMatch(t, expected.ClientURIs, actual.ClientURIs)
		assert.Equal(t, expected.ObjectMetadata, actual.ObjectMetadata)
		assert.True(t, expected.CreatedAt.Equal(actual.CreatedAt))
		assert.True(t, expected.UpdatedAt.Equal(actual.UpdatedAt))
		if expected.IconSVG != nil {
			require.NotNil(t, actual.IconSVG)
			assert.Equal(t, []byte(*expected.IconSVG), []byte(*actual.IconSVG))
			*actual.IconSVG = "caller mutation"
		}
	}
	for _, lookup := range lookups {
		t.Run(lookup.name, func(t *testing.T) {
			actual, err := lookup.get()
			require.NoError(t, err)
			check(t, actual)
		})
	}
	for _, lookup := range []struct {
		name string
		get  func() ([]*storage.Agent, error)
	}{
		{"list", func() ([]*storage.Agent, error) { return repo.List(ctx) }},
		{"batch IDs", func() ([]*storage.Agent, error) {
			return repo.GetByIDs(ctx, []id.AgentID{expected.ID, id.NewAgentID(), expected.ID})
		}},
		{"permission set", func() ([]*storage.Agent, error) {
			return repo.ListByPermissionSet(ctx, expected.PermissionSets[0].PermissionSetID)
		}},
	} {
		t.Run(lookup.name, func(t *testing.T) {
			agents, err := lookup.get()
			require.NoError(t, err)
			var found []*storage.Agent
			for _, agent := range agents {
				if agent.ID == expected.ID {
					found = append(found, agent)
				}
			}
			require.Len(t, found, 1)
			check(t, found[0])
		})
	}
	actual, err := repo.Get(ctx, expected.ID)
	require.NoError(t, err)
	assert.Equal(t, expected.IconSVG, actual.IconSVG, "returned sources must not alias persisted state")
}

func TestAgentIconsRepositoryAllReadWritePaths(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	repo := NewAgentRepository(adapter)
	ctx := context.Background()
	for _, mode := range []string{"proxy", "cimd", "pattern", "absent"} {
		t.Run(mode, func(t *testing.T) {
			agent := newIconTestAgent(t, adapter, "icon-"+mode)
			switch mode {
			case "proxy":
				agent.ClientID = ptr.To(id.ClientID("icon-client"))
			case "cimd":
				agent.ClientURIs = []string{"https://agent.example.test/client.json"}
			case "pattern":
				agent.ClientURIs = []string{"https://agent.example.test/*/client.json"}
			case "absent":
				agent.IconSVG = nil
			}
			require.NoError(t, repo.Create(ctx, agent))
			assertAgentIconReads(t, repo, agent)
			agent.IconSVG = ptr.To(agentIconReplacement)
			require.NoError(t, repo.Update(ctx, agent))
			assertAgentIconReads(t, repo, agent)
			agent.IconSVG = nil
			require.NoError(t, repo.Update(ctx, agent))
			assertAgentIconReads(t, repo, agent)
		})
	}
}

func TestAgentIconsRepositoryReplacementAndRemovalSurviveReopen(t *testing.T) {
	url, cleanup := setupMigratedConnString(t)
	defer cleanup()
	ctx := context.Background()
	open := func() *Adapter {
		adapter, err := NewAdapter(testStorageConfig(url), slog.New(slog.DiscardHandler))
		require.NoError(t, err)
		require.NoError(t, adapter.Initialize(ctx))
		return adapter
	}
	adapter := open()
	defer func() { require.NoError(t, adapter.Close(ctx)) }()
	repo := NewAgentRepository(adapter)
	agent := newIconTestAgent(t, adapter, "durable-icon")
	peer := newIconTestAgent(t, adapter, "untouched-peer")
	peer.IconSVG = ptr.To(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="8"/></svg>`)
	require.NoError(t, repo.Create(ctx, agent))
	require.NoError(t, repo.Create(ctx, peer))

	for _, source := range []*string{ptr.To(agentIconReplacement), nil} {
		agent.IconSVG = source
		require.NoError(t, repo.Update(ctx, agent))
		require.NoError(t, adapter.Close(ctx))
		adapter = open()
		repo = NewAgentRepository(adapter)
		assertAgentIconReads(t, repo, agent)
		assertAgentIconReads(t, repo, peer)
		var stored sql.NullString
		require.NoError(t, adapter.db.QueryRowContext(ctx, `SELECT icon_svg FROM agents WHERE id=$1`, agent.ID).Scan(&stored))
		if source == nil {
			assert.False(t, stored.Valid)
		} else {
			require.True(t, stored.Valid)
			assert.Equal(t, []byte(*source), []byte(stored.String))
		}
	}
}

func TestAgentIconsRepositorySQLShapeConstraints(t *testing.T) {
	adapter, cleanup := setupAgentTestDB(t)
	defer cleanup()
	ctx := context.Background()
	repo := NewAgentRepository(adapter)
	agent := newIconTestAgent(t, adapter, "shape-icon")
	require.NoError(t, repo.Create(ctx, agent))
	for _, source := range []string{"", strings.Repeat("x", 65537), strings.Repeat("界", 21845) + "xx"} {
		_, err := adapter.db.ExecContext(ctx, `UPDATE agents SET icon_svg=$1 WHERE id=$2`, source, agent.ID)
		var pgErr *pgconn.PgError
		require.ErrorAs(t, err, &pgErr)
		assert.Equal(t, "23514", pgErr.Code)
		assert.Equal(t, "chk_agents_icon_svg", pgErr.ConstraintName)
	}
	assertAgentIconReads(t, repo, agent)
}
