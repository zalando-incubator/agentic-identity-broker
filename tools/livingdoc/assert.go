package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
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

func checkAssert(claim Claim, exchanges []evidence.Exchange) Result {
	stale := func(format string, args ...any) Result {
		return Result{Claim: claim, Verdict: verdictStale, Detail: fmt.Sprintf("`%s`: ", claim.Assert.Expr) + fmt.Sprintf(format, args...)}
	}
	env, err := assertEnv()
	if err != nil {
		return stale("%v", err)
	}
	ast, issues := env.Compile(claim.Assert.Expr)
	if issues.Err() != nil {
		return stale("invalid expression: %v", issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		return stale("invalid expression: %v", err)
	}
	if context := claim.Assert.Context; context != nil {
		var selected []evidence.Exchange
		for _, exchange := range exchanges {
			if matches(context, exchange) {
				selected = append(selected, exchange)
			}
		}
		if len(selected) == 0 {
			return stale("the block for this example (%s %s) matches no recorded exchange", context.Method, context.Target)
		}
		exchanges = selected
	}
	if len(exchanges) == 0 {
		return stale("the test recorded no exchange to read the value from")
	}
	var seen []string
	for _, exchange := range exchanges {
		out, _, err := program.Eval(activation(exchange))
		if err != nil {
			seen = appendNew(seen, err.Error())
			continue
		}
		got, isBool, err := shown(out)
		if err != nil {
			return stale("%v", err)
		}
		if got == claim.Assert.Text || (isBool && got == "true" && claim.Assert.Text != "false") {
			return Result{Claim: claim, Verdict: verdictPassed}
		}
		seen = appendNew(seen, strconv.Quote(got))
	}
	return stale("the page says %q, the test recorded %s", claim.Assert.Text, strings.Join(seen, ", "))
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

func activation(exchange evidence.Exchange) map[string]any {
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
