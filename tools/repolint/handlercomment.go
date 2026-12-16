package repolint

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const (
	handlerCommentSource = "internal/AGENTS.md, tools/repolint/handlercomment.go"
	routingPackage       = "adapters/http/routing"
	httpMethods          = `(?:GET|HEAD|POST|PUT|PATCH|DELETE|OPTIONS|CONNECT|TRACE)`
)

var serverSetups = []string{"SetupAdminRoutes", "SetupEnduserRoutes"}

// handlesComment matches "handles <METHOD> <path>" and "handles <METHOD> and <METHOD> <path>".
var handlesComment = regexp.MustCompile(`\bhandles (` + httpMethods + `(?:(?:,| and|, and) ` + httpMethods + `)*) (/\S*)`)

var httpMethod = regexp.MustCompile(httpMethods)

// HandlerComment reports a comment that says a handler handles a route that is not registered.
var HandlerComment = &analysis.Analyzer{
	Name: "handlercomment",
	Doc: `reject a handler comment that names an unregistered route

handlercomment reads each comment of the form

  handles <METHOD> <path>
  handles <METHOD> and <METHOD> <path>

in the production code of internal/adapters/http/routing and of the packages that it imports,
directly or through other packages. It reports a comment whose method and path are not a route
that SetupAdminRoutes or SetupEnduserRoutes in internal/adapters/http/routing registers (the
result of routetable).

A path parameter is {name} or :name. The parameter name is not compared, and the comparison
ignores a trailing slash and trailing punctuation.

The diagnostic is at the first function of internal/adapters/http/routing that registers routes,
because the route table is known only there. The message starts with the file and the line of the
comment. Correct the comment, or register the route.

The server registers the health and readiness routes outside internal/adapters/http/routing. A
comment in a checked package must not name them with this form.`,
	Run:       runHandlerComment,
	Requires:  []*analysis.Analyzer{RouteTable},
	FactTypes: []analysis.Fact{new(handlerComments)},
}

// handlerComments is the package fact that carries handler comments to
// internal/adapters/http/routing. It holds the comments of the package and of the packages that
// the package imports, directly or through other packages: a driver such as go vet gives an
// analyzer only the package facts of the direct imports.
type handlerComments struct {
	Comments []handlerComment
}

type handlerComment struct {
	// File is the file path below the module root.
	File   string
	Line   int
	Method string
	Path   string
}

func (*handlerComments) AFact() {}

func (f *handlerComments) String() string {
	texts := make([]string, len(f.Comments))
	for i, comment := range f.Comments {
		texts[i] = fmt.Sprintf("%s:%d %s %s", comment.File, comment.Line, comment.Method, comment.Path)
	}
	return strings.Join(texts, ", ")
}

func runHandlerComment(pass *analysis.Pass) (any, error) {
	// No package imports a main package, so it has no use for the fact.
	if !strings.HasPrefix(pass.Pkg.Path(), brokerModule+"/") || pass.Pkg.Name() == "main" {
		return nil, nil
	}
	comments := readHandlerComments(pass)
	seen := map[handlerComment]bool{}
	for _, comment := range comments {
		seen[comment] = true
	}
	for _, imported := range pass.Pkg.Imports() {
		var fact handlerComments
		if !pass.ImportPackageFact(imported, &fact) {
			continue
		}
		for _, comment := range fact.Comments {
			if !seen[comment] {
				seen[comment] = true
				comments = append(comments, comment)
			}
		}
	}
	sort.Slice(comments, func(i, j int) bool {
		a, b := comments[i], comments[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Method != b.Method {
			return a.Method < b.Method
		}
		return a.Path < b.Path
	})
	if len(comments) > 0 {
		pass.ExportPackageFact(&handlerComments{Comments: comments})
	}

	if rel, ok := internalPath(pass.Pkg.Path()); !ok || rel != routingPackage {
		return nil, nil
	}
	routes, ok := pass.ResultOf[RouteTable].(*Routes)
	if !ok {
		return nil, fmt.Errorf("routetable returned %T", pass.ResultOf[RouteTable])
	}
	var setups []*RouteSetup
	for _, name := range serverSetups {
		if setup := routes.Setup(name); setup != nil {
			setups = append(setups, setup)
		}
	}
	if len(setups) == 0 {
		return nil, nil
	}
	registered := map[string]bool{}
	for _, setup := range setups {
		for _, route := range setup.Routes {
			for _, shape := range route.Shapes() {
				registered[route.Method+" "+withoutTrailingSlash(shape)] = true
			}
		}
	}
	for _, comment := range comments {
		// chi reads :name as literal text, so a registered literal segment is tried first.
		if registered[comment.Method+" "+withoutTrailingSlash(RouteShape(comment.Path))] ||
			registered[comment.Method+" "+withoutTrailingSlash(commentRouteShape(comment.Path))] {
			continue
		}
		pass.Reportf(setups[0].Pos, "%s:%d: the handler comment names %s %s, which is not a registered route; correct the comment or register the route (%s)",
			comment.File, comment.Line, comment.Method, comment.Path, handlerCommentSource)
	}
	return nil, nil
}

// commentRouteShape normalizes a handler comment path, where :name is shorthand for a parameter.
func commentRouteShape(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if strings.HasPrefix(segment, ":") {
			segments[i] = "{}"
		}
	}
	return RouteShape(strings.Join(segments, "/"))
}

func withoutTrailingSlash(shape string) string {
	if trimmed := strings.TrimSuffix(shape, "/"); trimmed != "" {
		return trimmed
	}
	return "/"
}

func readHandlerComments(pass *analysis.Pass) []handlerComment {
	dir := strings.TrimPrefix(pass.Pkg.Path(), brokerModule+"/")
	var comments []handlerComment
	for _, file := range pass.Files {
		if isTestFile(pass, file) {
			continue
		}
		for _, group := range file.Comments {
			for _, comment := range group.List {
				comments = append(comments, parseHandlerComment(pass, dir, comment)...)
			}
		}
	}
	return comments
}

func parseHandlerComment(pass *analysis.Pass, dir string, comment *ast.Comment) []handlerComment {
	var comments []handlerComment
	position := pass.Fset.Position(comment.Pos())
	file := dir + "/" + filepath.Base(position.Filename)
	for _, match := range handlesComment.FindAllStringSubmatchIndex(comment.Text, -1) {
		line := position.Line + strings.Count(comment.Text[:match[0]], "\n")
		path := strings.TrimRight(comment.Text[match[4]:match[5]], ".,;:)")
		for _, method := range httpMethod.FindAllString(comment.Text[match[2]:match[3]], -1) {
			comments = append(comments, handlerComment{File: file, Line: line, Method: method, Path: path})
		}
	}
	return comments
}
