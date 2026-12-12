package repolint

import (
	"go/ast"
	"go/types"
	"regexp"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const (
	mustParseIDSource   = "internal/domain/id/AGENTS.md rules 1 and 2, tools/repolint/typedid.go"
	idConversionSource  = "ADR 013-strongly-typed-entity-ids, tools/repolint/typedid.go"
	typedIDPackageInner = "domain/id"
)

var mustParseIDName = regexp.MustCompile(`^MustParse[A-Z][A-Za-z0-9]*ID$`)

// MustParseID reports MustParseXxxID where a parse failure must be an error.
var MustParseID = &analysis.Analyzer{
	Name: "mustparseid",
	Doc: `reject MustParseXxxID outside test fixtures with constant arguments

mustparseid reports a reference to a MustParseXxxID function of internal/domain/id, a call or a
function value, in a file that is not a test file:

  - in a package under internal/ or cmd/, each reference
  - in another package, such as tests/e2e/fixtures, a call whose argument is not a constant and
    each function value

The function is resolved through the type checker, so an aliased or dot import is checked, and a
function of another package with the same name is not. MustParseXxxID panics on invalid input.
Production code parses with ParseXxxID and handles the error. A test fixture may use
MustParseXxxID with a constant valid UUID (internal/domain/id/AGENTS.md, rules 1 and 2). In a
fixture that receives the UUID, take the typed ID as the parameter or return the parse error.
Test files are not checked.`,
	Run: runMustParseID,
}

// IDConversion reports conversions from one typed ID to another.
var IDConversion = &analysis.Analyzer{
	Name: "idconversion",
	Doc: `reject conversions between different typed IDs

idconversion reports a conversion to a type of internal/domain/id, or to a pointer to one, when
the operand has a different type of internal/domain/id, or a pointer to one. It also reports the
conversion when the operand is a conversion of such a value to another type, such as
id.AgentID(uuid.UUID(serviceID)) or id.ClientID(string(principal)). Types are resolved through
the type checker, so aliases and parenthesized expressions are checked.

A conversion to the same type, from uuid.UUID, from string, and from a typed ID to uuid.UUID or
string is permitted. Typed IDs exist so that the compiler rejects an ID of one entity where the ID
of another is expected (ADR 013-strongly-typed-entity-ids). A conversion between them removes
that protection. Get the ID of the target entity, or correct the type of the parameter or field
that holds the value. Do not parse the string form of the other ID: the parse succeeds with the
same UUID and keeps the mix-up. Parse only raw input at a boundary. Test files are checked too.`,
	Run: runIDConversion,
}

func runMustParseID(pass *analysis.Pass) (any, error) {
	restricted := isProductionTree(pass.Pkg.Path())
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		calls := map[*ast.Ident]*ast.CallExpr{}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if ident := calledIdent(call.Fun); ident != nil {
					calls[ident] = call
				}
			}
			ident, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			fn, ok := pass.TypesInfo.Uses[ident].(*types.Func)
			if !ok || !isMustParseID(fn) {
				return true
			}
			call := calls[ident]
			switch {
			case restricted:
				pass.Reportf(ident.Pos(), "production code uses %s, which panics on invalid input; use %s and handle the error (%s)",
					fn.Name(), strings.TrimPrefix(fn.Name(), "Must"), mustParseIDSource)
			case call == nil:
				pass.Reportf(ident.Pos(), "%s is used as a function value, so its argument cannot be checked; call it with a constant UUID (%s)",
					fn.Name(), mustParseIDSource)
			case len(call.Args) == 1 && !isConstant(pass, call.Args[0]):
				pass.Reportf(call.Args[0].Pos(), "%s has an argument that is not a constant; use %s and handle the error, or pass the typed ID (%s)",
					fn.Name(), strings.TrimPrefix(fn.Name(), "Must"), mustParseIDSource)
			}
			return true
		})
	}
	return nil, nil
}

// calledIdent returns the identifier that names the called function in fun, through parentheses
// and a package qualifier.
func calledIdent(fun ast.Expr) *ast.Ident {
	switch f := ast.Unparen(fun).(type) {
	case *ast.Ident:
		return f
	case *ast.SelectorExpr:
		return f.Sel
	}
	return nil
}

func isMustParseID(fn *types.Func) bool {
	return fn.Signature().Recv() == nil && isTypedIDPackage(fn.Pkg()) && mustParseIDName.MatchString(fn.Name())
}

func isConstant(pass *analysis.Pass, expr ast.Expr) bool {
	tv, ok := pass.TypesInfo.Types[expr]
	return ok && tv.Value != nil
}

// isProductionTree reports whether pkgPath is a package of the broker module below an internal
// or cmd element, like internalPath, so the fixtures under tools/lintrules/testdata are checked
// like internal/ and cmd/.
func isProductionTree(pkgPath string) bool {
	rest, ok := strings.CutPrefix(pkgPath, brokerModule+"/")
	if !ok {
		return false
	}
	rest = "/" + rest + "/"
	return strings.Contains(rest, "/internal/") || strings.Contains(rest, "/cmd/")
}

func isTypedIDPackage(pkg *types.Package) bool {
	if pkg == nil {
		return false
	}
	rel, ok := internalPath(pkg.Path())
	return ok && rel == typedIDPackageInner
}

func runIDConversion(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			target, ok := conversionTarget(pass, call)
			if !ok {
				return true
			}
			targetID := typedID(target)
			if targetID == nil {
				return true
			}
			if sourceID := convertedTypedID(pass, call.Args[0]); sourceID != nil && !types.Identical(sourceID, targetID) {
				pass.Reportf(call.Pos(), "conversion from %s to %s; get the ID of the target entity or correct the type of the value, and do not parse the other ID (%s)",
					types.TypeString(sourceID, packageName), types.TypeString(targetID, packageName), idConversionSource)
			}
			return true
		})
	}
	return nil, nil
}

// conversionTarget returns the type that call converts to, when call is a conversion.
func conversionTarget(pass *analysis.Pass, call *ast.CallExpr) (types.Type, bool) {
	tv, ok := pass.TypesInfo.Types[call.Fun]
	if !ok || !tv.IsType() || len(call.Args) != 1 {
		return nil, false
	}
	return tv.Type, true
}

// convertedTypedID returns the typed ID type of expr, through conversions to types that are not
// typed IDs, such as uuid.UUID or string.
func convertedTypedID(pass *analysis.Pass, expr ast.Expr) types.Type {
	for {
		t := pass.TypesInfo.TypeOf(expr)
		if t == nil {
			return nil
		}
		if id := typedID(t); id != nil {
			return id
		}
		call, ok := ast.Unparen(expr).(*ast.CallExpr)
		if !ok {
			return nil
		}
		if _, ok := conversionTarget(pass, call); !ok {
			return nil
		}
		expr = call.Args[0]
	}
}

// typedID returns t when it is a named type of internal/domain/id or a pointer to one, without
// aliases.
func typedID(t types.Type) types.Type {
	t = types.Unalias(t)
	named, ok := deref(t).(*types.Named)
	if !ok || !isTypedIDPackage(named.Obj().Pkg()) {
		return nil
	}
	return t
}
