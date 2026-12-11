package repolint

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const (
	portBypassSource = "constitution Principle VI, tools/repolint/portbypass.go"

	// drivenPortDirective marks an interface as a driven port. It must start a line of the doc
	// comment of an interface type declaration.
	drivenPortDirective = "//repolint:drivenport"
	directivePrefix     = "//repolint:"

	// brokerModule is the module path of the broker. The rules of repolint that name a package
	// under internal/ apply to the packages of this module with that path below an internal
	// element, so the fixtures under tools/lintrules/testdata/internal are checked like internal/.
	brokerModule = "github.com/agentic-identity-broker/agentic-identity-broker"
)

// PortBypass reports HTTP adapter code that uses a driven port instead of a domain service.
var PortBypass = &analysis.Analyzer{
	Name: "portbypass",
	Doc: `reject driven port use in HTTP adapters

portbypass reports a reference to a method of a driven port in the production code of a package
under internal/adapters/http/: a call, a method value, or a method expression. A driven port is an
interface whose doc comment holds the directive line

  //repolint:drivenport

A comment can follow the directive on its line. The interfaces of internal/ports/storage.go and
internal/ports/thirdparty_provider.go carry it. Mark a new driven port interface the same way.
The mark is exported as a fact, so each package that imports the interface sees it.

The method is a method of a driven port when the interface that declares it carries the mark,
also through an embedding interface or struct, or when the receiver has the type of a marked
interface. A type alias of a marked interface is the same interface. An interface that only has
the same methods as a driven port, without embedding it, is not a driven port. Other interfaces
of internal/ports, such as SigningKeyManager or OAuth2Service, are service contracts and are not
reported.

portbypass also reports a repolint directive that it does not know, and the drivenport directive
outside the doc comment of an interface type declaration.

A handler parses the request, calls a domain service, and maps the result to a response. A
handler that calls a repository bypasses the rules of the domain service (constitution
Principle VI). Call a domain service that owns the operation instead. Test files are not checked.`,
	FactTypes: []analysis.Fact{new(drivenPort)},
	Run:       runPortBypass,
}

// drivenPort marks the type name of a driven port interface.
type drivenPort struct{}

func (*drivenPort) AFact() {}

func (*drivenPort) String() string { return "drivenport" }

func runPortBypass(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		exportDrivenPorts(pass, file)
	}
	rel, ok := internalPath(pass.Pkg.Path())
	if !ok || (rel != "adapters/http" && !strings.HasPrefix(rel, "adapters/http/")) {
		return nil, nil
	}
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				checkPortSelection(pass, sel)
			}
			return true
		})
	}
	return nil, nil
}

// exportDrivenPorts exports a fact for each interface of file that carries the drivenport
// directive, and reports each repolint directive in another place.
func exportDrivenPorts(pass *analysis.Pass, file *ast.File) {
	placed := map[*ast.Comment]bool{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			doc := ts.Doc
			if doc == nil && !gen.Lparen.IsValid() {
				doc = gen.Doc
			}
			directive := findDirective(doc)
			if directive == nil {
				continue
			}
			if _, isInterface := ts.Type.(*ast.InterfaceType); !isInterface || ts.Assign.IsValid() {
				continue
			}
			if obj, ok := pass.TypesInfo.Defs[ts.Name].(*types.TypeName); ok {
				placed[directive] = true
				pass.ExportObjectFact(obj, new(drivenPort))
			}
		}
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			word := directiveWord(c)
			switch {
			case placed[c] || !strings.HasPrefix(word, directivePrefix):
			case word == drivenPortDirective:
				pass.Reportf(c.Pos(), "%s must be a line of the doc comment of an interface type declaration (%s)",
					drivenPortDirective, portBypassSource)
			default:
				pass.Reportf(c.Pos(), "unknown repolint directive %s; the only directive is %s (%s)",
					word, drivenPortDirective, portBypassSource)
			}
		}
	}
}

// directiveWord returns the first word of a line comment. A directive can be followed by a
// comment, such as the reason for it.
func directiveWord(c *ast.Comment) string {
	return strings.Fields(c.Text)[0]
}

func findDirective(doc *ast.CommentGroup) *ast.Comment {
	if doc == nil {
		return nil
	}
	for _, c := range doc.List {
		if directiveWord(c) == drivenPortDirective {
			return c
		}
	}
	return nil
}

// checkPortSelection reports sel when it selects a method of a driven port.
func checkPortSelection(pass *analysis.Pass, sel *ast.SelectorExpr) {
	selection := pass.TypesInfo.Selections[sel]
	if selection == nil || selection.Kind() == types.FieldVal {
		return
	}
	method, ok := selection.Obj().(*types.Func)
	if !ok {
		return
	}
	candidates := []types.Type{selection.Recv()}
	if recv := method.Signature().Recv(); recv != nil {
		candidates = append(candidates, recv.Type())
	}
	for _, t := range candidates {
		if port := markedInterface(pass, t); port != nil {
			pass.Reportf(sel.Sel.Pos(), "%s uses method %s of driven port %s; call a domain service that owns the operation (%s)",
				types.ExprString(sel), method.Name(), types.TypeString(port, packageName), portBypassSource)
			return
		}
	}
}

// markedInterface returns t, or the type that t points to, when it is a driven port interface.
func markedInterface(pass *analysis.Pass, t types.Type) *types.Named {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || !types.IsInterface(named) {
		return nil
	}
	if !pass.ImportObjectFact(named.Origin().Obj(), new(drivenPort)) {
		return nil
	}
	return named
}

// internalPath returns the part of pkgPath after its first internal element, when pkgPath is a
// package of the broker module below such an element.
func internalPath(pkgPath string) (string, bool) {
	rest, ok := strings.CutPrefix(pkgPath, brokerModule+"/")
	if !ok {
		return "", false
	}
	_, rel, ok := strings.Cut("/"+rest+"/", "/internal/")
	return strings.TrimSuffix(rel, "/"), ok
}

func isTestFile(pass *analysis.Pass, file *ast.File) bool {
	return strings.HasSuffix(pass.Fset.File(file.Pos()).Name(), "_test.go")
}
