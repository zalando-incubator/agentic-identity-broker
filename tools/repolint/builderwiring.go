package repolint

import (
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"

	"golang.org/x/tools/go/analysis"
)

const (
	builderWiringSource = "constitution Principle XII, tools/repolint/builderwiring.go"

	builderFile          = "builder.go"
	localProviderFactory = "buildLocalProvider"
)

// sharedConstructor is a constructor that builder.go calls one time, for local and hybrid mode
// together.
type sharedConstructor struct {
	// pkg is the package path below internal/.
	pkg     string
	pkgName string
	name    string
	// service marks a service that the provider factory must not construct.
	service bool
}

func (c sharedConstructor) String() string {
	return c.pkgName + "." + c.name
}

var sharedConstructors = []sharedConstructor{
	{pkg: "domain/oauth2server", pkgName: "oauth2server", name: "NewSigningKeyService", service: true},
	{pkg: "domain/oauth2server", pkgName: "oauth2server", name: "NewClientAuthService", service: true},
	{pkg: "adapters/http/handlers/admin", pkgName: "admin", name: "NewClientCredentialsHandler"},
	{pkg: "adapters/http/handlers/admin", pkgName: "admin", name: "NewSigningKeysHandler"},
}

// BuilderWiring reports local OAuth2 server wiring that local and hybrid mode do not share.
var BuilderWiring = &analysis.Analyzer{
	Name: "builderwiring",
	Doc: `require one wiring of the local OAuth2 server services and admin handlers

Local and hybrid mode both issue tokens with the local OAuth2 server. builderwiring checks, in
builder.go of internal/app, that the two modes share one wiring:

  - builder.go calls each of these constructors one time, also through an aliased or dot import:
    oauth2server.NewSigningKeyService, oauth2server.NewClientAuthService,
    admin.NewClientCredentialsHandler, and admin.NewSigningKeysHandler
  - builder.go does not use one of them as a function value. Code can call a function value more
    than one time, and the analyzer cannot count these calls
  - the function buildLocalProvider, and each function literal in it, does not reference
    oauth2server.NewSigningKeyService or oauth2server.NewClientAuthService. buildLocalProvider is
    a function declaration, a method, or a variable with a function literal as its value; any
    assignment of a non-literal value to buildLocalProvider is rejected
  - builder.go declares buildLocalProvider

A second call gives one mode its own instance, and the modes then drift apart (constitution
Principle XII). Construct the services and the handlers one time, outside buildLocalProvider. The
analyzer counts constructor calls. It does not check which instance a consumer receives. The
diagnostic for a constructor that builder.go does not call, and for an absent buildLocalProvider,
is at the package clause of builder.go.

The other files of internal/app and test files are not checked. Production internal/app must
contain builder.go; test fixture packages without builder.go are not checked.`,
	Run: runBuilderWiring,
}

func runBuilderWiring(pass *analysis.Pass) (any, error) {
	if rel, ok := internalPath(pass.Pkg.Path()); !ok || rel != "app" {
		return nil, nil
	}
	var first *ast.File
	found := false
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		if first == nil {
			first = file
		}
		if filepath.Base(pass.Fset.File(file.Pos()).Name()) == builderFile {
			found = true
			checkBuilderWiring(pass, file)
		}
	}
	if !found && first != nil && pass.Pkg.Path() == brokerModule+"/internal/app" {
		pass.Reportf(first.Name.Pos(), "internal/app does not contain %s; keep local OAuth2 wiring in %s so that builderwiring checks it (%s)",
			builderFile, builderFile, builderWiringSource)
	}
	return nil, nil
}

func checkBuilderWiring(pass *analysis.Pass, file *ast.File) {
	factories, nonLiterals := localProviderFactories(file)
	for _, value := range nonLiterals {
		pass.Reportf(value.Pos(), "%s assigns a value that is not a function literal to %s; declare %s as a function, method, or function literal so that local and hybrid mode share one inspectable wiring (%s)",
			builderFile, localProviderFactory, localProviderFactory, builderWiringSource)
	}
	if len(factories) == 0 && len(nonLiterals) == 0 {
		pass.Reportf(file.Name.Pos(), "%s does not declare the function %s; local and hybrid mode build the local provider with this one function (%s)",
			builderFile, localProviderFactory, builderWiringSource)
	}
	inFactory := func(pos token.Pos) bool {
		for _, body := range factories {
			if body.Pos() <= pos && pos < body.End() {
				return true
			}
		}
		return false
	}

	called := map[*ast.Ident]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			switch fun := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				called[fun] = true
			case *ast.SelectorExpr:
				called[fun.Sel] = true
			}
		}
		return true
	})

	calls := make([]int, len(sharedConstructors))
	referenced := make([]bool, len(sharedConstructors))
	ast.Inspect(file, func(n ast.Node) bool {
		ident, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		fn, ok := pass.TypesInfo.Uses[ident].(*types.Func)
		if !ok {
			return true
		}
		i := sharedConstructorIndex(fn)
		if i < 0 {
			return true
		}
		constructor := sharedConstructors[i]
		referenced[i] = true
		switch {
		case constructor.service && inFactory(ident.Pos()):
			pass.Reportf(ident.Pos(), "%s references %s; construct the service one time outside %s, so that local and hybrid mode share one wiring (%s)",
				localProviderFactory, constructor, localProviderFactory, builderWiringSource)
		case !called[ident]:
			pass.Reportf(ident.Pos(), "%s uses %s as a function value; call it one time, so that local and hybrid mode share one instance (%s)",
				builderFile, constructor, builderWiringSource)
		default:
			calls[i]++
			if calls[i] > 1 {
				pass.Reportf(ident.Pos(), "%s calls %s more than one time; call it one time, so that local and hybrid mode share one instance (%s)",
					builderFile, constructor, builderWiringSource)
			}
		}
		return true
	})
	for i, constructor := range sharedConstructors {
		if !referenced[i] {
			pass.Reportf(file.Name.Pos(), "%s does not call %s; call it one time in %s, so that local and hybrid mode share one instance (%s)",
				builderFile, constructor, builderFile, builderWiringSource)
		}
	}
}

// localProviderFactories returns the body of each function of file with the name of the local
// provider factory (a function declaration, a method, or a variable with a function literal as its
// value) and any non-literal value assigned to that name.
func localProviderFactories(file *ast.File) (bodies []*ast.BlockStmt, nonLiterals []ast.Node) {
	bind := func(names, values []ast.Expr) {
		if len(values) == 0 {
			return
		}
		for i, name := range names {
			ident, ok := ast.Unparen(name).(*ast.Ident)
			if !ok || ident.Name != localProviderFactory {
				continue
			}
			if len(names) != len(values) {
				nonLiterals = append(nonLiterals, ident)
				continue
			}
			if lit, ok := ast.Unparen(values[i]).(*ast.FuncLit); ok {
				bodies = append(bodies, lit.Body)
			} else {
				nonLiterals = append(nonLiterals, values[i])
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Name.Name == localProviderFactory && n.Body != nil {
				bodies = append(bodies, n.Body)
			}
		case *ast.AssignStmt:
			bind(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			names := make([]ast.Expr, len(n.Names))
			for i, name := range n.Names {
				names[i] = name
			}
			bind(names, n.Values)
		}
		return true
	})
	return bodies, nonLiterals
}

// sharedConstructorIndex returns the index of fn in sharedConstructors, or -1.
func sharedConstructorIndex(fn *types.Func) int {
	if fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return -1
	}
	rel, ok := internalPath(fn.Pkg().Path())
	if !ok {
		return -1
	}
	for i, constructor := range sharedConstructors {
		if constructor.pkg == rel && constructor.name == fn.Name() {
			return i
		}
	}
	return -1
}
