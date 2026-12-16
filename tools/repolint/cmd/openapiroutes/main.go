// Command openapiroutes compares the routes that the broker registers with the operations of its
// OpenAPI documents: constitution Principle IV requires each API in api/{enduser,admin}/openapi.yaml.
// It compares the method and the path only. From the repository root:
//
//	(cd tools/repolint && go run ./cmd/openapiroutes -root ../..)
//
// It runs the routetable analyzer of repolint on internal/adapters/http/routing through
// golang.org/x/tools/go/analysis/checker, without the start of the broker. Each server has one
// function that registers its routes and one document. The command reports:
//
//   - a route that is not an operation of the document
//   - an operation of the document that has no route
//   - a registration that routetable cannot extract, because the route table is then incomplete
//   - an entry of the exception list that permits no difference
//
// Parameter names and parameter matchers are not compared: /api/x/{id}, /api/x/{resource:.*}, and
// /api/x/{x-id} are the same path.
//
// Exit codes: 0 when the routes and the documents agree, 1 when they differ, 2 on a usage or load
// error.
package main

import (
	"errors"
	"flag"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/packages"

	"github.com/agentic-identity-broker/agentic-identity-broker/tools/repolint"
)

const (
	routingDir = "internal/adapters/http/routing"
	source     = "constitution Principle IV, tools/repolint/cmd/openapiroutes"
)

// contract pairs the function that registers the routes of one server with the OpenAPI document
// of that server.
type contract struct {
	// setup is a function in internal/adapters/http/routing.
	setup string
	// document is a path below the repository root.
	document string
}

var contracts = []contract{
	{setup: "SetupAdminRoutes", document: "api/admin/openapi.yaml"},
	{setup: "SetupEnduserRoutes", document: "api/enduser/openapi.yaml"},
}

type difference int

const (
	// operationWithoutRoute is an operation that internal/adapters/http/routing does not register.
	operationWithoutRoute difference = iota
	// routeWithoutOperation is a route that the document does not have.
	routeWithoutOperation
)

// exception permits one difference between a document and the routes of its server.
type exception struct {
	document   string
	method     string
	path       string
	difference difference
	reason     string
}

// exceptions holds only the probe routes and the SPA routes. Do not add an API operation.
var exceptions = []exception{
	{"api/admin/openapi.yaml", "GET", "/health", operationWithoutRoute, "the server registers the health route (internal/adapters/http/server.go)"},
	{"api/enduser/openapi.yaml", "GET", "/health", operationWithoutRoute, "the server registers the health route (internal/adapters/http/server.go)"},
	{"api/enduser/openapi.yaml", "GET", "/ready", operationWithoutRoute, "the server registers the readiness route (internal/adapters/http/server.go)"},
	{"api/enduser/openapi.yaml", "GET", "/*", routeWithoutOperation, "the SPA handler serves the static views, which are not an API"},
	{"api/enduser/openapi.yaml", "HEAD", "/*", routeWithoutOperation, "the SPA handler serves the static views, which are not an API"},
}

// operation is one method of one path of an OpenAPI document.
type operation struct {
	method string
	path   string
	line   int
}

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	findings, err := check(*root, contracts, exceptions)
	if err != nil {
		fmt.Fprintln(os.Stderr, "openapiroutes:", err)
		os.Exit(2)
	}
	for _, finding := range findings {
		fmt.Println(finding)
	}
	if len(findings) > 0 {
		fmt.Fprintln(os.Stderr, "openapiroutes: the routes and the OpenAPI documents differ.")
		os.Exit(1)
	}
}

// check returns one line for each difference between the routes below root and the documents.
func check(root string, contracts []contract, exceptions []exception) ([]string, error) {
	routes, position, err := loadRoutes(root)
	if err != nil {
		return nil, err
	}
	var findings []string
	for _, contract := range contracts {
		operations, err := readOperations(filepath.Join(root, contract.document))
		if err != nil {
			return nil, err
		}
		setup := routes.Setup(contract.setup)
		if setup == nil {
			return nil, fmt.Errorf("%s has no function %s that receives a chi router", routingDir, contract.setup)
		}
		findings = append(findings, compare(contract.document, operations, setup, position, exceptions)...)
	}
	return findings, nil
}

// loadRoutes returns the route table of internal/adapters/http/routing below root, and a function
// that formats a position of that package as a path below root.
func loadRoutes(root string) (*repolint.Routes, func(token.Pos) string, error) {
	fset := token.NewFileSet()
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
			packages.NeedTypes | packages.NeedTypesSizes | packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedModule,
		Dir:  root,
		Fset: fset,
	}, "./"+routingDir)
	if err != nil {
		return nil, nil, fmt.Errorf("load %s: %w", routingDir, err)
	}
	if len(pkgs) != 1 {
		return nil, nil, fmt.Errorf("load %s: found %d packages, want 1", routingDir, len(pkgs))
	}
	if len(pkgs[0].Errors) > 0 {
		return nil, nil, fmt.Errorf("load %s: %w", routingDir, pkgs[0].Errors[0])
	}
	graph, err := checker.Analyze([]*analysis.Analyzer{repolint.RouteTable}, pkgs, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("analyze %s: %w", routingDir, err)
	}
	if len(graph.Roots) != 1 {
		return nil, nil, fmt.Errorf("analyze %s: got %d results, want 1", routingDir, len(graph.Roots))
	}
	action := graph.Roots[0]
	if action.Err != nil {
		return nil, nil, fmt.Errorf("analyze %s: %w", routingDir, action.Err)
	}
	routes, ok := action.Result.(*repolint.Routes)
	if !ok {
		return nil, nil, fmt.Errorf("analyze %s: routetable returned %T", routingDir, action.Result)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, err
	}
	position := func(pos token.Pos) string {
		at := fset.Position(pos)
		if rel, err := filepath.Rel(absRoot, at.Filename); err == nil {
			at.Filename = filepath.ToSlash(rel)
		}
		return at.String()
	}
	return routes, position, nil
}

// readOperations returns the operations of the OpenAPI document in that file, in document order.
func readOperations(file string) ([]operation, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var document struct {
		Paths yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if document.Paths.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: paths is not a mapping", file)
	}
	var operations []operation
	paths := document.Paths.Content
	for i := 0; i+1 < len(paths); i += 2 {
		path, item := paths[i], paths[i+1]
		if strings.HasPrefix(path.Value, "x-") {
			continue
		}
		if item.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s:%d: the path item of %s is not a mapping", file, path.Line, path.Value)
		}
		for j := 0; j+1 < len(item.Content); j += 2 {
			key := item.Content[j]
			switch key.Value {
			case "get", "put", "post", "delete", "options", "head", "patch", "trace":
				operations = append(operations, operation{method: strings.ToUpper(key.Value), path: path.Value, line: key.Line})
			case "$ref":
				return nil, fmt.Errorf("%s:%d: the path item of %s is a reference, which openapiroutes does not read", file, key.Line, path.Value)
			}
		}
	}
	if len(operations) == 0 {
		return nil, errors.New(file + ": the document has no operations")
	}
	return operations, nil
}

// compare returns one line for each difference between the operations of a document and the
// routes of its server that no exception permits, and one line for each exception of the document
// that permits no difference.
func compare(document string, operations []operation, setup *repolint.RouteSetup, position func(token.Pos) string, exceptions []exception) []string {
	key := func(method, path string) string { return method + " " + repolint.RouteShape(path) }
	permitted := map[difference]map[string]*exception{operationWithoutRoute: {}, routeWithoutOperation: {}}
	for i := range exceptions {
		if exception := &exceptions[i]; exception.document == document {
			permitted[exception.difference][key(exception.method, exception.path)] = exception
		}
	}
	used := map[*exception]bool{}
	documented := map[string]bool{}
	for _, operation := range operations {
		documented[key(operation.method, operation.path)] = true
	}
	registered := map[string]bool{}
	for _, route := range setup.Routes {
		registered[key(route.Method, route.Path)] = true
	}

	var findings []string
	for _, unextracted := range setup.Unextracted {
		findings = append(findings, fmt.Sprintf("%s: the route table of %s is incomplete: %s (%s)",
			position(unextracted.Pos), setup.Name, unextracted.Reason, source))
	}
	for _, route := range setup.Routes {
		routeKey := key(route.Method, route.Path)
		if documented[routeKey] {
			continue
		}
		if exception := permitted[routeWithoutOperation][routeKey]; exception != nil {
			used[exception] = true
			continue
		}
		findings = append(findings, fmt.Sprintf("%s: the route %s %s is not an operation of %s; define the operation in the document before the route (%s)",
			position(route.Pos), route.Method, route.Path, document, source))
	}
	for _, operation := range operations {
		operationKey := key(operation.method, operation.path)
		if registered[operationKey] {
			continue
		}
		if exception := permitted[operationWithoutRoute][operationKey]; exception != nil {
			used[exception] = true
			continue
		}
		findings = append(findings, fmt.Sprintf("%s:%d: the operation %s %s has no route in %s of %s; register the route or remove the operation (%s)",
			document, operation.line, operation.method, operation.path, setup.Name, routingDir, source))
	}
	var unused []string
	for _, byKey := range permitted {
		for _, exception := range byKey {
			if !used[exception] {
				unused = append(unused, fmt.Sprintf("%s: the exception for %s %s permits no difference (%s); remove it from the exception list (%s)",
					document, exception.method, exception.path, exception.reason, source))
			}
		}
	}
	sort.Strings(unused)
	return append(findings, unused...)
}
