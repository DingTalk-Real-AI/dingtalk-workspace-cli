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

func TestNPMSplitHistoricalRepairUsesFrozenManifest(t *testing.T) {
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
const template = JSON.parse(fs.readFileSync("../../build/npm/package.json.tmpl", "utf8").replaceAll("__VERSION__", "1.2.3"));
const oh = "openharmony-arm64";
const archive = "dws-openharmony-arm64.tar.gz";
function run(manifest) {
  fs.mkdirSync(path.dirname(main), { recursive: true });
  fs.writeFileSync(main, JSON.stringify(manifest));
  execFileSync(process.execPath, [stage, dist, "1.2.3", "--main"], { env: { ...process.env, DWS_STAGE_NPM_SPLITS: "1" } });
  return JSON.parse(fs.readFileSync(path.join(root, "index.json"), "utf8"));
}
const modern = run(template);
assert.equal(modern.packages.length, 8);
const legacy = { ...template };
delete legacy.optionalDependencies;
const old = run(legacy); // The frozen release also contains a non-npm OpenHarmony archive.
assert.equal(old.packages.length, 7);
assert.deepEqual(old.packages, modern.packages.filter(p => p.directory !== oh));
assert.ok(!fs.existsSync(path.join(root, oh)));
const anchors = JSON.parse(fs.readFileSync(main, "utf8")).dwsUpgrade.assets;
assert.equal(Object.keys(anchors).length, 7);
assert.ok(!anchors[archive]);
validateSplitIndex(root, old);
assert.throws(() => validateSplitIndex(root, modern));
assert.throws(() => validateSplitIndex(root, { ...old, packages: modern.packages.slice(1) }));
assert.throws(() => validateSplitIndex(root, { ...old, packages: [...old.packages.slice(1), old.packages[1]] }));
run(template);
validateSplitIndex(root, modern);
assert.throws(() => validateSplitIndex(root, old));
assert.throws(() => validateSplitIndex(root, { ...modern, version: "1.2.4" }));
const swapped = JSON.parse(JSON.stringify(modern));
swapped.packages[0].sha256 = "0".repeat(64);
assert.throws(() => validateSplitIndex(root, swapped));
fs.unlinkSync(path.join(dist, archive));
assert.throws(() => run(template));
delete template.optionalDependencies[name + "-" + oh];
assert.deepEqual(run(template), old);
validateSplitIndex(root, old);
`
	if out, err := exec.Command(node, "-e", code, npmSplitFixtures(t)).CombinedOutput(); err != nil {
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
	mainRoot := filepath.Join(dist, "npm", "dingtalk-workspace-cli")
	template := readTextFile(t, "../../build/npm/package.json.tmpl")
	mainPath := filepath.Join(mainRoot, "package.json")
	mustWriteFile(t, mainPath, []byte(strings.ReplaceAll(template, "__VERSION__", "1.2.3")), 0o644)
	t.Setenv("DWS_STAGE_NPM_SPLITS", "1")
	cmd := exec.Command(node, script, dist, "1.2.3", "--main")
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
	var main struct {
		OS, CPU              []string
		OptionalDependencies map[string]string
		DWSUpgrade           struct {
			Assets map[string]struct {
				SHA256 string
				Size   int
			}
		}
	}
	if err := json.Unmarshal([]byte(readTextFile(t, mainPath)), &main); err != nil {
		t.Fatal(err)
	}
	if main.OS != nil || main.CPU != nil || len(main.OptionalDependencies) != 8 || len(main.DWSUpgrade.Assets) != 8 {
		t.Fatalf("unexpected main manifest: %+v", main)
	}
	if len(index.Packages) != 8 {
		t.Fatalf("packages = %d", len(index.Packages))
	}
	for _, pkg := range index.Packages {
		data := []byte("fixture for " + pkg.Asset)
		anchor := main.DWSUpgrade.Assets[pkg.Asset]
		if anchor.Size != len(data) || anchor.SHA256 != fmt.Sprintf("%x", sha256.Sum256(data)) || main.OptionalDependencies[pkg.Name] != "1.2.3" {
			t.Fatalf("missing exact dependency or resource anchor for %s", pkg.Name)
		}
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

func TestNPMSplitDistTagAdvancement(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required")
	}
	script, err := filepath.Abs("../../scripts/release/publish-npm-splits.cjs")
	if err != nil {
		t.Fatal(err)
	}
	const code = `
const assert = require("node:assert/strict");
const { advanceChannel } = require(process.argv[1]);
const registry = "https://registry.npmjs.org";
const name = "dingtalk-workspace-cli-openharmony-arm64";
function scenario(version, existing, expected, mode = "") {
  const tags = { ...existing, ["release-" + version]: version };
  const writes = [];
  const run = args => {
    assert.equal(args[args.indexOf("--registry") + 1], registry);
    if (args[0] === "view") {
      assert.deepEqual(args.slice(0, 3), ["view", name + "@" + version, "dist-tags"]);
      assert.ok(args.includes("--prefer-online"));
      if (mode === "read-error") return { status: 1 };
      return { status: 0, stdout: JSON.stringify(tags) };
    }
    assert.deepEqual(args.slice(0, 3), ["dist-tag", "add", name + "@" + version]);
    writes.push(args[3]);
    if (mode === "write-error") return { status: 1 };
    if (mode !== "stale") tags[args[3]] = version;
    return { status: 0 };
  };
  advanceChannel({ version, registry }, name, ".", run);
  assert.deepEqual(writes, expected);
  assert.deepEqual(tags, { ...existing, ["release-" + version]: version, ...(expected.length ? { [expected[0]]: version } : {}) });
}
scenario("1.10.0", { latest: "1.9.99", beta: "1.11.0-beta.1" }, ["latest"]);
scenario("1.2.3", { latest: "1.2.3" }, []);
scenario("1.2.3", { latest: "2.0.0" }, []);
scenario("1.2.3", {}, ["latest"]);
scenario("1.2.3-beta.10", { latest: "1.2.2", beta: "1.2.3-beta.9" }, ["beta"]);
scenario("1.2.3-beta.1", { latest: "1.0.0" }, ["beta"]);
scenario("1.2.3-beta.2", { beta: "1.2.3-beta.10" }, []);
scenario("1.2.3-beta.1", { beta: "1.2.3" }, []);
scenario("1.2.3-beta.1", { beta: "1.2.3-beta.1" }, []);
assert.throws(() => scenario("1.2.3", { latest: "unknown" }, []), /unexpected/);
for (const mode of ["read-error", "write-error", "stale"]) {
  assert.throws(() => scenario("1.2.3", { latest: "1.2.2" }, [], mode), /cannot|unconfirmed/);
}
`
	if out, err := exec.Command(node, "-e", code, script).CombinedOutput(); err != nil {
		t.Fatalf("split dist-tags: %v %s", err, out)
	}
}
