package oauth2server

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/ory/fosite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ptr"
)

func TestNewTokenClaimsEvaluator(t *testing.T) {
	t.Run("empty expression returns nil evaluator", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator("")
		require.NoError(t, err)
		assert.Nil(t, eval)
	})

	t.Run("valid expression compiles", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"team": "engineering"}`)
		require.NoError(t, err)
		require.NotNil(t, eval)
	})

	t.Run("invalid expression fails at startup", func(t *testing.T) {
		_, err := NewTokenClaimsEvaluator(`invalid syntax !!!`)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid token_claims_expression")
	})

	t.Run("expression with agent variable compiles", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"client": agent.client_id}`)
		require.NoError(t, err)
		require.NotNil(t, eval)
	})
}

func TestTokenClaimsEvaluator_Evaluate(t *testing.T) {
	t.Run("static claims evaluated correctly", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"team": "engineering", "env": "prod"}`)
		require.NoError(t, err)
		require.NotNil(t, eval)

		req := buildTestRequest("test-client", "user@example.com", []string{"read"})
		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		require.NotNil(t, claims)
		assert.Equal(t, "engineering", claims["team"])
		assert.Equal(t, "prod", claims["env"])
	})

	t.Run("nil evaluator produces no claims", func(t *testing.T) {
		var eval *TokenClaimsEvaluator
		req := buildTestRequest("test-client", "user@example.com", []string{"read"})
		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		assert.Nil(t, claims)
	})

	t.Run("expression with agent context works", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"agent_name": agent.client_id, "agent_uuid": agent.id}`)
		require.NoError(t, err)

		agentID := id.NewAgentID()
		req := &fosite.Request{
			Client: &confidentialClient{clientID: agentID.String(),
				agent: &storage.Agent{
					ConsentGranularity: storage.ConsentGranularityServices,
					ID:                 agentID,
					ClientID:           ptr.To(id.ClientID("upstream-client-id")),
				},
				credential: &storage.ClientCredential{},
			},
			Session: &fosite.DefaultSession{
				Subject: "user@example.com",
				ExpiresAt: map[fosite.TokenType]time.Time{
					fosite.AccessToken: time.Now().Add(time.Hour),
				},
			},
			GrantedScope: []string{"read"},
		}
		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, "upstream-client-id", claims["agent_name"])
		assert.Equal(t, agentID.String(), claims["agent_uuid"])
	})

	t.Run("expression with public client uses broker agent id when available", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"agent_uuid": agent.id}`)
		require.NoError(t, err)

		agentID := id.NewAgentID()
		clientMetadataURI := "https://vscode.dev/oauth/client-metadata.json"
		req := &fosite.Request{
			Client: &publicClient{
				clientID: clientMetadataURI,
				agent: &storage.Agent{
					ConsentGranularity: storage.ConsentGranularityServices,
					ID:                 agentID,
					DisplayName:        "VS Code",
				},
				redirectURIs: []string{"https://insiders.vscode.dev/redirect"},
			},
			Session: &fosite.DefaultSession{
				Subject: "user@example.com",
				ExpiresAt: map[fosite.TokenType]time.Time{
					fosite.AccessToken: time.Now().Add(time.Hour),
				},
			},
			GrantedScope: []string{"read"},
		}

		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, agentID.String(), claims["agent_uuid"])
		assert.NotEqual(t, clientMetadataURI, claims["agent_uuid"])
	})

	t.Run("expression with principal.id works", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"user": principal.id}`)
		require.NoError(t, err)

		req := buildTestRequest("my-agent", "admin@example.com", []string{"read"})
		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, "admin@example.com", claims["user"])
	})

	t.Run("expression with agent.display_name works", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"name": agent.display_name}`)
		require.NoError(t, err)

		req := &fosite.Request{
			Client: &confidentialClient{clientID: "test",
				agent:      &storage.Agent{ID: id.NewAgentID(), ClientID: ptr.To(id.ClientID("c")), DisplayName: "My Agent", ConsentGranularity: storage.ConsentGranularityServices},
				credential: &storage.ClientCredential{},
			},
			Session: &fosite.DefaultSession{
				Subject:   "user@example.com",
				ExpiresAt: map[fosite.TokenType]time.Time{fosite.AccessToken: time.Now().Add(time.Hour)},
			},
			GrantedScope: []string{"read"},
		}
		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, "My Agent", claims["name"])
	})

	t.Run("expression with request.grant_type works", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"grant": request.grant_type}`)
		require.NoError(t, err)

		session := &fosite.DefaultSession{
			Subject:   "user@example.com",
			ExpiresAt: map[fosite.TokenType]time.Time{fosite.AccessToken: time.Now().Add(time.Hour)},
		}
		ar := fosite.NewAccessRequest(session)
		ar.Client = &confidentialClient{clientID: "test",
			agent:      &storage.Agent{ID: id.NewAgentID(), ClientID: ptr.To(id.ClientID("c")), ConsentGranularity: storage.ConsentGranularityServices},
			credential: &storage.ClientCredential{},
		}
		ar.GrantTypes = fosite.Arguments{"client_credentials"}
		ar.GrantedScope = fosite.Arguments{"read"}

		claims, err := eval.Evaluate(context.Background(), ar)
		require.NoError(t, err)
		assert.Equal(t, "client_credentials", claims["grant"])
	})

	t.Run("principal profile claims come from session extra claims", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"email": principal.email, "name": principal.display_name}`)
		require.NoError(t, err)

		session := &fosite.DefaultSession{
			Subject:   "u@example.com",
			ExpiresAt: map[fosite.TokenType]time.Time{fosite.AccessToken: time.Now().Add(time.Hour)},
		}
		setSessionProfile(session, ptr.To("u@example.com"), "Jane Doe")
		req := &fosite.Request{
			Client:       &confidentialClient{clientID: "c", agent: &storage.Agent{ID: id.NewAgentID(), ClientID: ptr.To(id.ClientID("c")), ConsentGranularity: storage.ConsentGranularityServices}, credential: &storage.ClientCredential{}},
			Session:      session,
			GrantedScope: []string{"read"},
		}

		claims, err := eval.Evaluate(context.Background(), req)
		require.NoError(t, err)
		assert.Equal(t, "u@example.com", claims["email"])
		assert.Equal(t, "Jane Doe", claims["name"])
	})

	t.Run("principal profile claims default to empty", func(t *testing.T) {
		eval, err := NewTokenClaimsEvaluator(`{"email": principal.email}`)
		require.NoError(t, err)

		claims, err := eval.Evaluate(context.Background(), buildTestRequest("c", "u@example.com", []string{"read"}))
		require.NoError(t, err)
		assert.Equal(t, "", claims["email"]) //nolint:testifylint // the claim is present, and its value is the empty string
	})
}

func TestTokenClaimsEvaluator_AgentLabels(t *testing.T) {
	for _, public := range []bool{false, true} {
		t.Run(fmt.Sprintf("public=%t", public), func(t *testing.T) {
			agent := &storage.Agent{
				ID: id.NewAgentID(),
				ObjectMetadata: model.RestoreObjectMetadata(
					map[string]string{"team": "platform", "example.com/empty": "", "agenticidentitybroker.dev/test": "stored"},
					map[string]string{"private-note": "not-for-tokens"},
				),
			}
			req := buildTestRequest("client", "user", nil).(*fosite.Request)
			if public {
				req.Client = &publicClient{clientID: "client", agent: agent}
			} else {
				req.Client = &confidentialClient{clientID: "client", agent: agent}
			}
			eval, err := NewTokenClaimsEvaluator(`{"team": agent.labels["team"], "empty": agent.labels["example.com/empty"], "reserved": agent.labels["agenticidentitybroker.dev/test"], "annotations": has(agent.annotations), "metadata": has(agent.metadata)}`)
			require.NoError(t, err)
			claims, err := eval.Evaluate(context.Background(), req)
			require.NoError(t, err)
			assert.Equal(t, map[string]interface{}{"team": "platform", "empty": "", "reserved": "stored", "annotations": false, "metadata": false}, claims)
			assert.Equal(t, "platform", agent.ObjectMetadata.Labels()["team"])

			eval, err = NewTokenClaimsEvaluator(`{"labels": agent.labels}`)
			require.NoError(t, err)
			claims, err = eval.Evaluate(context.Background(), req)
			require.NoError(t, err)
			encoded, err := json.Marshal(claims)
			require.NoError(t, err)
			assert.JSONEq(t, `{"labels":{"team":"platform","example.com/empty":"","agenticidentitybroker.dev/test":"stored"}}`, string(encoded))
		})
	}

	for _, client := range []fosite.Client{
		&fosite.DefaultClient{ID: "external"},
		&confidentialClient{clientID: "no-agent"},
		&publicClient{clientID: "no-agent"},
		&confidentialClient{clientID: "empty", agent: &storage.Agent{}},
	} {
		t.Run(client.GetID(), func(t *testing.T) {
			req := buildTestRequest("client", "user", nil).(*fosite.Request)
			req.Client = client
			eval, err := NewTokenClaimsEvaluator(`{"team": "team" in agent.labels ? agent.labels["team"] : "unassigned", "count": size(agent.labels)}`)
			require.NoError(t, err)
			claims, err := eval.Evaluate(context.Background(), req)
			require.NoError(t, err)
			assert.Equal(t, "unassigned", claims["team"])
			assert.EqualValues(t, 0, claims["count"])

			eval, err = NewTokenClaimsEvaluator(`{"team": agent.labels["team"]}`)
			require.NoError(t, err)
			claims, err = eval.Evaluate(context.Background(), req)
			require.Error(t, err)
			assert.Nil(t, claims)
		})
	}
}

// buildTestRequest creates a fosite.Requester for testing CEL evaluation.
// clientID is set as Agent.ClientID (upstream OAuth2 client ID); agent.id is a fresh UUID.
func buildTestRequest(clientID, subject string, scopes []string) fosite.Requester {
	session := &fosite.DefaultSession{
		Subject: subject,
		ExpiresAt: map[fosite.TokenType]time.Time{
			fosite.AccessToken: time.Now().Add(time.Hour),
		},
	}
	agent := &storage.Agent{
		ConsentGranularity: storage.ConsentGranularityServices,
		ID:                 id.NewAgentID(),
		ClientID:           ptr.To(id.ClientID(clientID)),
	}
	return &fosite.Request{
		Client:       &confidentialClient{clientID: agent.ID.String(), agent: agent, credential: &storage.ClientCredential{}},
		Session:      session,
		GrantedScope: scopes,
	}
}
