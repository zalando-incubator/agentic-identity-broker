package repolint

import (
	"go/ast"
	"go/constant"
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

  - a comparison (==, !=, <, <=, >, >=) with the text as an operand. A comparison with the
    empty string only tests that there is a message and is not a decision.
  - a comparison of the length of a list derived from the text, such as
    len(strings.Split(text, ":")), with a constant
  - a switch whose tag or case expression is the text
  - a map lookup with the text as the key
  - a function or method of package strings, bytes, or regexp that returns a bool, an int, or a
    slice of int, such as strings.Contains, strings.HasPrefix, strings.Index, strings.Cut,
    bytes.Contains, or Regexp.MatchString, with the text as an argument. A method whose name
    starts with Write, such as strings.Builder.WriteString, writes the text and is not a
    decision.

The text is the result of Error(), also called through a method value or a method expression,
or a value that is derived from it on each path that reaches the decision: a strings, bytes, or
regexp function that returns only strings, slices of strings, or a sequence of strings
(strings.ToLower, strings.Split, strings.SplitSeq, Regexp.FindString), an index or slice of it,
a conversion, an interface that holds it, or a concatenation with it. A local variable is
followed through its assignments in their order of execution, and a range over a sequence of
text through its loop variable. Other parameters, and variables whose address is taken, are not
followed.

A wrapped error or a changed message in a dependency makes such a decision wrong without a
compile error. Decide with errors.Is or errors.As on a sentinel or a typed error instead.
Test files and generated files are not checked.`,
	Requires: []*analysis.Analyzer{buildssa.Analyzer},
	Run:      runErrorText,
}

var (
	errorType      = types.Universe.Lookup("error").Type()
	errorInterface = errorType.Underlying().(*types.Interface)
)

type errorTextChecker struct {
	pass     *analysis.Pass
	skipped  map[string]bool
	switches map[token.Pos]token.Pos
	reported map[token.Pos]bool
	// yields holds the loop variable parameters of range-over-func bodies that receive the
	// elements of a sequence of text.
	yields map[*ssa.Parameter]bool
}

func runErrorText(pass *analysis.Pass) (any, error) {
	c := &errorTextChecker{
		pass:     pass,
		skipped:  map[string]bool{},
		switches: map[token.Pos]token.Pos{},
		reported: map[token.Pos]bool{},
		yields:   map[*ssa.Parameter]bool{},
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
// initializations. Each function comes before its function literals, so a range-over-func body is
// checked after the function that ranges.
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
	text := c.textValues(fn)
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			switch v := instr.(type) {
			case *ssa.BinOp:
				if textComparison(text, v) {
					if tag, ok := c.switches[v.Pos()]; ok {
						c.report(tag, "switch on the text of an error")
					} else {
						c.report(v.Pos(), "comparison with the text of an error")
					}
				}
			case *ssa.Lookup:
				if _, isMap := v.X.Type().Underlying().(*types.Map); isMap && text[v.Index] {
					c.report(v.Pos(), "map lookup with the text of an error")
				}
			case *ssa.Call:
				if fn := textFunc(&v.Call); fn != nil && isDecision(fn) && anyText(text, v.Call.Args) {
					c.report(v.Pos(), fn.FullName()+" on the text of an error")
				}
				c.followRange(text, v)
			}
		}
	}
}

// followRange marks the loop variable of a range-over-func body as text when call passes the
// body to a sequence of text. The body must be a closure that only this call uses, as the
// compiler creates for a range statement.
func (c *errorTextChecker) followRange(text map[ssa.Value]bool, call *ssa.Call) {
	if call.Call.IsInvoke() || !text[call.Call.Value] || len(call.Call.Args) != 1 {
		return
	}
	closure, ok := call.Call.Args[0].(*ssa.MakeClosure)
	if !ok || len(*closure.Referrers()) != 1 {
		return
	}
	if body, ok := closure.Fn.(*ssa.Function); ok && len(body.Params) == 1 {
		c.yields[body.Params[0]] = true
	}
}

// report reports without the analyzer name, because golangci-lint starts each message with it.
func (c *errorTextChecker) report(pos token.Pos, what string) {
	if !pos.IsValid() || c.reported[pos] || c.skipped[c.pass.Fset.File(pos).Name()] {
		return
	}
	c.reported[pos] = true
	c.pass.Reportf(pos, "%s; decide with errors.Is or errors.As on a sentinel or a typed error (%s)",
		what, errorTextSource)
}

// textValues returns the values of fn that hold error text on each path that reaches them. It
// starts from all values and removes those whose operands do not hold text until nothing changes,
// so that a loop that only transforms the text keeps it.
func (c *errorTextChecker) textValues(fn *ssa.Function) map[ssa.Value]bool {
	text := map[ssa.Value]bool{}
	for _, param := range fn.Params {
		if c.yields[param] {
			text[param] = true
		}
	}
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
	case *ssa.Parameter:
		// textValues adds only the loop variables of ranges over text.
		return true
	case *ssa.Call:
		if isErrorCall(&v.Call) {
			return true
		}
		fn := textFunc(&v.Call)
		return fn != nil && returnsOnlyText(fn) && anyReadableText(text, v.Call.Args)
	case *ssa.Phi:
		slice := isSliceType(v.Type())
		for _, edge := range v.Edges {
			if !text[edge] || (slice && !onlyRead(edge, nil)) {
				return false
			}
		}
		return len(v.Edges) > 0
	case *ssa.BinOp:
		return v.Op == token.ADD && (text[v.X] || text[v.Y] || phiAddDerivesText(text, v.X, v.Y))
	case *ssa.UnOp:
		element, isIndex := v.X.(*ssa.IndexAddr)
		return v.Op == token.MUL && isIndex && text[element.X] && onlyRead(element.X, nil)
	case *ssa.Index:
		return text[v.X]
	case *ssa.Slice:
		return text[v.X] && (isString(v.Type()) || onlyRead(v.X, nil))
	case *ssa.ChangeType:
		return text[v.X] && (!isSliceType(v.Type()) || onlyRead(v.X, nil))
	case *ssa.Convert:
		return text[v.X] && (!isSliceType(v.Type()) || onlyRead(v, nil))
	case *ssa.MakeInterface:
		return !isSliceType(v.X.Type()) && !isTextSeq(v.X.Type()) && text[v.X]
	case *ssa.TypeAssert:
		return !isSliceType(v.AssertedType) && text[v.X]
	case *ssa.Extract:
		ta, ok := v.Tuple.(*ssa.TypeAssert)
		return ok && v.Index == 0 && text[ta]
	}
	return false
}

func phiAddDerivesText(text map[ssa.Value]bool, x, y ssa.Value) bool {
	px, okX := x.(*ssa.Phi)
	py, okY := y.(*ssa.Phi)
	if !okX || !okY || px.Block() != py.Block() || len(px.Edges) == 0 || len(px.Edges) != len(py.Edges) {
		return false
	}
	for i := range px.Edges {
		if !text[px.Edges[i]] && !text[py.Edges[i]] {
			return false
		}
	}
	return true
}

// textComparison reports whether v compares the text, other than with the empty string, or
// compares the length of a list derived from the text with a constant.
func textComparison(text map[ssa.Value]bool, v *ssa.BinOp) bool {
	switch v.Op {
	case token.EQL, token.NEQ:
		if isEmptyString(v.X) || isEmptyString(v.Y) {
			return false
		}
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
	default:
		return false
	}
	if text[v.X] || text[v.Y] {
		return true
	}
	_, constX := v.X.(*ssa.Const)
	_, constY := v.Y.(*ssa.Const)
	return (constY && isTextCount(text, v.X)) || (constX && isTextCount(text, v.Y))
}

// isTextCount reports whether v is the length of a list derived from the text, such as the parts
// of strings.Split or the submatches of Regexp.FindStringSubmatch.
func isTextCount(text map[ssa.Value]bool, v ssa.Value) bool {
	call, ok := v.(*ssa.Call)
	if !ok || len(call.Call.Args) != 1 {
		return false
	}
	if builtin, ok := call.Call.Value.(*ssa.Builtin); !ok || builtin.Name() != "len" {
		return false
	}
	list := call.Call.Args[0]
	slice, ok := list.Type().Underlying().(*types.Slice)
	if !ok || !text[list] {
		return false
	}
	_, nested := slice.Elem().Underlying().(*types.Slice)
	return nested || isString(slice.Elem())
}

func isEmptyString(v ssa.Value) bool {
	c, ok := v.(*ssa.Const)
	return ok && c.Value != nil && c.Value.Kind() == constant.String && constant.StringVal(c.Value) == ""
}

// onlyRead reports whether the elements of slice are only read: loaded, converted to a string,
// re-sliced, type-changed, merged, returned, or passed to len, cap, a bytes.Cut* function whose
// extracted slice results are only read, or a function of package strings, bytes, or regexp that
// returns no slice it could have written or that aliases its arguments. A loaded element that is
// a slice must itself be only read.
func onlyRead(slice ssa.Value, seen map[ssa.Value]bool) bool {
	if seen[slice] {
		return true
	}
	if seen == nil {
		seen = map[ssa.Value]bool{}
	}
	seen[slice] = true
	for _, ref := range *slice.Referrers() {
		switch ref := ref.(type) {
		case *ssa.IndexAddr:
			for _, use := range *ref.Referrers() {
				load, ok := use.(*ssa.UnOp)
				if !ok || load.Op != token.MUL {
					return false
				}
				if isSliceType(load.Type()) && !onlyRead(load, seen) {
					return false
				}
			}
		case *ssa.Slice:
			if !onlyRead(ref, seen) {
				return false
			}
		case *ssa.ChangeType:
			if !onlyRead(ref, seen) {
				return false
			}
		case *ssa.Phi:
			if !onlyRead(ref, seen) {
				return false
			}
		case *ssa.Convert:
			if !isString(ref.Type()) {
				return false
			}
		case *ssa.Return:
			continue
		case *ssa.Call:
			if fn := textFunc(&ref.Call); fn != nil {
				if returnsNoAlias(fn) {
					continue
				}
				if isBytesCut(fn) && extractedSlicesOnlyRead(ref, seen) {
					continue
				}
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

func isSliceType(t types.Type) bool {
	_, ok := t.Underlying().(*types.Slice)
	return ok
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

func anyReadableText(text map[ssa.Value]bool, args []ssa.Value) bool {
	for _, arg := range args {
		if text[arg] && (!isSliceType(arg.Type()) || onlyRead(arg, nil)) {
			return true
		}
	}
	return false
}

// isErrorCall reports whether call is x.Error() for an x that implements error, called directly,
// through a method value, or through a method expression.
func isErrorCall(call *ssa.CallCommon) bool {
	if call.IsInvoke() {
		return call.Method.Name() == "Error" && isErrorSignature(call.Signature()) &&
			types.Implements(call.Value.Type(), errorInterface)
	}
	return isErrorCallee(call.Value, nil)
}

func isErrorCallee(v ssa.Value, seen map[ssa.Value]bool) bool {
	switch v := v.(type) {
	case *ssa.Function:
		return isErrorMethod(v)
	case *ssa.MakeClosure:
		fn, ok := v.Fn.(*ssa.Function)
		return ok && isErrorMethod(fn)
	case *ssa.Phi:
		if len(v.Edges) == 0 {
			return false
		}
		if seen[v] {
			return true
		}
		if seen == nil {
			seen = map[ssa.Value]bool{}
		}
		seen[v] = true
		for _, edge := range v.Edges {
			if !isErrorCallee(edge, seen) {
				return false
			}
		}
		return true
	}
	return false
}

func isErrorMethod(callee *ssa.Function) bool {
	method, ok := callee.Object().(*types.Func)
	if !ok || method.Name() != "Error" || !isErrorSignature(method.Signature()) {
		return false
	}
	recv := method.Signature().Recv()
	return recv != nil && types.Implements(recv.Type(), errorInterface)
}

func isErrorSignature(sig *types.Signature) bool {
	if sig.Params().Len() != 0 || sig.Results().Len() != 1 {
		return false
	}
	basic, ok := types.Unalias(sig.Results().At(0).Type()).(*types.Basic)
	return ok && basic.Kind() == types.String
}

// textFunc returns the callee of call when it is a function or method of package strings, bytes,
// or regexp.
func textFunc(call *ssa.CallCommon) *types.Func {
	callee := call.StaticCallee()
	if callee == nil {
		return nil
	}
	fn, ok := callee.Object().(*types.Func)
	if !ok || fn.Pkg() == nil {
		return nil
	}
	switch fn.Pkg().Path() {
	case "strings", "bytes", "regexp":
		return fn
	}
	return nil
}

// isDecision reports whether fn answers a question about its text arguments: it returns a bool,
// an int, or a slice of int. A method whose name starts with Write returns the number of bytes
// written.
func isDecision(fn *types.Func) bool {
	if fn.Signature().Recv() != nil && strings.HasPrefix(fn.Name(), "Write") {
		return false
	}
	for v := range fn.Signature().Results().Variables() {
		if basic, ok := elementType(v.Type()).(*types.Basic); ok &&
			(basic.Kind() == types.Bool || basic.Kind() == types.Int) {
			return true
		}
	}
	return false
}

// returnsNoAlias reports whether each result of fn is a bool, an int, a slice of int, a string, or
// (for a package-level function) an error, so that it neither appends to nor writes a slice
// argument and returns no sub-slice of one.
func returnsNoAlias(fn *types.Func) bool {
	for v := range fn.Signature().Results().Variables() {
		if fn.Signature().Recv() == nil && types.Identical(v.Type(), errorType) {
			continue
		}
		_, isSlice := v.Type().(*types.Slice)
		basic, ok := elementType(v.Type()).(*types.Basic)
		switch {
		case !ok:
			return false
		case isSlice && basic.Kind() != types.Int:
			return false
		case !isSlice && basic.Kind() != types.Bool && basic.Kind() != types.Int && basic.Kind() != types.String:
			return false
		}
	}
	return true
}

func isBytesCut(fn *types.Func) bool {
	if fn.Pkg() == nil || fn.Pkg().Path() != "bytes" || fn.Signature().Recv() != nil {
		return false
	}
	switch fn.Name() {
	case "Cut", "CutLast", "CutPrefix", "CutSuffix":
		return true
	}
	return false
}

func extractedSlicesOnlyRead(call *ssa.Call, seen map[ssa.Value]bool) bool {
	for _, ref := range *call.Referrers() {
		extract, ok := ref.(*ssa.Extract)
		if !ok {
			return false
		}
		if isSliceType(extract.Type()) && !onlyRead(extract, seen) {
			return false
		}
	}
	return true
}

// returnsOnlyText reports whether each result of fn is a string, a slice of strings at any depth,
// or an iter.Seq[string].
func returnsOnlyText(fn *types.Func) bool {
	results := fn.Signature().Results()
	if results.Len() == 0 {
		return false
	}
	for v := range results.Variables() {
		if isTextSeq(v.Type()) {
			continue
		}
		if basic, ok := elementType(v.Type()).(*types.Basic); !ok || basic.Kind() != types.String {
			return false
		}
	}
	return true
}

// isTextSeq reports whether t is iter.Seq[string].
func isTextSeq(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != "iter" || named.Obj().Name() != "Seq" {
		return false
	}
	args := named.TypeArgs()
	if args.Len() != 1 {
		return false
	}
	basic, ok := args.At(0).(*types.Basic)
	return ok && basic.Kind() == types.String
}

// elementType returns the element type of t after removing each level of slice.
func elementType(t types.Type) types.Type {
	for {
		slice, ok := t.(*types.Slice)
		if !ok {
			return t
		}
		t = slice.Elem()
	}
}
