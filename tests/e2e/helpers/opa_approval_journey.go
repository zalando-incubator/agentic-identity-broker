package helpers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/agentic-identity-broker/agentic-identity-broker/tests/e2e/fixtures"
)

// OPAApprovalStep describes an HTTP observation, not a seeded approval. IDs, argument hashes
// and sync versions must come from the broker responses, never from synthetic counters.
type OPAApprovalStep struct {
	Name               string
	StatusCode         int
	PolicyAllowed      bool
	invocation         string
	subject, assertion string
	reuseETag          bool
}

// OPAApprovalJourney preserves Journey 2 Step 5's admission and credential chronology.
// Admit the denying revision between steps 4 and 5, keeping both credentials unchanged.
func OPAApprovalJourney(subject, assertion string) []OPAApprovalStep {
	return []OPAApprovalStep{
		{Name: "create pending prompt", StatusCode: http.StatusCreated, PolicyAllowed: true, invocation: "inventory-call-1", subject: subject, assertion: assertion},
		{Name: "replay pending invocation", StatusCode: http.StatusOK, PolicyAllowed: true, invocation: "inventory-call-1", subject: subject, assertion: assertion},
		{Name: "synchronize gateway state", StatusCode: http.StatusOK, PolicyAllowed: true, assertion: assertion},
		{Name: "long-poll unchanged state", StatusCode: http.StatusNotModified, PolicyAllowed: true, assertion: assertion, reuseETag: true},
		{Name: "deny a new invocation", StatusCode: http.StatusUnauthorized, invocation: "inventory-call-2", subject: subject, assertion: assertion},
		{Name: "deny sync without waiting or revealing state", StatusCode: http.StatusUnauthorized, assertion: assertion, reuseETag: true},
	}
}

func (s OPAApprovalStep) Request(ctx context.Context, baseURL, observedETag string) (*http.Request, error) {
	if s.invocation != "" {
		raw, err := json.Marshal(fixtures.OPATokenExchangeApprovalBody(s.invocation))
		if err != nil {
			return nil, err
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/approvals", bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+s.subject)
		request.Header.Set(ApprovalClientAssertionHeader, s.assertion)
		return request, nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/approvals?principal="+url.QueryEscape(fixtures.OPATokenExchangePrincipal), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+s.assertion)
	request.Header.Set("X-Long-Poll-Timeout", "1")
	if s.reuseETag {
		request.Header.Set("If-None-Match", observedETag)
	}
	return request, nil
}
