package main

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

func tokenExchange(status int, body string) evidence.Exchange {
	return evidence.Exchange{
		Method: "POST", Target: "/oauth2/token?trace=1",
		RequestHeader:  map[string][]string{"Content-Type": {"application/x-www-form-urlencoded"}},
		RequestBody:    "grant_type=refresh_token&scope=a+b",
		Status:         status,
		ResponseHeader: map[string][]string{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}},
		ResponseBody:   body,
	}
}

func checkSentence(t *testing.T, sentence string, exchanges ...evidence.Exchange) []Result {
	t.Helper()
	claims, err := parsePage("tokens.md", sentence)
	if err != nil {
		t.Fatalf("parsePage: %v", err)
	}
	return check(claims, []evidence.Record{{Example: "tokens.refresh", State: evidence.StatePassed, Kind: evidence.KindE2E, Exchanges: exchanges}})
}

func TestParsePage_ReadsValueAssertionsOutsideCode(t *testing.T) {
	claims, err := parsePage("tokens.md", "The broker answers [400](assert:tokens.refresh \"response.status\") with\n"+
		"[`invalid_grant`](assert:tokens.refresh 'response.body.error == \"invalid_grant\"'). See [the RFC](https://example.com \"title\").\n\n"+
		"```text\n[1](assert:tokens.refresh \"response.status\")\n```\n")
	if err != nil {
		t.Fatalf("parsePage: %v", err)
	}
	if len(claims) != 2 {
		t.Fatalf("expected 2 claims, got %+v", claims)
	}
	first, second := claims[0], claims[1]
	if first.Example != "tokens.refresh" || first.Line != 1 || first.Assert == nil || first.Assert.Text != "400" || first.Assert.Expr != "response.status" {
		t.Errorf("first claim: %+v %+v", first, first.Assert)
	}
	if second.Line != 2 || second.Assert == nil || second.Assert.Text != "invalid_grant" || second.Assert.Expr != `response.body.error == "invalid_grant"` {
		t.Errorf("second claim: %+v %+v", second, second.Assert)
	}
}

func TestCheck_ValueAssertionComparesTheShownTextWithTheRecordedValue(t *testing.T) {
	body := `{"error":"invalid_grant","expires_in":3600,"active":false}`
	cases := map[string]string{
		`[400](assert:tokens.refresh "response.status")`:                                  verdictPassed,
		"[`invalid_grant`](assert:tokens.refresh \"response.body.error\")":                verdictPassed,
		`[3600](assert:tokens.refresh "response.body.expires_in")`:                        verdictPassed,
		`[false](assert:tokens.refresh "response.body.active")`:                           verdictPassed,
		`[no-store](assert:tokens.refresh "response.headers['cache-control']")`:           verdictPassed,
		`[refresh_token](assert:tokens.refresh "request.body.grant_type")`:                verdictPassed,
		`[POST](assert:tokens.refresh "request.method")`:                                  verdictPassed,
		`[/oauth2/token](assert:tokens.refresh "request.path")`:                           verdictPassed,
		`[1](assert:tokens.refresh "request.query.trace")`:                                verdictPassed,
		`[rejects the request](assert:tokens.refresh "response.status >= 400")`:           verdictPassed,
		`[401](assert:tokens.refresh "response.status")`:                                  verdictStale,
		`[accepts the request](assert:tokens.refresh "response.status < 400")`:            verdictStale,
		`[x](assert:tokens.refresh "response.body.missing")`:                              verdictStale,
		`[x](assert:tokens.refresh "response.status +")`:                                  verdictStale,
		`[x](assert:tokens.refresh "response.body")`:                                      verdictStale,
		`[x](assert:tokens.other "response.status")`:                                      verdictUnbound,
		`[two scopes](assert:tokens.refresh "request.body.scope.split(' ').size() == 2")`: verdictPassed,
	}
	for sentence, want := range cases {
		results := checkSentence(t, sentence, tokenExchange(400, body))
		if len(results) != 1 || results[0].Verdict != want {
			t.Errorf("%s: want %s, got %+v", sentence, want, results)
		}
	}
}

func TestCheck_StaleValueAssertionNamesBothValues(t *testing.T) {
	results := checkSentence(t, `[invalid_grant](assert:tokens.refresh "response.body.error")`,
		tokenExchange(400, `{"error":"invalid_request"}`))
	if results[0].Verdict != verdictStale || !strings.Contains(results[0].Detail, `"invalid_grant"`) || !strings.Contains(results[0].Detail, `"invalid_request"`) {
		t.Errorf("got %+v", results[0])
	}
}

func TestCheck_ValueAssertionWithoutBlockHoldsWhenAnyExchangeYieldsTheValue(t *testing.T) {
	results := checkSentence(t, `[400](assert:tokens.refresh "response.status")`,
		tokenExchange(200, `{}`), tokenExchange(400, `{}`))
	if results[0].Verdict != verdictPassed {
		t.Errorf("got %+v", results[0])
	}
}

func TestCheck_ValueAssertionUsesTheExchangeOfTheClosestBlockOfItsExample(t *testing.T) {
	page := "Then the broker answers [200](assert:tokens.refresh \"response.status\").\n\n" +
		"```http example=\"tokens.refresh\"\nPOST /oauth2/token?trace=1 HTTP/1.1\n\ngrant_type=refresh_token&scope=a+b\n\nHTTP/1.1 400 Bad Request\n\n{\"error\": \"invalid_grant\"}\n```\n\n" +
		"The error is [invalid_grant](assert:tokens.refresh \"response.body.error\").\n"
	results := checkSentence(t, page, tokenExchange(200, `{}`), tokenExchange(400, `{"error":"invalid_grant"}`))
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %+v", results)
	}
	if results[0].Verdict != verdictStale || results[1].Verdict != verdictPassed || results[2].Verdict != verdictPassed {
		t.Errorf("verdicts: %s, %s, %s (%s)", results[0].Verdict, results[1].Verdict, results[2].Verdict, results[0].Detail)
	}
}

func TestCheck_ValueAssertionReadsClaimsOfAToken(t *testing.T) {
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"alice@example.com","aud":["broker"]}`))
	body := `{"access_token":"eyJhbGciOiJub25lIn0.` + claims + `.sig"}`
	results := checkSentence(t, "[alice@example.com](assert:tokens.refresh \"jwt(response.body.access_token).sub\") for "+
		"[broker](assert:tokens.refresh \"jwt(response.body.access_token).aud[0]\") and "+
		"[x](assert:tokens.refresh \"jwt(response.headers['content-type']).sub\")", tokenExchange(200, body))
	if results[0].Verdict != verdictPassed || results[1].Verdict != verdictPassed || results[2].Verdict != verdictStale {
		t.Errorf("got %+v", results)
	}
}

func TestCheck_ValueAssertionNeedsRecordedExchanges(t *testing.T) {
	claims, _ := parsePage("tokens.md", `[400](assert:tokens.refresh "response.status")`)
	results := check(claims, []evidence.Record{{Example: "tokens.refresh", State: evidence.StatePassed, Kind: evidence.KindUnit}})
	if results[0].Verdict != verdictStale {
		t.Errorf("passed test without exchanges: got %+v", results[0])
	}
	results = check(claims, []evidence.Record{{Example: "tokens.refresh", State: evidence.StateSkipped}})
	if results[0].Verdict != verdictNotRun {
		t.Errorf("skipped test: got %+v", results[0])
	}
}

func TestStatus_ReportsEachValueAssertionUnderItsExpression(t *testing.T) {
	results := checkSentence(t, "`example:tokens.refresh` [400](assert:tokens.refresh \"response.status\") [x](assert:tokens.refresh \"response.body.error\")",
		tokenExchange(400, `{"error":"invalid_grant"}`))
	got := status(results)
	if got["tokens.refresh"] != verdictStale || got["tokens.refresh#response.status"] != verdictPassed || got["tokens.refresh#response.body.error"] != verdictStale {
		t.Errorf("got %v", got)
	}
}
