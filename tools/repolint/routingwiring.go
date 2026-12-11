package repolint

import (
	"go/ast"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
)

const routingWiringSource = "constitution Principle XII, tools/repolint/routingwiring.go"

// routingPermitted holds the packages below internal/ whose constructors and values HTTP routing
// may use: the routing middleware and the port contracts with their configuration.
var routingPermitted = map[string]bool{
	"adapters/http/middleware": true,
	"ports":                    true,
}

// RoutingWiring reports construction of services, handlers, and adapters in HTTP routing.
var RoutingWiring = &analysis.Analyzer{
	Name: "routingwiring",
	Doc: `reject construction in HTTP routing

routingwiring reports, in the production code of internal/adapters/http/routing:

  - a reference to a constructor, a package-level function whose name is New or starts with New
    and an upper-case letter or a digit, of another package under internal/: a call, also
    through an aliased or dot import, or a function value
  - a composite literal of a struct type of another package under internal/, also with the
    address operator or with the type elided in an enclosing literal
  - a call of the built-in new with such a struct type

internal/adapters/http/middleware and internal/ports are permitted: routing applies middleware
and reads configuration. The standard library and other modules are permitted, such as
http.NewCrossOriginProtection or chi.NewRouter.

internal/app/builder.go constructs the services, handlers, and adapters, and passes the handlers
to routing (constitution Principle XII). Add the dependency to internal/app/handlers.go or to the
route configuration, and construct it in the builder. Test files are not checked.`,
	Run: runRoutingWiring,
}

func runRoutingWiring(pass *analysis.Pass) (any, error) {
	if rel, ok := internalPath(pass.Pkg.Path()); !ok || rel != "adapters/http/routing" {
		return nil, nil
	}
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident:
				if fn, ok := pass.TypesInfo.Uses[n].(*types.Func); ok && isConstructor(fn) && constructsOutsideRouting(pass, fn.Pkg()) {
					reportConstruction(pass, n, fn.Pkg().Name()+"."+fn.Name())
				}
			case *ast.CompositeLit:
				if named := constructedStruct(pass, pass.TypesInfo.TypeOf(n), true); named != nil {
					reportConstruction(pass, n, "a "+types.TypeString(named, packageName)+" literal")
				}
			case *ast.CallExpr:
				if isBuiltinNew(pass, n.Fun) && len(n.Args) == 1 {
					if named := constructedStruct(pass, pass.TypesInfo.TypeOf(n.Args[0]), false); named != nil {
						reportConstruction(pass, n, "new("+types.TypeString(named, packageName)+")")
					}
				}
			}
			return true
		})
	}
	return nil, nil
}

func reportConstruction(pass *analysis.Pass, at ast.Node, what string) {
	pass.Reportf(at.Pos(), "routing constructs %s; construct it in internal/app/builder.go and pass it to routing (%s)",
		what, routingWiringSource)
}

func isConstructor(fn *types.Func) bool {
	if fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return false
	}
	rest, ok := strings.CutPrefix(fn.Name(), "New")
	if !ok {
		return false
	}
	next, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || unicode.IsUpper(next) || unicode.IsDigit(next)
}

// constructsOutsideRouting reports whether pkg is a package under internal/ that routing must not
// construct values of.
func constructsOutsideRouting(pass *analysis.Pass, pkg *types.Package) bool {
	if pkg == nil || pkg == pass.Pkg {
		return false
	}
	rel, ok := internalPath(pkg.Path())
	return ok && !routingPermitted[rel]
}

// constructedStruct returns the named struct type of t when routing must not construct it.
// When unwrapPtr is true, it also unwraps a single pointer level for elided composite literals
// such as []*T{{}}, whose type is *T.
func constructedStruct(pass *analysis.Pass, t types.Type, unwrapPtr bool) *types.Named {
	if unwrapPtr {
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
			t = ptr.Elem()
		}
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return nil
	}
	if _, isStruct := named.Underlying().(*types.Struct); !isStruct || !constructsOutsideRouting(pass, named.Obj().Pkg()) {
		return nil
	}
	return named
}

func isBuiltinNew(pass *analysis.Pass, fun ast.Expr) bool {
	ident, ok := ast.Unparen(fun).(*ast.Ident)
	if !ok {
		return false
	}
	builtin, ok := pass.TypesInfo.Uses[ident].(*types.Builtin)
	return ok && builtin.Name() == "new"
}

func packageName(pkg *types.Package) string {
	return pkg.Name()
}
