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
call of a function value, a function value passed to a call, or another interface method. In a
file that imports a test framework, such a call makes the result unknown, and testcanfail does not
report the test. In other files such a call cannot fail the test. The rule does not judge if the
assertions of a test are sufficient.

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
	if (fn.Synthetic == "" || fn.Synthetic == "range-over-func yield") && c.testFiles[c.pass.Fset.File(fn.Pos())] {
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
					for _, arg := range common.Args {
						if unresolvedFuncArg(arg) {
							raise(unresolved)
						}
					}
				case common.StaticCallee() == nil:
					if _, builtin := common.Value.(*ssa.Builtin); !builtin {
						raise(unresolved)
					}
				default:
					args := common.Args
					if common.StaticCallee().Signature.Recv() != nil && len(args) > 0 {
						args = args[1:]
					}
					for _, arg := range args {
						if unresolvedFuncArg(arg) {
							raise(unresolved)
						}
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

func unresolvedFuncArg(v ssa.Value) bool {
	for {
		switch x := v.(type) {
		case *ssa.MakeInterface:
			v = x.X
		case *ssa.ChangeType:
			v = x.X
		default:
			if _, ok := v.Type().Underlying().(*types.Signature); !ok {
				return false
			}
			switch v.(type) {
			case *ssa.Function, *ssa.MakeClosure, *ssa.Const:
				return false
			default:
				return true
			}
		}
	}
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
		if body := specBody(arg, call); body != nil && c.functionState(call.Parent(), body, unresolved) == cannotFail {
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
func specBody(arg ssa.Value, at ssa.Instruction) *ssa.Function {
	return specBodySeen(arg, at, nil)
}

func specBodySeen(arg ssa.Value, at ssa.Instruction, seen map[*ssa.Alloc]bool) *ssa.Function {
	switch v := arg.(type) {
	case *ssa.Function:
		return v
	case *ssa.MakeClosure:
		return v.Fn.(*ssa.Function)
	case *ssa.MakeInterface:
		return specBodySeen(v.X, at, seen)
	case *ssa.Slice:
		alloc, low, high, _, ok := resolveSlice(v)
		if !ok || low >= high || seen[alloc] || alloc.Parent() != at.Parent() {
			return nil
		}
		writes, ok := collectAllocWrites(alloc, low, high)
		_, isDefer := at.(*ssa.Defer)
		_, isGo := at.(*ssa.Go)
		deferredOrAsync := isDefer || isGo
		if !ok || (deferredOrAsync && len(writes.wildcard) > 0) || wildcardReaches(alloc, writes.wildcard, at) {
			return nil
		}
		if seen == nil {
			seen = map[*ssa.Alloc]bool{}
		}
		seen[alloc] = true
		defer delete(seen, alloc)
		var body *ssa.Function
		for _, stores := range writes.slots {
			if deferredOrAsync && len(stores) > 1 {
				return nil
			}
			store, ok := reachingSlotStore(alloc, stores, at)
			if !ok {
				return nil
			}
			if store == nil {
				if deferredOrAsync {
					return nil
				}
				continue
			}
			if fn := specBodySeen(store.Val, store, seen); fn != nil {
				if body != nil && body != fn {
					return nil
				}
				body = fn
			}
		}
		return body
	}
	return nil
}

func resolveSlice(v ssa.Value) (*ssa.Alloc, int64, int64, int64, bool) {
	switch x := v.(type) {
	case *ssa.Alloc:
		ptr, ok := x.Type().(*types.Pointer)
		if !ok {
			return nil, 0, 0, 0, false
		}
		arr, ok := ptr.Elem().Underlying().(*types.Array)
		if !ok {
			return nil, 0, 0, 0, false
		}
		n := arr.Len()
		return x, 0, n, n, true
	case *ssa.Slice:
		alloc, baseLow, baseHigh, baseCap, ok := resolveSlice(x.X)
		if !ok {
			return nil, 0, 0, 0, false
		}
		parentLen := baseHigh - baseLow
		parentCap := baseCap - baseLow
		relLow := int64(0)
		if x.Low != nil {
			relLow, ok = constInt64(x.Low)
			if !ok {
				return nil, 0, 0, 0, false
			}
		}
		relHigh := parentLen
		if x.High != nil {
			relHigh, ok = constInt64(x.High)
			if !ok {
				return nil, 0, 0, 0, false
			}
		}
		relMax := parentCap
		if x.Max != nil {
			relMax, ok = constInt64(x.Max)
			if !ok {
				return nil, 0, 0, 0, false
			}
		}
		if relLow < 0 || relLow > relHigh || relHigh > relMax || relMax > parentCap {
			return nil, 0, 0, 0, false
		}
		return alloc, baseLow + relLow, baseLow + relHigh, baseLow + relMax, true
	default:
		return nil, 0, 0, 0, false
	}
}

type allocWrites struct {
	slots    map[int64]map[*ssa.Store]struct{}
	wildcard map[ssa.Instruction]struct{}
}

func collectAllocWrites(alloc *ssa.Alloc, low, high int64) (allocWrites, bool) {
	refs := alloc.Referrers()
	if refs == nil {
		return allocWrites{}, false
	}
	w := allocWrites{
		slots:    map[int64]map[*ssa.Store]struct{}{},
		wildcard: map[ssa.Instruction]struct{}{},
	}
	for _, ref := range *refs {
		switch r := ref.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.UnOp:
			if r.Op == token.MUL {
				continue
			}
			w.wildcard[r] = struct{}{}
		case *ssa.IndexAddr:
			if r.X != alloc {
				w.wildcard[r] = struct{}{}
				continue
			}
			idx, constIdx := constInt64(r.Index)
			uses := r.Referrers()
			if uses == nil {
				continue
			}
			for _, use := range *uses {
				if isReadOrDebug(use) {
					continue
				}
				if store, ok := use.(*ssa.Store); ok && store.Addr == r {
					if !constIdx {
						w.wildcard[store] = struct{}{}
						continue
					}
					if idx >= low && idx < high {
						if w.slots[idx] == nil {
							w.slots[idx] = map[*ssa.Store]struct{}{}
						}
						w.slots[idx][store] = struct{}{}
					}
					continue
				}
				if !constIdx || (idx >= low && idx < high) {
					w.wildcard[use] = struct{}{}
				}
			}
		case *ssa.Slice:
			if r.X != alloc {
				w.wildcard[r] = struct{}{}
				continue
			}
			collectSliceWrites(r, w.wildcard)
		default:
			w.wildcard[ref] = struct{}{}
		}
	}
	return w, true
}

func isReadOrDebug(instr ssa.Instruction) bool {
	switch u := instr.(type) {
	case *ssa.DebugRef:
		return true
	case *ssa.UnOp:
		return u.Op == token.MUL
	}
	return false
}

func collectSliceWrites(s *ssa.Slice, wildcard map[ssa.Instruction]struct{}) {
	refs := s.Referrers()
	if refs == nil {
		return
	}
	for _, ref := range *refs {
		switch r := ref.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.Slice:
			if r.X == s {
				collectSliceWrites(r, wildcard)
			} else {
				wildcard[r] = struct{}{}
			}
		case *ssa.IndexAddr:
			if r.X != s {
				wildcard[r] = struct{}{}
				continue
			}
			uses := r.Referrers()
			if uses == nil {
				continue
			}
			for _, use := range *uses {
				if !isReadOrDebug(use) {
					wildcard[use] = struct{}{}
				}
			}
		default:
			if call, ok := ref.(ssa.CallInstruction); ok {
				if _, isSpec := ginkgoSpec(call.Common().Value); isSpec {
					continue
				}
				if b, ok := call.Common().Value.(*ssa.Builtin); ok && (b.Name() == "len" || b.Name() == "cap") {
					continue
				}
			}
			wildcard[ref] = struct{}{}
		}
	}
}

// wildcardReaches reports whether any instruction in writes can execute between alloc and at.
func wildcardReaches(alloc *ssa.Alloc, writes map[ssa.Instruction]struct{}, at ssa.Instruction) bool {
	if len(writes) == 0 {
		return false
	}
	blk := at.Block()
	if blk == nil {
		return true
	}
	pos := slices.Index(blk.Instrs, at)
	if pos < 0 {
		return true
	}
	for i := pos - 1; i >= 0; i-- {
		instr := blk.Instrs[i]
		if _, ok := writes[instr]; ok {
			return true
		}
		if instr == alloc {
			return false
		}
	}
	visited := map[*ssa.BasicBlock]bool{}
	queue := append([]*ssa.BasicBlock(nil), blk.Preds...)
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		if visited[b] {
			continue
		}
		visited[b] = true
		stopped := false
		for i := len(b.Instrs) - 1; i >= 0; i-- {
			instr := b.Instrs[i]
			if _, ok := writes[instr]; ok {
				return true
			}
			if instr == alloc {
				stopped = true
				break
			}
		}
		if !stopped {
			queue = append(queue, b.Preds...)
		}
	}
	return false
}

// reachingSlotStore returns the single store to a slice slot that reaches at, nil if no store
// reaches at, or ok=false if multiple values (including uninitialized) can reach at.
func reachingSlotStore(alloc *ssa.Alloc, stores map[*ssa.Store]struct{}, at ssa.Instruction) (*ssa.Store, bool) {
	blk := at.Block()
	if blk == nil {
		return nil, false
	}
	pos := slices.Index(blk.Instrs, at)
	if pos < 0 {
		return nil, false
	}
	for i := pos - 1; i >= 0; i-- {
		instr := blk.Instrs[i]
		if store, ok := instr.(*ssa.Store); ok {
			if _, match := stores[store]; match {
				return store, true
			}
		}
		if instr == alloc {
			return nil, true
		}
	}
	if len(blk.Preds) == 0 {
		return nil, true
	}
	var found *ssa.Store
	uninit := false
	visited := map[*ssa.BasicBlock]bool{}
	queue := append([]*ssa.BasicBlock(nil), blk.Preds...)
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		if visited[b] {
			continue
		}
		visited[b] = true
		stopped := false
		for i := len(b.Instrs) - 1; i >= 0; i-- {
			instr := b.Instrs[i]
			if store, ok := instr.(*ssa.Store); ok {
				if _, match := stores[store]; match {
					if found != nil && found != store {
						return nil, false
					}
					found = store
					stopped = true
					break
				}
			}
			if instr == alloc {
				uninit = true
				stopped = true
				break
			}
		}
		if !stopped {
			if len(b.Preds) == 0 {
				uninit = true
			} else {
				queue = append(queue, b.Preds...)
			}
		}
		if found != nil && uninit {
			return nil, false
		}
	}
	return found, true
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
