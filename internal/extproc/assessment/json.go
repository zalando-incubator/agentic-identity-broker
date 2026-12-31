package assessment

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"math"
	"strconv"
)

var errInvalidJSON = errors.New("invalid JSON document")

// decodeObject decodes one JSON object by its exact member names. A struct field would also match
// a member with a different case. Two members with one name do not show which value applies, so the
// object is not valid.
func decodeObject(document []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(document))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errInvalidJSON
	}
	members := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		name, isString := token.(string)
		if _, duplicate := members[name]; err != nil || !isString || duplicate {
			return nil, errInvalidJSON
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, errInvalidJSON
		}
		members[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, errInvalidJSON
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errInvalidJSON
	}
	return members, nil
}

func present(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// decodeString rejects invalid UTF-8 and invalid Unicode escapes, which json.Unmarshal replaces.
func decodeString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' || !jsontext.Value(raw).IsValid() {
		return "", false
	}
	var value string
	err := json.Unmarshal(raw, &value)
	return value, err == nil
}

func decodeNumber(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return 0, false
	}
	value, err := strconv.ParseFloat(string(raw), 64)
	return value, err == nil && !math.IsInf(value, 0)
}

func decodeList(raw json.RawMessage) ([]json.RawMessage, bool) {
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var values []json.RawMessage
	err := json.Unmarshal(raw, &values)
	return values, err == nil
}

// canonicalJSON encodes value without HTML escapes, with sorted map keys and the numbers of the source.
func canonicalJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// canonicalObject rejects two members with one name and invalid UTF-8 at each depth.
func canonicalObject(raw json.RawMessage) (json.RawMessage, error) {
	if !jsontext.Value(raw).IsValid() {
		return nil, errInvalidJSON
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil || value == nil {
		return nil, errInvalidJSON
	}
	return canonicalJSON(value)
}
