package model

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"strings"
)

// Limits and signature algorithms of a service account's private key.
const (
	// ServiceAccountPrivateKeyMaxBytes is the upper bound of a submitted PEM, checked before parsing.
	ServiceAccountPrivateKeyMaxBytes = 16384
	serviceAccountRSAMinBits         = 2048

	// AlgorithmRS256 is the algorithm of an RSA key.
	AlgorithmRS256 = "RS256"
	// AlgorithmES256 is the algorithm of an EC P-256 key.
	AlgorithmES256 = "ES256"
)

// Refusals of a private key. They are constant and never quote the key or a library error.
var (
	ErrPrivateKeyTooLarge    = errors.New("private key is too large")
	ErrPrivateKeyMalformed   = errors.New("private key is not one unencrypted PEM private key")
	ErrPrivateKeyUnsupported = errors.New("private key is neither an RSA key of at least 2048 bits nor an EC P-256 key")
)

const pemBegin = "-----BEGIN "

// ParseServiceAccountPrivateKey parses one unencrypted PEM private key in PKCS#8, PKCS#1 or SEC1
// form and returns it with the only algorithm it signs: RS256 for an RSA key of at least 2048
// bits, ES256 for an EC P-256 key.
func ParseServiceAccountPrivateKey(pemText string) (crypto.Signer, string, error) {
	if len(pemText) > ServiceAccountPrivateKeyMaxBytes {
		return nil, "", ErrPrivateKeyTooLarge
	}
	// pem.Decode skips text and unreadable blocks before the block it returns.
	text := strings.TrimSpace(pemText)
	if !strings.HasPrefix(text, pemBegin) || strings.Count(text, pemBegin) != 1 {
		return nil, "", ErrPrivateKeyMalformed
	}
	block, rest := pem.Decode([]byte(text))
	if block == nil || len(rest) != 0 || block.Headers["Proc-Type"] != "" || block.Headers["DEK-Info"] != "" {
		return nil, "", ErrPrivateKeyMalformed
	}
	defer clear(block.Bytes)
	var key any
	var err error
	switch block.Type {
	case "PRIVATE KEY":
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	case "RSA PRIVATE KEY":
		key, err = x509.ParsePKCS1PrivateKey(block.Bytes)
	case "EC PRIVATE KEY":
		key, err = x509.ParseECPrivateKey(block.Bytes)
	default:
		return nil, "", ErrPrivateKeyMalformed
	}
	if err != nil {
		return nil, "", ErrPrivateKeyMalformed
	}
	switch key := key.(type) {
	case *rsa.PrivateKey:
		if key.N.BitLen() < serviceAccountRSAMinBits {
			return nil, "", ErrPrivateKeyUnsupported
		}
		if key.Validate() != nil {
			return nil, "", ErrPrivateKeyMalformed
		}
		return key, AlgorithmRS256, nil
	case *ecdsa.PrivateKey:
		if key.Curve != elliptic.P256() {
			return nil, "", ErrPrivateKeyUnsupported
		}
		return key, AlgorithmES256, nil
	default:
		return nil, "", ErrPrivateKeyUnsupported
	}
}

// KeyFingerprint returns the fingerprint of a public key: "SHA256:" and the unpadded standard
// base64 SHA-256 digest of its DER SubjectPublicKeyInfo. Equal keys have equal fingerprints.
func KeyFingerprint(key crypto.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		return "", errors.New("public key cannot be encoded")
	}
	digest := sha256.Sum256(der)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:]), nil
}
