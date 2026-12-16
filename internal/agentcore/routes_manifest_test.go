package agentcore

// P5d-2: the manifest is the source of truth and docs/design/agent-api.openapi.yaml
// is its projection. This file holds the generator (so `go test` can rewrite the
// spec) and the drift gate that fails when the two disagree.
//
// The generator owns the paths block and the root tags: extension. Everything
// else — info, servers, security, components — is copied byte for byte, so the
// hand-written schemas survive a regeneration. Operations are emitted from the
// manifest, which means a route that leaves the manifest leaves the contract.

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const specDocPath = "../../docs/design/agent-api.openapi.yaml"

// updateOpenAPI is set by scripts/gen-openapi: go test ... -args -update-openapi
var updateOpenAPI = flag.Bool("update-openapi", false, "rewrite "+specDocPath+" from the route manifest")

func TestRouteManifestInvariants(t *testing.T) {
	routes := AgentRoutes()
	if len(routes) == 0 {
		t.Fatal("the route manifest is empty")
	}
	for _, problem := range validateRoutes(routes) {
		t.Error(problem)
	}
	ids := map[string]string{}
	for _, r := range routes {
		id := routeOperationID(r)
		if prev, ok := ids[id]; ok {
			t.Errorf("operationId %q is shared by %s and %s %s", id, prev, r.Method, r.Pattern)
		}
		ids[id] = r.Method + " " + r.Pattern
		if r.Auth == AuthTicket && r.Pattern != apiPathTerminalWS {
			t.Errorf("%s %s: only the terminal socket uses a ticket", r.Method, r.Pattern)
		}
	}
}

// TestRouteManifestRouterCoverage proves every declared route reaches a
// handler: a claimed path answers 405/503/... for a wrong method, never the
// router's JSON 404. Placeholders use a value the closed action sets accept.
func TestRouteManifestRouterCoverage(t *testing.T) {
	server, _ := newTestAPIServer(t, APIOptions{})
	for _, r := range AgentRoutes() {
		path := r.Pattern
		for _, p := range RoutePathParams(path) {
			value := "x"
			switch p {
			case "action":
				value = "install"
			case "name":
				value = "redis-20260101-000000.rdb"
			}
			path = strings.ReplaceAll(path, "{"+p+"}", value)
		}
		if strings.Contains(r.Pattern, "/containers/{id}/{action}") {
			path = strings.Replace(path, "/install", "/start", 1)
		}
		if rec := apiDo(t, server, "OPTIONS", path, apiTestToken, ""); rec.Code == 404 {
			t.Errorf("%s %s: router answers 404: %s", r.Method, r.Pattern, rec.Body.String())
		}
	}
}

// pathConstant is one apiPath* declaration: its file for the error message and
// the expression the resolver folds.
type pathConstant struct {
	file string
	name string
	expr ast.Expr
}

// TestRouteManifestCoversPathConstants guards the other direction: every
// apiPath* constant names a route, so the manifest must cover it. The scan
// resolves constant concatenations, not just literals: a derived
// `apiPathX = apiPathBase + "/child"` is still a served route, and the earlier
// literal-only scan let apiPathComposeStorage escape the gate (P11 review R1).
func TestRouteManifestCoversPathConstants(t *testing.T) {
	consts := loadPathConstants(t)
	byName := map[string]ast.Expr{}
	for _, c := range consts {
		byName[c.name] = c.expr
	}
	routes := AgentRoutes()
	for _, c := range consts {
		value, ok := resolvePathExpr(c.expr, byName, map[string]bool{c.name: true})
		if !ok {
			t.Errorf("%s: %s is not a string literal or a resolvable apiPath constant; "+
				"extend the resolver so the route cannot escape the manifest", c.file, c.name)
			continue
		}
		if !strings.HasPrefix(value, "/v1/") || manifestCovers(routes, value) {
			continue
		}
		t.Errorf("%s: %s = %q is not in the route manifest", c.file, c.name, value)
	}
}

// loadPathConstants returns every apiPath* constant of the package's non-test
// files, in file order.
func loadPathConstants(t *testing.T) []pathConstant {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var out []pathConstant
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, id := range spec.Names {
				if !strings.HasPrefix(id.Name, "apiPath") {
					continue
				}
				c := pathConstant{file: name, name: id.Name}
				if i < len(spec.Values) {
					c.expr = spec.Values[i]
				}
				out = append(out, c)
			}
			return true
		})
	}
	return out
}

// resolvePathExpr folds a compile-time string expression: a literal, another
// apiPath constant, a parenthesised form, or a + of those. An unsupported
// spelling returns false and the caller fails the test rather than skipping
// the constant.
func resolvePathExpr(expr ast.Expr, byName map[string]ast.Expr, seen map[string]bool) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		value, err := strconv.Unquote(e.Value)
		return value, err == nil
	case *ast.ParenExpr:
		return resolvePathExpr(e.X, byName, seen)
	case *ast.Ident:
		inner, ok := byName[e.Name]
		if !ok || seen[e.Name] {
			return "", false
		}
		seen[e.Name] = true
		value, ok := resolvePathExpr(inner, byName, seen)
		delete(seen, e.Name)
		return value, ok
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, ok := resolvePathExpr(e.X, byName, seen)
		if !ok {
			return "", false
		}
		right, ok := resolvePathExpr(e.Y, byName, seen)
		return left + right, ok
	default:
		return "", false
	}
}

func manifestCovers(routes []Route, value string) bool {
	for _, r := range routes {
		if r.Pattern == value || strings.HasPrefix(r.Pattern, value+"/") ||
			strings.HasSuffix(value, "/") && strings.HasPrefix(r.Pattern, value) {
			return true
		}
	}
	return false
}

// TestRouteManifestOpenAPI is the drift gate. With -update-openapi it rewrites
// the spec (scripts/gen-openapi); otherwise the file must equal the projection
// byte for byte, which is the two-way "manifest == spec" check.
func TestRouteManifestOpenAPI(t *testing.T) {
	src, err := os.ReadFile(specDocPath)
	if err != nil {
		t.Fatalf("read %s: %v (run scripts/gen-openapi)", specDocPath, err)
	}
	want, err := renderSpec(src, AgentRoutes())
	if err != nil {
		t.Fatalf("render spec: %v", err)
	}
	if *updateOpenAPI {
		if err := os.WriteFile(specDocPath, want, 0o644); err != nil {
			t.Fatalf("write %s: %v", specDocPath, err)
		}
		t.Logf("wrote %s (%d bytes)", specDocPath, len(want))
		return
	}
	if string(want) != string(src) {
		t.Fatalf("%s is stale; run scripts/gen-openapi\n%s", specDocPath, firstDiffLine(string(src), string(want)))
	}
}

// TestRouteManifestOpenAPIShape re-reads the spec as YAML and checks the fields
// a generated operation promises: security, responses, path parameters and the
// x-saopanel write marker.
func TestRouteManifestOpenAPIShape(t *testing.T) {
	raw, err := os.ReadFile(specDocPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s is not valid YAML: %v", specDocPath, err)
	}
	want := map[string]Route{}
	for _, r := range AgentRoutes() {
		want[r.Method+" "+r.Pattern] = r
		item := doc.Paths[strings.TrimPrefix(r.Pattern, "/v1")]
		if item == nil {
			t.Errorf("%s %s: missing path in spec", r.Method, r.Pattern)
			continue
		}
		op, ok := item[strings.ToLower(r.Method)].(map[string]any)
		if !ok {
			t.Errorf("%s %s: missing operation in spec", r.Method, r.Pattern)
			continue
		}
		checkSpecOperation(t, r, op)
	}
	for path, item := range doc.Paths {
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/admin") {
			t.Errorf("panel endpoint %s must not appear in the agent contract", path)
		}
		for method := range item {
			key := strings.ToUpper(method) + " /v1" + path
			if _, ok := want[key]; !ok && isSpecMethod(method+":") {
				t.Errorf("spec documents %s but the manifest does not", key)
			}
		}
	}
}

func checkSpecOperation(t *testing.T, r Route, op map[string]any) {
	t.Helper()
	if _, ok := op["security"]; !ok {
		t.Errorf("%s %s: operation has no security", r.Method, r.Pattern)
	}
	if _, ok := op["responses"].(map[string]any); !ok {
		t.Errorf("%s %s: operation has no responses", r.Method, r.Pattern)
	}
	meta, ok := op["x-saopanel"].(map[string]any)
	if !ok {
		t.Errorf("%s %s: operation has no x-saopanel marker", r.Method, r.Pattern)
		return
	}
	if meta["scope"] != r.Scope {
		t.Errorf("%s %s: scope %v, want %s", r.Method, r.Pattern, meta["scope"], r.Scope)
	}
	if meta["risk"] != routeRisk(r) {
		t.Errorf("%s %s: risk %v, want %s", r.Method, r.Pattern, meta["risk"], routeRisk(r))
	}
	switch {
	case r.Approval != "":
		if meta["approval"] != "required" || meta["approval_tool"] != r.Approval {
			t.Errorf("%s %s: write marker %v, want approval_tool %s", r.Method, r.Pattern, meta, r.Approval)
		}
	case r.Exempt != "":
		if meta["approval"] != "not-required" || meta["approval_reason"] != r.Exempt {
			t.Errorf("%s %s: write marker %v, want exemption %s", r.Method, r.Pattern, meta, r.Exempt)
		}
	}
	names := specPathParamNames(op)
	for _, p := range RoutePathParams(r.Pattern) {
		if !names[p] && !names["*"] {
			t.Errorf("%s %s: path parameter {%s} is not declared", r.Method, r.Pattern, p)
		}
	}
}

func specPathParamNames(op map[string]any) map[string]bool {
	out := map[string]bool{}
	list, _ := op["parameters"].([]any)
	for _, raw := range list {
		p, ok := raw.(map[string]any)
		if !ok || p["in"] != "path" {
			continue
		}
		if name, ok := p["name"].(string); ok {
			out[name] = true
		} else if _, ok := p["$ref"].(string); ok {
			out["*"] = true // a components.parameters ref declares a path parameter
		}
	}
	return out
}

func firstDiffLine(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) && i < len(w); i++ {
		if g[i] != w[i] {
			return fmt.Sprintf("first difference at line %d:\n  file: %q\n  want: %q", i+1, g[i], w[i])
		}
	}
	return fmt.Sprintf("file has %d lines, want %d", len(g), len(w))
}
