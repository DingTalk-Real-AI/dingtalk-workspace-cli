package i18n

import (
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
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
		want := directive.FindAllString(key, -1)
		if !slices.Equal(want, directive.FindAllString(zh, -1)) || !slices.Equal(want, directive.FindAllString(en, -1)) {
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
	packages := map[string][]*ast.File{}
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
		packages[id] = append(packages[id], file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, files := range packages {
		for _, arg := range catalogArguments(t, fset, files) {
			count++
			if strings.TrimSpace(enCatalog[arg]) == "" || strings.TrimSpace(zhCatalog[arg]) == "" {
				t.Errorf("missing translation for %q", arg)
			}
		}
	}
	t.Logf("checked %d translation calls", count)
	if count == 0 {
		t.Fatal("no translation calls found")
	}
}

const catalogImport = "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"

func catalogArguments(t *testing.T, fset *token.FileSet, files []*ast.File) []string {
	t.Helper()
	type lookup struct {
		pkg *ast.Ident
		key ast.Expr
	}
	var calls []lookup
	for _, file := range files {
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil || path != catalogImport {
				continue
			}
			name := "i18n"
			if imp.Name != nil {
				name = imp.Name.Name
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
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == name {
					calls = append(calls, lookup{pkg, call.Args[0]})
				}
				return true
			})
		}
	}
	if len(calls) == 0 {
		return nil
	}
	// Only local constant evaluation and lexical scopes are needed. Imports
	// are not loaded and mutually exclusive platform files may redeclare names.
	info := types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Error: func(error) {}}
	_, _ = conf.Check(files[0].Name.Name, fset, files, &info)
	var keys []string
	for _, call := range calls {
		if info.Uses[call.pkg] == nil {
			t.Errorf("%s: unresolved import", fset.Position(call.pkg.Pos()))
			continue
		}
		if _, ok := info.Uses[call.pkg].(*types.PkgName); !ok {
			continue
		}
		value := info.Types[call.key].Value
		if value == nil || value.Kind() != constant.String {
			t.Errorf("%s: unresolved translation key", fset.Position(call.key.Pos()))
			continue
		}
		keys = append(keys, constant.StringVal(value))
	}
	return keys
}

func TestCrossPlatformCoverageCatalogScopes(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	for name, src := range map[string]string{
		"prefix.go": `package sample; const prefix="prefix"`,
		"calls.go": `package sample
 import tr "github.com/DingTalk-Real-AI/dingtalk-workspace-cli/internal/i18n"
 const key="outer"
 func f(){
 tr.T("alias")
 const key=prefix+" %s"
 tr.Tf(key,"value")
 {tr:=other;tr.T("shadowed")}
 tr.T(key)
 }`,
		"other.go": `package sample; import i18n "example.org/other"; func g(){i18n.T("unrelated")}`,
	} {
		file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	if got := catalogArguments(t, fset, files); !slices.Equal(got, []string{"alias", "prefix %s", "prefix %s"}) {
		t.Fatalf("translation keys = %q", got)
	}
}

func TestCrossPlatformCoverageEnglishLoginGuidance(t *testing.T) {
	t.Cleanup(PushLang("en"))
	if got := T("   请执行 dws auth 重新登录。"); got != "   Run dws auth login to sign in again." {
		t.Errorf("login hint = %q", got)
	}
	if got := T("认证已失效，请执行 dws auth 重新登录"); got != "Your session has expired. Run dws auth login to sign in again." {
		t.Errorf("session error = %q", got)
	}
	if got := Tf("未知状态: %s", "pending"); got != "Unknown status: pending" {
		t.Errorf("status = %q", got)
	}
}
