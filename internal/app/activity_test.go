package app

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/principal"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
)

const activityUnavailableBody = `{"error":"not found","message":"activity is not available"}`

type activityPolicyDouble struct{ ownerMatchable bool }

func (activityPolicyDouble) Render(principal id.Principal) string { return principal.String() }
func (p activityPolicyDouble) OwnerMatchable() bool               { return p.ownerMatchable }

func readActivity(t *testing.T, handler http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request = request.WithContext(principal.WithPrincipal(request.Context(), id.NewPrincipal("alice@example.com")))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func buildWithLedger(t *testing.T, enabled bool, store *storagefake.Storage) (*App, error) {
	t.Helper()
	t.Cleanup(func() { assert.NoError(t, store.Close(context.Background())) })
	application, err := NewBuilder().WithConfig(domainEventsBuilderConfig(enabled)).WithStorage(store).
		WithLogger(slog.New(slog.DiscardHandler)).WithJWKSPublisher(&mockJWKSPublisher{}).Build()
	if err == nil {
		t.Cleanup(func() { assert.NoError(t, application.Shutdown(context.Background())) })
	}
	return application, err
}

func TestBuilderConstructsTheActivityHandler(t *testing.T) {
	application, err := buildWithLedger(t, true, storagefake.New())
	require.NoError(t, err)
	require.NotNil(t, application.EnduserHandlers.Activity)

	recorder := readActivity(t, application.EnduserHandlers.Activity, "/api/me/activity")

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.JSONEq(t, `{"data":[]}`, recorder.Body.String())
}

func TestBuilderRequiresTheDomainEventOwnerReader(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "ledger enabled", false: "ledger disabled"}[enabled], func(t *testing.T) {
			store := storagefake.New()
			store.Repos.DomainEventOwners = nil

			application, err := buildWithLedger(t, enabled, store)

			require.ErrorContains(t, err, "domain event owner reader")
			assert.Nil(t, application)
		})
	}
}

func TestBuilderActivityIsNotFoundWhileTheLedgerIsDisabled(t *testing.T) {
	application, err := buildWithLedger(t, false, storagefake.New())
	require.NoError(t, err)
	require.NotNil(t, application.EnduserHandlers.Activity, "the handler is built, so the route stays registered")

	for _, target := range []string{"/api/me/activity", "/api/me/activity?foo=1", "/api/me/activity?limit=0", "/api/me/activity?cursor=garbage"} {
		recorder := readActivity(t, application.EnduserHandlers.Activity, target)

		require.Equal(t, http.StatusNotFound, recorder.Code, target)
		assert.JSONEq(t, activityUnavailableBody, recorder.Body.String(), target)
	}
}

func TestBuilderWarnsOnceWhenThePrincipalPolicyIsNotOwnerMatchable(t *testing.T) {
	for name, test := range map[string]struct {
		enabled        bool
		ownerMatchable bool
		wantWarning    bool
		wantStatus     int
	}{
		"ledger enabled, policy not owner-matchable":  {enabled: true, wantWarning: true, wantStatus: http.StatusNotFound},
		"ledger enabled, policy owner-matchable":      {enabled: true, ownerMatchable: true, wantStatus: http.StatusOK},
		"ledger disabled, policy not owner-matchable": {wantStatus: http.StatusNotFound},
		"ledger disabled, policy owner-matchable":     {ownerMatchable: true, wantStatus: http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			store := storagefake.New()
			t.Cleanup(func() { assert.NoError(t, store.Close(context.Background())) })
			var output bytes.Buffer
			builder := NewBuilder().WithConfig(domainEventsBuilderConfig(test.enabled)).WithStorage(store).
				WithLogger(slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug})))

			handler, err := builder.newActivityHandler(activityPolicyDouble{ownerMatchable: test.ownerMatchable})

			require.NoError(t, err)
			require.NotNil(t, handler)
			if test.wantWarning {
				var record map[string]any
				require.NoError(t, json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record), "exactly one record: %s", output.String())
				assert.Equal(t, "WARN", record["level"])
				assert.Equal(t, "activity is unavailable", record["msg"])
				assert.Equal(t, "activity.read.disabled", record["event"])
				assert.Equal(t, "principal_policy", record["reason"])
				assert.Len(t, record, 5, "time, level, msg, event, and reason only")
			} else {
				assert.Empty(t, output.String())
			}

			output.Reset()
			for range 2 {
				assert.Equal(t, test.wantStatus, readActivity(t, handler, "/api/me/activity").Code)
			}
			assert.Empty(t, output.String(), "the warning is written at start only")
		})
	}
}

var _ ports.PrincipalPolicy = activityPolicyDouble{}
