package integration_test

import (
	"testing"

	"github.com/dlclark/regexp2"
	"github.com/getkin/kin-openapi/openapi3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ecmaPattern compiles schema patterns with ECMAScript semantics, which OpenAPI 3.0 uses;
// Go's regexp rejects valid ECMAScript constructs such as lookahead.
type ecmaPattern struct{ expression *regexp2.Regexp }

func (p ecmaPattern) MatchString(value string) bool {
	matched, err := p.expression.MatchString(value)
	return err == nil && matched
}

func compileECMAPattern(expression string) (openapi3.RegexMatcher, error) {
	compiled, err := regexp2.Compile(expression, regexp2.ECMAScript)
	if err != nil {
		return nil, err
	}
	return ecmaPattern{expression: compiled}, nil
}

func TestOpenAPIDocumentsAreValid(t *testing.T) {
	for _, path := range []string{"../../api/admin/openapi.yaml", "../../api/enduser/openapi.yaml"} {
		t.Run(path, func(t *testing.T) {
			loader := openapi3.NewLoader()
			document, err := loader.LoadFromFile(path)
			require.NoError(t, err)
			assert.Equal(t, "3.0.3", document.OpenAPI)
			assert.NoError(t, document.Validate(loader.Context,
				openapi3.EnableMultiError(),
				openapi3.SetRegexCompiler(compileECMAPattern),
			))
		})
	}
}
