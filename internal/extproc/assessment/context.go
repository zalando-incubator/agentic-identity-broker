package assessment

import (
	"errors"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/extproc/config"
)

var errContextTooLarge = errors.New("assessment context is larger than its limit")

// contextDocument is the only text about a call that the model gets. The author of each section
// is fixed: the operator, the gateway metadata, the tool server, and the caller.
type contextDocument struct {
	Organization organizationSection `json:"organization"`
	Server       serverSection       `json:"server"`
	Tool         toolDocument        `json:"tool"`
	Call         callSection         `json:"call"`
}

type organizationSection struct {
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	InternalDomains []string `json:"internal_domains"`
}

type serverSection struct {
	Name string `json:"name"`
}

type callSection struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func buildContext(organization config.AssessmentOrganizationConfig, server string, definition toolDefinition, arguments map[string]any, limit int) ([]byte, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	document, err := canonicalJSON(contextDocument{
		Organization: organizationSection(organization),
		Server:       serverSection{Name: server},
		Tool:         definition.document(),
		Call:         callSection{Name: definition.name, Arguments: arguments},
	})
	if err != nil {
		return nil, err
	}
	if len(document) > limit {
		return nil, errContextTooLarge
	}
	return document, nil
}
