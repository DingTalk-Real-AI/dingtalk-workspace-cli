package scripts_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type schemaCredentialCase struct {
	json    string
	blocked bool
}

func TestSchemaCredentialGuardDistinguishesDeclaredArgvNames(t *testing.T) {
	checkSchemaCredentialCases(t, []schemaCredentialCase{
		{`{"canonical_path":"dev.connect","parameters":{"robot-client-secret":{"description":"机器人凭证输入","type":"string","property":"robotClientSecret","required":false}}}`, false},
		{`{"example":"--robot-client-secret fixture-value"}`, true},
		{`{"robot-client-secret":"fixture-value"}`, true},
		{`{"default_access_token":"fixture-value"}`, true},
		{`{"client_secret":"fixture"}`, true},
		{`{"access-token":"fixture"}`, true},
		{`{"example":"Authorization: fixture"}`, true},
		{`{"example":"Bearer fixture"}`, true},
		{`{"canonical_path":"dev.connect","parameters":{"robot-credential-parameter":"Bearer fixture","robot-client-secret":{"description":"输入","type":"string","property":"robotClientSecret","required":false}}}`, true},
		{`{"example":"https://mcp.dingtalk.com/server"}`, true},
		{`{"example":"https://mcp-gw.dingtalk.com"}`, true},
		{`{"canonical_path":"dev.connect","parameters":{"robot-client-secret":{"description":"输入","type":"string","property":"robotClientSecret","required":false,"default":"fixture-value"}}}`, true},
		{`{"canonical_path":"another.command","parameters":{"robot-client-secret":{"description":"输入","type":"string","property":"robotClientSecret","required":false}}}`, true},
	})
}

func TestCrossPlatformCoverageSchemaCredentialResetAlias(t *testing.T) {
	const tool = `{"canonical_path":"dev.reset_dev_app_credentials","parameters":{"old-secret":{"aliases":["previous","old-client-secret"],"description":"旧凭证","type":"string","property":"oldClientSecret","required":true,"field_provenance":{"type":{"value":"string"}}}}}`
	const catalog = `{"tools":{"dev.reset_dev_app_credentials":` + tool + `}}`
	replace := func(from, to string) string { return strings.Replace(catalog, from, to, 1) }
	checkSchemaCredentialCases(t, []schemaCredentialCase{
		{catalog, false},
		{tool, false},
		{replace(`"previous",`, ``), false},
		{replace(`"dev.reset_dev_app_credentials"`, `"another.command"`), true},
		{replace(`"canonical_path":"dev.reset_dev_app_credentials"`, `"canonical_path":"dev.connect"`), true},
		{replace(`"old-secret"`, `"other"`), true},
		{replace(`"string"`, `"number"`), true},
		{replace(`"oldClientSecret"`, `"other"`), true},
		{replace(`"required":true`, `"required":false`), true},
		{replace(`"required":true`, `"required":true,"default":null`), true},
		{replace(`"required":true`, `"required":true,"default":"fixture"`), true},
		{replace(`"required":true`, `"required":true,"unknown":true`), true},
		{replace(`"field_provenance":{"type"`, `"field_provenance":{"unknown"`), true},
		{replace(`"value":"string"`, `"value":"old-client-secret"`), true},
		{replace(`"旧凭证"`, `"old-client-secret"`), true},
		{replace(`"previous"`, `"access_token"`), true},
		{replace(`"previous"`, `"other-client-secret"`), true},
		{replace(`"previous"`, `null`), true},
		{replace(`["previous","old-client-secret"]`, `"old-client-secret"`), true},
		{replace(`"old-client-secret"`, `"old-client-secret-extra"`), true},
		{replace(`"parameters":`, `"examples":[`+tool+`],"parameters":`), true},
	})
}

func checkSchemaCredentialCases(t *testing.T, cases []schemaCredentialCase) {
	t.Helper()
	root := filepath.Join("..", "..")
	script := readTestFile(t, filepath.Join(root, "scripts", "policy", "check-schema-catalog.sh"))
	var pattern string
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, "if policy_search_paths 'mcp-gw") {
			pattern = strings.Split(line, "'")[1]
		}
	}
	if pattern == "" {
		t.Fatal("credential scan missing")
	}
	for _, tc := range cases {
		filter := exec.Command("jq", "-f", filepath.Join(root, "scripts", "policy", "schema-credential-scan.jq"))
		filter.Stdin = strings.NewReader(tc.json)
		data, err := filter.Output()
		if err != nil {
			t.Fatal(err)
		}
		guard := exec.Command("grep", "-E", pattern)
		guard.Stdin = strings.NewReader(string(data))
		err = guard.Run()
		if err != nil {
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
				t.Fatal(err)
			}
		}
		if (err == nil) != tc.blocked {
			t.Fatalf("guard result for %s: %v", tc.json, err)
		}
	}
	for _, field := range []string{`has("client_secret")`, `has("access_token")`} {
		if !strings.Contains(script, field) {
			t.Fatalf("structured credential prohibition removed: %s", field)
		}
	}
}
