package oauth2session

import (
	"log/slog"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"golang.org/x/sync/singleflight"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/model"
	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// TestServiceAccountSessionServiceDependencyAllowList keeps the service away from human state:
// a new dependency, such as a human session revoker, a refresh-token, authorization-code,
// approval or ledger port, fails this test until the principal-state inventory admits it.
func TestServiceAccountSessionServiceDependencyAllowList(t *testing.T) {
	allowed := map[reflect.Type]bool{
		reflect.TypeFor[ports.ServiceAccountSessionRepository]():          true,
		reflect.TypeFor[ServiceAccountReader]():                           true,
		reflect.TypeFor[ports.AgentServiceAccountLinkLoader]():            true,
		reflect.TypeFor[ports.EncryptionPort]():                           true,
		reflect.TypeFor[map[model.ServiceAccountKind]TokenSource]():       true,
		reflect.TypeFor[ports.ServiceAccountLastTokenRequestRepository](): true,
		reflect.TypeFor[func() time.Time]():                               true,
		reflect.TypeFor[*slog.Logger]():                                   true,
		reflect.TypeFor[singleflight.Group]():                             true,
	}
	service := reflect.TypeFor[ServiceAccountSessionService]()
	for i := range service.NumField() {
		field := service.Field(i)
		assert.True(t, allowed[field.Type], "ServiceAccountSessionService.%s has a dependency outside the allow-list: %s", field.Name, field.Type)
	}
	allowedForSources := map[reflect.Type]bool{
		reflect.TypeFor[ports.EncryptionPort](): true,
		reflect.TypeFor[*http.Client]():         true,
		reflect.TypeFor[ServiceReader]():        true,
		reflect.TypeFor[func() time.Time]():     true,
		reflect.TypeFor[bool]():                 true,
	}
	for _, source := range []reflect.Type{reflect.TypeFor[JWTBearerSource](), reflect.TypeFor[ClientCredentialsSource]()} {
		for i := range source.NumField() {
			field := source.Field(i)
			assert.True(t, allowedForSources[field.Type], "%s.%s has a dependency outside the allow-list: %s", source.Name(), field.Name, field.Type)
		}
	}
	services := reflect.TypeFor[ServiceReader]()
	assert.Equal(t, 1, services.NumMethod(), "the service reader reads one service and writes nothing")
	reader := reflect.TypeFor[ServiceAccountReader]()
	assert.Equal(t, 1, reader.NumMethod(), "the account reader reads one account and writes nothing")
	links := reflect.TypeFor[ports.AgentServiceAccountLinkLoader]()
	assert.Equal(t, 1, links.NumMethod(), "the link loader reads links and writes nothing")
	sessions := reflect.TypeFor[ports.ServiceAccountSessionRepository]()
	for i := range sessions.NumMethod() {
		assert.Contains(t, []string{"FindByAgentAndService", "WithLockedServiceAccountSession"}, sessions.Method(i).Name)
	}
	outcomes := reflect.TypeFor[ports.ServiceAccountLastTokenRequestRepository]()
	for i := range outcomes.NumMethod() {
		assert.Contains(t, []string{"RecordTokenSuccess", "RecordTokenFailure"}, outcomes.Method(i).Name)
	}
}
