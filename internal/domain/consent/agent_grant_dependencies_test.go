package consent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/tools/go/packages"
)

const agentGrantModule = "github.com/agentic-identity-broker/agentic-identity-broker/internal/"

// These snapshots deliberately do not derive their method sets from the live ports:
// widening a correctly named port must require a review of this closed boundary (#473).
var agentGrantAllowedMethods = map[string][]string{
	agentGrantModule + "ports.AgentGrantRepository": {
		"method Delete(context.Context,id.AgentID,*storage.GrantRevision)(*storage.UserGrant,error)",
		"method Get(context.Context,id.AgentID)(*storage.UserGrant,error)",
		"method Save(context.Context,*storage.UserGrant,*storage.GrantRevision)(bool,error)",
	},
	agentGrantModule + "ports.AgentGrantAgentReader": {
		"method Get(context.Context,id.AgentID)(*storage.Agent,error)",
		"method GetByCanonicalID(context.Context,string)(*storage.Agent,error)",
	},
	agentGrantModule + "domain/servicescope.PermissionSetLookup": {"method GetByIDs(context.Context,[]id.PermissionSetID)([]*storage.PermissionSet,error)"},
	agentGrantModule + "domain/capability.Resolver":              {"method GetByIDs(context.Context,[]id.CapabilityID)([]storage.Capability,error)"},
	agentGrantModule + "ports.ServiceAccountCeilingReader":       {"method GetCeilings(context.Context,map[id.ServiceID]id.ServiceAccountID)([]model.ServiceAccount,error)"},
	agentGrantModule + "ports.CapabilityModelWriteLock":          {"method WithLock(context.Context,func(context.Context) error)(error)"},
}

type agentGrantDependencyGuard struct {
	pkg       *types.Package
	info      *types.Info
	funcs     map[*types.Func]*ast.FuncDecl
	seenTypes map[types.Type]bool
	seenFuncs map[*types.Func]bool
	failures  []string
}

func agentGrantTuple(tuple *types.Tuple) string {
	parts := make([]string, tuple.Len())
	for i := range tuple.Len() {
		parts[i] = types.TypeString(tuple.At(i).Type(), func(p *types.Package) string { return p.Name() })
	}
	return "(" + strings.Join(parts, ",") + ")"
}

func agentGrantMethodSet(typ types.Type) []string {
	set := types.NewMethodSet(typ)
	result := make([]string, 0, set.Len())
	for i := range set.Len() {
		method := set.At(i).Obj()
		signature, ok := method.Type().(*types.Signature)
		if !ok {
			continue
		}
		result = append(result, "method "+method.Name()+agentGrantTuple(signature.Params())+agentGrantTuple(signature.Results()))
	}
	slices.Sort(result)
	return result
}

func (g *agentGrantDependencyGuard) reject(path string, typ types.Type) {
	g.failures = append(g.failures, path+": forbidden dependency "+types.TypeString(typ, nil))
}

func (g *agentGrantDependencyGuard) dependency(typ types.Type, path string) {
	typ = types.Unalias(typ)
	if g.seenTypes[typ] {
		return
	}
	g.seenTypes[typ] = true
	if pointer, ok := typ.(*types.Pointer); ok {
		g.dependency(pointer.Elem(), path)
		return
	}
	if named, ok := typ.(*types.Named); ok {
		object := named.Obj()
		qualified := object.Name()
		if object.Pkg() != nil {
			qualified = object.Pkg().Path() + "." + object.Name()
		}
		if want, allowed := agentGrantAllowedMethods[qualified]; allowed {
			if _, ok := named.Underlying().(*types.Interface); !ok || !slices.Equal(want, agentGrantMethodSet(named)) {
				g.reject(path, typ)
			}
			return
		}
		switch qualified {
		case "log/slog.Logger", "time.Time", "context.Context":
			return
		}
		if object.Pkg() == g.pkg && object.Name() != "Service" {
			if fields, ok := named.Underlying().(*types.Struct); ok {
				for i := range fields.NumFields() {
					g.dependency(fields.Field(i).Type(), path+"."+fields.Field(i).Name())
				}
				for i := range named.NumMethods() {
					g.function(named.Method(i))
				}
				return
			}
		}
		g.reject(path, typ)
		return
	}
	if signature, ok := typ.(*types.Signature); ok {
		if agentGrantTuple(signature.Params()) == "()" && agentGrantTuple(signature.Results()) == "(time.Time)" {
			return
		}
	}
	g.reject(path, typ)
}

func (g *agentGrantDependencyGuard) parameter(typ types.Type, path string) {
	// Method inputs are domain data, not capabilities to access human state.
	switch value := types.Unalias(typ).(type) {
	case *types.Basic:
		return
	case *types.Pointer:
		g.parameter(value.Elem(), path)
		return
	case *types.Slice:
		g.parameter(value.Elem(), path)
		return
	case *types.Named:
		if value.Obj().Pkg() != nil && (value.Obj().Pkg().Path() == agentGrantModule+"domain/storage" || value.Obj().Pkg().Path() == agentGrantModule+"domain/id") {
			return
		}
	}
	g.dependency(typ, path)
}

func (g *agentGrantDependencyGuard) function(fn *types.Func) {
	if g.seenFuncs[fn] {
		return
	}
	g.seenFuncs[fn] = true
	decl := g.funcs[fn]
	if decl == nil {
		return
	}
	signature, ok := fn.Type().(*types.Signature)
	if !ok {
		return
	}
	for i := range signature.Params().Len() {
		param := signature.Params().At(i)
		if strings.HasPrefix(fn.Name(), "NewAgentGrant") || strings.HasPrefix(fn.Name(), "With") {
			g.dependency(param.Type(), fn.Name()+" parameter "+param.Name())
		} else {
			g.parameter(param.Type(), fn.Name()+" parameter "+param.Name())
		}
	}
	if decl.Body == nil {
		return
	}
	ast.Inspect(decl.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.CompositeLit:
			typ := g.info.TypeOf(n)
			if pointer, ok := typ.(*types.Pointer); ok {
				typ = pointer.Elem()
			}
			if named, ok := typ.(*types.Named); ok && named.Obj().Pkg() == g.pkg {
				g.parameter(named, fn.Name()+" helper")
			}
		case *ast.Ident:
			switch object := g.info.Uses[n].(type) {
			case *types.Func:
				if object.Pkg() == g.pkg {
					g.function(object)
				}
			case *types.Var:
				if object.Pkg() == g.pkg && object.Parent() == g.pkg.Scope() && !types.Identical(object.Type(), types.Universe.Lookup("error").Type()) {
					g.dependency(object.Type(), fn.Name()+" global "+object.Name())
				}
			}
		}
		return true
	})
}

func checkAgentGrantDependencies(pkg *types.Package, info *types.Info, files []*ast.File) []string {
	guard := &agentGrantDependencyGuard{pkg: pkg, info: info, funcs: map[*types.Func]*ast.FuncDecl{}, seenTypes: map[types.Type]bool{}, seenFuncs: map[*types.Func]bool{}}
	for _, file := range files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				if object, ok := info.Defs[fn.Name].(*types.Func); ok {
					guard.funcs[object] = fn
				}
			}
		}
	}
	object := pkg.Scope().Lookup("AgentGrantService")
	if object == nil {
		return []string{"AgentGrantService missing"}
	}
	guard.dependency(object.Type(), "AgentGrantService")
	// Check all constructors/options returning or accepting the service, including
	// package-level option constructors not yet called by another function.
	for fn := range guard.funcs {
		signature, ok := fn.Type().(*types.Signature)
		if !ok {
			continue
		}
		tuples := []*types.Tuple{signature.Params(), signature.Results()}
		for _, tuple := range tuples {
			for i := range tuple.Len() {
				if strings.Contains(types.TypeString(tuple.At(i).Type(), nil), "AgentGrantService") {
					guard.function(fn)
				}
			}
		}
	}
	return guard.failures
}

func TestAgentGrantDependencyAllowList(t *testing.T) {
	loaded, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo}, ".")
	require.NoError(t, err)
	require.Len(t, loaded, 1)
	require.Empty(t, loaded[0].Errors)
	assert.Empty(t, checkAgentGrantDependencies(loaded[0].Types, loaded[0].TypesInfo, loaded[0].Syntax), "AgentGrantService must retain the R3/R4 closed dependency boundary")
}

func TestAgentGrantDependencyGuardFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		allowed      bool
	}{
		{"empty service", "type AgentGrantService struct{}", true},
		{"human revoker", "type humanRevoker interface{ RevokeByPrincipalAndAgent(string,string) error }; type AgentGrantService struct{ r humanRevoker }", false},
		{"ledger publisher", "type ledger interface{ Publish(string) error }; type AgentGrantService struct{ l ledger }", false},
		{"wrapped human revoker", "type humanRevoker interface{ RevokeByPrincipalAndAgent(string,string) error }; type inner struct{r humanRevoker};type outer struct{ inner *inner };type AgentGrantService struct{ helper *outer }", false},
		{"wrapped ledger", "type ledger interface{ Publish(string) error };type inner struct{l ledger};type outer struct{ inner *inner };type AgentGrantService struct{ helper *outer }", false},
		{"embedded consent service", "type Service struct{};type AgentGrantService struct{ *Service }", false},
		{"storage factory", "type factory interface{ UserGrants() any };type AgentGrantService struct{ f factory }", false},
		{"unrestricted interface", "type AgentGrantService struct{ x any }", false},
		{"unrestricted callback", "type AgentGrantService struct{ callback func() }", false},
		{"constructor only", "type AgentGrantService struct{};func NewAgentGrantService(x any)*AgentGrantService{return &AgentGrantService{}}", false},
		{"option only", "type AgentGrantService struct{};func(s *AgentGrantService) WithUnsafe(x func())*AgentGrantService{return s}", false},
		{"package option", "type AgentGrantService struct{};func WithUnsafe(x any)func(*AgentGrantService){return func(*AgentGrantService){}}", false},
		{"helper parameter", "type AgentGrantService struct{};func(s *AgentGrantService) Run(){helper(nil)};func helper(x any){}", false},
		{"recursive helper chain", "type AgentGrantService struct{};func(s *AgentGrantService) Run(){first()};func first(){second()};func second(){first();third(nil)};func third(callback func()){}", false},
		{"helper dependency global", "var ledger any;type AgentGrantService struct{};func(s *AgentGrantService) Run(){helper()};func helper(){_ = ledger}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "fixture.go", "package consent\n"+tc.source, 0)
			require.NoError(t, err)
			info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
			config := types.Config{}
			pkg, err := config.Check("fixture/consent", fset, []*ast.File{file}, info)
			require.NoError(t, err)
			failures := checkAgentGrantDependencies(pkg, info, []*ast.File{file})
			if tc.allowed {
				assert.Empty(t, failures)
			} else {
				assert.NotEmpty(t, failures, "unsafe fixture must be rejected")
			}
		})
	}
}

func TestAgentGrantDependencyGuardRejectsWidenedApprovedInterface(t *testing.T) {
	loaded, err := packages.Load(&packages.Config{Mode: packages.NeedTypes}, ".")
	require.NoError(t, err)
	require.Len(t, loaded, 1)
	require.Empty(t, loaded[0].Errors)
	for qualified, methods := range agentGrantAllowedMethods {
		t.Run(qualified, func(t *testing.T) {
			// Use the exact approved package path and type name, not a lookalike.
			split := strings.LastIndex(qualified, ".")
			var original *types.Named
			for _, imported := range loaded[0].Types.Imports() {
				if imported.Path() == qualified[:split] {
					object := imported.Scope().Lookup(qualified[split+1:])
					require.NotNil(t, object)
					original, _ = object.Type().(*types.Named)
				}
			}
			require.NotNil(t, original)
			assert.Equal(t, methods, agentGrantMethodSet(original))
			pkg := types.NewPackage(qualified[:split], original.Obj().Pkg().Name())
			extra := types.NewFunc(token.NoPos, pkg, "RevokeHumanState", types.NewSignatureType(nil, nil, nil, types.NewTuple(), types.NewTuple(), false))
			allMethods := []*types.Func{extra}
			originalSet := types.NewMethodSet(original)
			for i := range originalSet.Len() {
				method, ok := originalSet.At(i).Obj().(*types.Func)
				require.True(t, ok)
				allMethods = append(allMethods, method)
			}
			widened := types.NewNamed(types.NewTypeName(token.NoPos, pkg, qualified[split+1:], nil), types.NewInterfaceType(allMethods, nil).Complete(), nil)
			guard := &agentGrantDependencyGuard{pkg: pkg, seenTypes: map[types.Type]bool{}}
			guard.dependency(widened, "widened approved interface")
			assert.NotEmpty(t, guard.failures, "%s must have exactly %v", qualified, methods)
		})
	}
}
