package repolint

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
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
	// the registration, without a trailing slash.
	Path string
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

  - Get, Post, Put, Patch, Delete, Head, Options, Connect, and Trace
  - Method and MethodFunc with a constant method
  - Route with a function literal or a function of the same package, which adds the pattern to
    the prefix, also when Route calls are nested
  - Group, and With chains, which keep the prefix
  - a router that is assigned to a variable
  - a call that passes a router to a function of the same package

A registration in an if statement is a route: the table is the set of routes that the function
can register. A Route call without registrations adds no route.

A path has no trailing slash, because chi serves a Route subrouter's "/" pattern at the prefix.
A parameter matcher, such as {resource:.*}, stays in the path. RouteShape removes it for a
comparison.

It records as unextracted, without a route: Handle and HandleFunc, which register every method;
Mount; a pattern or a method that is not a constant; and a router that is passed to a function
outside the package. A caller that needs the full table must fail when a function has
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
		walker := &routeWalker{pass: pass, decls: decls, setup: setup, routers: map[types.Object]string{}, active: map[*ast.FuncDecl]bool{decl: true}}
		for _, router := range routers {
			walker.routers[router] = ""
		}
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

// routerParams returns the named parameters of a chi router type.
func routerParams(pass *analysis.Pass, fn *ast.FuncType) []types.Object {
	var routers []types.Object
	for _, field := range fn.Params.List {
		for _, name := range field.Names {
			if obj := pass.TypesInfo.Defs[name]; obj != nil && isChiRouter(obj.Type()) {
				routers = append(routers, obj)
			}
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

type routeWalker struct {
	pass  *analysis.Pass
	decls map[*types.Func]*ast.FuncDecl
	setup *RouteSetup
	// routers maps each variable that holds a router to the path prefix of that router.
	routers map[types.Object]string
	// active holds the functions on the current call path, to stop at a recursive call.
	active map[*ast.FuncDecl]bool
}

func (w *routeWalker) walk(body *ast.BlockStmt) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, rhs := range n.Rhs {
					w.bind(n.Lhs[i], rhs)
				}
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, value := range n.Values {
					w.bind(n.Names[i], value)
				}
			}
		case *ast.CallExpr:
			w.call(n)
		}
		return true
	})
}

func (w *routeWalker) bind(lhs, rhs ast.Expr) {
	prefix, ok := w.router(rhs)
	if !ok {
		return
	}
	if ident, ok := ast.Unparen(lhs).(*ast.Ident); ok {
		if obj := w.pass.TypesInfo.ObjectOf(ident); obj != nil {
			w.routers[obj] = prefix
		}
	}
}

// router returns the path prefix of the router that expr evaluates to.
func (w *routeWalker) router(expr ast.Expr) (string, bool) {
	switch expr := ast.Unparen(expr).(type) {
	case *ast.Ident:
		prefix, ok := w.routers[w.pass.TypesInfo.Uses[expr]]
		return prefix, ok
	case *ast.CallExpr:
		sel, ok := ast.Unparen(expr.Fun).(*ast.SelectorExpr)
		if !ok {
			return "", false
		}
		prefix, ok := w.router(sel.X)
		if !ok {
			return "", false
		}
		switch sel.Sel.Name {
		case "With", "Group":
			return prefix, true
		case "Route":
			if len(expr.Args) > 0 {
				if pattern, ok := w.constant(expr.Args[0]); ok {
					return joinPattern(prefix, pattern), true
				}
			}
		}
	}
	return "", false
}

func (w *routeWalker) call(call *ast.CallExpr) {
	if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if prefix, ok := w.router(sel.X); ok {
			w.routerCall(call, sel.Sel.Name, prefix)
			return
		}
	}
	routers := map[int]string{}
	for index, arg := range call.Args {
		if prefix, ok := w.router(arg); ok {
			routers[index] = prefix
		}
	}
	if len(routers) > 0 {
		w.delegate(call, call.Fun, routers)
	}
}

// routerCall handles a call of the chi router method name on a router with that prefix.
func (w *routeWalker) routerCall(call *ast.CallExpr, name, prefix string) {
	switch name {
	case "Get", "Post", "Put", "Patch", "Delete", "Head", "Options", "Connect", "Trace":
		if len(call.Args) > 0 {
			w.route(call, strings.ToUpper(name), prefix, call.Args[0])
		}
	case "Method", "MethodFunc":
		if len(call.Args) < 2 {
			return
		}
		method, ok := w.constant(call.Args[0])
		if !ok {
			w.unextracted(call, "the method is not a constant string")
			return
		}
		w.route(call, strings.ToUpper(method), prefix, call.Args[1])
	case "Handle", "HandleFunc":
		w.unextracted(call, name+" registers every method; register each method with Method or a method function")
	case "Mount":
		w.unextracted(call, "Mount attaches a handler with its own routes; register the routes with Route")
	case "Route":
		if len(call.Args) < 2 {
			return
		}
		pattern, ok := w.constant(call.Args[0])
		if !ok {
			w.unextracted(call, "the pattern is not a constant string")
			return
		}
		w.subrouter(call, call.Args[1], joinPattern(prefix, pattern))
	case "Group":
		if len(call.Args) > 0 {
			w.subrouter(call, call.Args[0], prefix)
		}
	}
}

func (w *routeWalker) route(call *ast.CallExpr, method, prefix string, patternArg ast.Expr) {
	pattern, ok := w.constant(patternArg)
	if !ok {
		w.unextracted(call, "the pattern is not a constant string")
		return
	}
	path := strings.TrimSuffix(joinPattern(prefix, pattern), "/")
	if path == "" {
		path = "/"
	}
	w.setup.Routes = append(w.setup.Routes, Route{Method: method, Path: path, Pos: call.Pos()})
}

// subrouter gives the prefix to the router parameter of fn, the function argument of a Route or
// Group call. The walk of the enclosing body then reaches the body of a function literal.
func (w *routeWalker) subrouter(call *ast.CallExpr, fn ast.Expr, prefix string) {
	if literal, ok := ast.Unparen(fn).(*ast.FuncLit); ok {
		for _, router := range routerParams(w.pass, literal.Type) {
			w.routers[router] = prefix
		}
		return
	}
	w.delegate(call, fn, map[int]string{0: prefix})
}

// delegate follows fun, a function that receives routers. The keys of routers are the indexes of
// its router parameters, and the values are the prefixes of the routers that it receives.
func (w *routeWalker) delegate(at *ast.CallExpr, fun ast.Expr, routers map[int]string) {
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
	index := 0
	for _, field := range decl.Type.Params.List {
		for i := range max(len(field.Names), 1) {
			if prefix, ok := routers[index]; ok && i < len(field.Names) {
				if obj := w.pass.TypesInfo.Defs[field.Names[i]]; obj != nil {
					w.routers[obj] = prefix
				}
			}
			index++
		}
	}
	if w.active[decl] {
		return
	}
	w.active[decl] = true
	w.walk(decl.Body)
	delete(w.active, decl)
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

func (w *routeWalker) unextracted(call *ast.CallExpr, reason string) {
	w.setup.Unextracted = append(w.setup.Unextracted, Unextracted{Pos: call.Pos(), Reason: reason})
}

func joinPattern(prefix, pattern string) string {
	return strings.TrimSuffix(prefix, "/") + pattern
}

// RouteShape returns path in the form that identifies a route: each parameter is {} and the path
// has no trailing slash. It accepts the parameter forms of chi ({name} and {name:matcher}), of
// OpenAPI ({name}), and of handler comments (also :name). Two paths with the same shape differ
// only in parameter names and matchers, and name the same route.
func RouteShape(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if strings.HasPrefix(segment, ":") {
			segments[i] = "{}"
		}
	}
	var shape strings.Builder
	depth := 0
	for _, r := range strings.Join(segments, "/") {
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
	if trimmed := strings.TrimSuffix(shape.String(), "/"); trimmed != "" {
		return trimmed
	}
	return "/"
}
