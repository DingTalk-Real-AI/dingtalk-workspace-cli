package scripts_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func npmSplitFixtures(t *testing.T) string {
	t.Helper()
	dist := t.TempDir()
	names := []string{"dws-darwin-arm64.tar.gz", "dws-darwin-amd64.tar.gz", "dws-linux-arm64.tar.gz", "dws-linux-amd64.tar.gz", "dws-windows-arm64.zip", "dws-windows-amd64.zip", "dws-openharmony-arm64.tar.gz", "dws-skills.zip"}
	var checksums strings.Builder
	for _, name := range names {
		content := []byte("fixture for " + name)
		if err := os.WriteFile(filepath.Join(dist, name), content, 0600); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&checksums, "%x  %s\n", sha256.Sum256(content), name)
	}
	if err := os.WriteFile(filepath.Join(dist, "checksums.txt"), []byte(checksums.String()), 0600); err != nil {
		t.Fatal(err)
	}
	return dist
}

func TestNPMSplitGateAndHistoricalManifest(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required")
	}
	const code = `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync } = require("node:child_process");
const stage = require.resolve("../../scripts/release/stage-npm-splits.cjs");
const { validateSplitIndex } = require("../../scripts/release/publish-npm-splits.cjs");
const dist = process.argv[1];
const root = path.join(dist, "npm-split");
const name = "dingtalk-workspace-cli";
const main = path.join(dist, "npm", name, "package.json");
const validate = index => validateSplitIndex(JSON.parse(fs.readFileSync(main)), index);
const template = JSON.parse(fs.readFileSync("../../build/npm/package.json.tmpl", "utf8").replaceAll("__VERSION__", "1.2.3"));
const oh = "openharmony-arm64", archive = "dws-openharmony-arm64.tar.gz";
function run(manifest, flag = "1") {
  fs.mkdirSync(path.dirname(main), { recursive: true });
  fs.writeFileSync(main, JSON.stringify(manifest));
  const env = { ...process.env, DWS_STAGE_NPM_SPLITS: flag };
  if (flag === null) delete env.DWS_STAGE_NPM_SPLITS;
  execFileSync(process.execPath, [stage, dist, "1.2.3", "--main"], { env, stdio: "pipe" });
  if (flag !== "1") return JSON.parse(fs.readFileSync(main, "utf8"));
  return JSON.parse(fs.readFileSync(path.join(root, "index.json"), "utf8"));
}
for (const flag of [null, "0", "true"]) {
  const staged = run(template, flag);
  assert.ok(!("optionalDependencies" in staged));
  assert.ok(staged.dwsUpgrade.assets[archive]);
  assert.ok(!fs.existsSync(root));
}
// Execute the release and repair tag readers with the live flag inverted.
const workflow = fs.readFileSync("../../.github/workflows/release.yml", "utf8");
const readers = workflow.match(/const splits = tag\.data\.message.*\n\s*core\.setOutput\("npm_splits".*;/g);
assert.equal(readers.length, 2);
assert.ok(workflow.includes("NPM-Splits: ${process.env.NPM_SPLITS}"));
for (const source of ["needs.release-contract", "steps.authority"]) {
  assert.ok(workflow.includes('DWS_STAGE_NPM_SPLITS="${{ ' + source + '.outputs.npm_splits }}"'));
}
for (const flag of ["0", "1"]) {
  const tag = { data: { message: "Release v1.2.3\nNPM-Splits: " + flag + "\nRelease-Run: 9" } };
  const [original, repair] = readers.map(script => {
    let sealed;
    const core = { setOutput: (k, value) => { sealed = value; } };
    new Function("tag", "core", "process", script)(tag, core, { env: { LEGACY_NPM_SPLITS: flag === "1" ? "0" : "1" } });
    assert.equal(sealed, flag);
    if (process.platform === "win32" || !process.argv[2]) {
      run(template, sealed);
      return fs.readFileSync(main);
    }
    const env = { ...process.env, DWS_PACKAGE_DIST_DIR: dist, DWS_STAGE_NPM_SPLITS: sealed, DWS_PACKAGE_SOURCE_ROOT: path.resolve("../..") };
    execFileSync("sh", ["../../scripts/release/stage-npm-package.sh", "1.2.3"], { env });
    assert.equal(fs.existsSync(path.join(root, "index.json")), flag === "1");
    execFileSync(process.argv[2], ["pack", "--offline", "--ignore-scripts", "--silent", "--pack-destination", dist], { cwd: path.dirname(main) });
    return fs.readFileSync(path.join(dist, name + "-1.2.3.tgz"));
  });
  assert.deepEqual(repair, original);
}
const modern = run(template);
const pkg = JSON.parse(fs.readFileSync(main, "utf8"));
assert.ok(!pkg.os && !pkg.cpu);
assert.equal(modern.packages.length, 8);
assert.equal(Object.keys(pkg.optionalDependencies).length, 8);
for (const entry of modern.packages) {
  assert.equal(pkg.optionalDependencies[entry.name], "1.2.3");
  assert.deepEqual(pkg.dwsUpgrade.assets[entry.asset], { sha256: entry.sha256, size: entry.size });
}
validate(modern);
const stale = { ...template.optionalDependencies, [name + "-linux-x64"]: "1.2.2" };
assert.throws(() => validate(run({ ...template, optionalDependencies: stale })), /unpublished dependency/);
// Old releases include the archive but no npm split for it.
const old = run({ ...template, optionalDependencies: undefined });
assert.equal(old.packages.length, 7);
assert.deepEqual(old.packages, modern.packages.filter(p => p.directory !== oh));
assert.ok(!fs.existsSync(path.join(root, oh)));
const anchors = JSON.parse(fs.readFileSync(main, "utf8")).dwsUpgrade.assets;
assert.equal(Object.keys(anchors).length, 7);
assert.ok(!anchors[archive]);
validate(old);
assert.throws(() => validate(modern));
assert.throws(() => validate({ ...old, packages: [...old.packages.slice(1), old.packages[1]] }));
run(template);
validate(modern);
assert.throws(() => validate(old));
fs.unlinkSync(path.join(dist, archive));
assert.throws(() => run(template));
delete template.optionalDependencies[name + "-" + oh];
assert.deepEqual(run(template), old);
validate(old);
`
	npm, _ := exec.LookPath("npm")
	if out, err := exec.Command(node, "-e", code, npmSplitFixtures(t), npm).CombinedOutput(); err != nil {
		t.Fatalf("split repair: %v %s", err, out)
	}
}

func TestNPMSplitPlatformPackagesContainOnlyTheirOwnResources(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required")
	}
	dist := npmSplitFixtures(t)
	script, err := filepath.Abs("../../scripts/release/stage-npm-splits.cjs")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, script, dist, "1.2.3")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("stage: %v %s", err, out)
	}
	var index struct {
		Packages []struct{ Name, Directory, Asset string } `json:"packages"`
	}
	data, err := os.ReadFile(filepath.Join(dist, "npm-split/index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}
	if len(index.Packages) != 8 {
		t.Fatalf("packages = %d", len(index.Packages))
	}
	for _, pkg := range index.Packages {
		if pkg.Name != "dingtalk-workspace-cli-"+pkg.Directory {
			t.Fatalf("name: %s", pkg.Name)
		}
		entries, err := os.ReadDir(filepath.Join(dist, "npm-split", pkg.Directory, "assets"))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 {
			t.Fatalf("%s contains unrelated platform files", pkg.Name)
		}
		for _, entry := range entries {
			if entry.Name() != pkg.Asset && entry.Name() != "checksums.txt" {
				t.Fatalf("unexpected asset %s", entry.Name())
			}
		}
		manifestData, err := os.ReadFile(filepath.Join(dist, "npm-split", pkg.Directory, "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest map[string]any
		if err := json.Unmarshal(manifestData, &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest["scripts"] != nil {
			t.Fatal("split package has executable lifecycle scripts")
		}
		if pkg.Directory == "openharmony-arm64" && (pkg.Asset != "dws-openharmony-arm64.tar.gz" || manifest["os"].([]any)[0] != "openharmony" || manifest["cpu"].([]any)[0] != "arm64") {
			t.Fatal("wrong OpenHarmony platform mapping")
		}
		if pkg.Directory == "win32-x64" && (manifest["os"].([]any)[0] != "win32" || manifest["cpu"].([]any)[0] != "x64") {
			t.Fatal("wrong npm platform names")
		}
	}
	cmd = exec.Command(node, script, dist, "1.2.3-internal.1")
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "only public") {
		t.Fatalf("private publication target accepted: %v %s", err, out)
	}
}
