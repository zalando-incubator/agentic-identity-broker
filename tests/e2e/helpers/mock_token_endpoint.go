package helpers

import (
	"crypto"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/lestrrat-go/jwx/v4/jwa"
	"github.com/lestrrat-go/jwx/v4/jws"
)

// Grant and assertion types of the token requests in
// specs/20261223-194058-signed-assertions-client-credentials/contracts/token-request.md.
const (
	JWTBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer" // #nosec G101 -- RFC 7523 grant type URI, not a credential.

	// ProviderErrorDescription is the free-text description of every error the mock answers. The
	// broker must never repeat it.
	ProviderErrorDescription = "SYNTHETIC-PROVIDER-DESCRIPTION Invalid JWT Signature."
)

// TokenRequest is one request a token endpoint received.
type TokenRequest struct {
	Path          string
	Form          url.Values
	Authorization string
	// Assertion is the assertion or client assertion as sent, or empty.
	Assertion string
	// Header and Claims are those of the assertion. They are set only when its signature verifies
	// with the registered key of its kid.
	Header map[string]any
	Claims map[string]any
	// VerifyError says why the assertion did not verify.
	VerifyError error
}

// TokenAnswer is a scripted answer of the mock token endpoint.
type TokenAnswer struct {
	Status   int
	Location string
	Body     string
}

// TokenSuccess answers with a token. Members overrides or, with a nil value, removes members of
// {"access_token", "token_type": "Bearer", "expires_in": 3599}.
func TokenSuccess(accessToken string, members map[string]any) TokenAnswer {
	body := map[string]any{"access_token": accessToken, "token_type": "Bearer", "expires_in": 3599}
	for name, value := range members {
		if value == nil {
			delete(body, name)
			continue
		}
		body[name] = value
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		panic(fmt.Sprintf("marshal token answer: %v", err))
	}
	return TokenAnswer{Status: http.StatusOK, Body: string(encoded)}
}

// TokenFailure answers with an OAuth error and ProviderErrorDescription.
func TokenFailure(status int, code string) TokenAnswer {
	encoded, err := json.Marshal(map[string]string{"error": code, "error_description": ProviderErrorDescription})
	if err != nil {
		panic(fmt.Sprintf("marshal token failure: %v", err))
	}
	return TokenAnswer{Status: status, Body: string(encoded)}
}

type registeredAssertionKey struct {
	algorithm jwa.SignatureAlgorithm
	key       crypto.PublicKey
}

// MockTokenEndpoint is a provider's token endpoint on loopback. It records every request and
// verifies assertions with the registered public keys. An assertion that does not verify is
// answered with invalid_grant, as Google answers for a deleted key. Every other request gets the
// scripted answer, or a new token per request when none is scripted.
type MockTokenEndpoint struct {
	mu       sync.Mutex
	address  string
	server   *http.Server
	keys     map[string]registeredAssertionKey
	requests []TokenRequest
	answer   func(TokenRequest) TokenAnswer
	issued   []string
}

// NewMockTokenEndpoint starts the endpoint.
func NewMockTokenEndpoint() (*MockTokenEndpoint, error) {
	m := &MockTokenEndpoint{keys: map[string]registeredAssertionKey{}}
	return m, m.listen("127.0.0.1:0")
}

func (m *MockTokenEndpoint) listen(address string) error {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	server := &http.Server{Handler: http.HandlerFunc(m.serve), ReadHeaderTimeout: 5 * time.Second}
	m.mu.Lock()
	m.address, m.server = listener.Addr().String(), server
	m.mu.Unlock()
	go func() { _ = server.Serve(listener) }()
	return nil
}

// URL returns the token endpoint of the named provider.
func (m *MockTokenEndpoint) URL(provider string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return "http://" + m.address + "/" + provider + "/token"
}

// Stop closes the listener and every connection, so the endpoint is unreachable.
func (m *MockTokenEndpoint) Stop() error {
	m.mu.Lock()
	server := m.server
	m.mu.Unlock()
	return server.Close()
}

// Restart listens again on the same address after Stop.
func (m *MockTokenEndpoint) Restart() error {
	m.mu.Lock()
	address := m.address
	m.mu.Unlock()
	return m.listen(address)
}

// RegisterKey makes the public key known under its key ID. An earlier key of that ID is replaced.
func (m *MockTokenEndpoint) RegisterKey(keyID, algorithm string, key crypto.PublicKey) error {
	parsed, ok := jwa.LookupSignatureAlgorithm(algorithm)
	if !ok {
		return fmt.Errorf("unknown algorithm %q", algorithm)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[keyID] = registeredAssertionKey{algorithm: parsed, key: key}
	return nil
}

// RemoveKey makes the provider forget a key, so that its assertions no longer verify.
func (m *MockTokenEndpoint) RemoveKey(keyID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.keys, keyID)
}

// Answer scripts the answer of every following request; nil restores the default.
func (m *MockTokenEndpoint) Answer(answer func(TokenRequest) TokenAnswer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answer = answer
}

// AnswerWith scripts one constant answer.
func (m *MockTokenEndpoint) AnswerWith(answer TokenAnswer) {
	m.Answer(func(TokenRequest) TokenAnswer { return answer })
}

// Requests returns the recorded requests in order.
func (m *MockTokenEndpoint) Requests() []TokenRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]TokenRequest(nil), m.requests...)
}

// Sensitive returns every value of the exchange with the broker that no signal may hold: the
// assertions and Authorization headers received and the tokens and descriptions answered.
func (m *MockTokenEndpoint) Sensitive() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	values := append([]string{ProviderErrorDescription}, m.issued...)
	for _, request := range m.requests {
		if request.Assertion != "" {
			values = append(values, request.Assertion)
		}
		if _, credentials, found := strings.Cut(request.Authorization, " "); found {
			values = append(values, credentials)
		}
	}
	return values
}

func (m *MockTokenEndpoint) serve(w http.ResponseWriter, r *http.Request) {
	request := TokenRequest{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err == nil {
		request.Form, err = url.ParseQuery(string(body))
	}
	if err != nil || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		m.write(w, TokenFailure(http.StatusBadRequest, "invalid_request"))
		return
	}
	request.Assertion = request.Form.Get("assertion")
	if request.Assertion == "" {
		request.Assertion = request.Form.Get("client_assertion")
	}

	m.mu.Lock()
	if request.Assertion != "" {
		request.Header, request.Claims, request.VerifyError = m.verify(request.Assertion)
	}
	m.requests = append(m.requests, request)
	count, script := len(m.requests), m.answer
	m.mu.Unlock()

	var answer TokenAnswer
	switch {
	case request.VerifyError != nil:
		answer = TokenFailure(http.StatusBadRequest, "invalid_grant")
	case script != nil:
		answer = script(request)
	default:
		answer = TokenSuccess(fmt.Sprintf("SYNTHETIC-PROVIDER-TOKEN-%d-%d", count, time.Now().UnixNano()), nil)
	}
	m.write(w, answer)
}

func (m *MockTokenEndpoint) write(w http.ResponseWriter, answer TokenAnswer) {
	var success struct {
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal([]byte(answer.Body), &success) == nil && success.AccessToken != "" {
		m.mu.Lock()
		m.issued = append(m.issued, success.AccessToken)
		m.mu.Unlock()
	}
	w.Header().Set("Content-Type", "application/json")
	if answer.Location != "" {
		w.Header().Set("Location", answer.Location)
	}
	w.WriteHeader(answer.Status)
	_, _ = io.WriteString(w, answer.Body)
}

// verify checks the assertion with the registered key of its kid. The caller holds the lock.
func (m *MockTokenEndpoint) verify(assertion string) (map[string]any, map[string]any, error) {
	message, err := jws.Parse([]byte(assertion), jws.WithCompact())
	if err != nil || len(message.Signatures()) != 1 {
		return nil, nil, errors.New("assertion is not one compact JWS")
	}
	protected := message.Signatures()[0].ProtectedHeaders()
	keyID, _ := protected.KeyID()
	registered, ok := m.keys[keyID]
	if !ok {
		return nil, nil, fmt.Errorf("no key is registered for kid %q", keyID)
	}
	payload, err := jws.Verify([]byte(assertion), jws.WithKey(registered.algorithm, registered.key))
	if err != nil {
		return nil, nil, errors.New("assertion does not verify with the registered key")
	}
	header, claims := map[string]any{}, map[string]any{}
	encoded, err := json.Marshal(protected)
	if err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(encoded, &header); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, nil, err
	}
	return header, claims, nil
}
