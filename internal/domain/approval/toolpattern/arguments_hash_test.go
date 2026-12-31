package toolpattern

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decodeArguments(t *testing.T, document string, keepNumbers bool) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader([]byte(document)))
	if keepNumbers {
		decoder.UseNumber()
	}
	var arguments map[string]any
	require.NoError(t, decoder.Decode(&arguments))
	return arguments
}

func TestArgumentsHash_EqualNumbersHaveOneHash(t *testing.T) {
	want := ArgumentsHash(map[string]any{"n": 1.0, "nested": []any{map[string]any{"m": 1.0}}})
	for _, number := range []string{"1", "1.0", "1e0", "10e-1"} {
		document := `{"n":` + number + `,"nested":[{"m":` + number + `}]}`
		assert.Equal(t, want, ArgumentsHash(decodeArguments(t, document, true)), "ExtProc decoder: %s", number)
		assert.Equal(t, want, ArgumentsHash(decodeArguments(t, document, false)), "broker decoder: %s", number)
	}
	assert.NotEqual(t, want, ArgumentsHash(decodeArguments(t, `{"n":"1","nested":[{"m":1}]}`, true)))
	assert.NotEqual(t, want, ArgumentsHash(decodeArguments(t, `{"n":1,"nested":[{"m":1}],"added":1}`, true)))
}

func TestArgumentsHash_KeepsTheHashOfStoredApprovals(t *testing.T) {
	for _, document := range []string{
		`{}`,
		`{"file_id":"1Zx9QpL0aB3","role":"editor","transfer_ownership":false}`,
		`{"text":"<b>&</b> ü \u2028","empty":null,"list":[1,2.5,-0.0,1e21,1e-7,12345678901234567890]}`,
		`{"nested":{"b":{"z":1,"a":[]},"a":{}}}`,
	} {
		arguments := decodeArguments(t, document, false)
		encoded, err := json.Marshal(arguments)
		require.NoError(t, err)
		sum := sha256.Sum256(encoded)
		assert.Equal(t, hex.EncodeToString(sum[:]), ArgumentsHash(arguments), document)
	}
	sum := sha256.Sum256([]byte("null"))
	assert.Equal(t, hex.EncodeToString(sum[:]), ArgumentsHash(nil))
}
