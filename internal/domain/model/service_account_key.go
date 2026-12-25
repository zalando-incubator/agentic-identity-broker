package model

import (
	"crypto"
)

// ParseServiceAccountPrivateKey parses a private key and returns it with its algorithm.
func ParseServiceAccountPrivateKey(string) (crypto.Signer, string, error) {
	return nil, "", nil
}

// KeyFingerprint returns the fingerprint of a public key.
func KeyFingerprint(crypto.PublicKey) (string, error) {
	return "", nil
}
