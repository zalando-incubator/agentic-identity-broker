package toolpattern

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// ArgumentsHash returns the SHA-256 hash that identifies the exact arguments of a tool call. Equal
// arguments have one hash also if a decoder kept their numbers as text, for example 1 and 1.0.
func ArgumentsHash(arguments map[string]any) string {
	canonical, err := json.Marshal(arguments)
	if err != nil {
		canonical = []byte("{}")
	}
	var normalized map[string]any
	if json.Unmarshal(canonical, &normalized) == nil {
		if encoded, err := json.Marshal(normalized); err == nil {
			canonical = encoded
		}
	}
	hash := sha256.Sum256(canonical)
	return hex.EncodeToString(hash[:])
}
