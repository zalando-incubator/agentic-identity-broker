package telemetrylint

import (
	"go/ast"
	"go/token"
	"go/types"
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
func (c *checker) checkPrincipalLogs(file *ast.File, flow *valueFlow, spread map[ast.Expr][]sliceSpan) {
	// A value with a diagnostic. The expressions in it do not get a second one.
	var reported []ast.Expr
	check := func(keyExpr, value ast.Expr) {
		key, ok := c.constString(keyExpr)
		if !ok || !c.cfg.logKeys[key] || slices.Contains(reported, value) || isExactNamed(c.info.TypeOf(value), c.cfg.principal) {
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
	var logValue *ast.BlockStmt
	rendered := func(exprs []ast.Expr) {
		for _, expr := range exprs {
			if logValue != nil && logValue.Pos() <= expr.Pos() && expr.End() <= logValue.End() {
				continue
			}
			within := func(value ast.Expr) bool { return value.Pos() <= expr.Pos() && expr.End() <= value.End() }
			if !slices.ContainsFunc(reported, within) && c.rendersPrincipal(expr, flow) {
				c.reportf(expr, "principal-log: a principal is logged as a string; log the id.Principal value under a reserved key (LOGGING.md section 5.1)")
			}
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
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
					rendered([]ast.Expr{value})
				}
			case isAnySlice(typ):
				adjacent(n.Elts)
				if spans := spread[n]; len(spans) > 0 {
					rendered(sliceElements(n.Elts, spans))
				}
			}
		case *ast.CallExpr:
			switch {
			case c.isAppendToAnySlice(n):
				if args := flow.appendArgs[n]; len(args) > 0 && c.alignable(args) {
					appended := func(key, value ast.Expr) {
						if value.Pos() > n.Args[0].End() {
							check(key, value)
						}
					}
					c.eachPair(args, appended)
					// A call that spreads a part of the slice reads the pairs from the start of that part.
					for _, span := range spread[n] {
						c.eachPair(sliceElements(args, []sliceSpan{span}), appended)
					}
				} else {
					if args := flow.appendArgs[n]; len(args) > len(n.Args)-1 && len(n.Args) > 1 {
						prefix := args[:len(args)-(len(n.Args)-1)]
						if !c.alignable(prefix) || c.unpairedTailKey(prefix) != nil {
							check(prefix[len(prefix)-1], n.Args[1])
						}
					}
					adjacent(n.Args[1:])
				}
				if spans := spread[n]; len(spans) > 0 {
					rendered(flow.appendedElements(n, spans))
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
				rendered(n.Args)
			}
		}
		return true
	})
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
func (c *checker) rendersPrincipal(expr ast.Expr, flow *valueFlow) bool {
	expr = flow.resolve(expr)
	if call, ok := expr.(*ast.CallExpr); ok {
		if fn, _ := typeutil.Callee(c.info, call).(*types.Func); fn != nil && c.isPrincipalMethod(fn, "LogValue") {
			return true
		}
	}
	typ := c.info.TypeOf(expr)
	if typ == nil || isNamed(typ, c.cfg.principal.path, c.cfg.principal.name) {
		return false
	}
	return isString(typ) && c.derivesThrough(expr, c.cfg.principal, flow.principalString)
}

// checkEventKeys reports, in one file, a domain event definition that log/slog receives under a
// key other than the constant event, or in a group with a name (LOGGING.md section 8). It checks
// the same places as checkPrincipalLogs. It also follows a slog.Value variable to its initializer,
// and a key in a []any to the append that supplies its value.
func (c *checker) checkEventKeys(file *ast.File, flow *valueFlow) {
	report := func(node ast.Node) {
		c.reportf(node, "event-key: a %s value is logged under a key that is not the constant %q; log it only as the value of %q (LOGGING.md section 8)",
			c.cfg.event.short(), eventKey, eventKey)
	}
	// wrapsEvent reports whether value is slog.AnyValue of a definition, or a variable with that
	// known value.
	isEvent := func(value ast.Expr) bool {
		return isExactNamed(c.info.TypeOf(flow.resolve(value)), c.cfg.event)
	}
	wrapsEvent := func(value ast.Expr) bool {
		call, ok := flow.resolve(value).(*ast.CallExpr)
		return ok && len(call.Args) == 1 && c.callsSlog(call) && isEvent(call.Args[0])
	}
	holdsEvent := func(value ast.Expr) bool {
		return isEvent(value) || wrapsEvent(value)
	}
	checkPairs := func(exprs []ast.Expr, after token.Pos) {
		for len(exprs) > 0 {
			key := exprs[0]
			if len(exprs) > 1 && c.isStringKey(key) {
				if exprs[1].Pos() > after && holdsEvent(exprs[1]) && !c.isEventKey(key) {
					report(exprs[1])
				}
				exprs = exprs[2:]
				continue
			}
			if key.Pos() > after && isEvent(key) {
				report(key)
			}
			exprs = exprs[1:]
		}
	}
	// argEvents returns the places where the arguments of a group hold a definition under the event
	// key: the definition, or the variable or the group call that supplies it.
	var attrEvents func(attr ast.Expr) []ast.Expr
	argEvents := func(args []ast.Expr) []ast.Expr {
		var found []ast.Expr
		for len(args) > 0 {
			if len(args) > 1 && c.isStringKey(args[0]) {
				if c.isEventKey(args[0]) && holdsEvent(args[1]) {
					found = append(found, args[1])
				}
				args = args[2:]
				continue
			}
			events := attrEvents(args[0])
			if _, ok := ast.Unparen(args[0]).(*ast.Ident); ok && len(events) > 0 {
				events = args[:1]
			}
			found = append(found, events...)
			args = args[1:]
		}
		return found
	}
	// groupEvents returns the places in the arguments of a group call after its name. A spread
	// slice can also go to a correct call, so the place for it is the group call.
	groupEvents := func(call *ast.CallExpr) []ast.Expr {
		if !call.Ellipsis.IsValid() {
			return argEvents(c.keyValueArgs(call))
		}
		spread := ast.Unparen(call.Args[len(call.Args)-1])
		if lit, ok := spread.(*ast.CompositeLit); ok {
			return argEvents(lit.Elts)
		}
		for source, spans := range flow.sources(spread) {
			for _, span := range spans {
				var elements []ast.Expr
				switch source := source.(type) {
				case *ast.CompositeLit:
					elements = sliceElements(source.Elts, []sliceSpan{span})
				case *ast.CallExpr:
					if known, ok := flow.appendArgs[source]; ok {
						elements = sliceElements(known, []sliceSpan{span})
					} else {
						elements = flow.appendedElements(source, []sliceSpan{span})
					}
				}
				if len(argEvents(elements)) > 0 {
					return []ast.Expr{call}
				}
			}
		}
		return nil
	}
	// Many attributes can share one value, so each value is read one time. The entry also ends the
	// search in a group that a loop appends to the slice that it spreads.
	attrs := make(map[ast.Expr][]ast.Expr)
	attrEvents = func(attr ast.Expr) []ast.Expr {
		attr = flow.resolve(attr)
		if events, known := attrs[attr]; known {
			return events
		}
		attrs[attr] = nil
		var events []ast.Expr
		switch attr := attr.(type) {
		case *ast.CallExpr:
			if name, known := c.groupName(attr); known && name == "" {
				events = groupEvents(attr)
				break
			}
			// A function that is not variadic, such as slog.Any, makes one attribute.
			sig, _ := c.info.TypeOf(attr.Fun).(*types.Signature)
			if sig != nil && !sig.Variadic() && len(attr.Args) == 2 && c.callsSlog(attr) {
				events = argEvents(attr.Args)
			}
		case *ast.CompositeLit:
			if isNamed(c.info.TypeOf(attr), pkgSlog, "Attr") {
				if key, value := attrFields(attr); key != nil && value != nil && c.isEventKey(key) && wrapsEvent(value) {
					events = []ast.Expr{value}
				}
			}
		}
		attrs[attr] = events
		return events
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CallExpr:
			switch {
			case c.isAppendToAnySlice(n):
				if args, known := flow.appendArgs[n]; known {
					checkPairs(args, n.Args[0].End())
					break
				}
				// An append can start with the value of a key in the destination slice.
				for i, arg := range n.Args[1:] {
					if holdsEvent(arg) && (i == 0 || !c.isEventKey(n.Args[i])) {
						report(arg)
					}
				}
			case c.callsSlog(n):
				if c.callsAnyValue(n) {
					break
				}
				if !n.Ellipsis.IsValid() {
					checkPairs(c.keyValueArgs(n), token.NoPos)
				}
				if name, known := c.groupName(n); known && name != "" {
					// The ledger reads the event only at the top level of a record.
					for _, event := range groupEvents(n) {
						c.reportf(event, "event-key: a %s value is logged in the group %q; log it at the top level of the record, as the value of %q (LOGGING.md section 8)",
							c.cfg.event.short(), name, eventKey)
					}
				}
			}
		case *ast.CompositeLit:
			typ := c.info.TypeOf(n)
			switch {
			case typ == nil:
			case isAnySlice(typ):
				checkPairs(n.Elts, token.NoPos)
			case isNamed(typ, pkgSlog, "Attr"):
				if key, value := attrFields(n); wrapsEvent(value) && !c.isEventKey(key) {
					report(n)
				}
			}
		}
		return true
	})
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
	return c.isAppend(call) && isAnySlice(c.info.TypeOf(call.Args[0]))
}

func (c *checker) isAppend(call *ast.CallExpr) bool {
	builtin, ok := typeutil.Callee(c.info, call).(*types.Builtin)
	return ok && builtin.Name() == "append" && len(call.Args) > 0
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
	return ok && isEmptyInterface(slice.Elem())
}

func isEmptyInterface(typ types.Type) bool {
	iface, ok := typ.Underlying().(*types.Interface)
	return ok && iface.Empty()
}

// isLogSlice reports whether a call can spread typ as log arguments.
func isLogSlice(typ types.Type) bool {
	return isAnySlice(typ) || isAttrSlice(typ)
}

func isString(typ types.Type) bool {
	basic, ok := typ.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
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
