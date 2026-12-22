package telemetrylint

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/types/typeutil"
)

const eventKey = "event"

// checkPrincipalLogs reports, in one file, a value under a reserved principal key that is not the
// principal type, and a principal that a log/slog call receives as a string (LOGGING.md section
// 5.1, rules 2 and 5). It checks the key-value arguments of each log/slog call, the pairs in a
// []any literal and in an append to a []any, which a call spreads later with args..., and
// slog.Attr literals. A reserved key can be the last element of a []any and its value the first
// argument of the append that directly follows. In a []any, it reports a principal as a string only
// when a log/slog call of the file spreads that slice: a different []any is not a log argument. It
// follows a variable to its initializer. The LogValue method of the principal type renders the
// principal as a string: that is its slog.LogValuer form.
func (c *checker) checkPrincipalLogs(file *ast.File) {
	for _, re := range c.cfg.logExempt {
		if re.MatchString(c.pass.Pkg.Path()) {
			return
		}
	}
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
	initializers, appendArgs := c.bindings(file)
	var logValue *ast.BlockStmt
	rendered := func(exprs []ast.Expr, stack []ast.Node) {
		for _, expr := range exprs {
			if logValue != nil && logValue.Pos() <= expr.Pos() && expr.End() <= logValue.End() {
				continue
			}
			within := func(value ast.Expr) bool { return value.Pos() <= expr.Pos() && expr.End() <= value.End() }
			if !slices.ContainsFunc(reported, within) && c.rendersPrincipal(expr, initializers, stack) {
				c.reportf(expr, "principal-log: a principal is logged as a string; log the id.Principal value under a reserved key (LOGGING.md section 5.1)")
			}
		}
	}
	spread := c.spreadSlices(file)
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
				if value, found := c.untypedPrincipalAttr(n); found && value != nil {
					reported = append(reported, value)
				}
			case isAnySlice(typ):
				adjacent(n.Elts)
				if spread[n] {
					rendered(n.Elts, stack)
				}
			}
		case *ast.CallExpr:
			switch {
			case c.isAppendToAnySlice(n):
				if args := appendArgs[n]; len(args) > len(n.Args)-1 && len(n.Args) > 1 {
					check(args[len(args)-len(n.Args)], n.Args[1])
				}
				adjacent(n.Args[1:])
				if spread[n] {
					rendered(n.Args[1:], stack)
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

// spreadUses holds the uses of one []any variable as a spread log argument, or as the input of one.
type spreadUses struct {
	// late is true for a use in a loop or a closure, and for a package-level variable: the use can
	// run after each assignment of the file.
	late bool
	at   []token.Pos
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
// of one file spread with args.... It follows each spread argument to the variable, and each
// assignment to such a variable to its value. It does not follow a function result, a field, or a
// parameter. In straight-line code of a function without a goto, it ignores an assignment after
// the last use of the variable, and an assignment that a new literal replaces before the use.
func (c *checker) spreadSlices(file *ast.File) map[ast.Expr]bool {
	exprs := make(map[ast.Expr]bool)
	vars := make(map[types.Object]*spreadUses)
	// late is true while add follows a use in a closure or a loop.
	late, changed := false, false
	var add func(expr ast.Expr)
	add = func(expr ast.Expr) {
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
				if !uses.late {
					uses.late, changed = true, true
				}
			case !slices.Contains(uses.at, expr.Pos()):
				uses.at, changed = append(uses.at, expr.Pos()), true
			}
		case *ast.SliceExpr:
			add(expr.X)
		case *ast.CompositeLit:
			exprs[expr] = true
		case *ast.CallExpr:
			if !c.isAppendToAnySlice(expr) {
				return
			}
			exprs[expr] = true
			add(expr.Args[0])
			if expr.Ellipsis.IsValid() {
				add(expr.Args[len(expr.Args)-1])
			}
		}
	}
	var assignments []sliceAssignment
	// A goto can repeat a statement or jump over one.
	jumps := make(map[*ast.FuncDecl]bool)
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
				add(n.Args[len(n.Args)-1])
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
	// replaced reports whether a new literal replaces the value of a before the use.
	replaced := func(a sliceAssignment, use token.Pos) bool {
		return slices.ContainsFunc(assignments, func(next sliceAssignment) bool {
			return next.obj == a.obj && next.ordered && next.list != nil &&
				a.value.Pos() < next.value.Pos() && next.end <= use && use < next.list.End()
		})
	}
	reaches := func(a sliceAssignment) bool {
		uses := vars[a.obj]
		if uses == nil {
			return false
		}
		if uses.late || !a.ordered {
			return true
		}
		return slices.ContainsFunc(uses.at, func(use token.Pos) bool {
			return a.value.Pos() < use && !replaced(a, use)
		})
	}
	// A value comes before its use, so the reverse order follows a slice built from a different
	// one. A closure can use a value that is assigned after it, so repeat until nothing changes.
	for changed {
		changed = false
		for _, a := range slices.Backward(assignments) {
			if reaches(a) {
				late = !a.ordered
				add(a.value)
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
	initializers, appendArgs := c.bindings(file)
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
			value = ast.Unparen(initializers[obj].valueAt(obj, name.Pos(), stack))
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
	// groupArgs returns the arguments of a slog.Group or slog.GroupAttrs call after its name. For
	// a spread argument, it returns the elements of the slice literal, or of the known literal of
	// a variable, and the call as the place of a finding in that variable.
	groupArgs := func(call *ast.CallExpr, stack []ast.Node) ([]ast.Expr, ast.Node) {
		if !call.Ellipsis.IsValid() {
			return c.keyValueArgs(call), nil
		}
		var site ast.Node
		spread := ast.Unparen(call.Args[len(call.Args)-1])
		if name, ok := spread.(*ast.Ident); ok {
			obj := c.info.ObjectOf(name)
			spread, site = ast.Unparen(initializers[obj].valueAt(obj, name.Pos(), stack)), call
		}
		if lit, ok := spread.(*ast.CompositeLit); ok && (isAnySlice(c.info.TypeOf(lit)) || isAttrSlice(c.info.TypeOf(lit))) {
			return lit.Elts, site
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
				if known := initializers[obj].valueAt(obj, ident.Pos(), stack); known != nil {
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
				if args, known := appendArgs[n]; known {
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

// consecutiveAppends returns, for each append to a []any that directly follows the declaration of
// its destination, the elements of the slice up to that append.
func (c *checker) consecutiveAppends(file *ast.File) map[*ast.CallExpr][]ast.Expr {
	appendArgs := make(map[*ast.CallExpr][]ast.Expr)
	for node := range ast.Preorder(file) {
		if block, ok := node.(*ast.BlockStmt); ok {
			c.collectAppendArgs(block, appendArgs)
		}
	}
	return appendArgs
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

// bindings returns the binding of each variable of file, and the result of consecutiveAppends.
func (c *checker) bindings(file *ast.File) (map[types.Object]binding, map[*ast.CallExpr][]ast.Expr) {
	initializers := make(map[types.Object]binding)
	bind := func(name ast.Expr, value ast.Expr, end token.Pos) {
		ident, ok := ast.Unparen(name).(*ast.Ident)
		if !ok {
			return
		}
		obj := c.info.ObjectOf(ident)
		if obj == nil {
			return
		}
		known, assigned := initializers[obj]
		if !assigned {
			initializers[obj] = binding{value: value}
		} else if !known.reassignedAt.IsValid() {
			// A reassignment ends the known binding after its RHS has been evaluated.
			known.reassignedAt = end
			initializers[obj] = known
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
				bind(name, value, n.End())
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, value := range n.Values {
					bind(n.Names[i], value, n.End())
				}
			}
		}
	}
	return initializers, c.consecutiveAppends(file)
}

// collectAppendArgs tracks consecutive assignments to a fresh []any in block, not aliases or
// control flow.
func (c *checker) collectAppendArgs(block *ast.BlockStmt, appendArgs map[*ast.CallExpr][]ast.Expr) {
	var name types.Object
	var args []ast.Expr
	for _, stmt := range block.List {
		lhs, rhs := sliceBinding(stmt)
		if lhs == nil || !isAnySlice(c.info.TypeOf(lhs)) {
			name = nil
			continue
		}
		obj := c.info.ObjectOf(lhs)
		switch rhs := ast.Unparen(rhs).(type) {
		case nil:
			name, args = obj, nil
			continue
		case *ast.CompositeLit:
			if isAnySlice(c.info.TypeOf(rhs)) {
				name, args = obj, rhs.Elts
				continue
			}
		case *ast.CallExpr:
			if name != nil && obj == name && c.isAppendToAnySlice(rhs) && !rhs.Ellipsis.IsValid() {
				if dst, ok := rhs.Args[0].(*ast.Ident); ok && c.info.ObjectOf(dst) == name {
					args = append(args, rhs.Args[1:]...)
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
			name, _ := stmt.Lhs[0].(*ast.Ident)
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
	builtin, ok := typeutil.Callee(c.info, call).(*types.Builtin)
	return ok && builtin.Name() == "append" && len(call.Args) > 0 && isAnySlice(c.info.TypeOf(call.Args[0]))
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
