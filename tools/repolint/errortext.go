package repolint

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

const errorTextSource = "AGENTS.md, Code Style"

// ErrorText reports decisions on the text of an error.
var ErrorText = &analysis.Analyzer{
	Name: "errortext",
	Doc: `reject decisions on the text of an error

errortext reports code that decides on the result of Error() for a value that implements error:

  - == and != with the text as an operand
  - a switch on the text
  - a function or method of package strings or regexp that returns more than text, such as
    strings.Contains, strings.HasPrefix, strings.Index, strings.Cut, or Regexp.MatchString,
    with the text as an argument

The text is the result of Error(), a strings or regexp function that returns only text derived
from it (strings.ToLower, strings.Split, Regexp.FindString), an index or slice of it, a
concatenation with it, or a local variable to which only such values are assigned.

A wrapped error or a changed message in a dependency makes such a decision wrong without a
compile error. Decide with errors.Is or errors.As on a sentinel or a typed error instead.
Test files and generated files are not checked.`,
	Run: runErrorText,
}

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

type errorTextChecker struct {
	pass *analysis.Pass
	text map[*types.Var]bool
}

func runErrorText(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		if strings.HasSuffix(pass.Fset.File(file.Pos()).Name(), "_test.go") || ast.IsGenerated(file) {
			continue
		}
		c := &errorTextChecker{pass: pass, text: map[*types.Var]bool{}}
		c.collectTextVars(file)
		ast.Inspect(file, c.check)
	}
	return nil, nil
}

// collectTextVars finds the local variables to which only error text is assigned. A nil value
// stands for an assignment that is not tracked, which disqualifies the variable.
func (c *errorTextChecker) collectTextVars(file *ast.File) {
	values := map[*types.Var][]ast.Expr{}
	assign := func(lhs []ast.Expr, rhs []ast.Expr, tracked bool) {
		for i, l := range lhs {
			v := c.localVar(l)
			if v == nil {
				continue
			}
			if tracked && len(lhs) == len(rhs) {
				values[v] = append(values[v], rhs[i])
			} else {
				values[v] = append(values[v], nil)
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			assign(n.Lhs, n.Rhs, n.Tok == token.ASSIGN || n.Tok == token.DEFINE)
		case *ast.ValueSpec:
			names := make([]ast.Expr, len(n.Names))
			for i, name := range n.Names {
				names[i] = name
			}
			if len(n.Values) > 0 {
				assign(names, n.Values, true)
			}
		case *ast.RangeStmt:
			assign([]ast.Expr{n.Key, n.Value}, nil, false)
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				assign([]ast.Expr{n.X}, nil, false)
			}
		}
		return true
	})

	for changed := true; changed; {
		changed = false
		for v, assigned := range values {
			if c.text[v] {
				continue
			}
			text := true
			for _, value := range assigned {
				if value == nil || !c.isText(value) {
					text = false
					break
				}
			}
			if text {
				c.text[v], changed = true, true
			}
		}
	}
}

func (c *errorTextChecker) localVar(expr ast.Expr) *types.Var {
	ident, ok := expr.(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := c.pass.TypesInfo.ObjectOf(ident).(*types.Var)
	if !ok || v.IsField() || v.Parent() == nil || v.Parent() == c.pass.Pkg.Scope() {
		return nil
	}
	return v
}

func (c *errorTextChecker) check(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.BinaryExpr:
		if (n.Op == token.EQL || n.Op == token.NEQ) && (c.isText(n.X) || c.isText(n.Y)) {
			c.report(n, "comparison with the text of an error")
		}
	case *ast.SwitchStmt:
		if n.Tag != nil && c.isText(n.Tag) {
			c.report(n.Tag, "switch on the text of an error")
		}
	case *ast.CallExpr:
		if fn := c.textFunc(n); fn != nil && !returnsOnlyText(fn) && c.anyText(n.Args) {
			c.report(n, fn.FullName()+" on the text of an error")
		}
	}
	return true
}

func (c *errorTextChecker) report(node ast.Node, what string) {
	c.pass.Reportf(node.Pos(), "errortext: %s; decide with errors.Is or errors.As on a sentinel or a typed error (%s)",
		what, errorTextSource)
}

func (c *errorTextChecker) isText(expr ast.Expr) bool {
	switch e := ast.Unparen(expr).(type) {
	case *ast.CallExpr:
		if c.isErrorCall(e) {
			return true
		}
		fn := c.textFunc(e)
		return fn != nil && returnsOnlyText(fn) && c.anyText(e.Args)
	case *ast.Ident:
		v := c.localVar(e)
		return v != nil && c.text[v]
	case *ast.IndexExpr:
		return c.isText(e.X)
	case *ast.SliceExpr:
		return c.isText(e.X)
	case *ast.BinaryExpr:
		return e.Op == token.ADD && (c.isText(e.X) || c.isText(e.Y))
	}
	return false
}

func (c *errorTextChecker) anyText(args []ast.Expr) bool {
	for _, arg := range args {
		if c.isText(arg) {
			return true
		}
	}
	return false
}

// isErrorCall reports whether call is x.Error() for an x that implements error.
func (c *errorTextChecker) isErrorCall(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Error" || len(call.Args) != 0 {
		return false
	}
	selection := c.pass.TypesInfo.Selections[sel]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	recv := selection.Recv()
	if types.Implements(recv, errorInterface) {
		return true
	}
	_, isPointer := recv.Underlying().(*types.Pointer)
	return !isPointer && !types.IsInterface(recv) && types.Implements(types.NewPointer(recv), errorInterface)
}

// textFunc returns the callee of call when it is a function or method of package strings or
// regexp.
func (c *errorTextChecker) textFunc(call *ast.CallExpr) *types.Func {
	fn, ok := typeutil.Callee(c.pass.TypesInfo, call).(*types.Func)
	if !ok || fn.Pkg() == nil {
		return nil
	}
	if path := fn.Pkg().Path(); path != "strings" && path != "regexp" {
		return nil
	}
	return fn
}

// returnsOnlyText reports whether each result of fn is a string or a []string.
func returnsOnlyText(fn *types.Func) bool {
	results := fn.Signature().Results()
	if results.Len() == 0 {
		return false
	}
	for v := range results.Variables() {
		t := v.Type()
		if slice, ok := t.(*types.Slice); ok {
			t = slice.Elem()
		}
		if basic, ok := t.(*types.Basic); !ok || basic.Kind() != types.String {
			return false
		}
	}
	return true
}
