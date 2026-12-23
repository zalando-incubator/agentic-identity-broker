package helpers

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestOPABundleServerControlledAdmission(t *testing.T) {
	server := NewOPABundleServer()
	defer server.Close()
	require.NoError(t, server.Publish("governance", OPABundle{Revision: "r1", Modules: map[string]string{"/policy.rego": "package test\nresult := true"}}))
	release := make(chan struct{})
	server.SetGate(release)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL()+"/"+server.Resource("governance"), nil)
	require.NoError(t, err)
	response, err := http.DefaultClient.Do(request)
	if response != nil {
		require.NoError(t, response.Body.Close())
	}
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 1, server.Requests("governance"))
	close(release)
	response, err = http.Get(server.URL() + "/" + server.Resource("governance"))
	require.NoError(t, err)
	defer func() { require.NoError(t, response.Body.Close()) }()
	require.Equal(t, http.StatusOK, response.StatusCode)
	raw, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NotEmpty(t, raw)
	require.NotEmpty(t, response.Header.Get("ETag"))
}
