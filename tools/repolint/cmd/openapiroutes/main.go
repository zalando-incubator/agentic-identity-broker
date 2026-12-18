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
// /api/x/{x-id} are the same path. A trailing slash is compared, because chi serves /api/x and
// /api/x/ as different routes. The "/" route of a Route subrouter matches both forms, because chi
// serves it at both.
//
// Exit codes: 0 when the routes and the documents agree, 1 when they differ, 2 on a usage or load
// error.
package main

import (
	"errors"
	"flag"
	"fmt"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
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
	documents, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer documents.Close()

	var findings []string
	for _, contract := range contracts {
		operations, err := readOperations(documents, contract.document)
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

type yamlPair struct {
	key   *yaml.Node
	value *yaml.Node
}

func resolveAlias(node *yaml.Node) *yaml.Node {
	seen := map[*yaml.Node]bool{}
	for node != nil && node.Kind == yaml.AliasNode {
		if seen[node] {
			return nil
		}
		seen[node] = true
		node = node.Alias
	}
	return node
}

// resolveKey returns the node that an alias key names, at the line of the alias. Any other key is
// returned as it is.
func resolveKey(key *yaml.Node) *yaml.Node {
	if key.Kind != yaml.AliasNode {
		return key
	}
	resolved := resolveAlias(key)
	if resolved == nil {
		return key
	}
	at := *resolved
	at.Line, at.Column = key.Line, key.Column
	return &at
}

func mappingPairs(file string, node *yaml.Node) ([]yamlPair, error) {
	return mappingPairsVisiting(file, node, map[*yaml.Node]bool{})
}

func mappingPairsVisiting(file string, node *yaml.Node, visiting map[*yaml.Node]bool) ([]yamlPair, error) {
	node = resolveAlias(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: expected a YAML mapping", file)
	}
	if visiting[node] {
		return nil, fmt.Errorf("%s:%d: cyclic YAML merge", file, node.Line)
	}
	visiting[node] = true
	defer delete(visiting, node)

	explicit := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := resolveKey(node.Content[i])
		if key.Tag != "!!merge" {
			explicit[key.Value] = true
		}
	}

	var pairs []yamlPair
	emitted := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := resolveKey(node.Content[i]), resolveAlias(node.Content[i+1])
		if key.Tag != "!!merge" {
			pairs = append(pairs, yamlPair{key: key, value: val})
			emitted[key.Value] = true
			continue
		}
		var targets []*yaml.Node
		switch {
		case val != nil && val.Kind == yaml.MappingNode:
			targets = []*yaml.Node{val}
		case val != nil && val.Kind == yaml.SequenceNode:
			for _, elem := range val.Content {
				target := resolveAlias(elem)
				if target == nil || target.Kind != yaml.MappingNode {
					return nil, fmt.Errorf("%s:%d: YAML merge value is not a mapping", file, key.Line)
				}
				targets = append(targets, target)
			}
		default:
			return nil, fmt.Errorf("%s:%d: YAML merge value is not a mapping", file, key.Line)
		}
		for _, target := range targets {
			merged, err := mappingPairsVisiting(file, target, visiting)
			if err != nil {
				return nil, err
			}
			for _, mp := range merged {
				if !explicit[mp.key.Value] && !emitted[mp.key.Value] {
					emitted[mp.key.Value] = true
					pairs = append(pairs, mp)
				}
			}
		}
	}
	return pairs, nil
}

// readOperations returns the operations of the OpenAPI document in that file, in document order.
func readOperations(documents *os.Root, file string) ([]operation, error) {
	data, err := documents.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return nil, fmt.Errorf("%s: document is not a mapping", file)
	}
	doc := resolveAlias(root.Content[0])
	if doc == nil || doc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: document is not a mapping", file)
	}
	docPairs, err := mappingPairs(file, doc)
	if err != nil {
		return nil, err
	}
	var pathsNode *yaml.Node
	for _, pair := range docPairs {
		if pair.key.Value == "paths" {
			pathsNode = resolveAlias(pair.value)
			break
		}
	}
	if pathsNode == nil || pathsNode.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: paths is not a mapping", file)
	}
	pathPairs, err := mappingPairs(file, pathsNode)
	if err != nil {
		return nil, err
	}
	var operations []operation
	for _, pair := range pathPairs {
		path, item := pair.key, pair.value
		if strings.HasPrefix(path.Value, "x-") {
			continue
		}
		ops, err := readPathItemOperations(file, doc, path.Value, path.Line, item, map[string]bool{}, 0)
		if err != nil {
			return nil, err
		}
		operations = append(operations, ops...)
	}
	if len(operations) == 0 {
		return nil, errors.New(file + ": the document has no operations")
	}
	return operations, nil
}

func readPathItemOperations(file string, doc *yaml.Node, path string, pathLine int, item *yaml.Node, visiting map[string]bool, refLine int) ([]operation, error) {
	item = resolveAlias(item)
	if item == nil || item.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s:%d: the path item of %s is not a mapping", file, pathLine, path)
	}
	pairs, err := mappingPairs(file, item)
	if err != nil {
		return nil, err
	}
	var operations []operation
	methods := map[string]bool{}
	add := func(op operation, at int) error {
		if methods[op.method] {
			return fmt.Errorf("%s:%d: the path item of %s has %s both next to its $ref and in the referenced path item, which OpenAPI leaves undefined", file, at, path, strings.ToLower(op.method))
		}
		methods[op.method] = true
		operations = append(operations, op)
		return nil
	}
	for _, pair := range pairs {
		if pair.key.Value != "$ref" {
			continue
		}
		val := resolveAlias(pair.value)
		if val == nil || val.Kind != yaml.ScalarNode || val.Tag != "!!str" {
			return nil, fmt.Errorf("%s:%d: the path item $ref of %s is not a string", file, pair.key.Line, path)
		}
		target, pointer, err := resolveLocalRef(file, doc, val.Value, path, pair.key.Line, visiting)
		if err != nil {
			return nil, err
		}
		line := refLine
		if line == 0 {
			line = pair.key.Line
		}
		visiting[pointer] = true
		referenced, err := readPathItemOperations(file, doc, path, pair.key.Line, target, visiting, line)
		delete(visiting, pointer)
		if err != nil {
			return nil, err
		}
		for _, op := range referenced {
			if err := add(op, pair.key.Line); err != nil {
				return nil, err
			}
		}
	}
	for _, pair := range pairs {
		switch pair.key.Value {
		case "get", "put", "post", "delete", "options", "head", "patch", "trace":
			line := pair.key.Line
			if refLine != 0 {
				line = refLine
			}
			if err := add(operation{method: strings.ToUpper(pair.key.Value), path: path, line: line}, pair.key.Line); err != nil {
				return nil, err
			}
		}
	}
	return operations, nil
}

// resolveLocalRef returns the node that ref, a reference within the document, names, and the JSON
// Pointer of ref. The fragment is percent-decoded before the pointer is split (RFC 6901, section 6).
func resolveLocalRef(file string, doc *yaml.Node, ref, path string, line int, visiting map[string]bool) (*yaml.Node, string, error) {
	fragment, local := strings.CutPrefix(ref, "#")
	if !local {
		return nil, "", fmt.Errorf("%s:%d: the path item of %s references %q, which openapiroutes cannot resolve", file, line, path, ref)
	}
	pointer, err := url.PathUnescape(fragment)
	if err != nil {
		return nil, "", fmt.Errorf("%s:%d: the path item of %s has an invalid reference %q: %w", file, line, path, ref, err)
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, "", fmt.Errorf("%s:%d: the path item of %s references %q, which openapiroutes cannot resolve", file, line, path, ref)
	}
	if visiting[pointer] {
		return nil, "", fmt.Errorf("%s:%d: the path item of %s has a cyclic reference %q", file, line, path, ref)
	}
	cur := doc
	for _, raw := range strings.Split(strings.TrimPrefix(pointer, "/"), "/") {
		token := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		cur = resolveAlias(cur)
		if cur == nil {
			return nil, "", fmt.Errorf("%s:%d: the path item of %s references %q, which does not resolve", file, line, path, ref)
		}
		switch cur.Kind {
		case yaml.MappingNode:
			pairs, err := mappingPairs(file, cur)
			if err != nil {
				return nil, "", err
			}
			var next *yaml.Node
			for _, pair := range pairs {
				if pair.key.Value == token {
					next = pair.value
					break
				}
			}
			if next == nil {
				return nil, "", fmt.Errorf("%s:%d: the path item of %s references %q, which does not resolve", file, line, path, ref)
			}
			cur = next
		case yaml.SequenceNode:
			idx, err := strconv.Atoi(token)
			if err != nil || idx < 0 || idx >= len(cur.Content) {
				return nil, "", fmt.Errorf("%s:%d: the path item of %s references %q, which does not resolve", file, line, path, ref)
			}
			cur = cur.Content[idx]
		default:
			return nil, "", fmt.Errorf("%s:%d: the path item of %s references %q, which does not resolve", file, line, path, ref)
		}
	}
	return resolveAlias(cur), pointer, nil
}

// compare returns one line for each difference between the operations of a document and the
// routes of its server that no exception permits, and one line for each exception of the document
// that permits no difference or duplicates another exception.
func compare(document string, operations []operation, setup *repolint.RouteSetup, position func(token.Pos) string, exceptions []exception) []string {
	key := func(method, path string) string { return method + " " + repolint.RouteShape(path) }
	var duplicates []string
	permitted := map[difference]map[string]*exception{operationWithoutRoute: {}, routeWithoutOperation: {}}
	for i := range exceptions {
		if exception := &exceptions[i]; exception.document == document {
			exceptionKey := key(exception.method, exception.path)
			if permitted[exception.difference][exceptionKey] != nil {
				duplicates = append(duplicates, fmt.Sprintf("%s: duplicate exception for %s %s (%s); remove the duplicate from the exception list (%s)",
					document, exception.method, exception.path, exception.reason, source))
				continue
			}
			permitted[exception.difference][exceptionKey] = exception
		}
	}
	used := map[*exception]bool{}
	documented := map[string]bool{}
	for _, operation := range operations {
		documented[key(operation.method, operation.path)] = true
	}
	registered := map[string]bool{}
	for _, route := range setup.Routes {
		for _, shape := range route.Shapes() {
			registered[route.Method+" "+shape] = true
		}
	}

	var findings []string
	for _, unextracted := range setup.Unextracted {
		findings = append(findings, fmt.Sprintf("%s: the route table of %s is incomplete: %s (%s)",
			position(unextracted.Pos), setup.Name, unextracted.Reason, source))
	}
	for _, route := range setup.Routes {
		routeKey := key(route.Method, route.Path)
		if slices.ContainsFunc(route.Shapes(), func(shape string) bool { return documented[route.Method+" "+shape] }) {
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
	findings = append(findings, unused...)
	return append(findings, duplicates...)
}
