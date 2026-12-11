package livingdoclint

import (
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const (
	modulePath   = "github.com/agentic-identity-broker/agentic-identity-broker/"
	evidencePath = modulePath + "tools/livingdoc/evidence"
	ginkgoPath   = modulePath + "tests/e2e/livingdoc"
	suitePrefix  = modulePath + "tests/e2e"
	gomegaPath   = "github.com/onsi/gomega"
	testifyPath  = "github.com/stretchr/testify/"
)

var (
	factName         = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	gomegaAssertions = map[string]bool{"Expect": true, "ExpectWithOffset": true, "Eventually": true, "Consistently": true, "Ω": true}
)

// Analyzer reports facts that a page could state although no assertion checks them.
var Analyzer = &analysis.Analyzer{
	Name:     "livingdoclint",
	Doc:      "checks that living-documentation facts have literal names and are passed straight to an assertion",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if strings.TrimSuffix(pass.Pkg.Path(), "_test") == evidencePath {
		return nil, nil
	}
	nodes, ok := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	if !ok {
		return nil, nil
	}
	nodes.WithStack([]ast.Node{(*ast.CallExpr)(nil)}, func(node ast.Node, push bool, stack []ast.Node) bool {
		if !push {
			return true
		}
		call := node.(*ast.CallExpr)
		kind := factKind(pass, call)
		if kind == notFact || inWrapper(stack) {
			return true
		}
		checkName(pass, call, kind)
		if !asserted(pass, call, stack) {
			pass.Reportf(call.Pos(), "fact-asserted: pass the result of Fact straight to an assertion, so that a page states only a value that the test checks")
		}
		if kind == goFact && !boundInFunction(pass, stack) {
			pass.Reportf(call.Pos(), "fact-bound: call evidence.ForTest in the test that records a fact, or t.Helper in a helper that a bound test calls")
		}
		return true
	})
	return nil, nil
}

type kind int

const (
	notFact kind = iota
	goFact
	ginkgoFact
)

func factKind(pass *analysis.Pass, call *ast.CallExpr) kind {
	callee := typeutil.Callee(pass.TypesInfo, call)
	if callee == nil || callee.Pkg() == nil {
		return notFact
	}
	path := callee.Pkg().Path()
	switch {
	case callee.Name() == "Fact" && path == evidencePath:
		return goFact
	case callee.Name() == "Fact" && path == ginkgoPath:
		return ginkgoFact
	case callee.Name() == "fact" && strings.HasPrefix(strings.TrimSuffix(path, "_test"), suitePrefix):
		return ginkgoFact
	}
	return notFact
}

// inWrapper reports whether the call is the body of a suite's own fact helper.
func inWrapper(stack []ast.Node) bool {
	for _, node := range stack {
		if declaration, ok := node.(*ast.FuncDecl); ok && declaration.Recv == nil && declaration.Name.Name == "fact" {
			return true
		}
	}
	return false
}

func checkName(pass *analysis.Pass, call *ast.CallExpr, kind kind) {
	index := 0
	if kind == goFact {
		index = 1
	}
	if len(call.Args) <= index {
		return
	}
	literal, ok := call.Args[index].(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		pass.Reportf(call.Args[index].Pos(), "fact-name: the name of a fact must be a string literal")
		return
	}
	if name, err := strconv.Unquote(literal.Value); err != nil || !factName.MatchString(name) {
		pass.Reportf(literal.Pos(), "fact-name: a fact name must be an identifier such as error_code")
	}
}

func asserted(pass *analysis.Pass, call *ast.CallExpr, stack []ast.Node) bool {
	if len(stack) < 2 {
		return false
	}
	parent, ok := stack[len(stack)-2].(*ast.CallExpr)
	if !ok {
		return false
	}
	isArgument := false
	for _, argument := range parent.Args {
		if argument == ast.Expr(call) {
			isArgument = true
		}
	}
	callee := typeutil.Callee(pass.TypesInfo, parent)
	if !isArgument || callee == nil || callee.Pkg() == nil {
		return false
	}
	path := callee.Pkg().Path()
	if strings.HasPrefix(path, testifyPath) {
		return true
	}
	return gomegaAssertions[callee.Name()] && (path == gomegaPath || strings.HasPrefix(path, gomegaPath+"/"))
}

func boundInFunction(pass *analysis.Pass, stack []ast.Node) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		var body *ast.BlockStmt
		switch function := stack[i].(type) {
		case *ast.FuncLit:
			body = function.Body
		case *ast.FuncDecl:
			body = function.Body
		}
		if body != nil && callsForTest(pass, body) {
			return true
		}
	}
	return false
}

func callsForTest(pass *analysis.Pass, body *ast.BlockStmt) bool {
	bound := false
	ast.Inspect(body, func(node ast.Node) bool {
		if _, nested := node.(*ast.FuncLit); nested {
			return false
		}
		if call, ok := node.(*ast.CallExpr); ok {
			if callee, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func); ok && callee.Pkg() != nil {
				forTest := callee.Name() == "ForTest" && callee.Pkg().Path() == evidencePath
				helper := callee.Name() == "Helper" && callee.Pkg().Path() == "testing"
				bound = forTest || helper
			}
		}
		return !bound
	})
	return bound
}
