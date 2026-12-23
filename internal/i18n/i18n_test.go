package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/language"
)

func TestCrossPlatformCoverageLanguageSelectionAndTranslation(t *testing.T) {
	Init()
	SetLang(" zh_CN.UTF-8 ")
	if Lang() != "zh" || LangTag() != language.Chinese {
		t.Fatalf("Chinese language = %q, %v", Lang(), LangTag())
	}
	var knownKey string
	for key := range zhCatalog {
		knownKey = key
		break
	}
	if knownKey == "" || T(knownKey) != zhCatalog[knownKey] {
		t.Fatalf("known Chinese translation was not resolved: %q", knownKey)
	}

	SetLang("EN-us")
	if Lang() != "en" || LangTag() != language.English {
		t.Fatalf("English language = %q, %v", Lang(), LangTag())
	}
	if T("missing.translation.key") != "missing.translation.key" {
		t.Fatal("missing translation did not fall back to its key")
	}

	const fallbackKey = "test.english.fallback"
	oldEnglish, hadEnglish := enCatalog[fallbackKey]
	oldChinese, hadChinese := zhCatalog[fallbackKey]
	enCatalog[fallbackKey] = "Hello %s"
	delete(zhCatalog, fallbackKey)
	t.Cleanup(func() {
		if hadEnglish {
			enCatalog[fallbackKey] = oldEnglish
		} else {
			delete(enCatalog, fallbackKey)
		}
		if hadChinese {
			zhCatalog[fallbackKey] = oldChinese
		}
	})
	SetLang("zh")
	if got := Tf(fallbackKey, "Codex"); got != "Hello Codex" {
		t.Fatalf("Tf() fallback = %q", got)
	}
	if catalogForLang("zh") != nil && len(catalogForLang("zh")) == 0 {
		t.Fatal("Chinese catalog is empty")
	}
	if len(catalogForLang("unsupported")) == 0 {
		t.Fatal("unsupported language did not use English catalog")
	}
}

func TestCrossPlatformCoverageLoadCatalogHandlesValidAndInvalidResources(t *testing.T) {
	if catalog := loadCatalog("en"); len(catalog) == 0 {
		t.Fatal("loadCatalog(en) returned an empty catalog")
	}
	if catalog := loadCatalog("missing"); len(catalog) != 0 {
		t.Fatalf("loadCatalog(missing) = %#v", catalog)
	}
	if catalog := parseCatalog([]byte(`{`)); len(catalog) != 0 {
		t.Fatalf("parseCatalog(invalid) = %#v", catalog)
	}
	if catalog := parseCatalog([]byte(`{"key":"value"}`)); catalog["key"] != "value" {
		t.Fatalf("parseCatalog(valid) = %#v", catalog)
	}
	SetLang(strings.Repeat(" ", 2))
	if Lang() != "zh" {
		t.Fatalf("blank language = %q", Lang())
	}
}

func TestAuthLoginSummaryTranslations(t *testing.T) {
	previous := Lang()
	t.Cleanup(func() { SetLang(previous) })

	SetLang("en")
	english := map[string]string{
		"推荐权限已全部授权或没有可授权项": "Recommended permissions are already granted, or none are available",
		"登录成功！": "Login successful!",
		"企业":    "Organization",
		"企业 ID": "Organization ID",
		"用户":    "User",
		"有效期":   "Expires",
		"Token 将自动刷新，无需重复登录": "The token will refresh automatically; no need to log in again",
		"已过期":   "Expired",
		"1 天后":  "in 1 day",
		"1 小时后": "in 1 hour",
		"授权成功":  "Authorization successful",
		"请返回终端继续操作。此页面可以关闭。": "Return to the terminal to continue. You may close this page.",
		"钉钉 CLI": "DingTalk CLI",
	}
	for key, want := range english {
		if got := T(key); got != want {
			t.Errorf("T(%q) = %q, want %q", key, got, want)
		}
	}
	if got := Tf("%.0f 天后", 30.0); got != "in 30 days" {
		t.Errorf("English day expiry = %q", got)
	}
	if got := Tf("%.0f 小时后", 2.0); got != "in 2 hours" {
		t.Errorf("English hour expiry = %q", got)
	}

	SetLang("zh")
	if got := T("登录成功！"); got != "登录成功！" {
		t.Errorf("Chinese login success = %q", got)
	}
	if got := Tf("%.0f 天后", 30.0); got != "30 天后" {
		t.Errorf("Chinese day expiry = %q", got)
	}
}

func TestCrossPlatformCoveragePushLangRestoresPreviousLocale(t *testing.T) {
	previous := Lang()
	t.Cleanup(func() { SetLang(previous) })

	SetLang("zh")
	restore := PushLang("en")
	if Lang() != "en" {
		t.Fatalf("pushed language = %q", Lang())
	}
	restore()
	if Lang() != "zh" {
		t.Fatalf("restored language = %q", Lang())
	}
}

func TestCrossPlatformCoverageLangPinnedByEnvOnlyHonorsDWSLang(t *testing.T) {
	t.Setenv("LANG", "zh_CN.UTF-8")
	t.Setenv("DWS_LANG", "")
	if LangPinnedByEnv() {
		t.Fatal("LANG alone must not pin the locale")
	}
	t.Setenv("DWS_LANG", "zh")
	if !LangPinnedByEnv() {
		t.Fatal("DWS_LANG must pin the locale")
	}
}

func TestCrossPlatformCoverageCatalogParity(t *testing.T) {
	Init()
	directive := regexp.MustCompile(`%([-+#0 ]*([0-9]+|\*)?(\.([0-9]+|\*)?)?(\[[0-9]+\])?[a-zA-Z%])`)
	for key, zh := range zhCatalog {
		en, ok := enCatalog[key]
		if !ok {
			t.Errorf("missing English translation for %q", key)
			continue
		}
		if !slices.Equal(directive.FindAllString(zh, -1), directive.FindAllString(en, -1)) {
			t.Errorf("format mismatch for %q: zh=%q en=%q", key, zh, en)
		}
	}
	for key := range enCatalog {
		if _, ok := zhCatalog[key]; !ok {
			t.Errorf("missing Chinese translation for %q", key)
		}
	}
}

func TestCrossPlatformCoverageCatalogCalls(t *testing.T) {
	Init()
	fset := token.NewFileSet()
	type sourcePackage struct {
		constants map[string]ast.Expr
		keys      []ast.Expr
	}
	packages := make(map[string]*sourcePackage)
	// Parse all platforms, including files excluded by the host's build tags.
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		id := filepath.Join(filepath.Dir(path), file.Name.Name)
		src := packages[id]
		if src == nil {
			src = &sourcePackage{constants: make(map[string]ast.Expr)}
			packages[id] = src
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			var values []ast.Expr
			for _, spec := range gen.Specs {
				v := spec.(*ast.ValueSpec)
				if len(v.Values) > 0 {
					values = v.Values
				}
				for i, name := range v.Names {
					if i < len(values) {
						src.constants[name.Name] = values[i]
					}
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "T" && sel.Sel.Name != "Tf") {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "i18n" {
				return true
			}
			src.keys = append(src.keys, call.Args[0])
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Resolve after walking so constants may be declared in another file.
	for _, src := range packages {
		for _, expr := range src.keys {
			key, ok := catalogKey(expr, src.constants)
			if !ok {
				t.Errorf("%s: unresolved translation key", fset.Position(expr.Pos()))
				continue
			}
			if strings.TrimSpace(enCatalog[key]) == "" || strings.TrimSpace(zhCatalog[key]) == "" {
				t.Errorf("%s: missing %q", fset.Position(expr.Pos()), key)
			}
		}
	}
}

func catalogKey(expr ast.Expr, constants map[string]ast.Expr) (string, bool) {
	switch e := ast.Unparen(expr).(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			s, err := strconv.Unquote(e.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			a, ok := catalogKey(e.X, constants)
			b, ok2 := catalogKey(e.Y, constants)
			return a + b, ok && ok2
		}
	case *ast.Ident:
		if value, ok := constants[e.Name]; ok {
			return catalogKey(value, constants)
		}
	}
	return "", false
}
