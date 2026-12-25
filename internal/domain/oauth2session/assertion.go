package oauth2session

import (
	"crypto"
	"time"
)

// assertionKey signs the assertions of one service account.
type assertionKey struct {
	signer    crypto.Signer
	algorithm string
	keyID     string
}

// assertionClaims are the claims that differ per credential format. Empty members are omitted.
type assertionClaims struct {
	issuer   string
	subject  string
	audience string
	scope    string
	// audienceString states aud as one string instead of a one-element array.
	audienceString bool
}

func (k assertionKey) sign(assertionClaims, time.Time) (string, error) {
	return "", nil
}
