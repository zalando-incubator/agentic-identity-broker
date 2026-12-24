package urivalidation

import (
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
	"github.com/stretchr/testify/assert"
)

func TestIsValidRedirectURI(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{"valid https", "https://client.example.com/callback", true},
		{"valid https with port", "https://client.example.com:8080/cb", true},
		{"valid https with query", "https://client.example.com/cb?foo=bar", true},
		{"http localhost allowed", "http://localhost/callback", true},
		{"http 127.0.0.1 allowed", "http://127.0.0.1/callback", true},
		{"http ::1 allowed", "http://[::1]/callback", true},
		{"empty port rejected", "http://localhost:/callback", false},
		{"ipv6 empty port rejected", "http://[::1]:/callback", false},
		{"port zero rejected", "http://localhost:0/callback", false},
		{"port above range rejected", "https://client.example.com:65536/cb", false},
		{"http non-local rejected", "http://client.example.com/callback", false},
		{"http non-local with port rejected", "http://client.example.com:8080/cb", false},
		{"private-use scheme is not a web redirect URI", "github-app://oauth/callback", false},
		{"empty string", "", false},
		{"no scheme", "client.example.com/callback", false},
		{"non-http scheme", "ftp://client.example.com/callback", false},
		{"no host", "https:///callback", false},
		{"fragment present", "https://client.example.com/callback#section", false},
		{"empty fragment", "https://client.example.com/callback#", false},
		{"space in path", "https://client.example.com/call back", false},
		{"relative path", "/callback", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsValidRedirectURI(tt.input))
		})
	}
}

func TestMatchesRedirectURI(t *testing.T) {
	cases := []struct {
		name       string
		registered string
		incoming   string
		want       bool
	}{
		// Loopback — port ignored
		{"loopback: portless reg, port in request", "http://localhost/cb", "http://localhost:52341/cb", true},
		{"loopback: explicit port reg, different port", "http://localhost:3000/cb", "http://localhost:9999/cb", true},
		{"loopback: explicit port reg, portless request", "http://localhost:3000/cb", "http://localhost/cb", true},
		{"loopback: both portless", "http://localhost/cb", "http://localhost/cb", true},
		{"loopback: 127.0.0.1 different ports", "http://127.0.0.1:8080/cb", "http://127.0.0.1:51234/cb", true},
		{"loopback: [::1] different ports", "http://[::1]:8080/cb", "http://[::1]:51234/cb", true},
		// Loopback — other components must still match
		{"loopback: path mismatch", "http://localhost/cb", "http://localhost:3000/other", false},
		{"loopback: scheme mismatch", "http://localhost/cb", "https://localhost/cb", false},
		{"loopback: host mismatch (localhost vs 127.0.0.1)", "http://localhost/cb", "http://127.0.0.1/cb", false},
		// Non-loopback — exact match required
		{"non-loopback: exact match", "https://app.example.com/cb", "https://app.example.com/cb", true},
		{"non-loopback: port differs", "https://app.example.com/cb", "https://app.example.com:9999/cb", false},
		{"non-loopback: explicit port differs", "https://app.example.com:8443/cb", "https://app.example.com:9000/cb", false},
		{"non-loopback: portless reg, port in request", "https://app.example.com/cb", "https://app.example.com:443/cb", false},
		{"private-use authority exact", "github-app://oauth/callback", "github-app://oauth/callback", true},
		{"private-use scheme case differs", "github-app://oauth/callback", "GITHUB-APP://oauth/callback", false},
		{"private-use host case differs", "github-app://oauth/callback", "github-app://OAUTH/callback", false},
		{"private-use path differs", "github-app://oauth/callback", "github-app://oauth/callback/", false},
		{"private-use query differs", "github-app://oauth/callback", "github-app://oauth/callback?x=1", false},
		{"private-use single-slash exact", "com.example.app:/oauth2redirect/example-provider", "com.example.app:/oauth2redirect/example-provider", true},
		// Defense-in-depth — reject malformed values even if legacy data bypassed write validation
		{"invalid: registered empty port rejected", "http://localhost:/cb", "http://localhost:52341/cb", false},
		{"invalid: incoming empty port rejected", "http://localhost/cb", "http://localhost:/cb", false},
		{"invalid: registered ipv6 empty port rejected", "http://[::1]:/cb", "http://[::1]:52341/cb", false},
		{"invalid: registered port zero rejected", "http://localhost:0/cb", "http://localhost:52341/cb", false},
		{"invalid: registered out-of-range port rejected", "http://localhost:65536/cb", "http://localhost:52341/cb", false},
		{"invalid: raw fragment rejected", "https://app.example.com/cb#frag", "https://app.example.com/cb#frag", false},
		{"invalid: raw whitespace rejected", "https://app.example.com/call back", "https://app.example.com/call back", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MatchesRedirectURI(tc.registered, tc.incoming)
			if got != tc.want {
				t.Errorf("MatchesRedirectURI(%q, %q) = %v, want %v", tc.registered, tc.incoming, got, tc.want)
			}
		})
	}
}

func TestIsRegisteredRedirectURI(t *testing.T) {
	evidence.ForTest(t, "client-registration-and-authentication.wildcard-redirect.client-kind")
	callback := "github-app://oauth/callback"
	wildcard := "https://preview*.app-*.example.com/callback"
	tests := []struct {
		name     string
		kind     RedirectURIClientKind
		client   []string
		agent    []string
		incoming string
		want     bool
	}{
		{"web URI comes from client list", RedirectURIClientCIMD, []string{"https://agent.example.com/callback"}, nil, "https://agent.example.com/callback", true},
		{"client-list wildcard stays exact", RedirectURIClientCIMD, []string{wildcard}, nil, "https://preview-pr-123.app-test.example.com/callback", false},
		{"loopback port may vary", RedirectURIClientCIMD, []string{"http://127.0.0.1/callback"}, nil, "http://127.0.0.1:53124/callback", true},
		{"private-use in both lists", RedirectURIClientCIMD, []string{callback}, []string{callback}, callback, true},
		{"private-use only in client list", RedirectURIClientCIMD, []string{callback}, nil, callback, false},
		{"private-use only in Agent list", RedirectURIClientCIMD, nil, []string{callback}, callback, false},
		{"scheme alone cannot authorize", RedirectURIClientCIMD, []string{callback}, []string{callback}, "github-app://evil/steal", false},
		{"host alone cannot authorize", RedirectURIClientCIMD, []string{callback}, []string{callback}, "github-app://oauth", false},
		{"prefix cannot authorize", RedirectURIClientCIMD, []string{callback}, []string{callback}, "github-app://oauth/callback/extra", false},
		{"wildcard cannot authorize", RedirectURIClientCIMD, []string{callback}, []string{callback}, "github-app://*/callback", false},
		{"case variant cannot authorize", RedirectURIClientCIMD, []string{callback}, []string{callback}, "GITHUB-APP://oauth/callback", false},
		{"port cannot vary", RedirectURIClientCIMD, []string{"myapp://oauth:8080/callback"}, []string{"myapp://oauth:8080/callback"}, "myapp://oauth:9090/callback", false},
		{"opaque Agent matches wildcard registration", RedirectURIClientOpaque, nil, []string{wildcard}, "https://preview-pr-123.app-test.example.com/callback", true},
		{"opaque Agent does not use client callback list", RedirectURIClientOpaque, []string{wildcard}, nil, "https://preview-pr-123.app-test.example.com/callback", false},
		{"unknown client kind is rejected", RedirectURIClientUnknown, []string{callback}, []string{callback}, callback, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsRegisteredRedirectURI(tt.kind, tt.client, tt.agent, tt.incoming)
			if tt.name == "client-list wildcard stays exact" {
				assert.Equal(t, tt.want, evidence.Fact(t, "document_wildcard_matches", got))
				return
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestIsAgentRedirectURIHostPattern(t *testing.T) {
	tests := []struct {
		name string
		uri  string
		want bool
	}{
		{name: "exact URI", uri: "https://client.example/callback", want: false},
		{name: "hostname wildcard", uri: "https://preview*.example.com/callback", want: true},
		{name: "literal path star", uri: "https://client.example/callback/*", want: false},
		{name: "literal query star", uri: "https://client.example/callback?target=*", want: false},
		{name: "malformed wildcard URI fails closed", uri: "https://preview*.example.com:bad/callback", want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, IsAgentRedirectURIHostPattern(test.uri))
		})
	}
}

func TestMatchesAgentRedirectURI(t *testing.T) {
	evidence.ForTest(t, "client-registration-and-authentication.wildcard-redirect.one-label")
	pattern := "https://preview*.app-*.example.com/api/oidc/callback"
	tests := []struct {
		name       string
		registered string
		incoming   string
		want       bool
	}{
		{"matches PR preview labels", pattern, "https://preview-pr-123.app-test.example.com/api/oidc/callback", true},
		{"matches zero-character wildcard suffix", pattern, "https://preview.app-test.example.com/api/oidc/callback", true},
		{"matches different wildcard labels", pattern, "https://preview.app-sandbox.example.com/api/oidc/callback", true},
		{"matches a label with a literal suffix", "https://preview*-test.example.com/callback", "https://preview123-test.example.com/callback", true},
		{"matches an empty wildcard before a literal suffix", "https://preview*-test.example.com/callback", "https://preview-test.example.com/callback", true},
		{"rejects a wrong literal suffix", "https://preview*-test.example.com/callback", "https://preview123-prod.example.com/callback", false},
		{"requires the literal suffix at the end of the label", "https://preview*-test.example.com/callback", "https://preview123-test-extra.example.com/callback", false},
		{"matches a label with internal and suffix literals", "https://preview*-qa-*-test.example.com/callback", "https://preview123-qa-456-test.example.com/callback", true},
		{"matches empty wildcards around an internal literal", "https://preview*-qa-*-test.example.com/callback", "https://preview-qa--test.example.com/callback", true},
		{"rejects a missing internal literal", "https://preview*-qa-*-test.example.com/callback", "https://preview123-456-test.example.com/callback", false},
		{"rejects a wrong internal literal", "https://preview*-qa-*-test.example.com/callback", "https://preview123-prod-456-test.example.com/callback", false},
		{"rejects a wrong suffix after an internal literal", "https://preview*-qa-*-test.example.com/callback", "https://preview123-qa-456-prod.example.com/callback", false},
		{"requires the suffix after an internal literal at the end of the label", "https://preview*-qa-*-test.example.com/callback", "https://preview123-qa-456-test-extra.example.com/callback", false},
		{"does not cross a private public suffix boundary", "https://*.*.amazonaws.com/callback", "https://bucket.s3.amazonaws.com/callback", false},
		{"does not cross hostname labels", pattern, "https://preview-pr-123.extra.app-test.example.com/api/oidc/callback", false},
		{"does not match another domain", pattern, "https://preview-pr-123.app-test.example.net/api/oidc/callback", false},
		{"scheme remains exact", pattern, "http://preview-pr-123.app-test.example.com/api/oidc/callback", false},
		{"path remains exact", pattern, "https://preview-pr-123.app-test.example.com/other/callback", false},
		{"port remains exact", "https://preview*.app-*.example.com:8443/api/oidc/callback", "https://preview-pr-123.app-test.example.com/api/oidc/callback", false},
		{"query remains exact", "https://preview*.app-*.example.com/callback?mode=one", "https://preview-pr-123.app-test.example.com/callback?mode=two", false},
		{"exact HTTPS URI remains exact", "https://client.example.com/callback", "https://client.example.com/callback", true},
		{"exact HTTPS URI still rejects a different path", "https://client.example.com/callback", "https://client.example.com/other", false},
		{"literal star in HTTPS path remains exact", "https://client.example.com/callback/*", "https://client.example.com/callback/*", true},
		{"literal star in HTTPS query remains exact", "https://client.example.com/callback?target=*", "https://client.example.com/callback?target=*", true},
		{"private-use URI remains exact", "com.example.app:/oauth2redirect/example-provider", "com.example.app:/oauth2redirect/example-provider", true},
		{"loopback HTTP still ignores port", "http://localhost/callback", "http://localhost:43127/callback", true},
		{"incoming URI cannot contain a wildcard", pattern, "https://preview-*.app-test.example.com/api/oidc/callback", false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := MatchesAgentRedirectURI(test.registered, test.incoming)
			switch test.name {
			case "does not cross hostname labels":
				assert.Equal(t, test.want, evidence.Fact(t, "extra_label_matches", got), "MatchesAgentRedirectURI(%q, %q)", test.registered, test.incoming)
			case "port remains exact", "query remains exact":
				assert.Equal(t, test.want, evidence.Fact(t, "other_port_or_query_matches", got), "MatchesAgentRedirectURI(%q, %q)", test.registered, test.incoming)
			default:
				assert.Equal(t, test.want, got, "MatchesAgentRedirectURI(%q, %q)", test.registered, test.incoming)
			}
		})
	}
}
