// Package policyenvelope projects transport facts into the credential-excluded OPA envelope.
package policyenvelope

import (
	"errors"
	"mime"
	"net/url"
	"sort"
	"strings"
)

// RequestAttributes are the transport facts of a token request. Form is the raw parsed body, taken
// before omitted-value normalization; the domain removes credential-bearing parameters from it.
type RequestAttributes struct {
	Method      string
	Path        string
	RawQuery    string
	Protocol    string
	ContentType string
	Headers     map[string][]string
	Form        map[string][]string
}

// excludedHeaders never reach the policy input. Pseudo-headers are excluded as well.
var excludedHeaders = map[string]bool{"authorization": true, "proxy-authorization": true, "cookie": true}

// excludedFormParameters carry credentials and never reach parsed_body.
var excludedFormParameters = []string{
	"client_assertion", "actor_token", "subject_token", "client_secret", "refresh_token", "code", "code_verifier",
}

// Build returns a fresh envelope without consumer-specific type or context.
// Host and scheme come only from the configured public URL.
func Build(in RequestAttributes, publicURL *url.URL) (map[string]any, error) {
	query, err := parsedQuery(in.RawQuery)
	if err != nil {
		return nil, err
	}
	http := map[string]any{
		"method":   in.Method,
		"path":     in.Path,
		"protocol": in.Protocol,
		"headers":  policyHeaders(in.Headers),
	}
	if publicURL != nil {
		http["host"] = publicURL.Host
		http["scheme"] = publicURL.Scheme
	}
	return map[string]any{
		"version":        map[string]any{"ext_authz": "v3", "encoding": "protojson"},
		"attributes":     map[string]any{"request": map[string]any{"http": http}},
		"parsed_path":    parsedPath(in.Path),
		"parsed_query":   query,
		"parsed_body":    parsedBody(in.ContentType, in.Form),
		"truncated_body": false,
	}, nil
}

// policyHeaders lower-cases names, joins repeated values with ", ", and drops credential and
// pseudo-headers.
func policyHeaders(headers map[string][]string) map[string]any {
	out := make(map[string]any, len(headers))
	for name, values := range headers {
		lower := strings.ToLower(name)
		if excludedHeaders[lower] || strings.HasPrefix(lower, ":") {
			continue
		}
		if existing, ok := out[lower].(string); ok {
			out[lower] = existing + ", " + strings.Join(values, ", ")
			continue
		}
		out[lower] = strings.Join(values, ", ")
	}
	return out
}

// parsedPath splits the path into segments as the Envoy plugin does.
func parsedPath(path string) []any {
	segments := strings.Split(strings.TrimLeft(path, "/"), "/")
	out := make([]any, 0, len(segments))
	for _, segment := range segments {
		if unescaped, err := url.PathUnescape(segment); err == nil {
			segment = unescaped
		}
		out = append(out, segment)
	}
	return out
}

// ErrMalformedQuery rejects a query that does not parse, because a policy shown only the pairs
// that do parse could allow a request it would deny with the full query.
var ErrMalformedQuery = errors.New("malformed query string")

func parsedQuery(raw string) (map[string]any, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, ErrMalformedQuery
	}
	return stringArrays(values, nil), nil
}

// parsedBody returns the form fields as string arrays without credential-bearing parameters, or
// nil (null) for any content type other than a form.
func parsedBody(contentType string, form map[string][]string) any {
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "application/x-www-form-urlencoded" {
		return nil
	}
	return stringArrays(form, excludedFormParameters)
}

func stringArrays(values map[string][]string, excluded []string) map[string]any {
	skip := make(map[string]bool, len(excluded))
	for _, name := range excluded {
		skip[name] = true
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		if !skip[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := make(map[string]any, len(keys))
	for _, key := range keys {
		items := make([]any, 0, len(values[key]))
		for _, value := range values[key] {
			items = append(items, value)
		}
		out[key] = items
	}
	return out
}
