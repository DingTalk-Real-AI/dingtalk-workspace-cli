package app

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type mockCandidate struct {
	Value  any    `json:"value"`
	Source string `json:"source"`
	Line   int    `json:"line"`
	Test   string `json:"test"`
}

// Extract literal-shaped candidate inputs from tests. Calls are never executed;
// a one-argument wrapper contributes its literal input, not an asserted function
// result. Every candidate still requires actual binary success before selection.
func TestAllCommandsExportMockCandidates(t *testing.T) {
	output := os.Getenv("DWS_ALL_COMMANDS_FIXTURES")
	if output == "" {
		t.Skip("opt-in acceptance fixture literal export")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`^[a-z][a-z0-9]*_[a-z0-9_]+$`)
	result := map[string][]mockCandidate{}
	seen := map[string]bool{}
	var eval func(ast.Expr, map[string]any) (any, bool)
	eval = func(expr ast.Expr, env map[string]any) (any, bool) {
		switch e := expr.(type) {
		case *ast.BasicLit:
			switch e.Kind {
			case token.STRING:
				s, err := strconv.Unquote(e.Value)
				return s, err == nil
			case token.INT, token.FLOAT:
				n, err := strconv.ParseFloat(e.Value, 64)
				return n, err == nil
			}
		case *ast.Ident:
			if e.Name == "nil" {
				return nil, true
			}
			if e.Name == "true" {
				return true, true
			}
			if e.Name == "false" {
				return false, true
			}
			v, ok := env[e.Name]
			return v, ok
		case *ast.UnaryExpr:
			if e.Op == token.AND {
				return eval(e.X, env)
			}
		case *ast.CompositeLit:
			if len(e.Elts) == 0 {
				if _, ok := e.Type.(*ast.MapType); ok {
					return map[string]any{}, true
				}
				return []any{}, true
			}
			if _, ok := e.Elts[0].(*ast.KeyValueExpr); ok {
				object := map[string]any{}
				for _, item := range e.Elts {
					kv, ok := item.(*ast.KeyValueExpr)
					if !ok {
						return nil, false
					}
					var key string
					if id, ok := kv.Key.(*ast.Ident); ok {
						key = id.Name
					} else {
						k, ok := eval(kv.Key, env)
						if !ok {
							return nil, false
						}
						key, ok = k.(string)
						if !ok {
							return nil, false
						}
					}
					value, ok := eval(kv.Value, env)
					if !ok {
						return nil, false
					}
					object[key] = value
				}
				return object, true
			}
			values := make([]any, 0, len(e.Elts))
			for _, item := range e.Elts {
				value, ok := eval(item.(ast.Expr), env)
				if !ok {
					return nil, false
				}
				values = append(values, value)
			}
			return values, true
		case *ast.CallExpr:
			if len(e.Args) == 1 {
				return eval(e.Args[0], env)
			}
			if len(e.Args) == 2 {
				if id, ok := e.Args[0].(*ast.Ident); ok && id.Name == "t" {
					return eval(e.Args[1], env)
				}
			}
		}
		return nil, false
	}
	for _, directory := range []string{"internal", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, d os.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return nil
			}
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			relative, _ := filepath.Rel(root, path)
			global := map[string]any{}
			ast.Inspect(file, func(n ast.Node) bool {
				if v, ok := n.(*ast.ValueSpec); ok {
					for i, name := range v.Names {
						if i < len(v.Values) {
							if value, ok := eval(v.Values[i], global); ok {
								global[name.Name] = value
							}
						}
					}
				}
				return true
			})
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				env := map[string]any{}
				for k, v := range global {
					env[k] = v
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if assignment, ok := n.(*ast.AssignStmt); ok {
						for i, target := range assignment.Lhs {
							if id, ok := target.(*ast.Ident); ok && i < len(assignment.Rhs) {
								if value, ok := eval(assignment.Rhs[i], env); ok {
									env[id.Name] = value
								}
							}
						}
					}
					return true
				})
				add := func(tool string, expr ast.Expr) {
					if !pattern.MatchString(tool) {
						return
					}
					v, ok := eval(expr, env)
					if !ok {
						return
					}
					if text, ok := v.(string); ok {
						if json.Unmarshal([]byte(text), &v) != nil {
							return
						}
					}
					switch value := v.(type) {
					case map[string]any:
						if value["success"] == false || value["ok"] == false || value["error"] != nil {
							return
						}
						for _, key := range []string{"code", "errcode", "errorCode"} {
							if code, exists := value[key]; exists && code != float64(0) && code != "" && code != "0" && code != "SUCCESS" {
								return
							}
						}
						plausible := false
						for _, key := range []string{"success", "result", "data", "content", "items", "records", "id", "code", "status", "jobId", "versions", "blocks", "templates", "downloadUrl", "url", "fields", "tools", "messageId", "value", "dataList", "scope", "messages", "hasNext"} {
							if _, ok := value[key]; ok {
								plausible = true
							}
						}
						if !plausible {
							return
						}
					case []any:
					default:
						return
					}
					b, err := json.Marshal(v)
					if err != nil {
						return
					}
					identity := tool + string(b)
					if seen[identity] {
						return
					}
					seen[identity] = true
					result[tool] = append(result[tool], mockCandidate{v, relative, set.Position(expr.Pos()).Line, fn.Name.Name})
				}
				var walk func(ast.Node, string)
				walk = func(node ast.Node, hint string) {
					if node == nil {
						return
					}
					switch n := node.(type) {
					case *ast.CaseClause:
						for _, expr := range n.List {
							if name, ok := eval(expr, env); ok {
								if tool, ok := name.(string); ok && pattern.MatchString(tool) {
									for _, s := range n.Body {
										walk(s, tool)
									}
									return
								}
							}
						}
					case *ast.CompositeLit:
						local := hint
						for _, item := range n.Elts {
							if kv, ok := item.(*ast.KeyValueExpr); ok {
								if id, ok := kv.Key.(*ast.Ident); ok && (id.Name == "tool" || id.Name == "operation") {
									if v, ok := eval(kv.Value, env); ok {
										if s, ok := v.(string); ok && pattern.MatchString(s) {
											local = s
										}
									}
								}
							}
						}
						if local != "" {
							add(local, n)
						}
						for _, item := range n.Elts {
							if kv, ok := item.(*ast.KeyValueExpr); ok {
								if key, ok := eval(kv.Key, env); ok {
									if tool, ok := key.(string); ok && pattern.MatchString(tool) {
										add(tool, kv.Value)
										walk(kv.Value, tool)
										continue
									}
								}
								walk(kv.Value, local)
							} else {
								walk(item, local)
							}
						}
						return
					case *ast.ReturnStmt:
						for _, expr := range n.Results {
							add(hint, expr)
						}
					case *ast.BasicLit:
						if hint != "" {
							add(hint, n)
						}
					}
					first := true
					ast.Inspect(node, func(child ast.Node) bool {
						if first {
							first = false
							return true
						}
						if child == nil {
							return false
						}
						walk(child, hint)
						return false
					})
				}
				walk(fn.Body, "")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	b, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(output, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, values := range result {
		count += len(values)
	}
	t.Logf("exported %d static candidates for %d tool keys", count, len(result))
}
