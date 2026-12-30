package i18n_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func git(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return string(out)
}

type catalog map[string]string

func readCatalog(t *testing.T, data string) catalog {
	var c catalog
	if err := json.Unmarshal([]byte(data), &c); err != nil || len(c) == 0 {
		t.Fatalf("invalid or empty catalog: %v", err)
	}
	return c
}

var han = regexp.MustCompile(`\p{Han}`)
var verb = regexp.MustCompile(`%(?:%|[-+# 0]*(?:(?:\[\d+\])?\*|\d*)(?:\.(?:(?:\[\d+\])?\*|\d*))?(?:\[\d+\])?[a-zA-Z])`)
var operand = regexp.MustCompile(`(?:\[(\d+)\])?([*a-zA-Z])`)

// formatOperands lists the argument index and verb of every operand, so a
// translation may reorder arguments with explicit indexes.
func formatOperands(format string) []string {
	var operands []string
	next := 1
	for _, v := range verb.FindAllString(format, -1) {
		for _, m := range operand.FindAllStringSubmatch(v, -1) {
			if m[1] != "" {
				next, _ = strconv.Atoi(m[1])
			}
			operands = append(operands, strconv.Itoa(next)+m[2])
			next++
		}
	}
	slices.Sort(operands)
	return slices.Compact(operands)
}

func validPair(zh, en string) bool {
	return strings.TrimSpace(zh) != "" && strings.TrimSpace(en) != "" && !han.MatchString(en) &&
		slices.Equal(formatOperands(zh), formatOperands(en))
}

// coreFlow limits mandatory translation to what every user meets: login, PAT
// authorization and the shared network/auth errors. Business commands may stay
// Chinese-only.
var coreFlow = regexp.MustCompile(`^internal/(?:auth/|pat/|app/(?:auth|pat)_[^/]*\.go$|errors/pat\.go$|transport/client\.go$)`)

func TestInternationalCLI(t *testing.T) {
	base := os.Getenv("DWS_I18N_BASE")
	if base == "" {
		t.Skip("run make test-plan with BASE_REF to check changed CLI strings")
	}
	root := strings.TrimSpace(git(t, "rev-parse", "--show-toplevel"))
	t.Chdir(root)
	base = strings.TrimSpace(git(t, "merge-base", "HEAD", base))
	const dir = "internal/i18n/locales/"
	load := func(lang string) catalog {
		data, err := os.ReadFile(dir + lang + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return readCatalog(t, string(data))
	}
	zh, en := load("zh"), load("en")
	old := readCatalog(t, git(t, "show", base+":"+dir+"zh.json"))
	for key, v := range zh {
		if !validPair(v, en[key]) {
			t.Errorf("%q: check zh/en translation and format verbs", key)
		}
		if old[key] != v && slices.Contains(verb.FindAllString(v, -1), "%w") {
			t.Errorf("%q: keep %%w in Go code", key)
		}
	}
	for key := range en {
		if _, ok := zh[key]; !ok {
			t.Errorf("%q: missing zh translation", key)
		}
	}
	// A dictionary-only deletion can break a call in an untouched file.
	removed := false
	for key := range old {
		if _, ok := zh[key]; !ok {
			removed = true
			break
		}
	}
	paths := []string{"--", "cmd", "internal", "pkg", "skills_embed.go"}
	files := git(t, append([]string{"diff", "--name-only", "--diff-filter=ACMR", "-z", base}, paths...)...)
	changed := map[string]bool{}
	for _, name := range strings.Split(files, "\x00") {
		changed[name] = true
	}
	if removed {
		files = git(t, append([]string{"ls-files", "-z"}, paths...)...)
	}
	for _, file := range strings.Split(files, "\x00") {
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		var lines map[int]bool
		if changed[file] && coreFlow.MatchString(file) {
			lines = addedLines(git(t, "diff", "-U0", base, "--", file))
		}
		checkSource(t, file, nil, func(spans []span, key string, translated bool) {
			line := spans[0].first
			changed := touches(lines, spans)
			if translated && key == "" {
				if changed {
					t.Errorf("%s:%d: use a non-empty constant translation key declared in this file", file, line)
				}
			} else if translated {
				if _, ok := zh[key]; !ok && (changed || old[key] != "") {
					t.Errorf("%s:%d: missing zh/en key %q", file, line, key)
				}
			} else if changed {
				t.Errorf("%s:%d: localize %q using i18n.T/Tf", file, line, key)
			}
		})
	}
}

var hunk = regexp.MustCompile(`(?m)^@@ -[0-9,]+ \+(\d+)(?:,(\d+))? @@`)

func addedLines(diff string) map[int]bool {
	lines := map[int]bool{}
	for _, m := range hunk.FindAllStringSubmatch(diff, -1) {
		first, _ := strconv.Atoi(m[1])
		n := 1
		if m[2] != "" {
			n, _ = strconv.Atoi(m[2])
		}
		for i := 0; i < n; i++ {
			lines[first+i] = true
		}
	}
	return lines
}

// span is the inclusive line range of an expression that contributes text.
type span struct{ first, last int }

func touches(lines map[int]bool, spans []span) bool {
	for _, sp := range spans {
		for line := sp.first; line <= sp.last; line++ {
			if lines[line] {
				return true
			}
		}
	}
	return false
}

// Restrict hard-coded text checks to runtime output, not help, wire values or aliases.
var output = regexp.MustCompile(`^(?:(?:Fprint|Print)(?:f|ln)?|Sprintf|Errorf|WithHint|Title|Description)$`)
var structuredError = regexp.MustCompile(`^New(?:API|Auth|Validation|Discovery|Internal)$`)

// Message and Hint are also wire field names; only diagnostics show them to users.
var diagnosticType = regexp.MustCompile(`(?:Error(?:Info)?|Diagnostic|Issue|checkResult)$`)

// constText folds string literals, same-file constants and their concatenation,
// and returns every expression that contributes to the text.
func constText(expr ast.Expr) (string, []ast.Expr, bool) {
	switch x := expr.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			s, err := strconv.Unquote(x.Value)
			return s, []ast.Expr{x}, err == nil
		}
	case *ast.ParenExpr:
		return constText(x.X)
	case *ast.BinaryExpr:
		left, leftFrom, leftOK := constText(x.X)
		right, rightFrom, rightOK := constText(x.Y)
		return left + right, append(leftFrom, rightFrom...), x.Op == token.ADD && leftOK && rightOK
	case *ast.Ident:
		// The parser resolves x in its own scope, so shadowed names stay distinct.
		if x.Obj == nil || x.Obj.Kind != ast.Con {
			break
		}
		if decl, ok := x.Obj.Decl.(*ast.ValueSpec); ok {
			for i, name := range decl.Names {
				if name.Name == x.Name && i < len(decl.Values) {
					return constText(decl.Values[i])
				}
			}
		}
	}
	return "", nil, false
}

func typeName(expr ast.Expr) string {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	case *ast.StarExpr:
		return typeName(x.X)
	case *ast.ArrayType:
		return typeName(x.Elt)
	case *ast.MapType:
		return typeName(x.Value)
	}
	return ""
}

// checkSource reports a translated key it cannot resolve as an empty key.
func checkSource(t *testing.T, file string, src any, report func([]span, string, bool)) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, file, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	elided := map[ast.Expr]string{} // element type of literals like []T{{...}}
	ast.Inspect(f, func(n ast.Node) bool {
		var args []ast.Expr
		translated := false
		switch x := n.(type) {
		case *ast.CallExpr:
			switch fn := x.Fun.(type) {
			case *ast.SelectorExpr:
				pkg, _ := fn.X.(*ast.Ident)
				name := fn.Sel.Name
				if pkg != nil && pkg.Name == "i18n" && (name == "T" || name == "Tf") && len(x.Args) > 0 {
					translated = true
					args = x.Args[:1]
				} else if pkg != nil && pkg.Name == "i18n" && (name == "TFor" || name == "TfFor") && len(x.Args) > 1 {
					translated = true
					args = x.Args[1:2]
				} else if (structuredError.MatchString(name) || name == "NewOption") && len(x.Args) > 0 {
					args = x.Args[:1]
				} else if output.MatchString(name) || (name == "New" && pkg != nil && strings.HasSuffix(pkg.Name, "errors")) {
					args = x.Args
				}
			case *ast.Ident:
				if structuredError.MatchString(fn.Name) && len(x.Args) > 0 {
					args = x.Args[:1]
				}
			}
		case *ast.CompositeLit:
			name := typeName(x.Type)
			if x.Type == nil {
				name = elided[x]
			}
			for _, elt := range x.Elts {
				field, _ := elt.(*ast.KeyValueExpr)
				if field != nil {
					elt = field.Value
				}
				if lit, ok := elt.(*ast.CompositeLit); ok && lit.Type == nil {
					elided[lit] = name
				}
				if field == nil {
					continue
				}
				if id, ok := field.Key.(*ast.Ident); ok && (id.Name == "Hint" || id.Name == "Message") && diagnosticType.MatchString(name) {
					args = append(args, field.Value)
				}
			}
		}
		for _, arg := range args {
			s, from, ok := constText(arg)
			if !ok {
				s = ""
			}
			if translated || (han.MatchString(s) && !json.Valid([]byte(s))) {
				var spans []span
				for _, expr := range append([]ast.Expr{arg}, from...) {
					spans = append(spans, span{fs.Position(expr.Pos()).Line, fs.Position(expr.End()).Line})
				}
				report(spans, s, translated)
			}
		}
		return true
	})
}

func TestGateRules(t *testing.T) {
	if !validPair("名称 %s", "Name %s") || validPair("名称", "") || validPair("名称", "名称") || validPair("名称 %s", "Name %d") {
		t.Fatal("unexpected translation result")
	}
	if !validPair("进度 %*s %.*f", "Progress %*s %.*f") || validPair("进度 %*s", "Progress %s") || validPair("进度 %*s", "Progress") || validPair("进度 %.*f", "Progress %f") {
		t.Fatal("dynamic width or precision not compared")
	}
	if !validPair("%s 共 %d 项", "%[2]d items in %[1]s") || validPair("%s 共 %d 项", "%[1]d items in %[2]s") || validPair("%s 共 %d 项", "Items in %[1]s") {
		t.Fatal("arguments not compared by index and verb")
	}
	for file, core := range map[string]bool{
		"internal/auth/device_flow.go":            true,
		"internal/pat/chmod.go":                   true,
		"internal/app/auth_command.go":            true,
		"internal/app/pat_auth_retry.go":          true,
		"internal/errors/pat.go":                  true,
		"internal/transport/client.go":            true,
		"internal/app/root_help.go":               false,
		"internal/helpers/doc.go":                 false,
		"internal/shortcut/attendance/auth_x.go":  false,
		"internal/helpers/internal/auth/other.go": false,
	} {
		if coreFlow.MatchString(file) != core {
			t.Errorf("%s: core = %v", file, !core)
		}
	}
	lines := addedLines("@@ -1 +1,0 @@\n@@ -3 +2 @@\n@@ -6 +5,2 @@")
	if len(lines) != 3 || !lines[2] || !lines[5] || !lines[6] {
		t.Fatal(lines)
	}
	var got []string
	checkSource(t, "example.go", `package example
 func f(){
 // fmt.Println("注释")
 fmt.Println("提示")
 fmt.Fprintf(w,i18n.Tf("等待 %s",name))
 fmt.Fprintf(w,i18n.TfFor(lang,"授权 %s",name))
 _=Command{Short:"帮助",Use:"别名"}
 errors.New("错误")
 apperrors.NewAuth("认证",WithReason("code"))
 NewValidation("验证","wire_field")
 NewAPI("接口")
 i18n.T(guide)
 i18n.T("拼接"+("文案"+suffix))
 i18n.T("动态"+name)
 fmt.Println("直接"+"输出")
 fs.String("name","默认值","用法")
 fs.StringVarP(&v,"name","n","默认值","变量用法")
 huh.NewOption("选项","业务值")
 _=wire{Message:"业务消息"}
 _=[]*pkg.CLIError{{Message:"诊断"}}
 _=[]Flag{{Usage:"标志"}}
 const guide="局部"
 i18n.T(guide)
 {
  guide:=load()
  i18n.T(guide)
 }
 }
 const guide,suffix="指引","后缀"`, func(_ []span, key string, tr bool) { got = append(got, strconv.FormatBool(tr)+key) })
	if !slices.Equal(got, []string{"false提示", "true等待 %s", "true授权 %s", "false错误", "false认证", "false验证", "false接口", "true指引", "true拼接文案后缀", "true", "false直接输出",
		"false选项", "false诊断", "true局部", "true"}) {
		t.Fatal(got)
	}

	var spans [][]span
	checkSource(t, "lines.go", "package example\nconst tip = \"提示\"\nfunc f() {\n\tfmt.Println(tip)\n\tfmt.Println(`a\n中文\nb`)\n}", func(sp []span, _ string, _ bool) { spans = append(spans, sp) })
	if len(spans) != 2 || !touches(map[int]bool{2: true}, spans[0]) || touches(map[int]bool{3: true}, spans[0]) ||
		!touches(map[int]bool{6: true}, spans[1]) || touches(map[int]bool{4: true}, spans[1]) {
		t.Fatal(spans)
	}
}
