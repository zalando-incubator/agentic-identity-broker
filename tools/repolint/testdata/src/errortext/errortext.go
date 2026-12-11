package errortext

import (
	"bytes"
	"context"
	"errors"
	"io"
	"regexp"
	"strings"
)

var errSentinel = errors.New("sentinel")

var predicate = func(err error) bool {
	return err.Error() == "EOF" // want `comparison with the text of an error`
}

var initialized = errSentinel.Error() == "sentinel" // want `comparison with the text of an error`

type codedError struct{ code int }

func (e codedError) Error() string { return "coded" }

type pointerError struct{}

func (*pointerError) Error() string { return "pointer" }

type report struct {
	Error func() string
}

func compare(err error) bool {
	if err.Error() == "context deadline exceeded" { // want `^comparison with the text of an error; decide with errors\.Is or errors\.As on a sentinel or a typed error \(tools/repolint/errortext\.go\)$`
		return true
	}
	return "EOF" != (err.Error()) // want `comparison with the text of an error`
}

func concreteTypes(coded codedError, value pointerError) bool {
	return strings.HasPrefix(coded.Error(), "coded") || // want `strings\.HasPrefix on the text of an error`
		value.Error() == "pointer" // want `comparison with the text of an error`
}

func search(err error) (bool, int) {
	found := strings.Contains(err.Error(), "deadline") // want `strings\.Contains on the text of an error`
	return found, strings.Index(err.Error(), ":")      // want `strings\.Index on the text of an error`
}

func derived(err error) bool {
	return strings.EqualFold(strings.TrimSpace(err.Error()), "eof") || // want `strings\.EqualFold on the text of an error`
		strings.Split(err.Error(), ":")[0] == "pq" || // want `comparison with the text of an error`
		err.Error()[:3] == "sql" || // want `comparison with the text of an error`
		"op: "+err.Error() == "op: EOF" // want `comparison with the text of an error`
}

func variables(err error) bool {
	message := strings.ToLower(err.Error())
	var text string = message
	var copied string
	copied = text
	return strings.Contains(copied, "timeout") // want `strings\.Contains on the text of an error`
}

func inPlace(err error) bool {
	message := err.Error()
	message = strings.TrimSpace(message)
	return message == "EOF" // want `comparison with the text of an error`
}

func loop(err error, prefixes []string) bool {
	message := err.Error()
	for _, prefix := range prefixes {
		message = strings.TrimPrefix(message, prefix)
	}
	return message == "EOF" // want `comparison with the text of an error`
}

func cut(err error) string {
	_, after, found := strings.Cut(err.Error(), ": ") // want `strings\.Cut on the text of an error`
	if found {
		return after
	}
	return ""
}

func pattern(err error) bool {
	return regexp.MustCompile(`deadline`).MatchString(err.Error()) // want `\(\*regexp\.Regexp\)\.MatchString on the text of an error`
}

func converted(err error) bool {
	b := []byte(err.Error())
	return len(b) > 0 && b[0] == 'X' // want `comparison with the text of an error`
}

func convertedPattern(err error) bool {
	return regexp.MustCompile(`deadline`).Match([]byte(err.Error())) // want `\(\*regexp\.Regexp\)\.Match on the text of an error`
}

func roundTrip(err error) bool {
	return string([]rune(err.Error())) == "EOF" // want `comparison with the text of an error`
}

func joined(err error) bool {
	parts := strings.Split(err.Error(), ":")
	return strings.Join(parts[1:], ":") == "EOF" // want `comparison with the text of an error`
}

func switches(err error) int {
	switch err.Error() { // want `switch on the text of an error`
	case "EOF":
		return 1
	}
	switch message := err.Error(); message { // want `switch on the text of an error`
	case "EOF":
		return 2
	}
	switch "EOF" { // want `switch on the text of an error`
	case "unexpected EOF", err.Error():
		return 3
	case err.Error() + ".":
		return 4
	}
	return 0
}

func closure(err error) func() bool {
	return func() bool {
		return err.Error() == "EOF" // want `comparison with the text of an error`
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

var codes = map[string]int{"EOF": 1}

func ordered(err error) bool {
	return err.Error() < "m" // want `comparison with the text of an error`
}

func counted(err error) bool {
	return len(strings.Split(err.Error(), ":")) > 1 // want `comparison with the text of an error`
}

func submatches(err error) bool {
	m := regexp.MustCompile(`(x)`).FindStringSubmatch(err.Error())
	return len(m) == 2 // want `comparison with the text of an error`
}

func allMatches(err error) bool {
	return regexp.MustCompile(`x`).FindAllStringIndex(err.Error(), -1) != nil // want `\(\*regexp\.Regexp\)\.FindAllStringIndex on the text of an error`
}

func allSubmatches(err error) bool {
	m := regexp.MustCompile(`(x)`).FindAllStringSubmatch(err.Error(), -1)
	return m[0][1] == "x" // want `comparison with the text of an error`
}

func byteSearch(err error) bool {
	return bytes.Contains([]byte(err.Error()), []byte("deadline")) // want `bytes\.Contains on the text of an error`
}

func methodValue(err error) bool {
	text := err.Error
	return text() == "EOF" // want `comparison with the text of an error`
}

func methodExpression(err error) bool {
	return error.Error(err) == "EOF" // want `comparison with the text of an error`
}

func lookup(err error) int {
	return codes[err.Error()] // want `map lookup with the text of an error`
}

func lookupFound(err error) bool {
	_, ok := codes[strings.ToLower(err.Error())] // want `map lookup with the text of an error`
	return ok
}

func boxed(err error) bool {
	return any(err.Error()) == any("EOF") // want `comparison with the text of an error`
}

func sequence(err error) bool {
	for part := range strings.SplitSeq(err.Error(), ":") {
		if part == "EOF" { // want `comparison with the text of an error`
			return true
		}
	}
	return false
}

func write(w io.Writer, err error) (int, error) {
	var b bytes.Buffer
	if _, werr := b.WriteString(err.Error()); werr != nil {
		return 0, werr
	}
	return strings.NewReplacer("\n", " ").WriteString(w, b.String())
}

func present(err error) string {
	if err.Error() != "" {
		return err.Error()
	}
	return "unknown"
}

func indexed(err error) int {
	parts := strings.Split(err.Error(), ":")
	n := 0
	for i := 0; i < len(parts); i++ {
		n += len(parts[i])
	}
	return n
}

func lines(err error) int {
	n := 0
	for line := range strings.Lines(err.Error()) {
		n += len(line)
	}
	return n
}

func writtenRows(err error) bool {
	m := regexp.MustCompile(`(x)`).FindAllStringSubmatch(err.Error(), -1)
	m[0][1] = "y"
	return m[0][1] == "y"
}

func constantSequence(values string) bool {
	for part := range strings.SplitSeq(values, ",") {
		if part == "EOF" {
			return true
		}
	}
	return false
}

func scalar(err error) bool {
	return int(err.Error()[0]) == 69 // want `comparison with the text of an error`
}

type messageText string

type initialByte byte

type errorText = string

type aliasError struct{}

func (aliasError) Error() errorText { return "alias" }

func regexpMatchBytes(err error) (bool, error) {
	return regexp.Match("deadline", []byte(err.Error())) // want `regexp\.Match on the text of an error`
}

func bytesCut(err error) []byte {
	_, after, found := bytes.Cut([]byte(err.Error()), []byte(": ")) // want `bytes\.Cut on the text of an error`
	if found {
		return after
	}
	return nil
}

func bytesCutPrefix(err error) bool {
	after, found := bytes.CutPrefix([]byte(err.Error()), []byte("op: ")) // want `bytes\.CutPrefix on the text of an error`
	return found && len(after) > 0
}

func bytesCutSuffix(err error) bool {
	before, found := bytes.CutSuffix([]byte(err.Error()), []byte("!")) // want `bytes\.CutSuffix on the text of an error`
	return found && len(before) > 0
}

func bytesCutWritten(err error) bool {
	b := []byte(err.Error())
	before, _, _ := bytes.Cut(b, []byte(":"))
	before[0] = 'X'
	return b[0] == 'X'
}

func bytesReaderRead(err error) bool {
	b := []byte(err.Error())
	_, _ = bytes.NewReader([]byte("X")).Read(b)
	return b[0] == 'X'
}

func writtenBaseSlice(err error) bool {
	parts := strings.Split(err.Error(), ":")
	rest := parts[1:]
	parts[1] = "fixed"
	return rest[0] == "fixed"
}

func unboxed(err error) bool {
	var boxed any = err.Error()
	return boxed.(string) == "EOF" // want `comparison with the text of an error`
}

func unboxedCommaOk(err error) bool {
	var boxed any = err.Error()
	s, ok := boxed.(string)
	return ok && s == "EOF" // want `comparison with the text of an error`
}

func unboxedOkOnly(err error) bool {
	var boxed any = err.Error()
	_, ok := boxed.(string)
	return ok == true
}

func mergedBytes(left, right error, pickRight bool) bool {
	var b []byte
	if pickRight {
		b = []byte(right.Error())
	} else {
		b = []byte(left.Error())
	}
	return bytes.Contains(b, []byte("EOF")) // want `bytes\.Contains on the text of an error`
}

func mergedBytesLoop(err error) bool {
	b := []byte(err.Error())
	for len(b) > 1 {
		b = b[1:]
	}
	return b[0] == 'X' // want `comparison with the text of an error`
}

func writtenJoined(err error) bool {
	parts := strings.SplitN(err.Error(), ":", 1)
	parts[0] = "fixed"
	return strings.Join(parts, ":") == "fixed"
}

func definedString(err error) bool {
	return messageText(err.Error()) == "EOF" // want `comparison with the text of an error`
}

func namedScalar(err error) bool {
	return initialByte(err.Error()[0]) == 'E' // want `comparison with the text of an error`
}

func boxedScalar(err error) bool {
	return any(int(err.Error()[0])) == any(69) // want `comparison with the text of an error`
}

func mergedMethodValue(left, right error, pickRight bool) bool {
	f := left.Error
	if pickRight {
		f = right.Error
	}
	return f() == "EOF" // want `comparison with the text of an error`
}

func aliasReturn(err aliasError) bool {
	return err.Error() == "alias" // want `comparison with the text of an error`
}

func correlatedConcat(err error, cond bool) bool {
	a, b := "p", "s"
	if cond {
		a = err.Error()
	} else {
		b = err.Error()
	}
	return a+b == "EOF" // want `comparison with the text of an error`
}

func uncorrelatedConcat(err error, cond bool) bool {
	a, b := "p", "s"
	if cond {
		a = err.Error()
	}
	return a+b == "ps"
}
