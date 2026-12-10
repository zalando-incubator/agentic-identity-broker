package repolint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

const testCanFailSource = "constitution Principle VIII, tools/repolint/testcanfail.go"

// TestCanFail reports tests that have no reachable failure call.
var TestCanFail = &analysis.Analyzer{
	Name: "testcanfail",
	Doc: `reject tests that cannot fail

testcanfail reports a test function (func TestXxx(t *testing.T) in a _test.go file) and the body of
a Ginkgo It, FIt, Specify, or FSpecify when no failure call is reachable from it. A failure call is:

  - Error, Errorf, Fatal, Fatalf, Fail, or FailNow of a type of package testing, such as
    *testing.T or testing.TB
  - a function of testify assert, require, or mock that takes the package's TestingT, or a method
    of assert.Assertions or require.Assertions
  - To, ToNot, NotTo, Should, or ShouldNot of a Gomega assertion
  - Fail, AbortSuite, or RunSpecs of Ginkgo, or a failure method of GinkgoT()
  - a call of a function that testcanfail marked as an asserter, also in another package: the
    mark is exported as a fact

A failure call is reachable when the test makes it, or a function that the test calls makes it.
A function literal or a function value that is used, for example passed to t.Run, t.Cleanup, or
Eventually, counts as called. A literal that is only declared does not count, and neither does
code after a return.

testcanfail knows the interface methods of these frameworks. It cannot resolve the target of a
call of a function value or of another interface method. In a file that imports a test framework, such a call makes the result
unknown, and testcanfail does not report the test. In other files such a call cannot fail the
test. The rule does not judge if the assertions of a test are sufficient.

A test that cannot fail passes for each implementation and gives no evidence (constitution
Principle VIII). Assert the expected behaviour, or delete the test. Move a compile-time interface
check to a package-level var _ Interface = Type{} declaration.`,
	Requires:  []*analysis.Analyzer{buildssa.Analyzer},
	FactTypes: []analysis.Fact{new(asserter)},
	Run:       runTestCanFail,
}

// asserter marks a function from which a failure call is reachable. Uncertain marks a function
// whose result is unknown, because it calls an unresolved function value or interface method.
type asserter struct {
	Uncertain bool
}

func (*asserter) AFact() {}

func (a *asserter) String() string {
	if a.Uncertain {
		return "asserter(unknown)"
	}
	return "asserter"
}

// failState orders the results: a function that can fail outranks one whose result is unknown.
type failState int

const (
	cannotFail failState = iota
	unknownFail
	canFail
)

const (
	testingPath   = "testing"
	testifyPrefix = "github.com/stretchr/testify/"
	gomegaPath    = "github.com/onsi/gomega"
	ginkgoPath    = "github.com/onsi/ginkgo/v2"
)

var (
	testingFailures = []string{"Error", "Errorf", "Fail", "FailNow", "Fatal", "Fatalf"}
	gomegaFailures  = []string{"NotTo", "Should", "ShouldNot", "To", "ToNot"}
	ginkgoFailures  = []string{"AbortSuite", "Fail", "RunSpecs"}
	ginkgoSpecs     = []string{"FIt", "FSpecify", "It", "Specify"}
	testifyFailures = []string{"Errorf", "FailNow"}
	testifyPackages = []string{"assert", "mock", "require"}
)

type testCanFailChecker struct {
	pass *analysis.Pass
	// testFiles holds the files that import a test framework. Only there does an unresolved call
	// make the result unknown.
	testFiles map[*token.File]bool
	state     map[*ssa.Function]failState
	callers   map[*ssa.Function]map[*ssa.Function]struct{}
	queue     []*ssa.Function
}

func runTestCanFail(pass *analysis.Pass) (any, error) {
	if frameworkPackage(pass.Pkg.Path()) {
		return nil, nil
	}
	result, ok := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
	if !ok {
		return nil, nil
	}
	c := &testCanFailChecker{
		pass:      pass,
		testFiles: map[*token.File]bool{},
		state:     map[*ssa.Function]failState{},
		callers:   map[*ssa.Function]map[*ssa.Function]struct{}{},
	}
	for _, file := range pass.Files {
		if importsFramework(file) {
			c.testFiles[pass.Fset.File(file.Pos())] = true
		}
	}
	for _, fn := range sourceFunctions(result) {
		c.enqueue(fn)
	}
	c.solve()
	c.exportFacts()
	c.reportTests(sourceFunctions(result))
	return nil, nil
}

// frameworkPackage reports packages whose failure calls testcanfail knows by identity. Their own
// bodies are not analyzed.
func frameworkPackage(path string) bool {
	return path == testingPath || strings.HasPrefix(path, testifyPrefix) ||
		path == gomegaPath || strings.HasPrefix(path, gomegaPath+"/") ||
		path == ginkgoPath || strings.HasPrefix(path, ginkgoPath+"/")
}

func importsFramework(file *ast.File) bool {
	for _, spec := range file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err == nil && frameworkPackage(path) {
			return true
		}
	}
	return false
}

func (c *testCanFailChecker) enqueue(fn *ssa.Function) {
	if _, ok := c.state[fn]; ok {
		return
	}
	c.state[fn] = cannotFail
	c.queue = append(c.queue, fn)
}

// solve raises the state of each function to the highest state of its calls until nothing
// changes. Each function starts as cannotFail, so a recursive cycle without a failure call stays
// cannotFail.
func (c *testCanFailChecker) solve() {
	for len(c.queue) > 0 {
		fn := c.queue[0]
		c.queue = c.queue[1:]
		if s := c.evaluate(fn); s > c.state[fn] {
			c.state[fn] = s
			for caller := range c.callers[fn] {
				c.queue = append(c.queue, caller)
			}
		}
	}
}

func (c *testCanFailChecker) unresolvedState(fn *ssa.Function) failState {
	if fn.Synthetic == "" && c.testFiles[c.pass.Fset.File(fn.Pos())] {
		return unknownFail
	}
	return cannotFail
}

func (c *testCanFailChecker) evaluate(fn *ssa.Function) failState {
	unresolved := c.unresolvedState(fn)
	result := cannotFail
	raise := func(s failState) { result = max(result, s) }
	var operands []*ssa.Value
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			if call, ok := instr.(ssa.CallInstruction); ok {
				common := call.Common()
				switch {
				case common.IsInvoke():
					raise(methodState(common.Method, unresolved))
				case common.StaticCallee() == nil:
					if _, builtin := common.Value.(*ssa.Builtin); !builtin {
						raise(unresolved)
					}
				}
			}
			if closure, ok := instr.(*ssa.MakeClosure); ok {
				// A literal that is only declared is never called.
				if refs := closure.Referrers(); refs != nil && len(*refs) > 0 {
					raise(c.functionState(fn, closure.Fn.(*ssa.Function), unresolved))
				}
				continue
			}
			for _, op := range instr.Operands(operands[:0]) {
				if callee, ok := (*op).(*ssa.Function); ok {
					raise(c.functionState(fn, callee, unresolved))
				}
			}
		}
	}
	return result
}

// functionState returns the state of callee, a function that caller calls or uses as a value. It
// records caller, so that solve evaluates caller again when the state of callee rises.
func (c *testCanFailChecker) functionState(caller, callee *ssa.Function, unresolved failState) failState {
	obj, _ := callee.Object().(*types.Func)
	if callee.Synthetic != "" && isInterfaceMethod(obj) {
		return methodState(obj, unresolved)
	}
	if obj != nil && obj.Pkg() != nil && frameworkPackage(obj.Pkg().Path()) {
		if failureFunc(obj) {
			return canFail
		}
		return cannotFail
	}
	// A function of this package, a synthetic wrapper, or an instance of a generic function has
	// a body. A function of another package has none, and its mark is a fact.
	if callee.Blocks != nil {
		c.enqueue(callee)
		if c.callers[callee] == nil {
			c.callers[callee] = map[*ssa.Function]struct{}{}
		}
		c.callers[callee][caller] = struct{}{}
		return c.state[callee]
	}
	var fact asserter
	if obj != nil && c.pass.ImportObjectFact(obj, &fact) {
		if fact.Uncertain {
			return unknownFail
		}
		return canFail
	}
	return cannotFail
}

// failureFunc reports a function or a concrete method of a framework package that fails a test.
func failureFunc(fn *types.Func) bool {
	pkg := fn.Pkg().Path()
	sig, ok := fn.Type().(*types.Signature)
	if !ok {
		return false
	}
	switch {
	case pkg == testingPath, strings.HasPrefix(pkg, ginkgoPath):
		if sig.Recv() != nil {
			return slices.Contains(testingFailures, fn.Name())
		}
		return pkg == ginkgoPath && slices.Contains(ginkgoFailures, fn.Name())
	case strings.HasPrefix(pkg, gomegaPath):
		return sig.Recv() != nil && slices.Contains(gomegaFailures, fn.Name())
	case !slices.Contains(testifyPackages, strings.TrimPrefix(pkg, testifyPrefix)):
		return false
	}
	if recv := sig.Recv(); recv != nil {
		if named, ok := derefNamed(recv.Type()); ok {
			switch named.Obj().Name() {
			case "Assertions":
				return true
			case "Mock":
				if fn.Name() == "Test" {
					return false
				}
			}
		}
	}
	if fn.Name() == "New" {
		return false
	}
	for param := range sig.Params().Variables() {
		if named, ok := param.Type().(*types.Named); ok && named.Obj().Pkg() == fn.Pkg() && named.Obj().Name() == "TestingT" {
			return true
		}
	}
	return false
}

// methodState returns the state of a call of an interface method. The methods of the framework
// packages are known. The target of another interface method is unresolved.
func methodState(method *types.Func, unresolved failState) failState {
	if method.Pkg() == nil || !frameworkPackage(method.Pkg().Path()) {
		return unresolved
	}
	var failures []string
	switch pkg := method.Pkg().Path(); {
	case pkg == testingPath, strings.HasPrefix(pkg, ginkgoPath):
		failures = testingFailures
	case strings.HasPrefix(pkg, gomegaPath):
		failures = gomegaFailures
	default:
		failures = testifyFailures
	}
	if slices.Contains(failures, method.Name()) {
		return canFail
	}
	return cannotFail
}

func derefNamed(t types.Type) (*types.Named, bool) {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	return named, ok
}

func isInterfaceMethod(fn *types.Func) bool {
	if fn == nil {
		return false
	}
	sig, ok := fn.Type().(*types.Signature)
	return ok && sig.Recv() != nil && types.IsInterface(sig.Recv().Type())
}

// exportFacts marks the exported functions and methods of the package that can fail a test or whose
// result is unknown. Other packages can call only these. Tests are not marked.
func (c *testCanFailChecker) exportFacts() {
	for fn, s := range c.state {
		if s == cannotFail || fn.Synthetic != "" || fn.Parent() != nil {
			continue
		}
		obj, ok := fn.Object().(*types.Func)
		if !ok || obj.Pkg() != c.pass.Pkg || !obj.Exported() {
			continue
		}
		if decl, ok := fn.Syntax().(*ast.FuncDecl); ok && testFunction(c.pass.Fset.File(decl.Pos()), decl, fn) {
			continue
		}
		c.pass.ExportObjectFact(obj, &asserter{Uncertain: s == unknownFail})
	}
}

func (c *testCanFailChecker) reportTests(funcs []*ssa.Function) {
	for _, fn := range funcs {
		if decl, ok := fn.Syntax().(*ast.FuncDecl); ok && testFunction(c.pass.Fset.File(decl.Pos()), decl, fn) {
			if c.state[fn] == cannotFail {
				c.pass.Reportf(decl.Name.Pos(), "%s has no reachable failure call; assert the expected behaviour or delete the test (%s)",
					decl.Name.Name, testCanFailSource)
			}
		}
		for _, block := range fn.Blocks {
			for _, instr := range block.Instrs {
				if call, ok := instr.(ssa.CallInstruction); ok {
					c.reportSpec(call)
				}
			}
		}
	}
}

// reportSpec reports a Ginkgo spec whose body cannot fail. A spec without a body is pending, and a
// body that is not a function literal or a declared function is not resolved.
func (c *testCanFailChecker) reportSpec(call ssa.CallInstruction) {
	common := call.Common()
	name, ok := ginkgoSpec(common.Value)
	if !ok {
		return
	}
	unresolved := cannotFail
	if c.testFiles[c.pass.Fset.File(call.Pos())] {
		unresolved = unknownFail
	}
	for _, arg := range common.Args {
		if body := specBody(arg); body != nil && c.functionState(call.Parent(), body, unresolved) == cannotFail {
			c.pass.Reportf(call.Pos(), "%s body has no reachable failure call; assert the expected behaviour or delete the spec (%s)",
				name, testCanFailSource)
		}
	}
}

// ginkgoSpec returns the name of the Ginkgo spec function that callee is. Ginkgo declares It and
// FIt as functions, and Specify and FSpecify as variables that hold them.
func ginkgoSpec(callee ssa.Value) (string, bool) {
	var obj types.Object
	switch v := callee.(type) {
	case *ssa.Function:
		obj = v.Object()
	case *ssa.UnOp:
		if global, ok := v.X.(*ssa.Global); ok && v.Op == token.MUL {
			obj = global.Object()
		}
	}
	if obj == nil || obj.Pkg() == nil || obj.Pkg().Path() != ginkgoPath || !slices.Contains(ginkgoSpecs, obj.Name()) {
		return "", false
	}
	return obj.Name(), true
}

// specBody returns the function that a Ginkgo decorator argument holds, if it is one. Ginkgo
// passes the variadic arguments in a slice.
func specBody(arg ssa.Value) *ssa.Function {
	return specBodySeen(arg, nil)
}

func specBodySeen(arg ssa.Value, seen map[*ssa.Alloc]bool) *ssa.Function {
	switch v := arg.(type) {
	case *ssa.Function:
		return v
	case *ssa.MakeClosure:
		return v.Fn.(*ssa.Function)
	case *ssa.MakeInterface:
		return specBodySeen(v.X, seen)
	case *ssa.Slice:
		alloc, ok := v.X.(*ssa.Alloc)
		if !ok || seen[alloc] {
			return nil
		}
		low, high, ok := sliceBounds(v, alloc)
		if !ok || low >= high {
			return nil
		}
		refs := alloc.Referrers()
		if refs == nil {
			return nil
		}
		if seen == nil {
			seen = map[*ssa.Alloc]bool{}
		}
		seen[alloc] = true
		var body *ssa.Function
		for _, ref := range *refs {
			index, ok := ref.(*ssa.IndexAddr)
			if !ok {
				continue
			}
			idx, constIdx := constInt64(index.Index)
			if constIdx && (idx < low || idx >= high) {
				continue
			}
			uses := index.Referrers()
			if uses == nil {
				continue
			}
			for _, use := range *uses {
				if store, ok := use.(*ssa.Store); ok && store.Addr == index {
					if !constIdx {
						return nil
					}
					if fn := specBodySeen(store.Val, seen); fn != nil {
						body = fn
					}
				}
			}
		}
		return body
	}
	return nil
}

func sliceBounds(s *ssa.Slice, alloc *ssa.Alloc) (int64, int64, bool) {
	ptr, ok := alloc.Type().(*types.Pointer)
	if !ok {
		return 0, 0, false
	}
	arr, ok := ptr.Elem().Underlying().(*types.Array)
	if !ok {
		return 0, 0, false
	}
	low := int64(0)
	if s.Low != nil {
		low, ok = constInt64(s.Low)
		if !ok {
			return 0, 0, false
		}
	}
	high := arr.Len()
	if s.High != nil {
		high, ok = constInt64(s.High)
		if !ok {
			return 0, 0, false
		}
	}
	if low < 0 || high > arr.Len() {
		return 0, 0, false
	}
	return low, high, true
}

func constInt64(v ssa.Value) (int64, bool) {
	c, ok := v.(*ssa.Const)
	if !ok || c.Value == nil || c.Value.Kind() != constant.Int {
		return 0, false
	}
	return constant.Int64Val(c.Value)
}

// testFunction reports a function that go test runs as a test: func TestXxx(t *testing.T), where
// Xxx does not start with a lowercase letter.
func testFunction(file *token.File, decl *ast.FuncDecl, fn *ssa.Function) bool {
	if !strings.HasSuffix(file.Name(), "_test.go") || decl.Recv != nil || decl.Type.TypeParams != nil {
		return false
	}
	name, ok := strings.CutPrefix(decl.Name.Name, "Test")
	if !ok {
		return false
	}
	if r, _ := utf8.DecodeRuneInString(name); name != "" && unicode.IsLower(r) {
		return false
	}
	params := fn.Signature.Params()
	if params.Len() != 1 || fn.Signature.Results().Len() != 0 {
		return false
	}
	ptr, ok := params.At(0).Type().(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(ptr.Elem()).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == testingPath && named.Obj().Name() == "T"
}
