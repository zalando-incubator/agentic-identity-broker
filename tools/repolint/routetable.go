package repolint

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"reflect"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const chiPackage = "github.com/go-chi/chi/v5"

// Route is one registration of a handler for a method and a path.
type Route struct {
	// Method is the HTTP method in upper case.
	Method string
	// Path is the full chi pattern: the patterns of the enclosing Route calls and the pattern of
	// the registration. For the "/" pattern of a Route subrouter, it is the pattern of the Route
	// call, without a trailing slash.
	Path string
	// TrailingSlash reports that chi also serves Path with a trailing slash: a Route subrouter
	// serves its "/" pattern with and without one. Any other route is served only at Path.
	TrailingSlash bool
	// Pos is the position of the registering call.
	Pos token.Pos
}

// Unextracted is a registration that RouteTable cannot add to the route table.
type Unextracted struct {
	Pos    token.Pos
	Reason string
}

// RouteSetup holds the routes that one function registers on the routers it receives.
type RouteSetup struct {
	// Name is the function name. For a method, it is the receiver type name, a dot, and the
	// method name.
	Name string
	// Pos is the position of the function name.
	Pos token.Pos
	// Routes are in registration order.
	Routes []Route
	// Unextracted is not empty when Routes can be incomplete.
	Unextracted []Unextracted
}

// Routes is the result of the RouteTable analyzer for one package.
type Routes struct {
	// Setups has one entry for each function that has a chi router parameter, in source order.
	Setups []*RouteSetup
}

// Setup returns the entry of the function with that name, or nil.
func (r *Routes) Setup(name string) *RouteSetup {
	for _, setup := range r.Setups {
		if setup.Name == name {
			return setup
		}
	}
	return nil
}

// RouteTable extracts the chi route registrations of a package. It reports no diagnostics.
var RouteTable = &analysis.Analyzer{
	Name: "routetable",
	Doc: `extract the chi route table

routetable returns a *Routes. For each function in the production code of the package that
has a parameter of type chi.Router or *chi.Mux, the table holds the routes that the function
registers on that router: the method, the full path, and the position of the registering call.
The parameter has the empty path prefix.

It follows:

  - Get, Post, Put, Patch, Delete, Head, Options, Connect, Trace, and Query
  - Method and MethodFunc with a constant method
  - Route with a function literal or a function of the same package, which adds the pattern to
    the prefix, also when Route calls are nested
  - Group, also with a nil function, and With chains, which keep the prefix
  - a router that is assigned to a variable
  - a call that passes a router to a function of the same package
  - a function literal that is called where it is written

A registration in an if statement is a route: the table is the set of routes that the function
can register. A Route call without registrations adds no route.

A path keeps the trailing slash of its pattern. The "/" pattern of a Route subrouter is the
exception: its path is the prefix without a trailing slash, and TrailingSlash is set, because chi
serves it with and without one. A parameter matcher, such as {resource:.*}, stays in the path.
RouteShape removes it for a comparison.

It records as unextracted, without a route: Handle and HandleFunc, which register every method;
Mount; a pattern or a method that is not a constant; and a router that is passed to a function
outside the package. It also records as unextracted each place where it cannot tell which router
a registration uses: a function literal that uses a router and is not an argument of Route or
Group, a deferred or goroutine call that uses a router, a router method used as a value, a router
that escapes into a pointer, composite value, field, element, channel, or package variable, a
router variable whose value depends on the path through the function, a router variable that a
range clause assigns, a router that is passed to a variadic parameter, a router with no known
prefix, and a recursive call that changes the prefix. A caller that needs the full table must fail when a function has
unextracted registrations. Test files are not read.`,
	Run:        runRouteTable,
	ResultType: reflect.TypeFor[*Routes](),
}

func runRouteTable(pass *analysis.Pass) (any, error) {
	table := &Routes{}
	decls := map[*types.Func]*ast.FuncDecl{}
	var functions []*types.Func
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if obj, ok := pass.TypesInfo.Defs[fn.Name].(*types.Func); ok {
				decls[obj] = fn
				functions = append(functions, obj)
			}
		}
	}
	for _, function := range functions {
		decl := decls[function]
		routers := routerParams(pass, decl.Type)
		if len(routers) == 0 {
			continue
		}
		setup := &RouteSetup{Name: setupName(function), Pos: decl.Name.Pos()}
		walker := &routeWalker{pass: pass, decls: decls, setup: setup, routers: map[types.Object]binding{}, active: map[*ast.FuncDecl]map[int]routerValue{decl: routers}}
		walker.bindParams(decl.Type, routers)
		walker.walk(decl.Body)
		table.Setups = append(table.Setups, setup)
	}
	return table, nil
}

func setupName(fn *types.Func) string {
	recv := fn.Signature().Recv()
	if recv == nil {
		return fn.Name()
	}
	receiver := recv.Type()
	if ptr, ok := types.Unalias(receiver).(*types.Pointer); ok {
		receiver = ptr.Elem()
	}
	if named, ok := types.Unalias(receiver).(*types.Named); ok {
		return named.Obj().Name() + "." + fn.Name()
	}
	return fn.Name()
}

// routerParams returns the empty path prefix for the index of each named parameter of a chi
// router type.
func routerParams(pass *analysis.Pass, fn *ast.FuncType) map[int]routerValue {
	routers := map[int]routerValue{}
	index := 0
	for _, field := range fn.Params.List {
		for _, name := range field.Names {
			if obj := pass.TypesInfo.Defs[name]; obj != nil && isChiRouter(obj.Type()) {
				routers[index] = routerValue{kind: routerKnown}
			}
			index++
		}
		if len(field.Names) == 0 {
			index++
		}
	}
	return routers
}

func isChiRouter(t types.Type) bool {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Pkg() != nil && obj.Pkg().Path() == chiPackage && (obj.Name() == "Router" || obj.Name() == "Mux")
}

type routerKind uint8

const (
	// routerNone means the expression is not a tracked or uncertain chi router.
	routerNone routerKind = iota
	// routerKnown means the router derives from a setup parameter with a known path prefix.
	routerKnown
	// routerDetached means the router is a fresh local router (chi.NewRouter or chi.NewMux) or
	// already produced an unextracted diagnostic at the expression that created it.
	routerDetached
	// routerUnknown means the expression has a chi router type whose provenance is unknown.
	routerUnknown
)

type routerValue struct {
	kind   routerKind
	prefix string
}

func (v routerValue) tracked() bool {
	return v.kind == routerKnown || v.kind == routerUnknown
}

// binding is the router value that a variable holds.
type binding struct {
	value routerValue
	// region is the region of the statement that set the value.
	region int
}

type routeWalker struct {
	pass  *analysis.Pass
	decls map[*types.Func]*ast.FuncDecl
	setup *RouteSetup
	// routers holds each router variable that the function on top of the call path can use.
	routers map[types.Object]binding
	// active maps each function on the current call path to the router values that it received,
	// by parameter index.
	active map[*ast.FuncDecl]map[int]routerValue
	// region identifies the statements that run under the same conditions. The body of an if
	// statement, a loop, a case clause, and a short-circuit right operand each have a region of
	// their own.
	region  int
	parents []int
}

// walk follows node in execution order.
func (w *routeWalker) walk(node ast.Node) {
	if node == nil {
		return
	}
	ast.Inspect(node, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			if w.usesRouter(n.Body) {
				w.unextracted(n, "the function literal uses the router, and it is not an argument of Route or Group; register the routes outside the function literal")
			}
		case *ast.DeferStmt:
			if w.usesRouter(n.Call) {
				w.unextracted(n, "a deferred call uses the router; register the routes directly")
			} else {
				w.walk(n.Call)
			}
		case *ast.GoStmt:
			if w.usesRouter(n.Call) {
				w.unextracted(n, "a goroutine call uses the router; register the routes directly")
			} else {
				w.walk(n.Call)
			}
		case *ast.AssignStmt:
			w.assign(n)
		case *ast.ValueSpec:
			w.declare(n)
		case *ast.CallExpr:
			w.call(n)
		case *ast.SelectorExpr:
			w.eval(n)
		case *ast.UnaryExpr:
			w.eval(n)
		case *ast.TypeAssertExpr:
			w.eval(n)
		case *ast.CompositeLit:
			w.compositeLit(n)
		case *ast.SendStmt:
			w.walk(n.Chan)
			w.checkNoEscape(n.Value, "the router is sent on a channel; pass the router directly")
		case *ast.BinaryExpr:
			if n.Op != token.LAND && n.Op != token.LOR {
				return true
			}
			w.walk(n.X)
			w.branch(n.Y)
		case *ast.IfStmt:
			w.walk(n.Init)
			w.walk(n.Cond)
			w.branch(n.Body)
			w.branch(n.Else)
		case *ast.ForStmt:
			w.walk(n.Init)
			w.walk(n.Cond)
			w.branch(n.Body, n.Post)
		case *ast.RangeStmt:
			w.walk(n.X)
			if n.Tok == token.ASSIGN {
				w.rangeAssign(n.Key)
				w.rangeAssign(n.Value)
			}
			w.branch(n.Body)
		case *ast.SwitchStmt:
			w.walk(n.Init)
			w.walk(n.Tag)
			w.switchClauses(n.Body)
		case *ast.CaseClause:
			for _, expr := range n.List {
				w.walk(expr)
			}
			w.branch(statements(n.Body)...)
		case *ast.CommClause:
			w.branch(append([]ast.Node{n.Comm}, statements(n.Body)...)...)
		default:
			return true
		}
		return false
	})
}

// switchClauses follows the clauses of an expression switch. Only the first case expression always
// runs: a later one runs only when no earlier expression matches.
func (w *routeWalker) switchClauses(body *ast.BlockStmt) {
	first := true
	for _, stmt := range body.List {
		clause, ok := stmt.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, expr := range clause.List {
			if first {
				w.walk(expr)
				first = false
				continue
			}
			w.branch(expr)
		}
		w.branch(statements(clause.Body)...)
	}
}

// rangeAssign handles target, a key or value that a range clause with = assigns on each iteration.
func (w *routeWalker) rangeAssign(target ast.Expr) {
	if target == nil {
		return
	}
	w.walk(target)
	ident, ok := ast.Unparen(target).(*ast.Ident)
	if !ok {
		return
	}
	obj := w.pass.TypesInfo.ObjectOf(ident)
	if b, ok := w.routers[obj]; ok && b.value.tracked() {
		w.unextracted(target, fmt.Sprintf("the router variable %s is assigned by a range clause; use one variable for each router", ident.Name))
		w.routers[obj] = binding{value: routerValue{kind: routerDetached}, region: w.region}
	}
}

func (w *routeWalker) compositeLit(lit *ast.CompositeLit) {
	isStruct := false
	if typ := w.pass.TypesInfo.TypeOf(lit); typ != nil {
		_, isStruct = typ.Underlying().(*types.Struct)
	}
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if !isStruct {
				w.checkNoEscape(kv.Key, "the router is stored in a composite value; pass the router directly")
			}
			w.checkNoEscape(kv.Value, "the router is stored in a composite value; pass the router directly")
			continue
		}
		w.checkNoEscape(elt, "the router is stored in a composite value; pass the router directly")
	}
}

func (w *routeWalker) checkNoEscape(expr ast.Expr, reason string) {
	if w.eval(expr).tracked() {
		w.unextracted(expr, reason)
	}
}

func statements(list []ast.Stmt) []ast.Node {
	nodes := make([]ast.Node, len(list))
	for i, stmt := range list {
		nodes[i] = stmt
	}
	return nodes
}

// branch follows nodes that run only on some paths through the function.
func (w *routeWalker) branch(nodes ...ast.Node) {
	outer := w.region
	w.parents = append(w.parents, outer)
	w.region = len(w.parents)
	for _, node := range nodes {
		w.walk(node)
	}
	w.region = outer
}

// replaces reports whether a statement in the current region replaces the value that a statement
// in that region assigned, on every path through the function.
func (w *routeWalker) replaces(region int) bool {
	for region != w.region {
		if region == 0 {
			return false
		}
		region = w.parents[region-1]
	}
	return true
}

func (w *routeWalker) usesRouter(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		if ident, ok := n.(*ast.Ident); ok {
			if b, ok := w.routers[w.pass.TypesInfo.Uses[ident]]; ok && b.value.tracked() {
				found = true
			}
		}
		return !found
	})
	return found
}

func (w *routeWalker) assign(stmt *ast.AssignStmt) {
	for _, lhs := range stmt.Lhs {
		w.walk(lhs)
	}
	w.bind(stmt.Lhs, stmt.Rhs, stmt.Tok == token.DEFINE)
}

func (w *routeWalker) declare(spec *ast.ValueSpec) {
	names := make([]ast.Expr, len(spec.Names))
	for i, name := range spec.Names {
		names[i] = name
		if len(spec.Values) == 0 {
			delete(w.routers, w.pass.TypesInfo.Defs[name])
		}
	}
	w.bind(names, spec.Values, true)
}

// bind follows the values in evaluation order, and then gives each variable the router value of
// its expression. A variable loses its known prefix when the value has no known prefix.
func (w *routeWalker) bind(variables, values []ast.Expr, define bool) {
	if len(values) == 0 {
		return
	}
	type evaluated struct {
		value     ast.Expr
		router    routerValue
		explained bool
	}
	evaluatedValues := make([]evaluated, len(values))
	for i, value := range values {
		reported := len(w.setup.Unextracted)
		rv := w.eval(value)
		evaluatedValues[i] = evaluated{
			value:     value,
			router:    rv,
			explained: len(w.setup.Unextracted) > reported,
		}
	}
	results := make([]evaluated, len(variables))
	for i := range variables {
		if len(variables) == len(values) {
			results[i] = evaluatedValues[i]
		} else {
			results[i] = evaluated{
				value:     evaluatedValues[0].value,
				explained: evaluatedValues[0].explained,
			}
		}
	}
	for i, variable := range variables {
		result := results[i]
		ident, ok := ast.Unparen(variable).(*ast.Ident)
		if !ok {
			if result.router.tracked() {
				w.unextracted(variable, "the router is stored outside a local variable; use a local variable for each router")
			}
			continue
		}
		obj := w.pass.TypesInfo.ObjectOf(ident)
		if obj == nil {
			continue
		}
		if obj.Parent() == w.pass.Pkg.Scope() {
			if result.router.tracked() {
				w.unextracted(variable, fmt.Sprintf("the router is stored in the package variable %s; use a local variable for each router", ident.Name))
			}
			continue
		}
		previous, bound := w.routers[obj]
		declared := define && w.pass.TypesInfo.Defs[ident] != nil
		if bound && !declared && previous.value.tracked() && result.router != previous.value && !w.replaces(previous.region) {
			w.unextracted(variable, fmt.Sprintf("the router variable %s has a different value on another path through the function; use one variable for each router", ident.Name))
		}
		switch result.router.kind {
		case routerKnown:
			region := w.region
			if bound && !declared && result.router == previous.value && !w.replaces(previous.region) {
				region = previous.region
			}
			w.routers[obj] = binding{value: result.router, region: region}
		case routerDetached:
			w.routers[obj] = binding{value: result.router, region: w.region}
		case routerUnknown:
			if result.explained {
				w.routers[obj] = binding{value: routerValue{kind: routerDetached}, region: w.region}
				continue
			}
			if isChiRouter(obj.Type()) && w.usesRouter(result.value) {
				w.unextracted(result.value, fmt.Sprintf("the router that %s receives has no known path prefix; assign the result of With, Group, or Route with a constant pattern", ident.Name))
				w.routers[obj] = binding{value: routerValue{kind: routerDetached}, region: w.region}
				continue
			}
			w.routers[obj] = binding{value: result.router, region: w.region}
		default:
			if !result.explained && isChiRouter(obj.Type()) && !isUntypedNil(w.pass, result.value) {
				if w.usesRouter(result.value) {
					w.unextracted(result.value, fmt.Sprintf("the router that %s receives has no known path prefix; assign the result of With, Group, or Route with a constant pattern", ident.Name))
					w.routers[obj] = binding{value: routerValue{kind: routerDetached}, region: w.region}
					continue
				}
				w.routers[obj] = binding{value: routerValue{kind: routerUnknown}, region: w.region}
				continue
			}
			delete(w.routers, obj)
		}
	}
}

func isUntypedNil(pass *analysis.Pass, expr ast.Expr) bool {
	if expr == nil {
		return false
	}
	return pass.TypesInfo.TypeOf(expr) == types.Typ[types.UntypedNil]
}

// eval walks expr in execution order and returns the router value that expr evaluates to.
func (w *routeWalker) eval(expr ast.Expr) routerValue {
	if expr == nil {
		return routerValue{}
	}
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		obj := w.pass.TypesInfo.Uses[expr]
		if b, ok := w.routers[obj]; ok {
			return b.value
		}
		if obj != nil && obj.Parent() == w.pass.Pkg.Scope() && isChiRouter(obj.Type()) {
			return routerValue{kind: routerUnknown}
		}
		return routerValue{}
	case *ast.CallExpr:
		return w.call(expr)
	case *ast.SelectorExpr:
		recv := w.eval(expr.X)
		if recv.tracked() && isRoutingMethod(expr.Sel.Name) {
			w.unextracted(expr, fmt.Sprintf("the router method %s is used as a value; call %s directly on the router", expr.Sel.Name, expr.Sel.Name))
			return routerValue{}
		}
		return w.fallbackRouter(expr)
	case *ast.UnaryExpr:
		if expr.Op == token.AND {
			if w.eval(expr.X).tracked() {
				w.unextracted(expr, "the address of a router is taken; pass the router directly")
			}
			return routerValue{}
		}
		w.walk(expr.X)
		return w.fallbackRouter(expr)
	case *ast.TypeAssertExpr:
		inner := w.eval(expr.X)
		if inner.kind != routerNone && isChiRouter(w.pass.TypesInfo.TypeOf(expr)) {
			return inner
		}
		return w.fallbackRouter(expr)
	default:
		w.walk(expr)
		return w.fallbackRouter(expr)
	}
}

func (w *routeWalker) fallbackRouter(expr ast.Expr) routerValue {
	if typ := w.pass.TypesInfo.TypeOf(expr); typ != nil && isChiRouter(typ) {
		return routerValue{kind: routerUnknown}
	}
	return routerValue{}
}

func isNewChiRouter(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != chiPackage {
		return false
	}
	return fn.Name() == "NewRouter" || fn.Name() == "NewMux"
}

func isRoutingMethod(name string) bool {
	switch name {
	case "Get", "Post", "Put", "Patch", "Delete", "Head", "Options", "Connect", "Trace", "Query",
		"Method", "MethodFunc", "Handle", "HandleFunc", "Mount",
		"Route", "Group", "With":
		return true
	}
	return false
}

func (w *routeWalker) call(call *ast.CallExpr) routerValue {
	if isNewChiRouter(w.function(call.Fun)) {
		w.walkArgs(call, -1)
		return routerValue{kind: routerDetached}
	}
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		if sel := w.pass.TypesInfo.Selections[fun]; sel != nil && sel.Kind() == types.MethodExpr {
			routers := map[int]routerValue{}
			for index, arg := range call.Args {
				val := w.eval(arg)
				if !val.tracked() {
					continue
				}
				if index == 0 {
					w.unextracted(call, fmt.Sprintf("the router method %s is used as a method expression; call %s directly on the router", fun.Sel.Name, fun.Sel.Name))
					continue
				}
				routers[index-1] = val
			}
			if len(routers) > 0 {
				w.delegate(call, call.Fun, routers)
			}
			return w.fallbackRouter(call)
		}
		recv := w.eval(fun.X)
		switch recv.kind {
		case routerKnown:
			return w.routerCall(call, fun.Sel.Name, recv.prefix)
		case routerUnknown:
			return w.unknownRouterCall(call, fun.Sel.Name)
		case routerDetached:
			return w.detachedRouterCall(call, fun.Sel.Name)
		}
		routers := w.evalArgs(call)
		if len(routers) > 0 {
			w.delegate(call, call.Fun, routers)
		}
		return w.fallbackRouter(call)
	case *ast.FuncLit:
		routers := w.evalArgs(call)
		w.dropVariadic(call, fun.Type, "the function literal", routers)
		w.bindParams(fun.Type, routers)
		w.walk(fun.Body)
		return w.fallbackRouter(call)
	default:
		w.walk(call.Fun)
		routers := w.evalArgs(call)
		if len(routers) > 0 {
			w.delegate(call, call.Fun, routers)
		}
		return w.fallbackRouter(call)
	}
}

func (w *routeWalker) evalArgs(call *ast.CallExpr) map[int]routerValue {
	routers := map[int]routerValue{}
	for index, arg := range call.Args {
		if val := w.eval(arg); val.tracked() {
			routers[index] = val
		}
	}
	return routers
}

// walkArgs follows the arguments of call, except the argument at the index skip.
func (w *routeWalker) walkArgs(call *ast.CallExpr, skip int) {
	for index, arg := range call.Args {
		if index != skip {
			w.walk(arg)
		}
	}
}

// routerCall handles a call of the chi router method name on a router with that prefix.
func (w *routeWalker) routerCall(call *ast.CallExpr, name, prefix string) routerValue {
	switch name {
	case "Route":
		if len(call.Args) < 2 {
			break
		}
		pattern, ok := w.constant(call.Args[0])
		if !ok {
			w.unextracted(call, "the pattern is not a constant string")
			w.walkArgs(call, -1)
			return routerValue{kind: routerDetached}
		}
		sub := joinPattern(prefix, pattern)
		w.walkArgs(call, 1)
		w.subrouter(call, call.Args[1], routerValue{kind: routerKnown, prefix: sub})
		return routerValue{kind: routerKnown, prefix: sub}
	case "Group":
		if len(call.Args) > 0 {
			w.walkArgs(call, 0)
			if !isUntypedNil(w.pass, call.Args[0]) {
				w.subrouter(call, call.Args[0], routerValue{kind: routerKnown, prefix: prefix})
			}
			return routerValue{kind: routerKnown, prefix: prefix}
		}
	case "With":
		w.walkArgs(call, -1)
		return routerValue{kind: routerKnown, prefix: prefix}
	}
	w.walkArgs(call, -1)
	switch name {
	case "Get", "Post", "Put", "Patch", "Delete", "Head", "Options", "Connect", "Trace", "Query":
		if len(call.Args) > 0 {
			w.route(call, strings.ToUpper(name), prefix, call.Args[0])
		}
	case "Method", "MethodFunc":
		if len(call.Args) < 2 {
			return routerValue{}
		}
		method, ok := w.constant(call.Args[0])
		if !ok {
			w.unextracted(call, "the method is not a constant string")
			return routerValue{}
		}
		w.route(call, strings.ToUpper(method), prefix, call.Args[1])
	case "Handle", "HandleFunc":
		w.unextracted(call, name+" registers every method; register each method with Method or a method function")
	case "Mount":
		w.unextracted(call, "Mount attaches a handler with its own routes; register the routes with Route")
	}
	return routerValue{}
}

func (w *routeWalker) unknownRouterCall(call *ast.CallExpr, name string) routerValue {
	if name == "With" {
		w.walkArgs(call, -1)
		return routerValue{kind: routerUnknown}
	}
	if isRoutingMethod(name) {
		switch name {
		case "Route":
			w.walkArgs(call, 1)
		case "Group":
			w.walkArgs(call, 0)
		default:
			w.walkArgs(call, -1)
		}
		w.unextracted(call, "the router has no known path prefix; register routes on the router parameter or a router derived from it with With, Group, or Route")
		return routerValue{kind: routerDetached}
	}
	w.walkArgs(call, -1)
	return w.fallbackRouter(call)
}

func (w *routeWalker) detachedRouterCall(call *ast.CallExpr, name string) routerValue {
	switch name {
	case "Route":
		if len(call.Args) >= 2 {
			w.walkArgs(call, 1)
			w.subrouter(call, call.Args[1], routerValue{kind: routerDetached})
			return routerValue{kind: routerDetached}
		}
	case "Group":
		if len(call.Args) > 0 {
			w.walkArgs(call, 0)
			w.subrouter(call, call.Args[0], routerValue{kind: routerDetached})
			return routerValue{kind: routerDetached}
		}
	case "With":
		w.walkArgs(call, -1)
		return routerValue{kind: routerDetached}
	}
	w.walkArgs(call, -1)
	return routerValue{}
}

func (w *routeWalker) route(call *ast.CallExpr, method, prefix string, patternArg ast.Expr) {
	pattern, ok := w.constant(patternArg)
	if !ok {
		w.unextracted(call, "the pattern is not a constant string")
		return
	}
	route := Route{Method: method, Path: joinPattern(prefix, pattern), Pos: call.Pos()}
	// chi mounts a Route subrouter at the prefix and at the prefix with a slash, unless the Route
	// pattern ends in a slash, and serves the subrouter's "/" pattern at both.
	if pattern == "/" && prefix != "" && !strings.HasSuffix(prefix, "/") {
		route.Path = prefix
		route.TrailingSlash = true
	}
	w.setup.Routes = append(w.setup.Routes, route)
}

// subrouter follows fn, the function argument of a Route or Group call, with that router value.
func (w *routeWalker) subrouter(call *ast.CallExpr, fn ast.Expr, val routerValue) {
	routers := map[int]routerValue{0: val}
	if literal, ok := ast.Unparen(fn).(*ast.FuncLit); ok {
		w.bindParams(literal.Type, routers)
		w.walk(literal.Body)
		return
	}
	w.walk(fn)
	if val.tracked() {
		w.delegate(call, fn, routers)
	}
}

// bindParams gives the router values in routers to the parameters of fn with those indexes.
func (w *routeWalker) bindParams(fn *ast.FuncType, routers map[int]routerValue) {
	index := 0
	for _, field := range fn.Params.List {
		for i := range max(len(field.Names), 1) {
			if val, ok := routers[index]; ok && i < len(field.Names) {
				if obj := w.pass.TypesInfo.Defs[field.Names[i]]; obj != nil {
					w.routers[obj] = binding{value: val, region: w.region}
				}
			}
			index++
		}
	}
}

// delegate follows fun, a function that receives routers. The keys of routers are the indexes of
// its router parameters, and the values are the router values that it receives.
func (w *routeWalker) delegate(at *ast.CallExpr, fun ast.Expr, routers map[int]routerValue) {
	callee := w.function(fun)
	decl := w.decls[callee]
	if decl == nil {
		name := types.ExprString(fun)
		if callee != nil {
			name = callee.FullName()
		}
		w.unextracted(at, fmt.Sprintf("the router is passed to %s, which is not a function of this package; register the routes in this package", name))
		return
	}
	w.dropVariadic(at, decl.Type, callee.Name(), routers)
	if len(routers) == 0 {
		return
	}
	if received, ok := w.active[decl]; ok {
		if !maps.Equal(received, routers) {
			w.unextracted(at, fmt.Sprintf("the recursive call of %s gives the router a different path prefix; register the routes without recursion", callee.Name()))
		}
		return
	}
	caller := w.routers
	w.routers = map[types.Object]binding{}
	w.bindParams(decl.Type, routers)
	w.active[decl] = routers
	w.walk(decl.Body)
	delete(w.active, decl)
	w.routers = caller
}

// dropVariadic records the routers in routers that a call passes to the variadic parameter of fn as
// unextracted, and removes them: the walker binds a router only to a parameter of a router type.
func (w *routeWalker) dropVariadic(at *ast.CallExpr, fn *ast.FuncType, name string, routers map[int]routerValue) {
	params := fn.Params.List
	if len(params) == 0 {
		return
	}
	if _, ok := params[len(params)-1].Type.(*ast.Ellipsis); !ok {
		return
	}
	variadic := 0
	for _, field := range params[:len(params)-1] {
		variadic += max(len(field.Names), 1)
	}
	dropped := false
	for index := range routers {
		if index >= variadic {
			delete(routers, index)
			dropped = true
		}
	}
	if dropped {
		w.unextracted(at, fmt.Sprintf("the router is passed to the variadic parameter of %s; pass each router to a parameter of a chi router type", name))
	}
}

// function returns the function or method that fun names.
func (w *routeWalker) function(fun ast.Expr) *types.Func {
	var ident *ast.Ident
	switch fun := ast.Unparen(fun).(type) {
	case *ast.Ident:
		ident = fun
	case *ast.SelectorExpr:
		ident = fun.Sel
	default:
		return nil
	}
	fn, _ := w.pass.TypesInfo.Uses[ident].(*types.Func)
	return fn
}

func (w *routeWalker) constant(expr ast.Expr) (string, bool) {
	value := w.pass.TypesInfo.Types[expr].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

func (w *routeWalker) unextracted(at ast.Node, reason string) {
	w.setup.Unextracted = append(w.setup.Unextracted, Unextracted{Pos: at.Pos(), Reason: reason})
}

func joinPattern(prefix, pattern string) string {
	return strings.TrimSuffix(prefix, "/") + pattern
}

// RouteShape returns path in the form that identifies a route: each parameter is {}. It accepts
// the parameter forms of chi ({name} and {name:matcher}) and of OpenAPI ({name}). Two paths with
// the same shape differ only in parameter names and matchers, and name the same route. A trailing
// slash stays: chi serves /a and /a/ as different routes.
func RouteShape(path string) string {
	var shape strings.Builder
	depth := 0
	for _, r := range path {
		switch {
		case r == '{':
			if depth == 0 {
				shape.WriteString("{}")
			}
			depth++
		case r == '}' && depth > 0:
			depth--
		case depth == 0:
			shape.WriteRune(r)
		}
	}
	if shape.Len() == 0 {
		return "/"
	}
	return shape.String()
}

// Shapes returns the shapes of the request paths that chi serves for the route.
func (r Route) Shapes() []string {
	shape := RouteShape(r.Path)
	if r.TrailingSlash {
		return []string{shape, shape + "/"}
	}
	return []string{shape}
}
