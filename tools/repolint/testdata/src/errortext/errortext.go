package errortext

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

var errSentinel = errors.New("sentinel")

var predicate = func(err error) bool {
	return err.Error() == "EOF" // want `errortext: comparison with the text of an error`
}

var initialized = errSentinel.Error() == "sentinel" // want `errortext: comparison with the text of an error`

type codedError struct{ code int }

func (e codedError) Error() string { return "coded" }

type pointerError struct{}

func (*pointerError) Error() string { return "pointer" }

type report struct {
	Error func() string
}

func compare(err error) bool {
	if err.Error() == "context deadline exceeded" { // want `^errortext: comparison with the text of an error; decide with errors\.Is or errors\.As on a sentinel or a typed error \(tools/repolint/errortext\.go\)$`
		return true
	}
	return "EOF" != (err.Error()) // want `errortext: comparison with the text of an error`
}

func concreteTypes(coded codedError, value pointerError) bool {
	return strings.HasPrefix(coded.Error(), "coded") || // want `errortext: strings\.HasPrefix on the text of an error`
		value.Error() == "pointer" // want `errortext: comparison with the text of an error`
}

func search(err error) (bool, int) {
	found := strings.Contains(err.Error(), "deadline") // want `errortext: strings\.Contains on the text of an error`
	return found, strings.Index(err.Error(), ":")      // want `errortext: strings\.Index on the text of an error`
}

func derived(err error) bool {
	return strings.EqualFold(strings.TrimSpace(err.Error()), "eof") || // want `errortext: strings\.EqualFold on the text of an error`
		strings.Split(err.Error(), ":")[0] == "pq" || // want `errortext: comparison with the text of an error`
		err.Error()[:3] == "sql" || // want `errortext: comparison with the text of an error`
		"op: "+err.Error() == "op: EOF" // want `errortext: comparison with the text of an error`
}

func variables(err error) bool {
	message := strings.ToLower(err.Error())
	var text string = message
	var copied string
	copied = text
	return strings.Contains(copied, "timeout") // want `errortext: strings\.Contains on the text of an error`
}

func inPlace(err error) bool {
	message := err.Error()
	message = strings.TrimSpace(message)
	return message == "EOF" // want `errortext: comparison with the text of an error`
}

func loop(err error, prefixes []string) bool {
	message := err.Error()
	for _, prefix := range prefixes {
		message = strings.TrimPrefix(message, prefix)
	}
	return message == "EOF" // want `errortext: comparison with the text of an error`
}

func cut(err error) string {
	_, after, found := strings.Cut(err.Error(), ": ") // want `errortext: strings\.Cut on the text of an error`
	if found {
		return after
	}
	return ""
}

func pattern(err error) bool {
	return regexp.MustCompile(`deadline`).MatchString(err.Error()) // want `errortext: \(\*regexp\.Regexp\)\.MatchString on the text of an error`
}

func converted(err error) bool {
	b := []byte(err.Error())
	return len(b) > 0 && b[0] == 'X' // want `errortext: comparison with the text of an error`
}

func convertedPattern(err error) bool {
	return regexp.MustCompile(`deadline`).Match([]byte(err.Error())) // want `errortext: \(\*regexp\.Regexp\)\.Match on the text of an error`
}

func roundTrip(err error) bool {
	return string([]rune(err.Error())) == "EOF" // want `errortext: comparison with the text of an error`
}

func joined(err error) bool {
	parts := strings.Split(err.Error(), ":")
	return strings.Join(parts[1:], ":") == "EOF" // want `errortext: comparison with the text of an error`
}

func switches(err error) int {
	switch err.Error() { // want `errortext: switch on the text of an error`
	case "EOF":
		return 1
	}
	switch message := err.Error(); message { // want `errortext: switch on the text of an error`
	case "EOF":
		return 2
	}
	switch "EOF" { // want `errortext: switch on the text of an error`
	case "unexpected EOF", err.Error():
		return 3
	case err.Error() + ".":
		return 4
	}
	return 0
}

func closure(err error) func() bool {
	return func() bool {
		return err.Error() == "EOF" // want `errortext: comparison with the text of an error`
	}
}

func permitted(err error, r report, values []string) (bool, string) {
	var coded codedError
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errSentinel) || errors.As(err, &coded) {
		return true, ""
	}
	detail := strings.TrimPrefix(err.Error(), "op: ")
	message := "op: " + err.Error()
	field := r.Error() == "field"

	reassigned := err.Error()
	reassigned = "fixed"
	taken := err.Error()
	setText(&taken)
	for _, ranged := range values {
		if ranged == "x" {
			return reassigned == "fixed" || taken == "x", ranged
		}
	}
	return field || len(detail) > 0, message
}

func setText(*string) {}

func parameter(err error, message string) bool {
	matched := message == "ready"
	message = err.Error()
	_ = message
	return matched
}

func onePath(err error, failed bool) bool {
	message := "default"
	if failed {
		message = err.Error()
	}
	return message == "default"
}

func builder(err error) string {
	var b strings.Builder
	b.WriteString(err.Error())
	return b.String()
}

func writtenBytes(err error) bool {
	b := []byte(err.Error())
	b[0] = 'X'
	return b[0] == 'X'
}

func writtenParts(err error) bool {
	parts := strings.Split(err.Error(), ":")
	parts[0] = "pq"
	return parts[0] == "pq"
}

func expanded(err error) bool {
	b := []byte(err.Error())
	if len(b) == 0 {
		return false
	}
	re := regexp.MustCompile("x")
	re.ExpandString(b[:0], "X", "x", re.FindStringSubmatchIndex("x"))
	return b[0] == 'X'
}

func found(err error) bool {
	b := []byte(err.Error())
	match := regexp.MustCompile(".").Find(b)
	if len(match) == 0 {
		return false
	}
	match[0] = 'X'
	return b[0] == 'X'
}

func writtenSubslice(err error) bool {
	parts := strings.Split(err.Error(), ":")
	rest := parts[1:]
	rest[0] = "pq"
	return parts[1] == "pq"
}
