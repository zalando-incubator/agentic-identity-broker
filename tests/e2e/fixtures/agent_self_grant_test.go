package fixtures_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

type castAdmin struct {
	t      *testing.T
	paths  []string
	bodies []map[string]any
	closed int
	status int
}

type castResponseBody struct {
	io.Reader
	close func()
}

func (b castResponseBody) Close() error { b.close(); return nil }

func (a *castAdmin) DirectRequest(method, path, principal string, headers map[string]string, body io.Reader) (*http.Response, error) {
	require.Equal(a.t, http.MethodPost, method)
	require.Equal(a.t, "morgan@example.com", principal)
	require.Equal(a.t, "application/json", headers["Content-Type"])
	var object map[string]any
	require.NoError(a.t, json.NewDecoder(body).Decode(&object))
	a.paths = append(a.paths, path)
	a.bodies = append(a.bodies, object)
	response := `{"id":"` + castIDs[len(a.paths)-1] + `"}`
	if path == "/api/capability-groups" {
		response = `{"id":"` + castIDs[2] + `","capabilities":[{"id":"` + readID + `","canonical_id":"platform-read"},{"id":"` + writeID + `","canonical_id":"platform-write"},{"id":"` + driveID + `","canonical_id":"platform-drive-read"}]}`
	}
	// Services and agents use data envelopes; account and catalogue responses do not.
	if path == "/api/services" || path == "/api/agents" {
		response = `{"data":` + response + `}`
	}
	status := a.status
	if status == 0 {
		status = http.StatusCreated
	}
	return &http.Response{StatusCode: status, Body: castResponseBody{Reader: strings.NewReader(response), close: func() { a.closed++ }}}, nil
}

const (
	readID  = "660e8400-e29b-41d4-a716-446655440001"
	writeID = "660e8400-e29b-41d4-a716-446655440002"
	driveID = "660e8400-e29b-41d4-a716-446655440003"
)

var castIDs = []string{
	"880e8400-e29b-41d4-a716-446655440010",
	"990e8400-e29b-41d4-a716-446655440020",
	"660e8400-e29b-41d4-a716-446655440010",
	"770e8400-e29b-41d4-a716-446655440001",
	"770e8400-e29b-41d4-a716-446655440002",
	"550e8400-e29b-41d4-a716-446655440000",
}

func TestSeedAgentSelfGrantCast(t *testing.T) {
	admin := &castAdmin{t: t}
	cast, err := fixtures.SeedAgentSelfGrantCast(admin, "morgan@example.com")
	require.NoError(t, err)
	require.Equal(t, castIDs[5], cast.AgentID.String())
	require.Equal(t, castIDs[0], cast.PlatformID.String())
	require.Equal(t, castIDs[1], cast.AccountID.String())
	require.Equal(t, readID, cast.ReadID.String())
	require.Equal(t, writeID, cast.WriteID.String())
	require.Equal(t, driveID, cast.DriveReadID.String())
	require.Equal(t, []string{"/api/services", "/api/services/" + castIDs[0] + "/service-accounts", "/api/capability-groups", "/api/permission-sets", "/api/permission-sets", "/api/agents"}, admin.paths)
	require.Equal(t, len(admin.paths), admin.closed)
	require.Equal(t, "https://platform.example.com", admin.bodies[0]["issuer_uri"])
	require.Equal(t, map[string]any{
		"token_endpoint":     "https://platform.example.com/token",
		"authorize_endpoint": "https://platform.example.com/authorize",
	}, admin.bodies[0]["endpoints"])
	require.Equal(t, map[string]any{"enable_discovery": false}, admin.bodies[0]["discovery"])
	require.Equal(t, []any{"read", "write", "drive"}, admin.bodies[1]["scopes"])
	require.Equal(t, "signed_jwt", admin.bodies[1]["credential"].(map[string]any)["format"])
	require.Equal(t, []any{map[string]any{"capability_id": readID, "requirement_type": "mandatory"}}, admin.bodies[3]["capabilities"])
	require.Equal(t, []any{map[string]any{"capability_id": readID, "requirement_type": "mandatory"}, map[string]any{"capability_id": writeID, "requirement_type": "optional"}}, admin.bodies[4]["capabilities"])
	require.NotContains(t, admin.bodies[5], "service_account_links")
	linked := cast.AgentDefinition(map[string]string{cast.PlatformID.String(): cast.AccountID.String()})
	require.Equal(t, map[string]string{castIDs[0]: castIDs[1]}, linked["service_account_links"])
	require.Equal(t, "platform/triage-bot", linked["external_id"])
}

func TestSeedAgentSelfGrantCastStopsOnRefusal(t *testing.T) {
	admin := &castAdmin{t: t, status: http.StatusBadRequest}
	_, err := fixtures.SeedAgentSelfGrantCast(admin, "morgan@example.com")
	require.ErrorContains(t, err, "/api/services")
	require.ErrorContains(t, err, "400")
	require.Len(t, admin.paths, 1)
	require.Equal(t, 1, admin.closed)
}

type sessionSQL struct {
	query string
	args  []any
	err   error
}

func (s *sessionSQL) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	s.query = query
	s.args = args
	return nil, s.err
}

func TestSeedAgentKindSession(t *testing.T) {
	owner := id.NewAgentID()
	session := fixtures.SessionForService(owner.String(), id.NewServiceID())
	account := id.NewServiceAccountID()
	version := int64(4)
	session.ServiceAccountID = &account
	session.ServiceAccountVersion = &version
	session.RequestedScopes = []string{"read"}
	session.EncryptedRefreshToken = nil
	db := &sessionSQL{}
	require.NoError(t, fixtures.SeedAgentKindSession(context.Background(), db, owner, session))
	require.Contains(t, db.query, "principal_kind")
	require.Contains(t, db.query, "'agent'")
	require.Contains(t, db.query, "$4, NULL, $5", "an agent-kind session stores no refresh token")
	require.NotContains(t, db.query, "principal_agent_id")
	require.Equal(t, owner.String(), db.args[1])
	require.Equal(t, session.EncryptedAccessToken, db.args[3])
	require.Equal(t, session.EncryptionContext, db.args[8])
	require.Equal(t, &account, db.args[14])
	require.Equal(t, &version, db.args[15])
	require.Equal(t, pq.Array([]string{"read"}), db.args[16])
	db.err = errors.New("owner foreign key violation")
	require.ErrorContains(t, fixtures.SeedAgentKindSession(context.Background(), db, owner, session), "owner foreign key violation")
}

func TestSeedAgentKindSessionRejectsMismatchedOwner(t *testing.T) {
	db := &sessionSQL{}
	session := fixtures.SessionForService("human@example.com", id.NewServiceID())
	require.Error(t, fixtures.SeedAgentKindSession(context.Background(), db, id.NewAgentID(), session))
	require.Empty(t, db.query)
}
