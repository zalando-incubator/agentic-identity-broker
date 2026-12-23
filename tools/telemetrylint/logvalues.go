package telemetrylint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"slices"

	"golang.org/x/tools/go/types/typeutil"
)

const eventKey = "event"

func (c *checker) isPrincipalLogExempt() bool {
	for _, re := range c.cfg.logExempt {
		if re.MatchString(c.pass.Pkg.Path()) {
			return true
		}
	}
	return false
}

// checkPrincipalLogs reports, in one file, a value under a reserved principal key that is not the
// principal type, and a principal that a log/slog call receives as a string (LOGGING.md section
// 5.1, rules 2 and 5). It checks the key-value arguments of each log/slog call, the pairs in a
// []any literal and in an append to a []any, which a call spreads later with args..., and
// slog.Attr literals. A reserved key can be the last element of a []any and its value the first
// argument of the append that directly follows. In a []any, it reports a principal as a string only
// when a log/slog call of the package spreads that slice: a different []any is not a log argument.
// It follows a variable to its initializer. The LogValue method of the principal type renders the
// principal as a string: that is its slog.LogValuer form.
func (c *checker) checkPrincipalLogs(file *ast.File, spread map[ast.Expr][]sliceSpan) {
	// A value with a diagnostic. The expressions in it do not get a second one.
	var reported []ast.Expr
	check := func(keyExpr, value ast.Expr) {
		key, ok := c.constString(keyExpr)
		if !ok || !c.cfg.logKeys[key] || isExactNamed(c.info.TypeOf(value), c.cfg.principal) {
			return
		}
		c.reportf(value, "principal-log: key %q is reserved for principals; log the id.Principal value, not %s (LOGGING.md section 5.1)",
			key, types.ExprString(value))
		reported = append(reported, value)
	}
	// adjacent checks each expression with the one after it. Use it where the position of the
	// first key is not known: each constant reserved key counts as a key.
	adjacent := func(exprs []ast.Expr) {
		for i := 0; i+1 < len(exprs); i++ {
			check(exprs[i], exprs[i+1])
		}
	}
	state := c.bindings(file)
	var logValue *ast.BlockStmt
	rendered := func(exprs []ast.Expr, stack []ast.Node) {
		for _, expr := range exprs {
			if logValue != nil && logValue.Pos() <= expr.Pos() && expr.End() <= logValue.End() {
				continue
			}
			within := func(value ast.Expr) bool { return value.Pos() <= expr.Pos() && expr.End() <= value.End() }
			if !slices.ContainsFunc(reported, within) && c.rendersPrincipal(expr, state.initializers, stack) {
				c.reportf(expr, "principal-log: a principal is logged as a string; log the id.Principal value under a reserved key (LOGGING.md section 5.1)")
			}
		}
	}
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncDecl:
			if fn, ok := c.info.Defs[n.Name].(*types.Func); ok && c.isPrincipalMethod(fn, "LogValue") {
				logValue = n.Body
			}
		case *ast.CompositeLit:
			typ := c.info.TypeOf(n)
			switch {
			case typ == nil:
			case isNamed(typ, pkgSlog, "Attr"):
				if value, found := c.untypedPrincipalAttr(n); found {
					if value != nil {
						reported = append(reported, value)
					}
				} else if _, value := attrFields(n); value != nil {
					rendered([]ast.Expr{value}, stack)
				}
			case isAnySlice(typ):
				adjacent(n.Elts)
				if spans := spread[n]; len(spans) > 0 {
					rendered(sliceElements(n.Elts, spans), stack)
				}
			}
		case *ast.CallExpr:
			switch {
			case c.isAppendToAnySlice(n):
				if args := state.appendArgs[n]; len(args) > 0 && c.alignable(args) {
					c.eachPair(args, func(key, value ast.Expr) {
						if value.Pos() > n.Args[0].End() {
							check(key, value)
						}
					})
				} else {
					if args := state.appendArgs[n]; len(args) > len(n.Args)-1 && len(n.Args) > 1 {
						prefix := args[:len(args)-(len(n.Args)-1)]
						if !c.alignable(prefix) || c.unpairedTailKey(prefix) != nil {
							check(prefix[len(prefix)-1], n.Args[1])
						}
					}
					adjacent(n.Args[1:])
				}
				if spans := spread[n]; len(spans) > 0 {
					rendered(sliceElements(n.Args[1:], spans), stack)
				}
			case c.callsSlog(n):
				if !n.Ellipsis.IsValid() {
					args := c.keyValueArgs(n)
					if c.alignable(args) {
						c.eachPair(args, check)
					} else {
						adjacent(args)
					}
				}
				rendered(n.Args, stack)
			}
		}
		return true
	})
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

// spreadUses holds the uses of one []any variable as a spread log argument, or as the input of one.
type spreadUses struct {
	// late holds spans used in a loop or a closure, or for a package-level variable: the use can
	// run after any assignment in the package.
	late []sliceSpan
	at   []spreadUse
}

// sliceAssignment is one assignment of a value to a []any variable.
type sliceAssignment struct {
	obj   types.Object
	value ast.Expr
	// ordered is true when source order is execution order for the assignment: it is in a function
	// without a goto, and not in a loop or a closure.
	ordered bool
	// list is the statement list that holds an assignment of a new literal as a statement, and end
	// is the end of that statement. After end, the variable does not hold an earlier value in list.
	list ast.Node
	end  token.Pos
}

// spreadSlices returns the []any literals and the append calls whose elements the log/slog calls
// of files spread with args..., together with the index spans that reach log/slog. It follows each
// spread argument to the variable, and each assignment to such a variable to its value, across all
// checked files of the package. It does not follow a function result, a field, or a parameter. In
// straight-line code of a function without a goto, it ignores an assignment after the last use of
// the variable, and an assignment that a new literal replaces before the use.
func (c *checker) spreadSlices(files []*ast.File) map[ast.Expr][]sliceSpan {
	exprs := make(map[ast.Expr][]sliceSpan)
	vars := make(map[types.Object]*spreadUses)
	expanded := make(map[types.Object]int)
	// late is true while add follows a use in a closure or a loop.
	late, changed := false, false
	var add func(expr ast.Expr, span sliceSpan)
	add = func(expr ast.Expr, span sliceSpan) {
		if span.empty() {
			return
		}
		switch expr := ast.Unparen(expr).(type) {
		case *ast.Ident:
			obj := c.info.ObjectOf(expr)
			if obj == nil {
				return
			}
			uses := vars[obj]
			if uses == nil {
				uses = &spreadUses{}
				vars[obj] = uses
			}
			switch {
			case late || obj.Parent() == c.pass.Pkg.Scope():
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
			add(expr.X, c.sliceExprSpan(expr).compose(span))
		case *ast.CompositeLit:
			exprs[expr], _ = addSpan(exprs[expr], span)
		case *ast.CallExpr:
			if !c.isAppendToAnySlice(expr) {
				return
			}
			appended := sliceSpan{low: 0, high: span.high}
			exprs[expr], _ = addSpan(exprs[expr], appended)
			add(expr.Args[0], span)
			if expr.Ellipsis.IsValid() {
				add(expr.Args[len(expr.Args)-1], appended)
			}
		}
	}
	var assignments []sliceAssignment
	// A goto can repeat a statement or jump over one.
	jumps := make(map[*ast.FuncDecl]bool)
	for _, file := range files {
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			if branch, ok := node.(*ast.BranchStmt); ok && branch.Tok == token.GOTO {
				for _, parent := range stack {
					if decl, ok := parent.(*ast.FuncDecl); ok {
						jumps[decl] = true
					}
				}
			}
			return true
		})
	}
	for _, file := range files {
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			ordered := func() bool {
				inFunc := false
				for _, parent := range stack {
					switch parent := parent.(type) {
					case *ast.FuncDecl:
						inFunc = !jumps[parent]
					case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
						return false
					}
				}
				return inFunc
			}
			assign := func(name *ast.Ident, value ast.Expr, stmt ast.Stmt) {
				obj := c.info.ObjectOf(name)
				if obj == nil || !isAnySlice(obj.Type()) {
					return
				}
				a := sliceAssignment{obj: obj, value: value, ordered: ordered()}
				_, literal := ast.Unparen(value).(*ast.CompositeLit)
				if stmt != nil && literal {
					switch list := stack[len(stack)-1].(type) {
					case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
						a.list, a.end = list, stmt.End()
					}
				}
				assignments = append(assignments, a)
			}
			switch n := node.(type) {
			case *ast.CallExpr:
				if n.Ellipsis.IsValid() && c.callsSlog(n) {
					late = !ordered()
					add(n.Args[len(n.Args)-1], allElements)
				}
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i, lhs := range n.Lhs {
						if name, ok := ast.Unparen(lhs).(*ast.Ident); ok {
							assign(name, n.Rhs[i], n)
						}
					}
				}
			case *ast.ValueSpec:
				if len(n.Names) == len(n.Values) {
					for i, name := range n.Names {
						assign(name, n.Values[i], nil)
					}
				}
			}
			return true
		})
	}
	// replaced reports whether a new literal replaces the value of a before the use.
	replaced := func(a sliceAssignment, use token.Pos) bool {
		return slices.ContainsFunc(assignments, func(next sliceAssignment) bool {
			return next.obj == a.obj && next.ordered && next.list != nil &&
				a.value.Pos() < next.value.Pos() && next.end <= use && use < next.list.End()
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
		for _, u := range uses.at {
			if !a.ordered || (a.value.Pos() < u.pos && !replaced(a, u.pos)) {
				spans, _ = addSpan(spans, u.span)
			}
		}
		return spans
	}
	// A value comes before its use, so the reverse order follows a slice built from a different
	// one. A closure can use a value that is assigned after it, so repeat until nothing changes.
	for changed {
		changed = false
		for _, a := range slices.Backward(assignments) {
			for _, span := range reachedSpans(a) {
				late = !a.ordered
				add(a.value, span)
			}
		}
	}
	return exprs
}

// keyValueArgs returns the arguments of a log/slog call that hold keys, values, and attributes:
// the variadic arguments, or all arguments of a function that is not variadic, such as
// slog.String. It returns nil when one tuple expression supplies multiple parameters.
func (c *checker) keyValueArgs(call *ast.CallExpr) []ast.Expr {
	sig, ok := c.info.TypeOf(call.Fun).(*types.Signature)
	if !ok || !sig.Variadic() {
		return call.Args
	}
	fixed := sig.Params().Len() - 1
	if len(call.Args) < fixed {
		return nil
	}
	return call.Args[fixed:]
}

// alignable reports whether the static types of args show how log/slog reads them. An argument of
// an interface type can hold a string key, an attribute, or a different value.
func (c *checker) alignable(args []ast.Expr) bool {
	for _, arg := range args {
		if typ := c.info.TypeOf(arg); typ == nil || types.IsInterface(typ) {
			return false
		}
	}
	return true
}

// eachPair calls visit for each key and its value in args as log/slog reads them: a string is a
// key and the argument after it is its value. An argument of a different type stands alone.
func (c *checker) eachPair(args []ast.Expr, visit func(key, value ast.Expr)) {
	for len(args) > 1 {
		if !c.isStringKey(args[0]) {
			args = args[1:]
			continue
		}
		visit(args[0], args[1])
		args = args[2:]
	}
}

// unpairedTailKey returns the last element of an alignable prefix when log/slog reads it as a key
// awaiting its value in the next argument, or nil otherwise.
func (c *checker) unpairedTailKey(args []ast.Expr) ast.Expr {
	for len(args) > 1 {
		if !c.isStringKey(args[0]) {
			args = args[1:]
			continue
		}
		args = args[2:]
	}
	if len(args) == 1 && c.isStringKey(args[0]) {
		return args[0]
	}
	return nil
}

// untypedPrincipalAttr reports a slog.Attr literal whose reserved key holds a value other than
// slog.AnyValue of the principal type. It returns the value expression of a reported literal.
func (c *checker) untypedPrincipalAttr(lit *ast.CompositeLit) (ast.Expr, bool) {
	keyExpr, value := attrFields(lit)
	key, ok := c.constString(keyExpr)
	if !ok || !c.cfg.logKeys[key] {
		return nil, false
	}
	if value == nil {
		c.reportf(lit, "principal-log: key %q is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal (LOGGING.md section 5.1)", key)
		return nil, true
	}
	if call, ok := ast.Unparen(value).(*ast.CallExpr); ok && len(call.Args) == 1 {
		if fn, _ := typeutil.Callee(c.info, call).(*types.Func); fn != nil && isFunc(fn, pkgSlog, "AnyValue") &&
			isExactNamed(c.info.TypeOf(call.Args[0]), c.cfg.principal) {
			return nil, false
		}
	}
	c.reportf(lit, "principal-log: key %q is reserved for principals; set the slog.Attr value to slog.AnyValue of the id.Principal, not %s (LOGGING.md section 5.1)",
		key, types.ExprString(value))
	return value, true
}

// rendersPrincipal reports whether expr is a string that derives from a principal, or the result
// of the LogValue method of the principal type, which holds that string. It reads a variable as its
// known value.
func (c *checker) rendersPrincipal(expr ast.Expr, initializers map[types.Object]binding, stack []ast.Node) bool {
	expr = ast.Unparen(expr)
	if name, ok := expr.(*ast.Ident); ok {
		obj := c.info.ObjectOf(name)
		if value := initializers[obj].valueAt(obj, name.Pos(), stack); value != nil {
			expr = ast.Unparen(value)
		}
	}
	if call, ok := expr.(*ast.CallExpr); ok {
		if fn, _ := typeutil.Callee(c.info, call).(*types.Func); fn != nil && c.isPrincipalMethod(fn, "LogValue") {
			return true
		}
	}
	typ := c.info.TypeOf(expr)
	if typ == nil || isNamed(typ, c.cfg.principal.path, c.cfg.principal.name) {
		return false
	}
	basic, ok := typ.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0 && c.derives(expr, c.cfg.principal)
}

// checkEventKeys reports, in one file, a domain event definition that log/slog receives under a
// key other than the constant event, or in a group with a name (LOGGING.md section 8). It checks
// the same places as checkPrincipalLogs. It also follows a slog.Value variable to its initializer,
// and a key in a []any to the append that supplies its value.
func (c *checker) checkEventKeys(file *ast.File) {
	state := c.bindings(file)
	report := func(node ast.Node) {
		c.reportf(node, "event-key: a %s value is logged under a key that is not the constant %q; log it only as the value of %q (LOGGING.md section 8)",
			c.cfg.event.short(), eventKey, eventKey)
	}
	// wrapsEvent reports whether value is slog.AnyValue of a definition, or a variable with that
	// known value.
	wrapsEvent := func(value ast.Expr, stack []ast.Node) bool {
		value = ast.Unparen(value)
		if name, ok := value.(*ast.Ident); ok {
			obj := c.info.ObjectOf(name)
			value = ast.Unparen(state.initializers[obj].valueAt(obj, name.Pos(), stack))
		}
		call, ok := value.(*ast.CallExpr)
		return ok && len(call.Args) == 1 && c.callsSlog(call) && c.isEvent(call.Args[0])
	}
	holdsEvent := func(value ast.Expr, stack []ast.Node) bool {
		return c.isEvent(value) || wrapsEvent(value, stack)
	}
	checkPairs := func(exprs []ast.Expr, after token.Pos, stack []ast.Node) {
		for len(exprs) > 0 {
			key := exprs[0]
			if len(exprs) > 1 && c.isStringKey(key) {
				if exprs[1].Pos() > after && holdsEvent(exprs[1], stack) && !c.isEventKey(key) {
					report(exprs[1])
				}
				exprs = exprs[2:]
				continue
			}
			if key.Pos() > after && c.isEvent(key) {
				report(key)
			}
			exprs = exprs[1:]
		}
	}
	var resolveSlice func(expr ast.Expr, stack []ast.Node) ([]ast.Expr, bool)
	resolveSlice = func(expr ast.Expr, stack []ast.Node) ([]ast.Expr, bool) {
		expr = ast.Unparen(expr)
		if name, ok := expr.(*ast.Ident); ok {
			obj := c.info.ObjectOf(name)
			if elts, ok := state.sliceAt(obj, name.Pos(), stack); ok {
				return elts, true
			}
			expr = ast.Unparen(state.initializers[obj].valueAt(obj, name.Pos(), stack))
		}
		switch expr := expr.(type) {
		case *ast.CompositeLit:
			if isAnySlice(c.info.TypeOf(expr)) || isAttrSlice(c.info.TypeOf(expr)) {
				return expr.Elts, true
			}
		case *ast.CallExpr:
			if !expr.Ellipsis.IsValid() && (c.isAppendToSlice(expr, true) || c.isAppendToSlice(expr, false)) {
				if base, ok := resolveSlice(expr.Args[0], stack); ok {
					return append(slices.Clone(base), expr.Args[1:]...), true
				}
			}
		}
		return nil, false
	}
	// groupArgs returns the arguments of a slog.Group or slog.GroupAttrs call after its name. For
	// a spread argument, it returns the elements of the slice literal, of an append chain, or of
	// the tracked slice of a variable, and the call as the place of a finding in that variable.
	groupArgs := func(call *ast.CallExpr, stack []ast.Node) ([]ast.Expr, ast.Node) {
		if !call.Ellipsis.IsValid() {
			return c.keyValueArgs(call), nil
		}
		spread := ast.Unparen(call.Args[len(call.Args)-1])
		var site ast.Node
		if _, ok := spread.(*ast.Ident); ok {
			site = call
		}
		if elts, ok := resolveSlice(spread, stack); ok {
			return elts, site
		}
		return nil, nil
	}
	// checkGroup reports a definition under the event key in the arguments of a group with a name,
	// and in a group with an empty name in those arguments. It reads a variable as its known
	// value. The ledger reads the event only at the top level of a record. A finding is at site, at
	// the variable, or at the value.
	var checkGroup func(name string, args []ast.Expr, site ast.Node, stack []ast.Node)
	checkGroup = func(name string, args []ast.Expr, site ast.Node, stack []ast.Node) {
		for len(args) > 0 {
			var value ast.Expr
			arg, at := ast.Unparen(args[0]), site
			if ident, ok := arg.(*ast.Ident); ok {
				obj := c.info.ObjectOf(ident)
				if known := state.initializers[obj].valueAt(obj, ident.Pos(), stack); known != nil {
					arg = ast.Unparen(known)
					if at == nil {
						at = ident
					}
				}
			}
			switch arg := arg.(type) {
			case *ast.CallExpr:
				if inner, known := c.groupName(arg); known && inner == "" {
					innerArgs, innerSite := groupArgs(arg, stack)
					if at != nil {
						innerSite = at
					}
					checkGroup(name, innerArgs, innerSite, stack)
					break
				}
				// A function that is not variadic, such as slog.Any, makes one attribute.
				sig, _ := c.info.TypeOf(arg.Fun).(*types.Signature)
				if sig != nil && !sig.Variadic() && len(arg.Args) == 2 && c.callsSlog(arg) &&
					c.isEventKey(arg.Args[0]) && holdsEvent(arg.Args[1], stack) {
					value = arg.Args[1]
				}
			case *ast.CompositeLit:
				if isNamed(c.info.TypeOf(arg), pkgSlog, "Attr") {
					if key, attrValue := attrFields(arg); key != nil && attrValue != nil && c.isEventKey(key) && wrapsEvent(attrValue, stack) {
						value = attrValue
					}
				}
			}
			next := 1
			if len(args) > 1 && c.isStringKey(args[0]) {
				next = 2
				if c.isEventKey(args[0]) && holdsEvent(args[1], stack) {
					value, at = args[1], site
				}
			}
			if value != nil {
				var node ast.Node = value
				if at != nil {
					node = at
				}
				c.reportf(node, "event-key: a %s value is logged in the group %q; log it at the top level of the record, as the value of %q (LOGGING.md section 8)",
					c.cfg.event.short(), name, eventKey)
			}
			args = args[next:]
		}
	}
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			switch {
			case c.isAppendToAnySlice(n):
				if args, known := state.appendArgs[n]; known {
					checkPairs(args, n.Args[0].End(), stack)
					break
				}
				// An append can start with the value of a key in the destination slice.
				for i, arg := range n.Args[1:] {
					if holdsEvent(arg, stack) && (i == 0 || !c.isEventKey(n.Args[i])) {
						report(arg)
					}
				}
			case c.callsSlog(n):
				if c.callsAnyValue(n) {
					break
				}
				if !n.Ellipsis.IsValid() {
					checkPairs(c.keyValueArgs(n), token.NoPos, stack)
				}
				if name, known := c.groupName(n); known && name != "" {
					args, site := groupArgs(n, stack)
					checkGroup(name, args, site, stack)
				}
			}
		case *ast.CompositeLit:
			typ := c.info.TypeOf(n)
			switch {
			case typ == nil:
			case isAnySlice(typ):
				checkPairs(n.Elts, token.NoPos, stack)
			case isNamed(typ, pkgSlog, "Attr"):
				if key, value := attrFields(n); wrapsEvent(value, stack) && !c.isEventKey(key) {
					report(n)
				}
			}
		}
		return true
	})
}

// binding is the first value assigned to a variable, and the end of the first reassignment.
type binding struct {
	value        ast.Expr
	reassignedAt token.Pos
}

// valueAt returns the known value of the variable obj at pos, or nil when it is not known.
func (b binding) valueAt(obj types.Object, pos token.Pos, stack []ast.Node) ast.Expr {
	if b.value == nil || b.value.End() > pos {
		return nil
	}
	if !b.reassignedAt.IsValid() {
		return b.value
	}
	if pos >= b.reassignedAt {
		return nil
	}
	for _, node := range slices.Backward(stack) {
		switch node.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			// Source order does not establish when a closure reads a captured variable.
			if obj.Pos() >= node.Pos() {
				return b.value
			}
			return nil
		}
	}
	return nil
}

type sliceSnapshot struct {
	block *ast.BlockStmt
	end   token.Pos
	elts  []ast.Expr
}

type fileBindings struct {
	initializers map[types.Object]binding
	assignPos    map[types.Object][]token.Pos
	appendArgs   map[*ast.CallExpr][]ast.Expr
	snapshots    map[types.Object][]sliceSnapshot
}

// sliceAt returns the known elements of a tracked []any or []slog.Attr variable at pos from
// consecutive literal and append statements in an enclosing block, when no intervening assignment
// invalidates the snapshot.
func (b fileBindings) sliceAt(obj types.Object, pos token.Pos, stack []ast.Node) ([]ast.Expr, bool) {
	snaps := b.snapshots[obj]
	if len(snaps) == 0 {
		return nil, false
	}
	var latest *sliceSnapshot
	for i := range snaps {
		s := &snaps[i]
		if s.end <= pos && pos < s.block.End() {
			if latest == nil || s.end > latest.end {
				latest = s
			}
		}
	}
	if latest == nil {
		return nil, false
	}
	for _, p := range b.assignPos[obj] {
		if latest.end <= p && p < pos {
			return nil, false
		}
	}
	// If a closure captures obj and another assignment exists after latest, execution order is unknown.
	for _, node := range slices.Backward(stack) {
		switch node.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			if obj.Pos() < node.Pos() {
				for _, p := range b.assignPos[obj] {
					if p >= latest.end {
						return nil, false
					}
				}
			}
			return latest.elts, true
		}
	}
	return latest.elts, true
}

// groupName returns the name of a slog.Group or slog.GroupAttrs call with a constant name. A
// group with an empty name puts its attributes at the level of the group.
func (c *checker) groupName(call *ast.CallExpr) (name string, known bool) {
	fn, _ := typeutil.Callee(c.info, call).(*types.Func)
	if fn == nil || !isFunc(fn, pkgSlog, "Group") && !isFunc(fn, pkgSlog, "GroupAttrs") || len(call.Args) == 0 {
		return "", false
	}
	return c.constString(call.Args[0])
}

// bindings returns the variable bindings and consecutive append state of file.
func (c *checker) bindings(file *ast.File) fileBindings {
	state := fileBindings{
		initializers: make(map[types.Object]binding),
		assignPos:    make(map[types.Object][]token.Pos),
		appendArgs:   make(map[*ast.CallExpr][]ast.Expr),
		snapshots:    make(map[types.Object][]sliceSnapshot),
	}
	bind := func(name ast.Expr, value ast.Expr, start, end token.Pos) {
		ident, ok := ast.Unparen(name).(*ast.Ident)
		if !ok {
			return
		}
		obj := c.info.ObjectOf(ident)
		if obj == nil {
			return
		}
		state.assignPos[obj] = append(state.assignPos[obj], start)
		known, assigned := state.initializers[obj]
		if !assigned {
			state.initializers[obj] = binding{value: value}
		} else if !known.reassignedAt.IsValid() {
			// A reassignment ends the known binding after its RHS has been evaluated.
			known.reassignedAt = end
			state.initializers[obj] = known
		}
	}
	for node := range ast.Preorder(file) {
		switch n := node.(type) {
		case *ast.AssignStmt:
			for i, name := range n.Lhs {
				var value ast.Expr
				if len(n.Lhs) == len(n.Rhs) {
					value = n.Rhs[i]
				}
				bind(name, value, n.Pos(), n.End())
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, value := range n.Values {
					bind(n.Names[i], value, n.Pos(), n.End())
				}
			}
		case *ast.BlockStmt:
			c.collectAppendArgs(n, state.appendArgs, state.snapshots)
		}
	}
	return state
}

// collectAppendArgs tracks consecutive assignments to a fresh []any or []slog.Attr in block, not
// aliases or control flow.
func (c *checker) collectAppendArgs(block *ast.BlockStmt, appendArgs map[*ast.CallExpr][]ast.Expr, snapshots map[types.Object][]sliceSnapshot) {
	var name types.Object
	var args []ast.Expr
	var anySlice bool
	for _, stmt := range block.List {
		lhs, rhs := sliceBinding(stmt)
		if lhs == nil {
			name = nil
			continue
		}
		typ := c.info.TypeOf(lhs)
		isAny, isAttr := isAnySlice(typ), isAttrSlice(typ)
		if !isAny && !isAttr {
			name = nil
			continue
		}
		obj := c.info.ObjectOf(lhs)
		switch rhs := ast.Unparen(rhs).(type) {
		case nil:
			name, args, anySlice = obj, nil, isAny
			snapshots[obj] = append(snapshots[obj], sliceSnapshot{block: block, end: stmt.End()})
			continue
		case *ast.CompositeLit:
			if (isAny && isAnySlice(c.info.TypeOf(rhs))) || (isAttr && isAttrSlice(c.info.TypeOf(rhs))) {
				name, args, anySlice = obj, slices.Clone(rhs.Elts), isAny
				snapshots[obj] = append(snapshots[obj], sliceSnapshot{block: block, end: stmt.End(), elts: args})
				continue
			}
		case *ast.CallExpr:
			if name != nil && obj == name && c.isAppendToSlice(rhs, anySlice) && !rhs.Ellipsis.IsValid() {
				if dst, ok := ast.Unparen(rhs.Args[0]).(*ast.Ident); ok && c.info.ObjectOf(dst) == name {
					args = append(slices.Clone(args), rhs.Args[1:]...)
					if anySlice {
						appendArgs[rhs] = args
					}
					snapshots[obj] = append(snapshots[obj], sliceSnapshot{block: block, end: stmt.End(), elts: args})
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

func (c *checker) isEvent(expr ast.Expr) bool {
	return isExactNamed(c.info.TypeOf(expr), c.cfg.event)
}

func (c *checker) isEventKey(expr ast.Expr) bool {
	key, ok := c.constString(expr)
	return ok && key == eventKey
}

func (c *checker) isStringKey(expr ast.Expr) bool {
	typ := c.info.TypeOf(expr)
	return typ != nil && (types.Identical(typ, types.Typ[types.String]) || types.Identical(typ, types.Typ[types.UntypedString]))
}

// callsSlog reports whether call calls a function or a method of log/slog.
func (c *checker) callsSlog(call *ast.CallExpr) bool {
	fn, _ := typeutil.Callee(c.info, call).(*types.Func)
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == pkgSlog
}

func (c *checker) callsAnyValue(call *ast.CallExpr) bool {
	fn, _ := typeutil.Callee(c.info, call).(*types.Func)
	return fn != nil && isFunc(fn, pkgSlog, "AnyValue")
}

func (c *checker) isAppendToAnySlice(call *ast.CallExpr) bool {
	return c.isAppendToSlice(call, true)
}

func (c *checker) isAppendToSlice(call *ast.CallExpr, anySlice bool) bool {
	builtin, ok := typeutil.Callee(c.info, call).(*types.Builtin)
	if !ok || builtin.Name() != "append" || len(call.Args) == 0 {
		return false
	}
	typ := c.info.TypeOf(call.Args[0])
	if anySlice {
		return isAnySlice(typ)
	}
	return isAttrSlice(typ)
}

// attrFields returns the key and the value expressions of a slog.Attr literal, keyed or
// positional. An expression is nil when the literal does not set the field.
func attrFields(lit *ast.CompositeLit) (key, value ast.Expr) {
	for i, element := range lit.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if field, ok := pair.Key.(*ast.Ident); ok {
				switch field.Name {
				case "Key":
					key = pair.Value
				case "Value":
					value = pair.Value
				}
			}
			continue
		}
		switch i {
		case 0:
			key = element
		case 1:
			value = element
		}
	}
	return key, value
}

func isAnySlice(typ types.Type) bool {
	if typ == nil {
		return false
	}
	slice, ok := typ.Underlying().(*types.Slice)
	if !ok {
		return false
	}
	elem, ok := slice.Elem().Underlying().(*types.Interface)
	return ok && elem.Empty()
}

func isAttrSlice(typ types.Type) bool {
	if typ == nil {
		return false
	}
	slice, ok := typ.Underlying().(*types.Slice)
	return ok && isExactNamed(slice.Elem(), qualifiedType{path: pkgSlog, name: "Attr"})
}

// isExactNamed reports whether typ is the type q, or an alias of it. A pointer to q is not q.
func isExactNamed(typ types.Type, q qualifiedType) bool {
	if typ == nil {
		return false
	}
	named, ok := types.Unalias(typ).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Pkg() != nil && obj.Pkg().Path() == q.path && obj.Name() == q.name
}
