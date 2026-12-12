package app

import (
	"context"
	"log/slog"
	"reflect"
	"testing"

	storageadapter "github.com/agentic-identity-broker/agentic-identity-broker/internal/adapters/storage"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/capability"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/consent"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/oauth2session"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/permissionset"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/thirdparty"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
	"github.com/agentic-identity-broker/agentic-identity-broker/tests/storagefake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSplitStorageAccessors(t *testing.T) {
	expected := map[string]string{
		"UserGrants": "UserGrantRepository", "UserGrantQueries": "UserGrantQueryRepository",
		"UserSessions": "UserSessionRepository", "UserSessionQueries": "UserSessionQueryRepository",
		"ServiceSessionReferences":     "ServiceSessionReferenceCounter",
		"PermissionSetGrantReferences": "PermissionSetGrantReferenceCounter",
		"CapabilityGrantReferences":    "CapabilityGrantReferenceCounter",
	}
	for _, contract := range []reflect.Type{reflect.TypeFor[Storage](), reflect.TypeFor[*storageadapter.Adapter]()} {
		for name, result := range expected {
			t.Run(contract.String()+"/"+name, func(t *testing.T) {
				method, ok := contract.MethodByName(name)
				require.True(t, ok, "missing split storage accessor")
				require.Equal(t, 1, method.Type.NumOut())
				assert.Equal(t, result, method.Type.Out(0).Name())
			})
		}
	}
}

func TestSplitStorageConsumerWiring(t *testing.T) {
	tests := []struct {
		name        string
		constructor any
		ports       []string
	}{
		{"capability", capability.NewService, []string{"CapabilityGrantReferenceCounter"}},
		{"permission sets", permissionset.NewPermissionSetService, []string{"PermissionSetGrantReferenceCounter"}},
		{"service protection", (*thirdparty.ThirdpartyOAuth2ProviderService).WithUserSessions, []string{"ServiceSessionReferenceCounter"}},
		{"consent", consent.NewService, []string{"UserGrantRepository", "UserGrantQueryRepository", "UserSessionRepository", "UserSessionQueryRepository"}},
		{"authorization", oauth2.NewAuthorizationService, []string{"UserGrantQueryRepository", "UserSessionRepository"}},
		{"sessions", oauth2session.NewOAuth2SessionService, []string{"UserSessionRepository", "UserSessionQueryRepository", "UserSessionRefreshRepository", "UserGrantQueryRepository"}},
	}
	tracked := map[string]bool{
		"UserGrantRepository": true, "UserGrantQueryRepository": true,
		"UserSessionRepository": true, "UserSessionQueryRepository": true, "UserSessionRefreshRepository": true,
		"ServiceSessionReferenceCounter": true, "PermissionSetGrantReferenceCounter": true, "CapabilityGrantReferenceCounter": true,
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			constructor := reflect.TypeOf(test.constructor)
			var got []string
			for index := range constructor.NumIn() {
				name := constructor.In(index).Name()
				if tracked[name] {
					got = append(got, name)
				}
			}
			assert.Equal(t, test.ports, got)
		})
	}
}

type splitStorageAccessSpy struct {
	*storagefake.Storage
	calls map[string]int
}

func (s *splitStorageAccessSpy) UserGrantQueries() ports.UserGrantQueryRepository {
	s.calls["UserGrantQueries"]++
	return s.Storage.UserGrantQueries()
}

func (s *splitStorageAccessSpy) UserSessionQueries() ports.UserSessionQueryRepository {
	s.calls["UserSessionQueries"]++
	return s.Storage.UserSessionQueries()
}

func (s *splitStorageAccessSpy) ServiceSessionReferences() ports.ServiceSessionReferenceCounter {
	s.calls["ServiceSessionReferences"]++
	return s.Storage.ServiceSessionReferences()
}

func (s *splitStorageAccessSpy) PermissionSetGrantReferences() ports.PermissionSetGrantReferenceCounter {
	s.calls["PermissionSetGrantReferences"]++
	return s.Storage.PermissionSetGrantReferences()
}

func (s *splitStorageAccessSpy) CapabilityGrantReferences() ports.CapabilityGrantReferenceCounter {
	s.calls["CapabilityGrantReferences"]++
	return s.Storage.CapabilityGrantReferences()
}

func TestBuilderUsesSplitStorageAccessors(t *testing.T) {
	store := &splitStorageAccessSpy{Storage: storagefake.New(), calls: make(map[string]int)}
	application, err := NewBuilder().WithConfig(builderProtectedResourceConfig()).WithStorage(store).
		WithLogger(slog.New(slog.DiscardHandler)).Build()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, application.Shutdown(context.Background())) })
	for _, name := range []string{"UserGrantQueries", "UserSessionQueries", "ServiceSessionReferences", "PermissionSetGrantReferences", "CapabilityGrantReferences"} {
		assert.Positive(t, store.calls[name], "%s must be wired independently", name)
	}
}
