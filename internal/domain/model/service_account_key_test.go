package model

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestRSAKey(t testing.TB, bits int) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	require.NoError(t, err)
	return key
}

func newTestECKey(t testing.TB, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	require.NoError(t, err)
	return key
}

func pkcs8TestPEM(t testing.TB, key any) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)
	return testPEM("PRIVATE KEY", der)
}

func sec1TestPEM(t testing.TB, key *ecdsa.PrivateKey) string {
	t.Helper()
	der, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)
	return testPEM("EC PRIVATE KEY", der)
}

func testPEM(blockType string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

func TestParseServiceAccountPrivateKey_Accepts(t *testing.T) {
	rsaKey, ecKey := newTestRSAKey(t, 2048), newTestECKey(t, elliptic.P256())
	pkcs8 := pkcs8TestPEM(t, rsaKey)
	for _, tc := range []struct {
		name, pem, algorithm string
		public               crypto.PublicKey
	}{
		{"RSA PKCS#8", pkcs8, "RS256", rsaKey.Public()},
		{"RSA PKCS#1", testPEM("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey)), "RS256", rsaKey.Public()},
		{"EC PKCS#8", pkcs8TestPEM(t, ecKey), "ES256", ecKey.Public()},
		{"EC SEC1", sec1TestPEM(t, ecKey), "ES256", ecKey.Public()},
		{"surrounding white space", "\n " + pkcs8 + "\r\n", "RS256", rsaKey.Public()},
		{"no final line break", strings.TrimSpace(pkcs8), "RS256", rsaKey.Public()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer, algorithm, err := ParseServiceAccountPrivateKey(tc.pem)
			require.NoError(t, err)
			assert.Equal(t, tc.algorithm, algorithm)
			assert.Equal(t, tc.public, signer.Public())
		})
	}
}

func TestParseServiceAccountPrivateKey_Refuses(t *testing.T) {
	rsaKey, ecKey := newTestRSAKey(t, 2048), newTestECKey(t, elliptic.P256())
	valid := pkcs8TestPEM(t, rsaKey)
	pkcs1 := x509.MarshalPKCS1PrivateKey(rsaKey)
	publicDER, err := x509.MarshalPKIXPublicKey(rsaKey.Public())
	require.NoError(t, err)
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	encrypted := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: pkcs1,
		Headers: map[string]string{"Proc-Type": "4,ENCRYPTED", "DEK-Info": "AES-256-CBC,00"}}))
	for _, tc := range []struct {
		name, pem string
		want      error
	}{
		{"empty", "", ErrPrivateKeyMalformed},
		{"no PEM", "no key at all", ErrPrivateKeyMalformed},
		{"text before the block", "Bag Attributes\n" + valid, ErrPrivateKeyMalformed},
		{"text after the block", valid + "trailing", ErrPrivateKeyMalformed},
		{"two blocks", valid + pkcs8TestPEM(t, ecKey), ErrPrivateKeyMalformed},
		{"unreadable block before a valid one", "-----BEGIN PRIVATE KEY-----\n!\n-----END PRIVATE KEY-----\n" + valid, ErrPrivateKeyMalformed},
		{"legacy encrypted PEM", encrypted, ErrPrivateKeyMalformed},
		{"PKCS#8 encrypted PEM", testPEM("ENCRYPTED PRIVATE KEY", pkcs1), ErrPrivateKeyMalformed},
		{"public key", testPEM("PUBLIC KEY", publicDER), ErrPrivateKeyMalformed},
		{"certificate", testPEM("CERTIFICATE", pkcs1), ErrPrivateKeyMalformed},
		{"block type of another encoding", testPEM("EC PRIVATE KEY", pkcs1), ErrPrivateKeyMalformed},
		{"undecodable DER", testPEM("PRIVATE KEY", []byte("nope")), ErrPrivateKeyMalformed},
		{"RSA below 2048 bits", pkcs8TestPEM(t, newTestRSAKey(t, 1024)), ErrPrivateKeyUnsupported},
		{"EC P-384", pkcs8TestPEM(t, newTestECKey(t, elliptic.P384())), ErrPrivateKeyUnsupported},
		{"EC P-224 in SEC1", sec1TestPEM(t, newTestECKey(t, elliptic.P224())), ErrPrivateKeyUnsupported},
		{"Ed25519", pkcs8TestPEM(t, edKey), ErrPrivateKeyUnsupported},
		{"one byte over the limit", valid + strings.Repeat("\n", ServiceAccountPrivateKeyMaxBytes+1-len(valid)), ErrPrivateKeyTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signer, algorithm, err := ParseServiceAccountPrivateKey(tc.pem)
			require.Equal(t, tc.want, err, "the constant reason without a library error")
			assert.Nil(t, signer)
			assert.Empty(t, algorithm)
		})
	}
	atLimit := valid + strings.Repeat("\n", ServiceAccountPrivateKeyMaxBytes-len(valid))
	_, _, err = ParseServiceAccountPrivateKey(atLimit)
	require.NoError(t, err)
}

func TestKeyFingerprint(t *testing.T) {
	rsaKey, ecKey := newTestRSAKey(t, 2048), newTestECKey(t, elliptic.P256())
	fingerprint := func(pemText string) string {
		signer, _, err := ParseServiceAccountPrivateKey(pemText)
		require.NoError(t, err)
		value, err := KeyFingerprint(signer.Public())
		require.NoError(t, err)
		assert.Regexp(t, `^SHA256:[A-Za-z0-9+/]{43}$`, value)
		return value
	}
	first := fingerprint(pkcs8TestPEM(t, rsaKey))
	assert.Equal(t, first, fingerprint(testPEM("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey))), "the PEM form does not matter")
	assert.Equal(t, fingerprint(pkcs8TestPEM(t, ecKey)), fingerprint(sec1TestPEM(t, ecKey)))
	assert.NotEqual(t, first, fingerprint(pkcs8TestPEM(t, newTestRSAKey(t, 2048))))
	_, err := KeyFingerprint("no key")
	require.Error(t, err)
}

func FuzzParseServiceAccountPrivateKey(f *testing.F) {
	f.Add(pkcs8TestPEM(f, newTestECKey(f, elliptic.P256())))
	f.Add("-----BEGIN PRIVATE KEY-----\n-----END PRIVATE KEY-----")
	f.Add("")
	f.Fuzz(func(t *testing.T, input string) {
		signer, algorithm, err := ParseServiceAccountPrivateKey(input)
		if (err == nil) != (signer != nil) || (err == nil) != (algorithm != "") {
			t.Fatalf("inconsistent result: signer %v, algorithm %q, error %v", signer != nil, algorithm, err)
		}
		if err != nil && len(input) > 60 && strings.Contains(err.Error(), input) {
			t.Fatal("the error quotes the input")
		}
	})
}
