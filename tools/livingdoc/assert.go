package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/ext"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/livingdoc/evidence"
)

func assertEnv() (*cel.Env, error) {
	message := cel.MapType(cel.StringType, cel.DynType)
	return cel.NewEnv(
		cel.Variable("request", message),
		cel.Variable("response", message),
		cel.Variable("facts", message),
		cel.Variable("last", cel.BoolType),
		ext.Strings(),
		cel.Function("jwt", cel.Overload("jwt_string", []*cel.Type{cel.StringType}, message, cel.UnaryBinding(jwtClaims))),
	)
}

// jwtClaims decodes the claims of a compact JWT without verifying it: the page
// states what a token carries, and the bound test proves that the token is valid.
func jwtClaims(token ref.Val) ref.Val {
	text, ok := token.Value().(string)
	parts := strings.Split(text, ".")
	if !ok || len(parts) != 3 {
		return types.NewErr("jwt: not a compact JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return types.NewErr("jwt: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return types.NewErr("jwt: %v", err)
	}
	return types.DefaultTypeAdapter.NativeToValue(claims)
}

// observation is one place where an expression can be evaluated: an exchange
// of a test together with that test's facts, or the facts of a test that
// recorded no exchange.
type observation struct {
	exchange *evidence.Exchange
	last     bool
	facts    map[string]any
}

func observations(records []evidence.Record) []observation {
	var all []observation
	for _, record := range records {
		if len(record.Exchanges) == 0 {
			if len(record.Facts) > 0 {
				all = append(all, observation{facts: record.Facts})
			}
			continue
		}
		for i := range record.Exchanges {
			all = append(all, observation{exchange: &record.Exchanges[i], last: i == len(record.Exchanges)-1, facts: record.Facts})
		}
	}
	return all
}

const whereKeyword = " where "

func checkAssert(claim Claim, records []evidence.Record) Result {
	stale := func(format string, args ...any) Result {
		return Result{Claim: claim, Verdict: verdictStale, Detail: fmt.Sprintf("`%s`: ", claim.Assert.Expr) + fmt.Sprintf(format, args...)}
	}
	env, err := assertEnv()
	if err != nil {
		return stale("%v", err)
	}
	valueExpr, whereExpr, selective := strings.Cut(claim.Assert.Expr, whereKeyword)
	value, err := compile(env, valueExpr)
	if err != nil {
		return stale("invalid expression: %v", err)
	}
	candidates := observations(records)
	if context := claim.Assert.Context; context != nil && !selective {
		var shown []observation
		for _, candidate := range candidates {
			if candidate.exchange != nil && matches(context, *candidate.exchange) {
				shown = append(shown, candidate)
			}
		}
		if len(shown) == 0 {
			return stale("the block for this example (%s %s) matches no recorded exchange", context.Method, context.Target)
		}
		candidates = shown
	}
	if selective {
		where, err := compile(env, whereExpr)
		if err != nil {
			return stale("invalid condition: %v", err)
		}
		if where.OutputType() != cel.BoolType && where.OutputType() != cel.DynType {
			return stale("the condition after `where` must be true or false")
		}
		var selected []observation
		for _, candidate := range candidates {
			if out, _, err := where.program.Eval(activation(candidate)); err == nil && out.Value() == true {
				selected = append(selected, candidate)
			}
		}
		if len(selected) == 0 {
			return stale("the test recorded nothing that satisfies `%s`", strings.TrimSpace(whereExpr))
		}
		candidates = selected
	}
	if len(candidates) == 0 {
		return stale("the test recorded no exchange and no fact to read the value from")
	}
	var seen []string
	holds := 0
	for _, candidate := range candidates {
		out, _, err := value.program.Eval(activation(candidate))
		if err != nil {
			seen = appendNew(seen, err.Error())
			continue
		}
		got, isBool, err := shown(out)
		if err != nil {
			return stale("%v", err)
		}
		if got == claim.Assert.Text || (isBool && got == "true" && claim.Assert.Text != "false") {
			holds++
			continue
		}
		seen = appendNew(seen, strconv.Quote(got))
	}
	// With a condition, every selected observation must yield the value.
	// Without one, the value must occur somewhere in the example.
	if holds == len(candidates) || (!selective && holds > 0) {
		return Result{Claim: claim, Verdict: verdictPassed}
	}
	return stale("the page says %q, the test recorded %s", claim.Assert.Text, strings.Join(seen, ", "))
}

type compiled struct {
	*cel.Ast
	program cel.Program
}

func compile(env *cel.Env, expression string) (compiled, error) {
	ast, issues := env.Compile(expression)
	if issues.Err() != nil {
		return compiled{}, issues.Err()
	}
	program, err := env.Program(ast)
	return compiled{Ast: ast, program: program}, err
}

var factReference = regexp.MustCompile(`\bfacts(?:\.([A-Za-z_][A-Za-z0-9_]*)|\[\s*['"]([^'"]+)['"]\s*\])`)

// unreadFacts lists, as "<example>: <fact>", the recorded facts that no value
// assertion of the example reads.
func unreadFacts(claims []Claim, records []evidence.Record) []string {
	read := map[string]bool{}
	for _, claim := range claims {
		if claim.Assert == nil {
			continue
		}
		for _, reference := range factReference.FindAllStringSubmatch(claim.Assert.Expr, -1) {
			read[claim.Example+": "+reference[1]+reference[2]] = true
		}
	}
	seen := map[string]bool{}
	var unread []string
	for _, record := range records {
		for name := range record.Facts {
			key := record.Example + ": " + name
			if !read[key] && !seen[key] {
				seen[key] = true
				unread = append(unread, key)
			}
		}
	}
	sort.Strings(unread)
	return unread
}

func appendNew(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func shown(out ref.Val) (string, bool, error) {
	switch value := out.Value().(type) {
	case string:
		return value, false, nil
	case bool:
		return strconv.FormatBool(value), true, nil
	case int64:
		return strconv.FormatInt(value, 10), false, nil
	case uint64:
		return strconv.FormatUint(value, 10), false, nil
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), false, nil
	default:
		return "", false, fmt.Errorf("the expression yields %s; it must yield a string, a number, or a boolean", out.Type().TypeName())
	}
}

func activation(observed observation) map[string]any {
	facts := observed.facts
	if facts == nil {
		facts = map[string]any{}
	}
	if observed.exchange == nil {
		return map[string]any{"facts": facts, "last": false}
	}
	exchange := *observed.exchange
	request := map[string]any{
		"method":  exchange.Method,
		"target":  exchange.Target,
		"path":    exchange.Target,
		"query":   map[string]any{},
		"headers": headerValues(exchange.RequestHeader),
		"body":    bodyValue(exchange.RequestHeader, exchange.RequestBody),
	}
	if target, err := url.ParseRequestURI(exchange.Target); err == nil {
		request["path"] = target.Path
		request["query"] = firstValues(target.Query())
	}
	return map[string]any{
		"facts":   facts,
		"last":    observed.last,
		"request": request,
		"response": map[string]any{
			"status":  exchange.Status,
			"headers": headerValues(exchange.ResponseHeader),
			"body":    bodyValue(exchange.ResponseHeader, exchange.ResponseBody),
		},
	}
}

func headerValues(header http.Header) map[string]any {
	values := map[string]any{}
	for name, list := range header {
		values[strings.ToLower(name)] = strings.Join(list, ", ")
	}
	return values
}

func firstValues(values url.Values) map[string]any {
	first := map[string]any{}
	for name, list := range values {
		if len(list) > 0 {
			first[name] = list[0]
		}
	}
	return first
}

func bodyValue(header http.Header, body string) any {
	if strings.HasPrefix(header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if form, err := url.ParseQuery(body); err == nil {
			return firstValues(form)
		}
	}
	var decoded any
	if err := json.Unmarshal([]byte(body), &decoded); err == nil {
		return decoded
	}
	return body
}
