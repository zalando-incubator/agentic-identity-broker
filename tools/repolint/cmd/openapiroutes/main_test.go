package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/txtar"
)

const (
	routingFile  = "internal/adapters/http/routing/routing.go"
	adminFile    = "api/admin/openapi.yaml"
	enduserFile  = "api/enduser/openapi.yaml"
	sourceSuffix = " (constitution Principle IV, tools/repolint/cmd/openapiroutes)"
)

// brokerFixture writes the module of testdata/broker.txtar to a new directory, after it applies
// the edits: each one replaces text in a file of the module.
func brokerFixture(t *testing.T, edits ...edit) string {
	t.Helper()

	archive, err := txtar.ParseFile(filepath.Join("testdata", "broker.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, file := range archive.Files {
		files[file.Name] = string(file.Data)
	}
	stub, err := os.ReadFile(filepath.Join("..", "..", "testdata", "routes", "src", "github.com", "go-chi", "chi", "v5", "chi.go"))
	if err != nil {
		t.Fatal(err)
	}
	files["chi/chi.go"] = string(stub)
	for _, edit := range edits {
		if !strings.Contains(files[edit.file], edit.old) {
			t.Fatalf("%s does not contain %q", edit.file, edit.old)
		}
		files[edit.file] = strings.Replace(files[edit.file], edit.old, edit.new, 1)
	}

	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture module needs no download and must not join a workspace.
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	return root
}

type edit struct {
	file, old, new string
}

func TestReadOperations(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "api", "admin"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, adminFile), []byte("paths:\n  /api/agents:\n    get: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	documents, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer documents.Close()

	t.Run("document relative to repository root", func(t *testing.T) {
		got, err := readOperations(documents, adminFile)
		if err != nil {
			t.Fatal(err)
		}
		want := []operation{{method: "GET", path: "/api/agents", line: 3}}
		if !slices.Equal(got, want) {
			t.Fatalf("readOperations() = %v, want %v", got, want)
		}
	})
	t.Run("missing document", func(t *testing.T) {
		_, err := readOperations(documents, enduserFile)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("readOperations() error = %v, want os.ErrNotExist", err)
		}
	})
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name  string
		edits []edit
		want  []string
	}{
		{
			name: "routes and documents agree",
		},
		{
			name: "route without operation",
			edits: []edit{{routingFile, `			r.Get("/", h.Agents)
			r.With(middleware).Post("/", h.Agents)`, `			r.Get("/", h.Agents)
			r.With(middleware).Post("/", h.Agents)
			r.With(middleware).Patch("/{id}", h.Agents)`}},
			want: []string{
				routingFile + ":23:4: the route PATCH /api/agents/{id} is not an operation of api/admin/openapi.yaml; define the operation in the document before the route" + sourceSuffix,
			},
		},
		{
			name:  "route in a condition without operation",
			edits: []edit{{adminFile, "  /api/keys/{kid}/current:\n    put:\n", "  /api/keys/{kid}:\n    put:\n"}},
			want: []string{
				routingFile + ":31:5: the route PUT /api/keys/{kid}/current is not an operation of api/admin/openapi.yaml; define the operation in the document before the route" + sourceSuffix,
				adminFile + ":41: the operation PUT /api/keys/{kid} has no route in SetupAdminRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name:  "operation without route",
			edits: []edit{{enduserFile, "  /api/me:\n", "  /api/me:\n    post:\n      responses:\n        \"204\":\n          description: No Content\n"}},
			want: []string{
				enduserFile + ":17: the operation POST /api/me has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name:  "route of the other server",
			edits: []edit{{adminFile, "  /api/agents:\n", "  /api/me:\n    get:\n      responses:\n        \"200\":\n          description: OK\n  /api/agents:\n"}},
			want: []string{
				adminFile + ":12: the operation GET /api/me has no route in SetupAdminRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name:  "extension under paths",
			edits: []edit{{adminFile, "paths:\n", "paths:\n  x-owner: platform\n  x-routes:\n    get:\n      responses: {}\n"}},
		},
		{
			name: "yaml alias path item",
			edits: []edit{{
				enduserFile,
				"paths:\n  /health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
				"paths:\n  x-health: &health_item\n    get:\n      responses:\n        \"200\":\n          description: OK\n  /health: *health_item\n",
			}},
		},
		{
			name: "yaml merge under paths and path item",
			edits: []edit{{
				enduserFile,
				"paths:\n  /health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
				"x-merged-paths: &merged_paths\n  /api/unrouted:\n    get:\n      responses:\n        \"200\":\n          description: OK\n" +
					"x-merged-ops: &merged_ops\n  post:\n    responses:\n      \"204\":\n        description: No Content\n" +
					"paths:\n  <<: *merged_paths\n  /health:\n    <<: *merged_ops\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
			}},
			want: []string{
				enduserFile + ":7: the operation GET /api/unrouted has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
				enduserFile + ":12: the operation POST /health has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name: "local path item ref resolved",
			edits: []edit{{
				enduserFile,
				"paths:\n  /health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
				"x-path-items:\n  health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n" +
					"  unrouted:\n    post:\n      responses:\n        \"204\":\n          description: No Content\n" +
					"paths:\n  /health:\n    $ref: \"#/x-path-items/health\"\n  /api/ref-missing:\n    $ref: \"#/x-path-items/unrouted\"\n",
			}},
			want: []string{
				enduserFile + ":20: the operation POST /api/ref-missing has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name: "literal colon segment does not match template parameter",
			edits: []edit{
				{routingFile, `authenticated.Get("/me", h.Agents)`, `authenticated.Get("/me", h.Agents)
			authenticated.Get("/:health", h.Agents)`},
				{enduserFile, "  /api/me:\n", "  /api/{health}:\n    get:\n      responses:\n        \"200\":\n          description: OK\n  /api/me:\n"},
			},
			want: []string{
				routingFile + ":41:4: the route GET /api/:health is not an operation of api/enduser/openapi.yaml; define the operation in the document before the route" + sourceSuffix,
				enduserFile + ":17: the operation GET /api/{health} has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name: "yaml alias as an operation key",
			edits: []edit{
				{enduserFile, "paths:\n", "x-method: &verb post\npaths:\n"},
				{enduserFile, "  /api/me:\n", "  /api/me:\n    *verb :\n      responses:\n        \"204\":\n          description: No Content\n"},
			},
			want: []string{
				enduserFile + ":18: the operation POST /api/me has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name: "operations next to a path item reference",
			edits: []edit{{
				enduserFile,
				"paths:\n  /health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
				"x-path-items:\n  health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n" +
					"paths:\n  /health:\n    $ref: \"#/x-path-items/health\"\n    post:\n      responses:\n        \"204\":\n          description: No Content\n",
			}},
			want: []string{
				enduserFile + ":14: the operation POST /health has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name: "percent-encoded reference fragment",
			edits: []edit{{
				enduserFile,
				"paths:\n  /health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
				"x-path-items:\n  health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n" +
					"paths:\n  /health:\n    $ref: \"#/x-path-items%2Fhealth\"\n",
			}},
		},
		{
			name:  "trailing slash on a literal leaf",
			edits: []edit{{enduserFile, "  /api/me:\n", "  /api/me/:\n"}},
			want: []string{
				routingFile + ":40:4: the route GET /api/me is not an operation of api/enduser/openapi.yaml; define the operation in the document before the route" + sourceSuffix,
				enduserFile + ":17: the operation GET /api/me/ has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name:  "subrouter root with a trailing slash",
			edits: []edit{{adminFile, "  /api/agents:\n", "  /api/agents/:\n"}},
		},
		{
			name: "double trailing slash",
			edits: []edit{
				{routingFile, `authenticated.Get("/me", h.Agents)`, `authenticated.Get("/me//", h.Agents)`},
				{enduserFile, "  /api/me:\n", "  /api/me//:\n"},
			},
		},
		{
			name:  "method differs",
			edits: []edit{{routingFile, `authenticated.Get("/me", h.Agents)`, `authenticated.Post("/me", h.Agents)`}},
			want: []string{
				routingFile + ":40:4: the route POST /api/me is not an operation of api/enduser/openapi.yaml; define the operation in the document before the route" + sourceSuffix,
				enduserFile + ":17: the operation GET /api/me has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name:  "routes registered outside routing",
			edits: []edit{{routingFile, `registerSessions(authenticated.With(middleware), h)`, `http.NewServeMux().Handle("/", authenticated)`}},
			want: []string{
				routingFile + ":41:4: the route table of SetupEnduserRoutes is incomplete: the router is passed to (*net/http.ServeMux).Handle, which is not a function of this package; register the routes in this package" + sourceSuffix,
				enduserFile + ":22: the operation GET /api/sessions/{service} has no route in SetupEnduserRoutes of internal/adapters/http/routing; register the route or remove the operation" + sourceSuffix,
			},
		},
		{
			name: "exceptions that permit no difference",
			edits: []edit{
				{routingFile, `		r.Method(http.MethodHead, "/*", h.SPA)
`, ""},
				{enduserFile, "  /ready:\n    get:\n      responses:\n        \"200\":\n          description: OK\n", ""},
				{routingFile, `	r.Route("/health", func(chi.Router) {})`, `	r.Get("/health", h.Agents)`},
			},
			want: []string{
				enduserFile + ": the exception for GET /health permits no difference (the server registers the health route (internal/adapters/http/server.go)); remove it from the exception list" + sourceSuffix,
				enduserFile + ": the exception for GET /ready permits no difference (the server registers the readiness route (internal/adapters/http/server.go)); remove it from the exception list" + sourceSuffix,
				enduserFile + ": the exception for HEAD /* permits no difference (the SPA handler serves the static views, which are not an API); remove it from the exception list" + sourceSuffix,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := check(brokerFixture(t, test.edits...), contracts, exceptions)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("check() returned\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(test.want, "\n"))
			}
		})
	}
}

func TestCheckErrors(t *testing.T) {
	tests := []struct {
		name  string
		edits []edit
		want  string
	}{
		{
			name:  "missing setup function",
			edits: []edit{{routingFile, "func SetupAdminRoutes(", "func setupAdminRoutes("}},
			want:  "internal/adapters/http/routing has no function SetupAdminRoutes that receives a chi router",
		},
		{
			name:  "package does not compile",
			edits: []edit{{routingFile, "func middleware(", "func unused("}},
			want:  "undefined: middleware",
		},
		{
			name:  "unresolved local path item reference",
			edits: []edit{{adminFile, "  /api/agents:\n", "  /api/referenced:\n    $ref: \"#/components/pathItems/Referenced\"\n  /api/agents:\n"}},
			want:  "openapi.yaml:12: the path item of /api/referenced references \"#/components/pathItems/Referenced\", which does not resolve",
		},
		{
			name:  "external path item reference",
			edits: []edit{{adminFile, "  /api/agents:\n", "  /api/referenced:\n    $ref: \"other.yaml#/paths/referenced\"\n  /api/agents:\n"}},
			want:  "openapi.yaml:12: the path item of /api/referenced references \"other.yaml#/paths/referenced\", which openapiroutes cannot resolve",
		},
		{
			name:  "cyclic path item reference",
			edits: []edit{{adminFile, "paths:\n", "x-items:\n  a:\n    $ref: \"#/x-items/b\"\n  b:\n    $ref: \"#/x-items/a\"\npaths:\n  /api/cycle:\n    $ref: \"#/x-items/a\"\n"}},
			want:  "has a cyclic reference \"#/x-items/a\"",
		},
		{
			name: "method next to a reference and in the referenced path item",
			edits: []edit{{
				enduserFile,
				"paths:\n  /health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
				"x-path-items:\n  health:\n    get:\n      responses:\n        \"200\":\n          description: OK\n" +
					"paths:\n  /health:\n    $ref: \"#/x-path-items/health\"\n    get:\n      responses:\n        \"200\":\n          description: OK\n",
			}},
			want: "openapi.yaml:14: the path item of /health has get both next to its $ref and in the referenced path item, which OpenAPI leaves undefined",
		},
		{
			name:  "invalid yaml merge target",
			edits: []edit{{adminFile, "paths:\n", "paths:\n  <<: invalid\n"}},
			want:  "YAML merge value is not a mapping",
		},
		{
			name:  "document without paths",
			edits: []edit{{enduserFile, "paths:\n", "x-paths:\n"}},
			want:  "paths is not a mapping",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			findings, err := check(brokerFixture(t, test.edits...), contracts, exceptions)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("check() returned %q and error %v, want an error with %q", findings, err, test.want)
			}
		})
	}
}

func TestDuplicateExceptions(t *testing.T) {
	withDuplicate := append(slices.Clone(exceptions), exception{
		document:   enduserFile,
		method:     "GET",
		path:       "/ready",
		difference: operationWithoutRoute,
		reason:     "duplicate probe exception",
	})
	got, err := check(brokerFixture(t), contracts, withDuplicate)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		enduserFile + ": duplicate exception for GET /ready (duplicate probe exception); remove the duplicate from the exception list" + sourceSuffix,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("check() returned\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The acceptance of issue #660 limits the exceptions to the probe routes and the SPA routes.
func TestExceptionsAreProbeAndSPARoutes(t *testing.T) {
	permitted := map[string]bool{"GET /health": true, "GET /ready": true, "GET /*": true, "HEAD /*": true}
	seen := map[string]bool{}
	for _, exception := range exceptions {
		if !permitted[exception.method+" "+exception.path] {
			t.Errorf("exception for %s %s in %s: only the probe routes and the SPA routes can be exceptions", exception.method, exception.path, exception.document)
		}
		if !slices.ContainsFunc(contracts, func(c contract) bool { return c.document == exception.document }) {
			t.Errorf("exception for %s %s names %s, which is not a document of a contract", exception.method, exception.path, exception.document)
		}
		uniqueKey := fmt.Sprintf("%s %d %s %s", exception.document, exception.difference, exception.method, exception.path)
		if seen[uniqueKey] {
			t.Errorf("duplicate exception for %s %s in %s", exception.method, exception.path, exception.document)
		}
		seen[uniqueKey] = true
	}
}
