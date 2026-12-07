package repolint

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

const errorTextSource = "tools/repolint/errortext.go"

// ErrorText reports decisions on the text of an error.
var ErrorText = &analysis.Analyzer{
	Name: "errortext",
	Doc: `reject decisions on the text of an error

errortext reports code that decides on the result of Error() for a value that implements error:

  - == and != with the text as an operand
  - a switch whose tag or case expression is the text
  - a function or method of package strings or regexp that returns a bool, an int, or an []int,
    such as strings.Contains, strings.HasPrefix, strings.Index, strings.Cut, or
    Regexp.MatchString, with the text as an argument. Writes to a strings.Builder are not
    decisions.

The text is the result of Error(), or a value that is derived from it on each path that reaches
the decision: a strings or regexp function that returns only strings (strings.ToLower,
strings.Split, Regexp.FindString), an index or slice of it, a conversion, or a concatenation
with it. A local variable is followed through its assignments in their order of execution.
A parameter, and a variable whose address is taken, are not followed.

A wrapped error or a changed message in a dependency makes such a decision wrong without a
compile error. Decide with errors.Is or errors.As on a sentinel or a typed error instead.
Test files and generated files are not checked.`,
	Requires: []*analysis.Analyzer{buildssa.Analyzer},
	Run:      runErrorText,
}

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

type errorTextChecker struct {
	pass     *analysis.Pass
	skipped  map[string]bool
	switches map[token.Pos]token.Pos
	reported map[token.Pos]bool
}

func runErrorText(pass *analysis.Pass) (any, error) {
	c := &errorTextChecker{
		pass:     pass,
		skipped:  map[string]bool{},
		switches: map[token.Pos]token.Pos{},
		reported: map[token.Pos]bool{},
	}
	for _, file := range pass.Files {
		name := pass.Fset.File(file.Pos()).Name()
		if strings.HasSuffix(name, "_test.go") || ast.IsGenerated(file) {
			c.skipped[name] = true
			continue
		}
		c.collectSwitchCases(file)
	}
	result, ok := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	if !ok {
		return nil, nil
	}
	for _, fn := range sourceFunctions(result) {
		c.checkFunction(fn)
	}
	return nil, nil
}

// sourceFunctions returns the functions of SrcFuncs and the synthetic package initializer with its
// function literals, which SrcFuncs omits. The initializer holds the package-level variable
// initializations.
func sourceFunctions(result *buildssa.SSA) []*ssa.Function {
	funcs := append([]*ssa.Function(nil), result.SrcFuncs...)
	var addAnons func(*ssa.Function)
	addAnons = func(fn *ssa.Function) {
		funcs = append(funcs, fn)
		for _, anon := range fn.AnonFuncs {
			addAnons(anon)
		}
	}
	if init := result.Pkg.Func("init"); init != nil {
		addAnons(init)
	}
	return funcs
}

// collectSwitchCases maps the position of each case expression of a tagged switch to the position
// of its tag. SSA compares the tag with each case expression at the position of the case
// expression.
func (c *errorTextChecker) collectSwitchCases(file *ast.File) {
	ast.Inspect(file, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok || sw.Tag == nil {
			return true
		}
		for _, stmt := range sw.Body.List {
			if clause, ok := stmt.(*ast.CaseClause); ok {
				for _, expr := range clause.List {
					c.switches[expr.Pos()] = sw.Tag.Pos()
				}
			}
		}
		return true
	})
}

func (c *errorTextChecker) checkFunction(fn *ssa.Function) {
	text := textValues(fn)
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			switch v := instr.(type) {
			case *ssa.BinOp:
				if (v.Op == token.EQL || v.Op == token.NEQ) && (text[v.X] || text[v.Y]) {
					if tag, ok := c.switches[v.Pos()]; ok {
						c.report(tag, "switch on the text of an error")
					} else {
						c.report(v.Pos(), "comparison with the text of an error")
					}
				}
			case *ssa.Call:
				if fn := textFunc(&v.Call); fn != nil && isDecision(fn) && anyText(text, v.Call.Args) {
					c.report(v.Pos(), fn.FullName()+" on the text of an error")
				}
			}
		}
	}
}

func (c *errorTextChecker) report(pos token.Pos, what string) {
	if !pos.IsValid() || c.reported[pos] || c.skipped[c.pass.Fset.File(pos).Name()] {
		return
	}
	c.reported[pos] = true
	c.pass.Reportf(pos, "errortext: %s; decide with errors.Is or errors.As on a sentinel or a typed error (%s)",
		what, errorTextSource)
}

// textValues returns the values of fn that hold error text on each path that reaches them. It
// starts from all values and removes those whose operands do not hold text until nothing changes,
// so that a loop that only transforms the text keeps it.
func textValues(fn *ssa.Function) map[ssa.Value]bool {
	text := map[ssa.Value]bool{}
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			if v, ok := instr.(ssa.Value); ok {
				text[v] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for v, isText := range text {
			if isText && !derivesText(text, v) {
				text[v], changed = false, true
			}
		}
	}
	return text
}

func derivesText(text map[ssa.Value]bool, v ssa.Value) bool {
	switch v := v.(type) {
	case *ssa.Call:
		if isErrorCall(&v.Call) {
			return true
		}
		fn := textFunc(&v.Call)
		return fn != nil && returnsOnlyText(fn) && anyText(text, v.Call.Args)
	case *ssa.Phi:
		for _, edge := range v.Edges {
			if !text[edge] {
				return false
			}
		}
		return len(v.Edges) > 0
	case *ssa.BinOp:
		return v.Op == token.ADD && (text[v.X] || text[v.Y])
	case *ssa.UnOp:
		element, isIndex := v.X.(*ssa.IndexAddr)
		return v.Op == token.MUL && isIndex && text[element.X] && onlyRead(element.X)
	case *ssa.Index:
		return text[v.X]
	case *ssa.Slice:
		return text[v.X] && (isString(v.Type()) || onlyRead(v))
	case *ssa.ChangeType:
		return isString(v.Type()) && text[v.X]
	case *ssa.Convert:
		return text[v.X] && (isString(v.Type()) || onlyRead(v))
	}
	return false
}

// onlyRead reports whether the elements of slice are only read: loaded, converted to a string,
// re-sliced into a slice that is only read, or passed to len, cap, or a function of package
// strings or regexp that returns no slice it could have written or that aliases its arguments.
func onlyRead(slice ssa.Value) bool {
	for _, ref := range *slice.Referrers() {
		switch ref := ref.(type) {
		case *ssa.IndexAddr:
			for _, use := range *ref.Referrers() {
				if load, ok := use.(*ssa.UnOp); !ok || load.Op != token.MUL {
					return false
				}
			}
		case *ssa.Slice:
			if !onlyRead(ref) {
				return false
			}
		case *ssa.Convert:
			if !isString(ref.Type()) {
				return false
			}
		case *ssa.Call:
			if fn := textFunc(&ref.Call); fn != nil && returnsNoAlias(fn) {
				continue
			}
			builtin, ok := ref.Call.Value.(*ssa.Builtin)
			if !ok || (builtin.Name() != "len" && builtin.Name() != "cap") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func isString(t types.Type) bool {
	basic, ok := t.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
}

func anyText(text map[ssa.Value]bool, args []ssa.Value) bool {
	for _, arg := range args {
		if text[arg] {
			return true
		}
	}
	return false
}

// isErrorCall reports whether call is x.Error() for an x that implements error.
func isErrorCall(call *ssa.CallCommon) bool {
	if call.IsInvoke() {
		return call.Method.Name() == "Error" && isErrorSignature(call.Signature()) &&
			types.Implements(call.Value.Type(), errorInterface)
	}
	callee := call.StaticCallee()
	if callee == nil || callee.Name() != "Error" || !isErrorSignature(callee.Signature) {
		return false
	}
	recv := callee.Signature.Recv()
	return recv != nil && types.Implements(recv.Type(), errorInterface)
}

func isErrorSignature(sig *types.Signature) bool {
	if sig.Params().Len() != 0 || sig.Results().Len() != 1 {
		return false
	}
	basic, ok := sig.Results().At(0).Type().(*types.Basic)
	return ok && basic.Kind() == types.String
}

// textFunc returns the callee of call when it is a function or method of package strings or
// regexp.
func textFunc(call *ssa.CallCommon) *types.Func {
	callee := call.StaticCallee()
	if callee == nil {
		return nil
	}
	fn, ok := callee.Object().(*types.Func)
	if !ok || fn.Pkg() == nil {
		return nil
	}
	if path := fn.Pkg().Path(); path != "strings" && path != "regexp" {
		return nil
	}
	return fn
}

// isDecision reports whether fn answers a question about its text arguments: it returns a bool,
// an int, or an []int. The methods of strings.Builder return the number of bytes written.
func isDecision(fn *types.Func) bool {
	if recv := fn.Signature().Recv(); recv != nil {
		if named, ok := types.Unalias(derefType(recv.Type())).(*types.Named); ok && named.Obj().Name() == "Builder" {
			return false
		}
	}
	for v := range fn.Signature().Results().Variables() {
		t := v.Type()
		if slice, ok := t.(*types.Slice); ok {
			t = slice.Elem()
		}
		if basic, ok := t.(*types.Basic); ok && (basic.Kind() == types.Bool || basic.Kind() == types.Int) {
			return true
		}
	}
	return false
}

// returnsNoAlias reports whether each result of fn is a bool, an int, an []int, or a string,
// so that it neither appends to a slice argument nor returns a sub-slice of one.
func returnsNoAlias(fn *types.Func) bool {
	for v := range fn.Signature().Results().Variables() {
		t := v.Type()
		if slice, ok := t.(*types.Slice); ok {
			t = slice.Elem()
			if basic, ok := t.(*types.Basic); !ok || basic.Kind() != types.Int {
				return false
			}
		}
		basic, ok := t.(*types.Basic)
		if !ok || (basic.Kind() != types.Bool && basic.Kind() != types.Int && basic.Kind() != types.String) {
			return false
		}
	}
	return true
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

func derefType(t types.Type) types.Type {
	if pointer, ok := t.(*types.Pointer); ok {
		return pointer.Elem()
	}
	return t
}
