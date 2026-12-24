package telemetrylint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"slices"
)

// valueFlow holds the values that the variables of a package's checked files get, for the rules
// that follow a variable to its value.
type valueFlow struct {
	c *checker
	// initializers holds the first value of each variable.
	initializers map[types.Object]binding
	// appendArgs holds, for each append to a []any or []slog.Attr that directly follows the
	// declaration of its destination, the elements of the slice up to that append.
	appendArgs map[*ast.CallExpr][]ast.Expr
	// assignments holds the values of the []any and []slog.Attr variables, in source order.
	assignments []sliceAssignment
	// funcs holds the functions and the closures.
	funcs []ast.Node
	// repeats holds the nodes in which source order is not execution order: a loop, a closure, and
	// a function with a goto.
	repeats []ast.Node
	// derived holds the results of principalString for each value.
	derived map[ast.Expr]bool
}

// binding is the first value assigned to a variable, and the end of the first reassignment.
type binding struct {
	value        ast.Expr
	reassignedAt token.Pos
}

// sliceAssignment is one assignment of a value to a slice variable.
type sliceAssignment struct {
	obj   types.Object
	value ast.Expr
	// list is the statement list that holds an assignment of a new literal as a statement, and end
	// is the end of that statement. After end, the variable does not hold an earlier value in list.
	list ast.Node
	end  token.Pos
}

func (c *checker) valueFlow(files []*ast.File) *valueFlow {
	f := &valueFlow{
		c:            c,
		initializers: make(map[types.Object]binding),
		appendArgs:   make(map[*ast.CallExpr][]ast.Expr),
		derived:      make(map[ast.Expr]bool),
	}
	for _, file := range files {
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			switch n := node.(type) {
			case *ast.FuncDecl:
				f.funcs = append(f.funcs, n)
			case *ast.FuncLit:
				f.funcs = append(f.funcs, n)
				f.repeats = append(f.repeats, n)
			case *ast.ForStmt, *ast.RangeStmt:
				f.repeats = append(f.repeats, n)
			case *ast.BranchStmt:
				// A goto can repeat a statement or jump over one.
				if n.Tok == token.GOTO {
					if fn := f.enclosingFunc(n.Pos()); fn != nil {
						f.repeats = append(f.repeats, fn)
					}
				}
			case *ast.BlockStmt:
				c.collectAppendArgs(n, f.appendArgs)
			case *ast.AssignStmt:
				for i, name := range n.Lhs {
					var value ast.Expr
					if len(n.Lhs) == len(n.Rhs) {
						value = n.Rhs[i]
					}
					f.assign(name, value, n, stack[len(stack)-1])
				}
			case *ast.ValueSpec:
				if len(n.Names) == len(n.Values) {
					for i, name := range n.Names {
						f.assign(name, n.Values[i], n, nil)
					}
				}
			}
			return true
		})
	}
	return f
}

// assign records that node assigns value to the variable name. The value is nil when it is not
// known.
func (f *valueFlow) assign(name, value ast.Expr, node, parent ast.Node) {
	ident, ok := ast.Unparen(name).(*ast.Ident)
	if !ok {
		return
	}
	obj := f.c.info.ObjectOf(ident)
	if obj == nil {
		return
	}
	known, assigned := f.initializers[obj]
	if !assigned {
		f.initializers[obj] = binding{value: value}
	} else if !known.reassignedAt.IsValid() {
		// A reassignment ends the known binding after its RHS has been evaluated.
		known.reassignedAt = node.End()
		f.initializers[obj] = known
	}
	if value == nil || !isLogSlice(obj.Type()) {
		return
	}
	a := sliceAssignment{obj: obj, value: value}
	if _, literal := ast.Unparen(value).(*ast.CompositeLit); literal {
		switch list := parent.(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
			a.list, a.end = list, node.End()
		}
	}
	f.assignments = append(f.assignments, a)
}

// enclosingFunc returns the innermost function or closure at pos, or nil at package level.
func (f *valueFlow) enclosingFunc(pos token.Pos) ast.Node {
	for _, fn := range slices.Backward(f.funcs) {
		if fn.Pos() <= pos && pos < fn.End() {
			return fn
		}
	}
	return nil
}

// ordered reports whether source order is execution order at pos.
func (f *valueFlow) ordered(pos token.Pos) bool {
	return f.enclosingFunc(pos) != nil && !slices.ContainsFunc(f.repeats, func(node ast.Node) bool {
		return node.Pos() <= pos && pos < node.End()
	})
}

// valueOf returns the known value of the variable name at its position, or nil when it is not
// known.
func (f *valueFlow) valueOf(name *ast.Ident) ast.Expr {
	obj := f.c.info.ObjectOf(name)
	known := f.initializers[obj]
	if known.value == nil || known.value.End() > name.Pos() {
		return nil
	}
	if !known.reassignedAt.IsValid() {
		return known.value
	}
	// Source order does not establish when a closure or another function reads a reassigned
	// captured or package-level variable.
	fn := f.enclosingFunc(name.Pos())
	if name.Pos() >= known.reassignedAt || fn == nil || obj.Parent() == f.c.pass.Pkg.Scope() || obj.Pos() < fn.Pos() {
		return nil
	}
	return known.value
}

// resolve follows a variable to its known value, also through other variables, and a conversion to
// an empty interface to its operand. Each value is before its use, so the search ends.
func (f *valueFlow) resolve(expr ast.Expr) ast.Expr {
	for {
		expr = ast.Unparen(expr)
		if call, ok := expr.(*ast.CallExpr); ok && len(call.Args) == 1 {
			if tv := f.c.info.Types[call.Fun]; tv.IsType() && isEmptyInterface(tv.Type) {
				expr = call.Args[0]
				continue
			}
		}
		name, ok := expr.(*ast.Ident)
		if !ok {
			return expr
		}
		value := f.valueOf(name)
		if value == nil {
			return expr
		}
		expr = value
	}
}

// principalString reports whether the known value of a variable is a principal, or a string that
// derives from one. Many variables can share one value, so each value is read one time.
func (f *valueFlow) principalString(name *ast.Ident) bool {
	value := f.resolve(name)
	if value == name {
		return false
	}
	result, known := f.derived[value]
	if !known {
		principal := f.c.cfg.principal
		result = isNamed(f.c.info.TypeOf(value), principal.path, principal.name) || f.c.rendersPrincipal(value, f)
		f.derived[value] = result
	}
	return result
}

// sliceSpan is the half-open element range [low, high) of a slice that reaches log/slog.
// A negative high means unbounded.
type sliceSpan struct {
	low  int
	high int
}

var allElements = sliceSpan{low: 0, high: -1}

func (s sliceSpan) empty() bool {
	return s.high >= 0 && s.low >= s.high
}

func (s sliceSpan) contains(i int) bool {
	return i >= s.low && (s.high < 0 || i < s.high)
}

func (s sliceSpan) covers(other sliceSpan) bool {
	if other.empty() {
		return true
	}
	if s.empty() || s.low > other.low {
		return false
	}
	return s.high < 0 || (other.high >= 0 && other.high <= s.high)
}

// compose returns the indices of an inner slice selected when outer slices the result of inner.
func (inner sliceSpan) compose(outer sliceSpan) sliceSpan {
	if inner.empty() || outer.empty() {
		return sliceSpan{low: 0, high: 0}
	}
	low := inner.low + outer.low
	if low < 0 {
		return sliceSpan{low: 0, high: 0}
	}
	if outer.high < 0 {
		return sliceSpan{low: low, high: inner.high}
	}
	high := inner.low + outer.high
	if high < 0 {
		return sliceSpan{low: low, high: inner.high}
	}
	if inner.high >= 0 && inner.high < high {
		high = inner.high
	}
	return sliceSpan{low: low, high: high}
}

func addSpan(spans []sliceSpan, span sliceSpan) ([]sliceSpan, bool) {
	if span.empty() {
		return spans, false
	}
	for _, existing := range spans {
		if existing.covers(span) {
			return spans, false
		}
	}
	return append(spans, span), true
}

func sliceElements(exprs []ast.Expr, spans []sliceSpan) []ast.Expr {
	var selected []ast.Expr
	for i, expr := range exprs {
		for _, span := range spans {
			if span.contains(i) {
				selected = append(selected, expr)
				break
			}
		}
	}
	return selected
}

// after returns the span of the elements that follow the first n elements.
func (s sliceSpan) after(n int) sliceSpan {
	low := max(0, s.low-n)
	if s.high < 0 {
		return sliceSpan{low: low, high: -1}
	}
	return sliceSpan{low: low, high: max(0, s.high-n)}
}

// appendedSpan returns the span of the elements that call appends, for a span of its result. When
// the length of the destination is not known, each element before the end of the span can be in it.
func (f *valueFlow) appendedSpan(call *ast.CallExpr, span sliceSpan) sliceSpan {
	if n, known := f.destinationLen(call); known {
		return span.after(n)
	}
	return sliceSpan{low: 0, high: span.high}
}

// appendedElements returns the new arguments of an append call in the spans of its result.
func (f *valueFlow) appendedElements(call *ast.CallExpr, spans []sliceSpan) []ast.Expr {
	appended := make([]sliceSpan, len(spans))
	for i, span := range spans {
		appended[i] = f.appendedSpan(call, span)
	}
	return sliceElements(call.Args[1:], appended)
}

// destinationLen returns the known length of the slice to which call appends.
func (f *valueFlow) destinationLen(call *ast.CallExpr) (n int, known bool) {
	if args, ok := f.appendArgs[call]; ok {
		return len(args) - len(call.Args[1:]), true
	}
	return f.sliceLen(call.Args[0])
}

func (f *valueFlow) sliceLen(expr ast.Expr) (n int, known bool) {
	expr = ast.Unparen(expr)
	if name, ok := expr.(*ast.Ident); ok {
		// Where source order is not execution order, the variable can hold a later value.
		if !f.ordered(name.Pos()) {
			return 0, false
		}
		expr = f.resolve(name)
	}
	switch expr := expr.(type) {
	case *ast.CompositeLit:
		return len(expr.Elts), !hasIndex(expr)
	case *ast.CallExpr:
		if !f.c.isAppend(expr) || expr.Ellipsis.IsValid() {
			return 0, false
		}
		n, known = f.destinationLen(expr)
		return n + len(expr.Args[1:]), known
	}
	return 0, false
}

// hasIndex reports whether an element of a slice literal sets its index.
func hasIndex(lit *ast.CompositeLit) bool {
	return slices.ContainsFunc(lit.Elts, func(elt ast.Expr) bool {
		_, ok := elt.(*ast.KeyValueExpr)
		return ok
	})
}

func (c *checker) sliceExprSpan(expr *ast.SliceExpr) sliceSpan {
	low := 0
	if expr.Low != nil {
		if v, ok := c.constNonNegativeInt(expr.Low); ok {
			low = v
		}
	}
	high := -1
	if expr.High != nil {
		if v, ok := c.constNonNegativeInt(expr.High); ok {
			high = v
		}
	}
	return sliceSpan{low: low, high: high}
}

func (c *checker) constNonNegativeInt(expr ast.Expr) (int, bool) {
	tv, ok := c.info.Types[expr]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.Int {
		return 0, false
	}
	v, ok := constant.Int64Val(tv.Value)
	if !ok || v < 0 || v > math.MaxInt {
		return 0, false
	}
	return int(v), true
}

type spreadUse struct {
	pos  token.Pos
	span sliceSpan
}

// spreadUses holds the uses of one slice variable as a spread argument, or as the input of one.
type spreadUses struct {
	// late holds spans used where source order is not execution order, or for a package-level
	// variable: the use can run after any assignment in the package.
	late []sliceSpan
	at   []spreadUse
}

// sources returns the slice literals and the append calls whose elements the spread arguments can
// hold, together with the index spans that reach the spread. The spans of an append call are spans
// of its result. It follows each argument to the
// variable, and each assignment to such a variable to its value, across all checked files of the
// package. It does not follow a function result, a field, or a parameter. Where source order is
// execution order, it ignores an assignment after the last use of the variable, and an assignment
// that a new literal replaces before the use.
func (f *valueFlow) sources(spreads ...ast.Expr) map[ast.Expr][]sliceSpan {
	exprs := make(map[ast.Expr][]sliceSpan)
	vars := make(map[types.Object]*spreadUses)
	expanded := make(map[types.Object]int)
	changed := false
	var add func(expr ast.Expr, span sliceSpan)
	add = func(expr ast.Expr, span sliceSpan) {
		if span.empty() {
			return
		}
		switch expr := ast.Unparen(expr).(type) {
		case *ast.Ident:
			obj := f.c.info.ObjectOf(expr)
			if obj == nil {
				return
			}
			uses := vars[obj]
			if uses == nil {
				uses = &spreadUses{}
				vars[obj] = uses
			}
			switch {
			case obj.Parent() == f.c.pass.Pkg.Scope() || !f.ordered(expr.Pos()):
				for _, existing := range uses.late {
					if existing.covers(span) {
						return
					}
				}
				expanded[obj]++
				if expanded[obj] > 4 {
					uses.late = []sliceSpan{allElements}
				} else {
					uses.late = append(uses.late, span)
				}
				changed = true
			default:
				for _, existing := range uses.at {
					if existing.pos == expr.Pos() && existing.span.covers(span) {
						return
					}
				}
				expanded[obj]++
				if expanded[obj] > 8 {
					span = allElements
				}
				uses.at = append(uses.at, spreadUse{pos: expr.Pos(), span: span})
				changed = true
			}
		case *ast.SliceExpr:
			add(expr.X, f.c.sliceExprSpan(expr).compose(span))
		case *ast.CompositeLit:
			exprs[expr], _ = addSpan(exprs[expr], span)
		case *ast.CallExpr:
			if !f.c.isAppend(expr) {
				return
			}
			exprs[expr], _ = addSpan(exprs[expr], span)
			add(expr.Args[0], span)
			if expr.Ellipsis.IsValid() {
				add(expr.Args[len(expr.Args)-1], f.appendedSpan(expr, span))
			}
		}
	}
	// replaced reports whether a new literal replaces the value of a before the use.
	replaced := func(a sliceAssignment, use token.Pos) bool {
		return slices.ContainsFunc(f.assignments, func(next sliceAssignment) bool {
			return next.obj == a.obj && next.list != nil && a.value.Pos() < next.value.Pos() &&
				next.end <= use && use < next.list.End() && f.ordered(next.value.Pos())
		})
	}
	reachedSpans := func(a sliceAssignment) []sliceSpan {
		uses := vars[a.obj]
		if uses == nil {
			return nil
		}
		var spans []sliceSpan
		for _, s := range uses.late {
			spans, _ = addSpan(spans, s)
		}
		ordered := f.ordered(a.value.Pos())
		for _, u := range uses.at {
			if !ordered || (a.value.Pos() < u.pos && !replaced(a, u.pos)) {
				spans, _ = addSpan(spans, u.span)
			}
		}
		return spans
	}
	for _, spread := range spreads {
		add(spread, allElements)
	}
	// A value comes before its use, so the reverse order follows a slice built from a different
	// one. A closure can use a value that is assigned after it, so repeat until nothing changes.
	for changed {
		changed = false
		for _, a := range slices.Backward(f.assignments) {
			for _, span := range reachedSpans(a) {
				add(a.value, span)
			}
		}
	}
	return exprs
}

// collectAppendArgs tracks consecutive assignments to a fresh []any or []slog.Attr in block, not
// aliases or control flow.
func (c *checker) collectAppendArgs(block *ast.BlockStmt, appendArgs map[*ast.CallExpr][]ast.Expr) {
	var name types.Object
	var args []ast.Expr
	for _, stmt := range block.List {
		lhs, rhs := sliceBinding(stmt)
		if lhs == nil || !isLogSlice(c.info.TypeOf(lhs)) {
			name = nil
			continue
		}
		obj := c.info.ObjectOf(lhs)
		switch rhs := ast.Unparen(rhs).(type) {
		case nil:
			name, args = obj, nil
			continue
		case *ast.CompositeLit:
			if isLogSlice(c.info.TypeOf(rhs)) && !hasIndex(rhs) {
				name, args = obj, slices.Clone(rhs.Elts)
				continue
			}
		case *ast.CallExpr:
			if name != nil && obj == name && c.isAppend(rhs) && !rhs.Ellipsis.IsValid() {
				if dst, ok := ast.Unparen(rhs.Args[0]).(*ast.Ident); ok && c.info.ObjectOf(dst) == name {
					args = append(slices.Clone(args), rhs.Args[1:]...)
					appendArgs[rhs] = args
					continue
				}
			}
		}
		name = nil
	}
}

// sliceBinding returns the variable and the value of a statement that assigns or declares one
// variable. The value is nil for a declaration without one.
func sliceBinding(stmt ast.Stmt) (*ast.Ident, ast.Expr) {
	switch stmt := stmt.(type) {
	case *ast.AssignStmt:
		if len(stmt.Lhs) == 1 && len(stmt.Rhs) == 1 {
			name, _ := ast.Unparen(stmt.Lhs[0]).(*ast.Ident)
			return name, stmt.Rhs[0]
		}
	case *ast.DeclStmt:
		decl, ok := stmt.Decl.(*ast.GenDecl)
		if !ok || decl.Tok != token.VAR || len(decl.Specs) != 1 {
			break
		}
		spec, ok := decl.Specs[0].(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 {
			break
		}
		if len(spec.Values) == 1 {
			return spec.Names[0], spec.Values[0]
		}
		return spec.Names[0], nil
	}
	return nil, nil
}
