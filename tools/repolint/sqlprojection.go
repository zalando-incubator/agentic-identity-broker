package repolint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const sqlProjectionSource = "AGENTS.md Code Style, tools/repolint/sqlprojection.go"

// sqlStatementKeywords hold the first keywords of the SQL statements that sqlprojection checks.
var sqlStatementKeywords = map[string]bool{
	"SELECT":  true,
	"WITH":    true,
	"INSERT":  true,
	"UPDATE":  true,
	"DELETE":  true,
	"MERGE":   true,
	"CREATE":  true,
	"EXPLAIN": true,
	"COPY":    true,
	"PREPARE": true,
	"DECLARE": true,
	"VALUES":  true,
	"TABLE":   true,
}

// SQLProjection reports SQL statements with a wildcard projection.
var SQLProjection = &analysis.Analyzer{
	Name: "sqlprojection",
	Doc: `reject wildcard projections in SQL statements

sqlprojection reports a constant string expression that is an SQL statement with a wildcard
projection: SELECT *, RETURNING *, a * in a select list after a comma or after DISTINCT ON (...),
or a qualified star such as t.*, "t".*, or (t).*. The value is the constant that the type checker
folds, so a query built from concatenated constants is checked as one statement and reported once,
at the largest constant expression. A constant that holds a complete statement is reported at its
declaration and not again where it is used.

The string can hold several statements separated by semicolons, such as a SET command before a
query. A statement is checked when its first word, after white space, comments, and opening
parentheses, is SELECT, WITH, INSERT, UPDATE, DELETE, MERGE, CREATE, EXPLAIN, COPY, PREPARE,
DECLARE, VALUES, or TABLE, in any case. The check skips string literals, quoted identifiers,
dollar-quoted strings, and comments in the statement. COUNT(*), multiplication, and operators that
contain a star, such as ~*, are permitted, and so is EXISTS (SELECT 1 ...).

A wildcard projection hides the columns that the code depends on and changes the result when the
schema changes. List the result columns. Test files are checked too.`,
	Run: runSQLProjection,
}

func runSQLProjection(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			expr, ok := n.(ast.Expr)
			if !ok {
				return true
			}
			value, ok := constantString(pass, expr)
			if !ok {
				return true
			}
			if isConstantReference(pass, expr) || !strings.Contains(value, "*") {
				return false
			}
			if wildcard, found := sqlWildcardProjection(value, reportedConstantRanges(pass, expr)); found {
				pass.Reportf(expr.Pos(), "SQL statement has the wildcard projection %q; list the result columns (%s)",
					wildcard, sqlProjectionSource)
			}
			return false
		})
	}
	return nil, nil
}

func constantString(pass *analysis.Pass, expr ast.Expr) (string, bool) {
	tv, ok := pass.TypesInfo.Types[expr]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

// isConstantReference reports whether expr only names a constant. The declaration of the
// constant is checked.
func isConstantReference(pass *analysis.Pass, expr ast.Expr) bool {
	_, ok := referencedConstant(pass, expr)
	return ok
}

func referencedConstant(pass *analysis.Pass, expr ast.Expr) (*types.Const, bool) {
	var ident *ast.Ident
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		ident = e
	case *ast.SelectorExpr:
		ident = e.Sel
	default:
		return nil, false
	}
	c, ok := pass.TypesInfo.Uses[ident].(*types.Const)
	return c, ok
}

type byteRange struct {
	start int
	end   int
}

// reportedConstantRanges returns the byte ranges in the folded value of expr that come from a
// referenced constant whose own value is already a statement with a wildcard projection. Those
// constants are reported at their declaration, while wildcards outside their ranges are still
// reported on expr.
func reportedConstantRanges(pass *analysis.Pass, expr ast.Expr) []byteRange {
	var ranges []byteRange
	collectReportedRanges(pass, expr, 0, &ranges)
	return ranges
}

func collectReportedRanges(pass *analysis.Pass, expr ast.Expr, pos int, ranges *[]byteRange) int {
	expr = ast.Unparen(expr)
	if c, ok := referencedConstant(pass, expr); ok && c.Val().Kind() == constant.String {
		val := constant.StringVal(c.Val())
		if _, found := sqlWildcardProjection(val, nil); found {
			*ranges = append(*ranges, byteRange{start: pos, end: pos + len(val)})
		}
		return pos + len(val)
	}
	if bin, ok := expr.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
		pos = collectReportedRanges(pass, bin.X, pos, ranges)
		return collectReportedRanges(pass, bin.Y, pos, ranges)
	}
	val, ok := constantString(pass, expr)
	if !ok {
		return pos
	}
	if call, ok := expr.(*ast.CallExpr); ok {
		if arg, ok := selectedConstantArg(pass, call, val); ok {
			return collectReportedRanges(pass, arg, pos, ranges)
		}
	}
	return pos + len(val)
}

// selectedConstantArg returns the argument whose constant value is the value val of call, when
// call is a conversion or a call of the builtin min or max.
func selectedConstantArg(pass *analysis.Pass, call *ast.CallExpr, val string) (ast.Expr, bool) {
	if _, isConv := conversionTarget(pass, call); !isConv {
		ident, ok := ast.Unparen(call.Fun).(*ast.Ident)
		if !ok {
			return nil, false
		}
		builtin, ok := pass.TypesInfo.Uses[ident].(*types.Builtin)
		if !ok || (builtin.Name() != "min" && builtin.Name() != "max") {
			return nil, false
		}
	}
	for _, arg := range call.Args {
		if argVal, ok := constantString(pass, arg); ok && argVal == val {
			return arg, true
		}
	}
	return nil, false
}

func inByteRanges(pos int, ranges []byteRange) bool {
	for _, r := range ranges {
		if pos >= r.start && pos < r.end {
			return true
		}
	}
	return false
}

type sqlTokenKind int

const (
	sqlWord     sqlTokenKind = iota // keyword, identifier, number, or parameter
	sqlQuoted                       // quoted identifier
	sqlLiteral                      // string literal
	sqlOperator                     // operator, such as * or ~*
	sqlPunct                        // one other character, such as ( ) , . or ;
)

type sqlToken struct {
	kind sqlTokenKind
	text string
	pos  int
}

// sqlWildcardProjection returns the first wildcard projection in s outside suppressed byte ranges,
// with the token before it. s can hold several statements separated by semicolons. Only the
// statements that isSQLStatement accepts are checked.
func sqlWildcardProjection(s string, suppressed []byteRange) (string, bool) {
	tokens := tokenizeSQL(s)
	for start := 0; start < len(tokens); {
		end := start
		for end < len(tokens) && (tokens[end].kind != sqlPunct || tokens[end].text != ";") {
			end++
		}
		if wildcard, found := statementWildcard(tokens[start:end], suppressed); found {
			return wildcard, true
		}
		start = end + 1
	}
	return "", false
}

func statementWildcard(tokens []sqlToken, suppressed []byteRange) (string, bool) {
	if !isSQLStatement(tokens) {
		return "", false
	}
	for i, tok := range tokens {
		if tok.kind == sqlOperator && tok.text == "*" && i > 0 && !inByteRanges(tok.pos, suppressed) && isWildcardStar(tokens, i) {
			return wildcardSnippet(tokens, i), true
		}
	}
	return "", false
}

// wildcardSnippet returns the star at tokens[i] with the token before it, and the qualifier for a
// qualified star.
func wildcardSnippet(tokens []sqlToken, i int) string {
	prev := tokens[i-1]
	if prev.text == "." && i >= 2 {
		return tokens[i-2].text + ".*"
	}
	return prev.text + " *"
}

func isSQLStatement(tokens []sqlToken) bool {
	for _, tok := range tokens {
		if tok.kind == sqlPunct && tok.text == "(" {
			continue
		}
		return tok.kind == sqlWord && sqlStatementKeywords[strings.ToUpper(tok.text)]
	}
	return false
}

// isWildcardStar reports whether the star at tokens[i] expands the columns of a row.
func isWildcardStar(tokens []sqlToken, i int) bool {
	prev := tokens[i-1]
	switch {
	case prev.kind == sqlPunct && prev.text == ".":
		return !inOperatorName(tokens, i)
	case prev.kind == sqlPunct && prev.text == ",":
		return true
	case prev.kind == sqlWord:
		if i >= 2 && tokens[i-2].kind == sqlPunct && tokens[i-2].text == "." {
			return false
		}
		switch strings.ToUpper(prev.text) {
		case "SELECT", "DISTINCT", "ALL", "RETURNING":
			return true
		}
	case prev.kind == sqlPunct && prev.text == ")":
		return closesDistinctOn(tokens, i-1)
	}
	return false
}

// inOperatorName reports whether the star at tokens[i] ends the qualified operator name of an
// OPERATOR(schema.*) construct, such as OPERATOR(pg_catalog.*), which multiplies.
func inOperatorName(tokens []sqlToken, i int) bool {
	j := i - 1
	for j >= 1 && tokens[j].text == "." && (tokens[j-1].kind == sqlWord || tokens[j-1].kind == sqlQuoted) {
		j -= 2
	}
	return j >= 1 && j < i-1 && tokens[j].kind == sqlPunct && tokens[j].text == "(" &&
		tokens[j-1].kind == sqlWord && strings.EqualFold(tokens[j-1].text, "OPERATOR")
}

// closesDistinctOn reports whether the parenthesis at tokens[closeAt] closes DISTINCT ON (...).
func closesDistinctOn(tokens []sqlToken, closeAt int) bool {
	depth := 0
	for j := closeAt; j >= 0; j-- {
		if tokens[j].kind != sqlPunct {
			continue
		}
		switch tokens[j].text {
		case ")":
			depth++
		case "(":
			depth--
			if depth == 0 {
				return j >= 2 && strings.EqualFold(tokens[j-1].text, "ON") && strings.EqualFold(tokens[j-2].text, "DISTINCT")
			}
		}
	}
	return false
}

const sqlOperatorChars = "+-*/<>=~!@#%^&|`?"

// tokenizeSQL splits s into PostgreSQL tokens. It drops white space and comments, and it does not
// fail: an unterminated literal or comment ends at the end of s.
func tokenizeSQL(s string) []sqlToken {
	var tokens []sqlToken
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case strings.HasPrefix(s[i:], "--"):
			end := strings.IndexAny(s[i:], "\n\r")
			if end < 0 {
				return tokens
			}
			i += end + 1
		case strings.HasPrefix(s[i:], "/*"):
			i = skipBlockComment(s, i)
		case c == '\'':
			end := skipQuoted(s, i, '\'', false)
			tokens = append(tokens, sqlToken{sqlLiteral, s[i:end], i})
			i = end
		case (c == 'E' || c == 'e') && i+1 < len(s) && s[i+1] == '\'' && !precededByWord(s, i):
			end := skipQuoted(s, i+1, '\'', true)
			tokens = append(tokens, sqlToken{sqlLiteral, s[i:end], i})
			i = end
		case c == '"':
			end := skipQuoted(s, i, '"', false)
			tokens = append(tokens, sqlToken{sqlQuoted, s[i:end], i})
			i = end
		case c == '$' && dollarTag(s, i) != "":
			tag := dollarTag(s, i)
			end := strings.Index(s[i+len(tag):], tag)
			if end < 0 {
				return append(tokens, sqlToken{sqlLiteral, s[i:], i})
			}
			end += i + 2*len(tag)
			tokens = append(tokens, sqlToken{sqlLiteral, s[i:end], i})
			i = end
		case isSQLWordChar(c) || (c == '.' && i+1 < len(s) && isDigit(s[i+1])):
			end := i + 1
			for end < len(s) && (isSQLWordChar(s[end]) || (s[end] == '.' && isDigit(s[i]) && !strings.Contains(s[i:end], "."))) {
				end++
			}
			tokens = append(tokens, sqlToken{sqlWord, s[i:end], i})
			i = end
		case strings.IndexByte(sqlOperatorChars, c) >= 0:
			end := i + 1
			for end < len(s) && strings.IndexByte(sqlOperatorChars, s[end]) >= 0 &&
				!strings.HasPrefix(s[end:], "--") && !strings.HasPrefix(s[end:], "/*") {
				end++
			}
			tokens = append(tokens, sqlToken{sqlOperator, s[i:end], i})
			i = end
		default:
			tokens = append(tokens, sqlToken{sqlPunct, s[i : i+1], i})
			i++
		}
	}
	return tokens
}

func isSQLWordChar(c byte) bool {
	return c == '_' || c == '$' || isDigit(c) || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func precededByWord(s string, i int) bool {
	return i > 0 && isSQLWordChar(s[i-1])
}

// skipQuoted returns the index after the quoted text that starts at s[start]. A doubled quote
// stands for one quote. With backslash, a backslash escapes the next character.
func skipQuoted(s string, start int, quote byte, backslash bool) int {
	for i := start + 1; i < len(s); i++ {
		switch {
		case backslash && s[i] == '\\':
			i++
		case s[i] == quote && i+1 < len(s) && s[i+1] == quote:
			i++
		case s[i] == quote:
			return i + 1
		}
	}
	return len(s)
}

// skipBlockComment returns the index after the block comment that starts at s[start]. Block
// comments nest.
func skipBlockComment(s string, start int) int {
	depth := 0
	for i := start; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(s[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return len(s)
}

// dollarTag returns the opening tag of a dollar-quoted string at s[i], such as $$ or $body$, or
// the empty string. A positional parameter such as $1 is not a tag.
func dollarTag(s string, i int) string {
	if precededByWord(s, i) {
		return ""
	}
	for j := i + 1; j < len(s); j++ {
		c := s[j]
		switch {
		case c == '$':
			return s[i : j+1]
		case c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80 || (isDigit(c) && j > i+1):
		default:
			return ""
		}
	}
	return ""
}
