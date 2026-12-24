package tokenexchange

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

// TestAgentSubjectReaderDependencyAllowList keeps the resolver's agent-subject branch to the
// agent grant, the agent definition with its account links and the credential-free ceiling reader. An encryption port, a
// credential-returning account reader or any human, refresh-token, approval or ledger dependency
// fails this test.
func TestAgentSubjectReaderDependencyAllowList(t *testing.T) {
	allowed := map[reflect.Type]bool{
		reflect.TypeFor[ports.AgentGrantReader]():              true,
		reflect.TypeFor[ports.AgentDefinitionSnapshotReader](): true,
		reflect.TypeFor[ports.ServiceAccountCeilingReader]():   true,
		reflect.TypeFor[func() time.Time]():                    true,
	}
	readers := reflect.TypeFor[agentSubjectReaders]()
	for i := range readers.NumField() {
		field := readers.Field(i)
		assert.True(t, allowed[field.Type], "agentSubjectReaders.%s has a dependency outside the allow-list: %s", field.Name, field.Type)
	}
	grants := reflect.TypeFor[ports.AgentGrantReader]()
	assert.Equal(t, 1, grants.NumMethod(), "the agent grant is read, never written, at request time")
	definitions := reflect.TypeFor[ports.AgentDefinitionSnapshotReader]()
	assert.Equal(t, 1, definitions.NumMethod(), "the agent definition is read, never written, at request time")
	ceilings := reflect.TypeFor[ports.ServiceAccountCeilingReader]()
	assert.Equal(t, 1, ceilings.NumMethod(), "the ceiling reader has no credential-returning method")
	assert.Equal(t, "GetCeilings", ceilings.Method(0).Name)
}
