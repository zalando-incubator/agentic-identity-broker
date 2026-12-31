package fixtures

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"time"

	"github.com/agentic-identity-broker/agentic-identity-broker/internal/domain/id"
)

// Values of the journeys in specs/20261223-194058-signed-assertions-client-credentials/spec.md.
// Keys are generated per run and every secret is synthetic.
const (
	GoogleDocsResource      = "https://mcp.example.com/docs"
	DirectoryResource       = "https://mcp.example.com/directory"
	BillingResource         = "https://mcp.example.com/billing"
	GoogleScopeDocuments    = "https://www.googleapis.com/auth/documents"
	GoogleScopeDrive        = "https://www.googleapis.com/auth/drive"
	GoogleScopeDriveRead    = "https://www.googleapis.com/auth/drive.readonly"
	GoogleClientEmail       = "reporting@acme-prod.iam.gserviceaccount.com"
	GoogleKeyID             = "4f2a9c1d7b3e"
	DirectoryIssuer         = "svc-broker"
	DirectoryAudience       = "https://idp.example.com/oauth2/token"
	DirectoryKeyID          = "2026-11"
	BillingClientID         = "broker-billing"
	BillingClientSecret     = "SYNTHETIC+billing/secret&value" // #nosec G101 -- synthetic client secret.
	providerPathGoogle      = "google"
	providerPathDirectory   = "directory"
	providerPathBilling     = "billing"
	serviceAccountCertHours = 1
)

// ServiceAccountKey is a key pair of the tests with its PKCS#8 PEM form.
type ServiceAccountKey struct {
	KeyID     string
	Algorithm string
	PEM       string
	Public    crypto.PublicKey
	private   any
}

// NewRSAServiceAccountKey generates an RSA key of the given size.
func NewRSAServiceAccountKey(keyID string, bits int) ServiceAccountKey {
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		panic(fmt.Sprintf("generate RSA key: %v", err))
	}
	return ServiceAccountKey{KeyID: keyID, Algorithm: "RS256", PEM: pkcs8PEM(key), Public: key.Public(), private: key}
}

// NewECServiceAccountKey generates an EC key on the given curve.
func NewECServiceAccountKey(keyID string, curve elliptic.Curve) ServiceAccountKey {
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		panic(fmt.Sprintf("generate EC key: %v", err))
	}
	return ServiceAccountKey{KeyID: keyID, Algorithm: "ES256", PEM: pkcs8PEM(key), Public: key.Public(), private: key}
}

func pkcs8PEM(key any) string {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(fmt.Sprintf("marshal private key: %v", err))
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// Fingerprint returns the key fingerprint the broker shows for the key.
func (k ServiceAccountKey) Fingerprint() string {
	der, err := x509.MarshalPKIXPublicKey(k.Public)
	if err != nil {
		panic(fmt.Sprintf("marshal public key: %v", err))
	}
	digest := sha256.Sum256(der)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(digest[:])
}

// CertificatePEM returns a self-signed certificate of the key.
func (k ServiceAccountKey) CertificatePEM() string {
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "synthetic"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(serviceAccountCertHours * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, k.Public, k.private)
	if err != nil {
		panic(fmt.Sprintf("create certificate: %v", err))
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// EncryptedPEM returns an RSA key as a password-protected legacy PEM block.
func (k ServiceAccountKey) EncryptedPEM() string {
	key, ok := k.private.(*rsa.PrivateKey)
	if !ok {
		panic("EncryptedPEM needs an RSA key")
	}
	//nolint:staticcheck // The broker must refuse this deprecated form, so the test has to build it.
	block, err := x509.EncryptPEMBlock(rand.Reader, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key), []byte("synthetic"), x509.PEMCipherAES256)
	if err != nil {
		panic(fmt.Sprintf("encrypt PEM block: %v", err))
	}
	return string(pem.EncodeToMemory(block))
}

// GoogleKeyFile returns a synthetic Google service-account key file. Members overrides or, with a
// nil value, removes members.
func GoogleKeyFile(key ServiceAccountKey, tokenURI string, members map[string]any) string {
	file := map[string]any{
		"type": "service_account", "project_id": "acme-prod", "private_key_id": key.KeyID, "private_key": key.PEM,
		"client_email": GoogleClientEmail, "client_id": "104857600000000000001", "token_uri": tokenURI,
	}
	for name, value := range members {
		if value == nil {
			delete(file, name)
			continue
		}
		file[name] = value
	}
	encoded, err := json.Marshal(file)
	if err != nil {
		panic(fmt.Sprintf("marshal Google key file: %v", err))
	}
	return string(encoded)
}

// GoogleCredential returns a google_service_account_json credential.
func GoogleCredential(keyFile string) map[string]any {
	return map[string]any{"format": "google_service_account_json", "service_account_json": keyFile}
}

// PrivateKeyCredential returns the private_key credential of Journey 2 with the given key.
func PrivateKeyCredential(key ServiceAccountKey, tokenEndpoint string) map[string]any {
	return map[string]any{
		"format": "private_key", "issuer": DirectoryIssuer, "subject": DirectoryIssuer, "audience": DirectoryAudience,
		"token_endpoint": tokenEndpoint, "algorithm": key.Algorithm, "key_id": key.KeyID, "private_key_pem": key.PEM,
	}
}

// ClientSecretCredential returns the client_secret credential of Journey 3.
func ClientSecretCredential(secret string) map[string]any {
	return map[string]any{"format": "client_secret", "client_id": BillingClientID, "client_secret": secret}
}

// PrivateKeyJWTCredential returns the private_key_jwt variant of Journey 3.
func PrivateKeyJWTCredential(key ServiceAccountKey) map[string]any {
	return map[string]any{"format": "private_key_jwt", "client_id": BillingClientID, "key_id": key.KeyID, "private_key_pem": key.PEM}
}

// ServiceAccountBody returns a create request.
func ServiceAccountBody(canonicalID, kind string, scopes []string, credential map[string]any) map[string]any {
	return map[string]any{"canonical_id": canonicalID, "kind": kind, "scopes": scopes, "credential": credential}
}

// TokenEndpointURLs returns the token endpoint of a named provider.
type TokenEndpointURLs interface{ URL(provider string) string }

// TokenRequestCast names the objects that Morgan creates in Journeys 1 to 3, seeded through the
// Admin API, with the keys and secrets as submitted.
type TokenRequestCast struct {
	GoogleID, DirectoryID, BillingID                                id.ServiceID
	GoogleAccountID, DirectoryAccountID, BillingAccountID           id.ServiceAccountID
	DriveReaderID, DocsEditorID, DirectoryReaderID, InvoiceReaderID id.PermissionSetID
	InvoiceEditorID                                                 id.PermissionSetID
	ReportReaderID, ReportWriterID, OnboardingBotID, InvoiceBotID   id.AgentID
	GoogleKey, DirectoryKey                                         ServiceAccountKey
	GoogleKeyFile                                                   string
	capabilities                                                    map[string]string
}

// GoogleCeiling returns the scopes of the account drive-reporting.
func GoogleCeiling() []string {
	return []string{GoogleScopeDocuments, GoogleScopeDrive, GoogleScopeDriveRead}
}

// SeedTokenRequestCast creates the services, capability groups, permission sets, accounts, agents,
// links and self-grants of Journeys 1 to 3.
func SeedTokenRequestCast(admin AgentGrantAdmin, principal string, endpoints TokenEndpointURLs) (*TokenRequestCast, error) {
	c := &TokenRequestCast{GoogleKey: NewRSAServiceAccountKey(GoogleKeyID, 2048), DirectoryKey: NewECServiceAccountKey(DirectoryKeyID, elliptic.P256()),
		capabilities: map[string]string{}}
	c.GoogleKeyFile = GoogleKeyFile(c.GoogleKey, endpoints.URL(providerPathGoogle), nil)
	for _, seed := range []func(AgentGrantAdmin, string, TokenEndpointURLs) error{c.seedServices, c.seedCapabilities, c.seedAccounts, c.seedAgents} {
		if err := seed(admin, principal, endpoints); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func tokenRequestServiceBody(canonicalID, name, tokenEndpoint, resource string, scopes ...string) map[string]any {
	body := agentSubjectServiceBody(canonicalID, name, "https://"+canonicalID+".example.com", resource, scopes...)
	body["endpoints"] = map[string]string{"token_endpoint": tokenEndpoint, "authorize_endpoint": "https://" + canonicalID + ".example.com/authorize"}
	return body
}

func (c *TokenRequestCast) seedServices(admin AgentGrantAdmin, principal string, endpoints TokenEndpointURLs) error {
	for _, service := range []struct {
		body map[string]any
		id   *id.ServiceID
	}{
		{tokenRequestServiceBody("google-workspace", "Google Workspace", endpoints.URL(providerPathGoogle), GoogleDocsResource, GoogleCeiling()...), &c.GoogleID},
		{tokenRequestServiceBody("directory", "Company directory", endpoints.URL(providerPathDirectory), DirectoryResource, "directory:read"), &c.DirectoryID},
		{tokenRequestServiceBody("billing", "Billing", endpoints.URL(providerPathBilling), BillingResource, "invoices:read", "invoices:write"), &c.BillingID},
	} {
		if err := seedAgentGrantObject(admin, principal, "/api/services", service.body, &struct {
			ID *id.ServiceID `json:"id"`
		}{service.id}); err != nil {
			return err
		}
	}
	return nil
}

func (c *TokenRequestCast) seedCapabilities(admin AgentGrantAdmin, principal string, _ TokenEndpointURLs) error {
	for _, group := range []CapabilityGroupBody{
		{CanonicalID: "google-docs", Name: "Google Docs", Description: "Work with company documents", Capabilities: []CapabilityBody{
			NewCapabilityBody("drive-read", "Read documents", "Read files in Google Drive", true, c.GoogleID.String(), GoogleScopeDriveRead),
			NewCapabilityBody("docs-edit", "Create and edit documents", "Create and change files and documents", false, c.GoogleID.String(), GoogleScopeDrive, GoogleScopeDocuments),
		}},
		{CanonicalID: "directory", Name: "Company directory", Description: "Look up colleagues", Capabilities: []CapabilityBody{
			NewCapabilityBody("directory-lookup", "Look up colleagues", "Read names, teams and offices", true, c.DirectoryID.String(), "directory:read"),
		}},
		{CanonicalID: "billing", Name: "Billing", Description: "Work with invoices", Capabilities: []CapabilityBody{
			NewCapabilityBody("invoice-read", "Read invoices", "Read invoices and their status", true, c.BillingID.String(), "invoices:read"),
			NewCapabilityBody("invoice-write", "Write invoices", "Create invoices", false, c.BillingID.String(), "invoices:write"),
		}},
	} {
		var created CapabilityGroupResponseBody
		if err := seedAgentGrantObject(admin, principal, "/api/capability-groups", group, &created); err != nil {
			return err
		}
		for _, capability := range group.Capabilities {
			c.capabilities[capability.CanonicalID] = created.CapabilityID(capability.CanonicalID)
		}
	}
	for _, set := range []struct {
		canonicalID, name, capability string
		id                            *id.PermissionSetID
	}{
		{"drive-reader", "Drive reader", "drive-read", &c.DriveReaderID},
		{"docs-editor", "Docs editor", "docs-edit", &c.DocsEditorID},
		{"directory-reader", "Directory reader", "directory-lookup", &c.DirectoryReaderID},
		{"invoice-reader", "Invoice reader", "invoice-read", &c.InvoiceReaderID},
		{"invoice-editor", "Invoice editor", "invoice-write", &c.InvoiceEditorID},
	} {
		if err := seedAgentGrantObject(admin, principal, "/api/permission-sets", PermissionSetBody{CanonicalID: set.canonicalID, Name: set.name,
			Description: set.name, Capabilities: []CapabilityEntryBody{Mandatory(c.capabilities[set.capability])}}, &struct {
			ID *id.PermissionSetID `json:"id"`
		}{set.id}); err != nil {
			return err
		}
	}
	return nil
}

func (c *TokenRequestCast) seedAccounts(admin AgentGrantAdmin, principal string, endpoints TokenEndpointURLs) error {
	for _, account := range []struct {
		serviceID id.ServiceID
		body      map[string]any
		id        *id.ServiceAccountID
	}{
		{c.GoogleID, ServiceAccountBody("drive-reporting", "jwt_bearer", GoogleCeiling(), GoogleCredential(c.GoogleKeyFile)), &c.GoogleAccountID},
		{c.DirectoryID, ServiceAccountBody("idp-automation", "jwt_bearer", []string{"directory:read"},
			PrivateKeyCredential(c.DirectoryKey, endpoints.URL(providerPathDirectory))), &c.DirectoryAccountID},
		{c.BillingID, ServiceAccountBody("billing-m2m", "client_credentials", []string{"invoices:read", "invoices:write"}, ClientSecretCredential(BillingClientSecret)), &c.BillingAccountID},
	} {
		if err := seedAgentGrantObject(admin, principal, "/api/services/"+account.serviceID.String()+"/service-accounts", account.body, &struct {
			ID *id.ServiceAccountID `json:"id"`
		}{account.id}); err != nil {
			return err
		}
	}
	return nil
}

func (c *TokenRequestCast) seedAgents(admin AgentGrantAdmin, principal string, _ TokenEndpointURLs) error {
	google := map[string]string{c.GoogleID.String(): c.GoogleAccountID.String()}
	for _, agent := range []struct {
		name  string
		links map[string]string
		sets  []AgentPermissionSetBody
		grant AgentSubjectGrantBody
		id    *id.AgentID
	}{
		{"report-reader", google, []AgentPermissionSetBody{mandatorySet(c.DriveReaderID)}, c.grantOf(c.DriveReaderID, "drive-read"), &c.ReportReaderID},
		{"report-writer", google, []AgentPermissionSetBody{mandatorySet(c.DriveReaderID), optionalSet(c.DocsEditorID)}, c.WriterGrant(), &c.ReportWriterID},
		{"onboarding-bot", map[string]string{c.DirectoryID.String(): c.DirectoryAccountID.String()}, []AgentPermissionSetBody{mandatorySet(c.DirectoryReaderID)},
			c.grantOf(c.DirectoryReaderID, "directory-lookup"), &c.OnboardingBotID},
		{"invoice-bot", map[string]string{c.BillingID.String(): c.BillingAccountID.String()},
			[]AgentPermissionSetBody{mandatorySet(c.InvoiceReaderID), optionalSet(c.InvoiceEditorID)}, c.InvoiceReadGrant(), &c.InvoiceBotID},
	} {
		if err := seedAgentGrantObject(admin, principal, "/api/agents", agentSubjectDefinition(agent.name, "example/"+agent.name, agent.links, agent.sets), &struct {
			ID *id.AgentID `json:"id"`
		}{agent.id}); err != nil {
			return err
		}
		if err := PutAgentSubjectGrant(admin, principal, *agent.id, agent.grant); err != nil {
			return err
		}
	}
	return nil
}

func mandatorySet(setID id.PermissionSetID) AgentPermissionSetBody {
	return AgentPermissionSetBody{PermissionSetID: setID.String(), RequirementType: "mandatory"}
}

func optionalSet(setID id.PermissionSetID) AgentPermissionSetBody {
	return AgentPermissionSetBody{PermissionSetID: setID.String(), RequirementType: "optional"}
}

func (c *TokenRequestCast) entry(setID id.PermissionSetID, capability string) AgentSubjectGrantEntry {
	return AgentSubjectGrantEntry{PermissionSetID: setID.String(), GrantedCapabilityIDs: []string{c.capabilities[capability]}}
}

func (c *TokenRequestCast) grantOf(setID id.PermissionSetID, capability string) AgentSubjectGrantBody {
	return AgentSubjectGrantBody{GrantedPermissionSets: []AgentSubjectGrantEntry{c.entry(setID, capability)}}
}

// WriterGrant returns the grant of report-writer: Drive reader and Docs editor.
func (c *TokenRequestCast) WriterGrant() AgentSubjectGrantBody {
	return AgentSubjectGrantBody{GrantedPermissionSets: []AgentSubjectGrantEntry{c.entry(c.DriveReaderID, "drive-read"), c.entry(c.DocsEditorID, "docs-edit")}}
}

// InvoiceReadGrant returns the grant of invoice-bot: Invoice reader only.
func (c *TokenRequestCast) InvoiceReadGrant() AgentSubjectGrantBody {
	return c.grantOf(c.InvoiceReaderID, "invoice-read")
}

// InvoiceEditGrant returns a grant of invoice-bot that also covers invoices:write.
func (c *TokenRequestCast) InvoiceEditGrant() AgentSubjectGrantBody {
	return AgentSubjectGrantBody{GrantedPermissionSets: []AgentSubjectGrantEntry{c.entry(c.InvoiceReaderID, "invoice-read"), c.entry(c.InvoiceEditorID, "invoice-write")}}
}

// Sensitive returns the submitted secrets and keys that no signal or response may hold.
func (c *TokenRequestCast) Sensitive() []string {
	return []string{c.GoogleKey.PEM, c.DirectoryKey.PEM, c.GoogleKeyFile, BillingClientSecret}
}
