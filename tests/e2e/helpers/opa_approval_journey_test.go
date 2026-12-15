package helpers

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

func TestOPAApprovalJourneyCredentialSplitAndChronology(t *testing.T) {
	steps := OPAApprovalJourney("signed-subject", "signed-gateway")
	require.Len(t, steps, 6)
	statuses := []int{201, 200, 200, 304, 401, 401}
	for index, step := range steps {
		require.Equal(t, statuses[index], step.StatusCode)
		require.Equal(t, index < 4, step.PolicyAllowed)
		request, err := step.Request(context.Background(), fixtures.OPATokenExchangePublicURL, `"observed-version"`)
		require.NoError(t, err)
		if request.Method == http.MethodPost {
			require.Equal(t, "Bearer signed-subject", request.Header.Get("Authorization"))
			require.Equal(t, "signed-gateway", request.Header.Get("X-Client-Assertion"))
			raw, err := io.ReadAll(request.Body)
			require.NoError(t, err)
			require.NoError(t, request.Body.Close())
			invocation := "inventory-call-1"
			if index == 4 {
				invocation = "inventory-call-2"
			}
			require.Contains(t, string(raw), invocation)
			require.Contains(t, string(raw), `"tool_name":"inventory.read"`)
		} else {
			require.Equal(t, "Bearer signed-gateway", request.Header.Get("Authorization"))
			require.Empty(t, request.Header.Get("X-Client-Assertion"))
			require.Equal(t, "alice@example.com", request.URL.Query().Get("principal"))
			require.Equal(t, "1", request.Header.Get("X-Long-Poll-Timeout"))
			if index == 3 || index == 5 {
				require.Equal(t, `"observed-version"`, request.Header.Get("If-None-Match"))
			} else {
				require.Empty(t, request.Header.Get("If-None-Match"))
			}
		}
	}
}
