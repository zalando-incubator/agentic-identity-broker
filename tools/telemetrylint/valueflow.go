package telemetrylint

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// valueFlow holds the values that the variables of one file get, for the rules that follow a
// variable to its value.
type valueFlow struct {
	c    *checker
	file *ast.File
	// initializers holds the first value of each variable.
	initializers map[types.Object]binding
	// appendArgs holds, for each append to a []any that directly follows the declaration of its
	// destination, the elements of the slice up to that append.
	appendArgs map[*ast.CallExpr][]ast.Expr
	// assignments holds the values of the []any and []slog.Attr variables, in source order.
	assignments []sliceAssignment
	// funcs holds the functions and the closures.
	funcs []ast.Node
	// repeats holds the nodes in which source order is not execution order: a loop, a closure, and
	// a function with a goto.
	repeats []ast.Node
	// derived holds the results of principalString for each value.
	derived map[ast.Expr]bool
}

// binding is the first value assigned to a variable, and the end of the first reassignment.
type binding struct {
	value        ast.Expr
	reassignedAt token.Pos
}

// sliceAssignment is one assignment of a value to a slice variable.
type sliceAssignment struct {
	obj   types.Object
	value ast.Expr
	// list is the statement list that holds an assignment of a new literal as a statement, and end
	// is the end of that statement. After end, the variable does not hold an earlier value in list.
	list ast.Node
	end  token.Pos
}

func (c *checker) valueFlow(file *ast.File) *valueFlow {
	f := &valueFlow{
		c:            c,
		file:         file,
		initializers: make(map[types.Object]binding),
		appendArgs:   make(map[*ast.CallExpr][]ast.Expr),
		derived:      make(map[ast.Expr]bool),
	}
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncDecl:
			f.funcs = append(f.funcs, n)
		case *ast.FuncLit:
			f.funcs = append(f.funcs, n)
			f.repeats = append(f.repeats, n)
		case *ast.ForStmt, *ast.RangeStmt:
			f.repeats = append(f.repeats, n)
		case *ast.BranchStmt:
			// A goto can repeat a statement or jump over one.
			if n.Tok == token.GOTO {
				f.repeats = append(f.repeats, f.enclosingFunc(n.Pos()))
			}
		case *ast.BlockStmt:
			c.collectAppendArgs(n, f.appendArgs)
		case *ast.AssignStmt:
			for i, name := range n.Lhs {
				var value ast.Expr
				if len(n.Lhs) == len(n.Rhs) {
					value = n.Rhs[i]
				}
				f.assign(name, value, n, stack[len(stack)-1])
			}
		case *ast.ValueSpec:
			if len(n.Names) == len(n.Values) {
				for i, name := range n.Names {
					f.assign(name, n.Values[i], n, nil)
				}
			}
		}
		return true
	})
	return f
}

// assign records that node assigns value to the variable name. The value is nil when it is not
// known.
func (f *valueFlow) assign(name, value ast.Expr, node, parent ast.Node) {
	ident, ok := ast.Unparen(name).(*ast.Ident)
	if !ok {
		return
	}
	obj := f.c.info.ObjectOf(ident)
	if obj == nil {
		return
	}
	known, assigned := f.initializers[obj]
	if !assigned {
		f.initializers[obj] = binding{value: value}
	} else if !known.reassignedAt.IsValid() {
		// A reassignment ends the known binding after its RHS has been evaluated.
		known.reassignedAt = node.End()
		f.initializers[obj] = known
	}
	if value == nil || !isAnySlice(obj.Type()) && !isAttrSlice(obj.Type()) {
		return
	}
	a := sliceAssignment{obj: obj, value: value}
	if _, literal := ast.Unparen(value).(*ast.CompositeLit); literal {
		switch list := parent.(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
			a.list, a.end = list, node.End()
		}
	}
	f.assignments = append(f.assignments, a)
}

// enclosingFunc returns the innermost function or closure at pos, or nil at package level.
func (f *valueFlow) enclosingFunc(pos token.Pos) ast.Node {
	for _, fn := range slices.Backward(f.funcs) {
		if fn.Pos() <= pos && pos < fn.End() {
			return fn
		}
	}
	return nil
}

// ordered reports whether source order is execution order at pos.
func (f *valueFlow) ordered(pos token.Pos) bool {
	return f.enclosingFunc(pos) != nil && !slices.ContainsFunc(f.repeats, func(node ast.Node) bool {
		return node.Pos() <= pos && pos < node.End()
	})
}

// valueOf returns the known value of the variable name at its position, or nil when it is not
// known.
func (f *valueFlow) valueOf(name *ast.Ident) ast.Expr {
	obj := f.c.info.ObjectOf(name)
	known := f.initializers[obj]
	if known.value == nil || known.value.End() > name.Pos() {
		return nil
	}
	if !known.reassignedAt.IsValid() {
		return known.value
	}
	// Source order does not establish when a closure reads a captured variable.
	fn := f.enclosingFunc(name.Pos())
	if name.Pos() >= known.reassignedAt || fn == nil || obj.Pos() < fn.Pos() {
		return nil
	}
	return known.value
}

// resolve follows a variable to its known value, also through other variables. Each value is
// before its use, so the search ends.
func (f *valueFlow) resolve(expr ast.Expr) ast.Expr {
	for {
		expr = ast.Unparen(expr)
		name, ok := expr.(*ast.Ident)
		if !ok {
			return expr
		}
		value := f.valueOf(name)
		if value == nil {
			return expr
		}
		expr = value
	}
}

// principalString reports whether the known value of a variable is a string that derives from a
// principal. Many variables can share one value, so each value is read one time.
func (f *valueFlow) principalString(name *ast.Ident) bool {
	value := f.resolve(name)
	if value == name {
		return false
	}
	result, known := f.derived[value]
	if !known {
		result = f.c.rendersPrincipal(value, f)
		f.derived[value] = result
	}
	return result
}

// spreadUses holds the uses of one slice variable as a spread argument, or as the input of one.
type spreadUses struct {
	// late is true for a use where source order is not execution order, and for a package-level
	// variable: the use can run after each assignment of the file.
	late bool
	at   []token.Pos
}

// sources returns the slice literals and the append calls whose elements the spread arguments can
// hold. It follows each argument to the variable, and each assignment to such a variable to its
// value. It does not follow a function result, a field, or a parameter. Where source order is
// execution order, it ignores an assignment after the last use of the variable, and an assignment
// that a new literal replaces before the use.
func (f *valueFlow) sources(spreads ...ast.Expr) map[ast.Expr]bool {
	exprs := make(map[ast.Expr]bool)
	vars := make(map[types.Object]*spreadUses)
	changed := false
	var add func(expr ast.Expr)
	add = func(expr ast.Expr) {
		switch expr := ast.Unparen(expr).(type) {
		case *ast.Ident:
			obj := f.c.info.ObjectOf(expr)
			if obj == nil {
				return
			}
			uses := vars[obj]
			if uses == nil {
				uses = &spreadUses{}
				vars[obj] = uses
			}
			switch {
			case uses.late || slices.Contains(uses.at, expr.Pos()):
			case obj.Parent() == f.c.pass.Pkg.Scope() || !f.ordered(expr.Pos()):
				uses.late, changed = true, true
			default:
				uses.at, changed = append(uses.at, expr.Pos()), true
			}
		case *ast.SliceExpr:
			add(expr.X)
		case *ast.CompositeLit:
			exprs[expr] = true
		case *ast.CallExpr:
			if !f.c.isAppend(expr) {
				return
			}
			exprs[expr] = true
			add(expr.Args[0])
			if expr.Ellipsis.IsValid() {
				add(expr.Args[len(expr.Args)-1])
			}
		}
	}
	// replaced reports whether a new literal replaces the value of a before the use.
	replaced := func(a sliceAssignment, use token.Pos) bool {
		return slices.ContainsFunc(f.assignments, func(next sliceAssignment) bool {
			return next.obj == a.obj && next.list != nil && a.value.Pos() < next.value.Pos() &&
				next.end <= use && use < next.list.End() && f.ordered(next.value.Pos())
		})
	}
	reaches := func(a sliceAssignment) bool {
		uses := vars[a.obj]
		if uses == nil {
			return false
		}
		if uses.late || !f.ordered(a.value.Pos()) {
			return true
		}
		return slices.ContainsFunc(uses.at, func(use token.Pos) bool {
			return a.value.Pos() < use && !replaced(a, use)
		})
	}
	for _, spread := range spreads {
		add(spread)
	}
	// A value comes before its use, so the reverse order follows a slice built from a different
	// one. A closure can use a value that is assigned after it, so repeat until nothing changes.
	for changed {
		changed = false
		for _, a := range slices.Backward(f.assignments) {
			if reaches(a) {
				add(a.value)
			}
		}
	}
	return exprs
}

// collectAppendArgs tracks consecutive assignments to a fresh []any in block, not aliases or
// control flow.
func (c *checker) collectAppendArgs(block *ast.BlockStmt, appendArgs map[*ast.CallExpr][]ast.Expr) {
	var name types.Object
	var args []ast.Expr
	for _, stmt := range block.List {
		lhs, rhs := sliceBinding(stmt)
		if lhs == nil || !isAnySlice(c.info.TypeOf(lhs)) {
			name = nil
			continue
		}
		obj := c.info.ObjectOf(lhs)
		switch rhs := ast.Unparen(rhs).(type) {
		case nil:
			name, args = obj, nil
			continue
		case *ast.CompositeLit:
			if isAnySlice(c.info.TypeOf(rhs)) {
				name, args = obj, rhs.Elts
				continue
			}
		case *ast.CallExpr:
			if name != nil && obj == name && c.isAppendToAnySlice(rhs) && !rhs.Ellipsis.IsValid() {
				if dst, ok := rhs.Args[0].(*ast.Ident); ok && c.info.ObjectOf(dst) == name {
					args = append(args, rhs.Args[1:]...)
					appendArgs[rhs] = args
					continue
				}
			}
		}
		name = nil
	}
}

// sliceBinding returns the variable and the value of a statement that assigns or declares one
// variable. The value is nil for a declaration without one.
func sliceBinding(stmt ast.Stmt) (*ast.Ident, ast.Expr) {
	switch stmt := stmt.(type) {
	case *ast.AssignStmt:
		if len(stmt.Lhs) == 1 && len(stmt.Rhs) == 1 {
			name, _ := stmt.Lhs[0].(*ast.Ident)
			return name, stmt.Rhs[0]
		}
	case *ast.DeclStmt:
		decl, ok := stmt.Decl.(*ast.GenDecl)
		if !ok || decl.Tok != token.VAR || len(decl.Specs) != 1 {
			break
		}
		spec, ok := decl.Specs[0].(*ast.ValueSpec)
		if !ok || len(spec.Names) != 1 {
			break
		}
		if len(spec.Values) == 1 {
			return spec.Names[0], spec.Values[0]
		}
		return spec.Names[0], nil
	}
	return nil, nil
}
