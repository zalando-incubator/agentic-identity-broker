package opa

import (
	"testing"

	"github.com/open-policy-agent/opa/v1/ast"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/ports"
)

func compileSources(t *testing.T, sources map[string]string) (*candidateCompilation, *rejection) {
	t.Helper()
	modules, rej := parseModules(sources)
	require.Nil(t, rej)
	return compileCandidate(modules)
}

func TestRestrictedCapabilitiesRejectEveryRemovedBuiltin(t *testing.T) {
	calls := map[string]string{
		"http.send":              `http.send({"method": "GET", "url": "http://127.0.0.1:1"})`,
		"net.lookup_ip_addr":     `net.lookup_ip_addr("example.com")`,
		"opa.runtime":            `opa.runtime()`,
		"rand.intn":              `rand.intn("seed", 10)`,
		"uuid.rfc4122":           `uuid.rfc4122("seed")`,
		"io.jwt.encode_sign":     `io.jwt.encode_sign({"alg": "HS256"}, {}, {"kty": "oct", "k": "AA"})`,
		"io.jwt.encode_sign_raw": `io.jwt.encode_sign_raw("{}", "{}", "{}")`,
		"json.verify_schema":     `json.verify_schema({})`,
		"json.match_schema":      `json.match_schema({}, {})`,
	}
	require.Len(t, calls, 9)
	for builtin, call := range calls {
		t.Run(builtin, func(t *testing.T) {
			_, rej := compileSources(t, map[string]string{
				"/decision.rego":  "package aib.broker.impersonation\n\nimport rego.v1\n\ndefault result := {\"action\": \"deny\"}\n",
				"/unreached.rego": "package helpers\n\nimport rego.v1\n\nunused := " + call + "\n",
			})
			require.NotNil(t, rej, "a call in an unreachable module still rejects the candidate")
			assert.Equal(t, reasonProhibitedBuiltin, rej.reason)
			assert.Equal(t, builtin, rej.builtin)
		})
	}
}

func TestRemovedBuiltinInsidePrintRejectsTheCandidate(t *testing.T) {
	_, rej := compileSources(t, map[string]string{
		"/decision.rego": "package aib.broker.impersonation\n\nimport rego.v1\n\ndefault result := {\"action\": \"deny\"}\n\n" +
			"result := {\"action\": \"allow\"} if {\n\tprint(http.send({\"method\": \"GET\", \"url\": \"http://127.0.0.1:1\"}))\n\ttrue\n}\n",
	})
	require.NotNil(t, rej, "print statements are erased before the compiler checks functions")
	assert.Equal(t, reasonProhibitedBuiltin, rej.reason)
	assert.Equal(t, "http.send", rej.builtin)
	assert.Equal(t, "/decision.rego", rej.module)
}

func TestImportAliasNamedLikeARemovedBuiltinIsAllowed(t *testing.T) {
	compiled, rej := compileSources(t, map[string]string{
		"/helpers.rego": "package helpers\n\nimport rego.v1\n\nsend(x) := x\n",
		"/decision.rego": "package aib.broker.impersonation\n\nimport rego.v1\nimport data.helpers as http\n\n" +
			"default result := {\"action\": \"deny\"}\n\nresult := {\"action\": \"allow\"} if http.send(true)\n",
	})
	require.Nil(t, rej, "the call resolves to data.helpers.send, not the removed built-in")
	require.NotNil(t, compiled)
}

func TestRestrictedCapabilitiesMatchCurrentOPANondeterminism(t *testing.T) {
	caps, removed := restrictedCapabilities()
	kept := map[string]bool{}
	for _, builtin := range caps.Builtins {
		kept[builtin.Name] = true
	}
	exceptions := map[string]bool{"time.now_ns": true, "io.jwt.decode_verify": true}
	assert.Equal(t, exceptions, clockBuiltins, "adding exceptions changes the security contract")
	for _, builtin := range ast.CapabilitiesForThisVersion().Builtins {
		prohibited := builtin.Nondeterministic && !exceptions[builtin.Name]
		assert.Equal(t, prohibited, removed[builtin.Name], builtin.Name)
		assert.Equal(t, !prohibited, kept[builtin.Name], builtin.Name)
	}
	for name := range exceptions {
		assert.True(t, kept[name], name)
	}
}

func TestRestrictedCapabilitiesKeepClockBuiltins(t *testing.T) {
	compiled, rej := compileSources(t, map[string]string{
		"/decision.rego": "package aib.broker.impersonation\n\nimport rego.v1\n\n" +
			"now := time.now_ns()\n\nverified := io.jwt.decode_verify(\"a.b.c\", {\"secret\": \"x\"})\n\n" +
			"default result := {\"action\": \"deny\"}\n\nresult := {\"action\": \"allow\"} if {\n\tprint(\"never emitted\")\n\tnow > 0\n}\n",
	})
	require.Nil(t, rej)
	require.NotNil(t, compiled)
}

func TestCompileFailuresOtherThanRemovedBuiltinsAreCompileFailed(t *testing.T) {
	for name, source := range map[string]string{
		"unknown function": "package p\n\nimport rego.v1\n\nx := not_a_builtin(1)\n",
		"type error":       "package p\n\nimport rego.v1\n\nx := 1 + \"a\"\n",
		"recursion":        "package p\n\nimport rego.v1\n\na if b\n\nb if a\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, rej := compileSources(t, map[string]string{"/p.rego": source})
			require.NotNil(t, rej)
			assert.Equal(t, reasonCompileFailed, rej.reason)
			assert.Empty(t, rej.builtin)
		})
	}
	_, rej := parseModules(map[string]string{"/p.rego": "package p\n\nx := {"})
	require.NotNil(t, rej)
	assert.Equal(t, reasonCompileFailed, rej.reason)
}

func TestDecisionPresenceUsesExactRuleLookup(t *testing.T) {
	compiled, rej := compileSources(t, map[string]string{
		"/defined.rego": "package company.impersonation\n\nimport rego.v1\n\ndefault result := {\"action\": \"deny\"}\n",
		"/nested.rego":  "package company.nested.result\n\nimport rego.v1\n\nallow := true\n",
	})
	require.Nil(t, rej)
	present := compiled.decisionPresence([]ports.PolicyDecisionRef{
		{Name: "defined", Package: "company.impersonation", Decision: "result"},
		{Name: "nested-only", Package: "company.nested", Decision: "result"},
		{Name: "data-only", Package: "governance", Decision: "agents"},
		{Name: "missing", Package: "aib.broker.impersonation", Decision: "result"},
	})
	assert.Equal(t, map[string]bool{"defined": true, "nested-only": false, "data-only": false, "missing": false}, present)
}
