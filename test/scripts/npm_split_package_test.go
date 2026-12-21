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

func TestNPMSplitChannelVersionHelpers(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required")
	}
	const code = `
const assert = require("node:assert/strict");
const { channelTagForVersion, compareReleaseVersions } = require("../../scripts/release/publish-npm-splits.cjs");

assert.equal(channelTagForVersion("1.0.74"), "latest");
assert.equal(channelTagForVersion("0.0.1"), "latest");
assert.equal(channelTagForVersion("1.0.74-beta.1"), "beta");
assert.equal(channelTagForVersion("1.0.74-beta.12"), "beta");
for (const invalid of ["v1.0.74", "0.0.0-stage", "1.0.74-beta.0", "1.0.74-alpha.1", "01.0.0", "", null, 123]) {
  assert.throws(() => channelTagForVersion(invalid), /unsupported release version/);
}

assert.equal(compareReleaseVersions("1.0.74", "1.0.70"), 1);
assert.equal(compareReleaseVersions("1.0.70", "1.0.74"), -1);
assert.equal(compareReleaseVersions("1.0.74", "1.0.74"), 0);
assert.equal(compareReleaseVersions("1.10.0", "1.2.9"), 1);
assert.equal(compareReleaseVersions("2.0.0-beta.1", "1.99.99"), 1);
assert.equal(compareReleaseVersions("1.0.74", "1.0.74-beta.99"), 1);
assert.equal(compareReleaseVersions("1.0.74-beta.99", "1.0.74"), -1);
assert.equal(compareReleaseVersions("1.0.74-beta.10", "1.0.74-beta.2"), 1);
assert.equal(compareReleaseVersions("1.0.74-beta.2", "1.0.74-beta.10"), -1);
assert.equal(compareReleaseVersions("1.0.74-beta.3", "1.0.74-beta.3"), 0);
for (const [left, right] of [
  ["1.0.74", "0.0.0-stage"],
  ["0.0.0-stage", "1.0.74"],
  ["1.0.74", "1.0.74-rc.1"],
  ["v1.0.74", "1.0.74"],
  ["1.0.74", ""],
  ["1.0.74", null],
]) {
  assert.throws(() => compareReleaseVersions(left, right), /unsupported release version/);
}
`
	if out, err := exec.Command(node, "-e", code).CombinedOutput(); err != nil {
		t.Fatalf("channel version helpers: %v %s", err, out)
	}
}

func TestNPMSplitPublishAdvancesChannelDistTags(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node required")
	}
	const code = `
const assert = require("node:assert/strict");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const { execFileSync, spawnSync } = require("node:child_process");

const stageScript = require.resolve("../../scripts/release/stage-npm-splits.cjs");
const publishScript = require.resolve("../../scripts/release/publish-npm-splits.cjs");
const templatePath = path.resolve("../../build/npm/package.json.tmpl");
const baseDist = process.argv[1];
const workRoot = process.argv[2];

const fakeNpmCli = path.join(workRoot, "npm-cli.js");
fs.writeFileSync(fakeNpmCli, ` + "`" + `
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");

const args = process.argv.slice(2);
const statePath = process.env.FAKE_NPM_STATE;
const logPath = process.env.FAKE_NPM_LOG;
fs.appendFileSync(logPath, JSON.stringify(args) + "\\n");

function readState() {
  return JSON.parse(fs.readFileSync(statePath, "utf8"));
}
function writeState(state) {
  fs.writeFileSync(statePath, JSON.stringify(state, null, 2));
}
function integrityFor(name, version, asset) {
  const payload = JSON.stringify({ name, version, asset });
  return "sha512-" + crypto.createHash("sha512").update(payload).digest("base64");
}

const cmd = args[0];
if (cmd === "pack") {
  const dir = args[1];
  const destIdx = args.indexOf("--pack-destination");
  const dest = destIdx >= 0 ? args[destIdx + 1] : process.cwd();
  const manifest = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8"));
  const asset = manifest.dwsUpgrade.asset;
  const filename = manifest.name + "-" + manifest.version + ".tgz";
  const payload = JSON.stringify({ name: manifest.name, version: manifest.version, asset });
  const integrity = integrityFor(manifest.name, manifest.version, asset);
  fs.writeFileSync(path.join(dest, filename), payload);
  process.stdout.write(JSON.stringify([{
    filename,
    integrity,
    files: [
      { path: "package.json" },
      { path: "assets/checksums.txt" },
      { path: "assets/" + asset },
    ],
  }]));
  process.exit(0);
}

if (cmd === "view") {
  const state = readState();
  const target = args[1];
  const field = args[2];
  if (field === "dist.integrity") {
    const mode = state.failVerify?.[target];
    if (mode === "E500") {
      process.stderr.write("npm error code E500\\n");
      process.exit(1);
    }
    if (Object.prototype.hasOwnProperty.call(state.published || {}, target)) {
      const value = mode === "mismatch" ? "sha512-corrupted" : state.published[target];
      process.stdout.write(JSON.stringify(value));
      process.exit(0);
    }
    process.stdout.write(JSON.stringify({ error: { code: "E404" } }));
    process.exit(1);
  }
  if (field === "dist-tags") {
    const mode = state.failViewDistTags?.[target];
    if (mode === "E500") {
      process.stdout.write(JSON.stringify({ error: { code: "E500" } }));
      process.exit(1);
    }
    if (mode === "array") {
      process.stdout.write(JSON.stringify(["1.0.70"]));
      process.exit(0);
    }
    if (mode === "null") {
      process.stdout.write("null");
      process.exit(0);
    }
    if (mode === "invalid-json") {
      process.stdout.write("{broken");
      process.exit(0);
    }
    process.stdout.write(JSON.stringify((state.distTags && state.distTags[target]) || {}));
    process.exit(0);
  }
  process.stderr.write("unexpected npm view: " + args.join(" ") + "\\n");
  process.exit(1);
}

if (cmd === "publish") {
  const state = readState();
  const tarball = args[1];
  const tagIdx = args.indexOf("--tag");
  const tag = tagIdx >= 0 ? args[tagIdx + 1] : "latest";
  const payload = JSON.parse(fs.readFileSync(tarball, "utf8"));
  const spec = payload.name + "@" + payload.version;
  if (state.failPublish?.[spec]) {
    process.stderr.write("npm error code " + state.failPublish[spec] + "\\n");
    process.exit(1);
  }
  state.published = state.published || {};
  state.distTags = state.distTags || {};
  state.published[spec] = integrityFor(payload.name, payload.version, payload.asset);
  state.distTags[payload.name] = state.distTags[payload.name] || {};
  state.distTags[payload.name][tag] = payload.version;
  writeState(state);
  process.exit(0);
}

if (cmd === "dist-tag" && args[1] === "add") {
  const state = readState();
  const spec = args[2];
  const tag = args[3];
  if (state.failDistTagAdd?.[spec]) {
    process.stderr.write("npm error code " + state.failDistTagAdd[spec] + "\\n");
    process.exit(1);
  }
  const at = spec.lastIndexOf("@");
  const pkg = spec.slice(0, at);
  const ver = spec.slice(at + 1);
  state.distTags = state.distTags || {};
  state.distTags[pkg] = state.distTags[pkg] || {};
  state.distTags[pkg][tag] = ver;
  writeState(state);
  process.exit(0);
}

process.stderr.write("unsupported fake npm args: " + args.join(" ") + "\\n");
process.exit(1);
` + "`" + `);

const fakeBin = path.join(workRoot, "bin");
fs.mkdirSync(fakeBin, { recursive: true });
if (process.platform !== "win32") {
  const shim = path.join(fakeBin, "npm");
  fs.writeFileSync(shim, "#!/bin/sh\nexec " + JSON.stringify(process.execPath) + " " + JSON.stringify(fakeNpmCli) + ' "$@"\n', { mode: 0o755 });
}

function integrityFor(entry, version) {
  const payload = JSON.stringify({ name: entry.name, version, asset: entry.asset });
  return "sha512-" + crypto.createHash("sha512").update(payload).digest("base64");
}

function stageCase(name, version, { historical7 = false } = {}) {
  const dist = path.join(workRoot, name);
  fs.cpSync(baseDist, dist, { recursive: true });
  const mainDir = path.join(dist, "npm", "dingtalk-workspace-cli");
  fs.mkdirSync(mainDir, { recursive: true });
  const manifest = JSON.parse(fs.readFileSync(templatePath, "utf8").replaceAll("__VERSION__", version));
  if (historical7) {
    delete manifest.optionalDependencies["dingtalk-workspace-cli-openharmony-arm64"];
  }
  fs.writeFileSync(path.join(mainDir, "package.json"), JSON.stringify(manifest));
  execFileSync(process.execPath, [stageScript, dist, version, "--main"], {
    env: { ...process.env, DWS_STAGE_NPM_SPLITS: "1" },
    stdio: "pipe",
  });
  const splitRoot = path.join(dist, "npm-split");
  const index = JSON.parse(fs.readFileSync(path.join(splitRoot, "index.json"), "utf8"));
  return { dist, splitRoot, index };
}

function runPublish(name, version, initialState, opts = {}) {
  const { splitRoot, index } = stageCase(name, version, opts);
  const statePath = path.join(workRoot, name + ".state.json");
  const logPath = path.join(workRoot, name + ".log.jsonl");
  const state = typeof initialState === "function" ? initialState(index) : initialState;
  fs.writeFileSync(statePath, JSON.stringify(state, null, 2));
  fs.writeFileSync(logPath, "");
  const env = {
    ...process.env,
    FAKE_NPM_STATE: statePath,
    FAKE_NPM_LOG: logPath,
  };
  if (process.platform === "win32") {
    env.npm_execpath = fakeNpmCli;
  } else {
    env.PATH = fakeBin + path.delimiter + (process.env.PATH || "");
    delete env.npm_execpath;
  }
  const result = spawnSync(process.execPath, [publishScript, splitRoot, "--publish"], {
    env,
    encoding: "utf8",
  });
  const calls = fs.readFileSync(logPath, "utf8").trim().split("\n").filter(Boolean).map(line => JSON.parse(line));
  const finalState = JSON.parse(fs.readFileSync(statePath, "utf8"));
  return { result, calls, finalState, index };
}

// 1. Stable release: all 8 packages publish+verify before any dist-tag add, then advance latest (including 1.0.70, 1.0.72, 0.0.0-stage).
{
  const { result, calls, finalState, index } = runPublish("stable-advance", "1.0.74", (idx) => {
    const distTags = {};
    for (const entry of idx.packages) {
      let current = "1.0.70";
      if (entry.directory === "openharmony-arm64") current = "1.0.72";
      if (entry.directory === "skills") current = "0.0.0-stage";
      distTags[entry.name] = { latest: current };
    }
    return { published: {}, distTags };
  });
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.equal(index.packages.length, 8);
  const publishCalls = calls.filter(c => c[0] === "publish");
  const distTagCalls = calls.filter(c => c[0] === "dist-tag" && c[1] === "add");
  assert.equal(publishCalls.length, 8);
  assert.equal(distTagCalls.length, 8);
  for (const call of publishCalls) {
    assert.ok(call.includes("--tag") && call.includes("release-1.0.74"), "publish must keep release-VERSION tag");
  }
  const lastPublishOrVerifyIdx = Math.max(
    ...calls.map((c, i) => (c[0] === "publish" || (c[0] === "view" && c[2] === "dist.integrity")) ? i : -1)
  );
  const firstDistTagViewOrAddIdx = calls.findIndex(c => (c[0] === "view" && c[2] === "dist-tags") || c[0] === "dist-tag");
  assert.ok(lastPublishOrVerifyIdx >= 0 && firstDistTagViewOrAddIdx > lastPublishOrVerifyIdx,
    "all publish and integrity checks must finish before dist-tag phase starts");
  for (const entry of index.packages) {
    assert.ok(distTagCalls.some(c =>
      c[2] === entry.name + "@1.0.74" && c[3] === "latest" && c[4] === "--registry" && c[5] === "https://registry.npmjs.org"
    ), "missing dist-tag add latest for " + entry.name);
    assert.equal(finalState.distTags[entry.name].latest, "1.0.74");
    assert.equal(finalState.distTags[entry.name].beta, undefined);
  }
}

// 2. Beta release: advances beta (both missing beta and older beta), never touches latest.
{
  const { result, calls, finalState, index } = runPublish("beta-advance", "1.0.74-beta.1", (idx) => {
    const distTags = {};
    idx.packages.forEach((entry, i) => {
      distTags[entry.name] = i < 4 ? { latest: "1.0.73" } : { latest: "1.0.73", beta: "1.0.73-beta.3" };
    });
    return { published: {}, distTags };
  });
  assert.equal(result.status, 0, result.stderr + result.stdout);
  const distTagCalls = calls.filter(c => c[0] === "dist-tag" && c[1] === "add");
  assert.equal(distTagCalls.length, 8);
  assert.equal(distTagCalls.filter(c => c[3] === "latest").length, 0, "beta must never modify latest");
  for (const entry of index.packages) {
    assert.ok(distTagCalls.some(c => c[2] === entry.name + "@1.0.74-beta.1" && c[3] === "beta"));
    assert.equal(finalState.distTags[entry.name].latest, "1.0.73");
    assert.equal(finalState.distTags[entry.name].beta, "1.0.74-beta.1");
  }
}

// 3a. No downgrade on repair-npm stable backfill (1.0.72 when latest=1.0.74).
{
  const { result, calls, finalState, index } = runPublish("no-downgrade-stable", "1.0.72", (idx) => ({
    published: {},
    distTags: Object.fromEntries(idx.packages.map(e => [e.name, { latest: "1.0.74" }])),
  }));
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.equal(calls.filter(c => c[0] === "dist-tag").length, 0);
  assert.match(result.stdout, /already points to newer 1\.0\.74/);
  for (const entry of index.packages) {
    assert.equal(finalState.distTags[entry.name].latest, "1.0.74");
  }
}

// 3b. No downgrade on repair-npm beta backfill (1.0.74-beta.2 when beta=1.0.75-beta.1 or 1.0.74-beta.10).
{
  const { result, calls, finalState, index } = runPublish("no-downgrade-beta", "1.0.74-beta.2", (idx) => ({
    published: {},
    distTags: Object.fromEntries(idx.packages.map((e, i) => [e.name, { latest: "1.0.74", beta: i < 4 ? "1.0.75-beta.1" : "1.0.74-beta.10" }])),
  }));
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.equal(calls.filter(c => c[0] === "dist-tag").length, 0);
  index.packages.forEach((entry, i) => {
    assert.equal(finalState.distTags[entry.name].beta, i < 4 ? "1.0.75-beta.1" : "1.0.74-beta.10");
  });
}

// 3c. Historical 7-package split release still advances all 7 packages cleanly.
{
  const { result, calls, finalState, index } = runPublish("historical-7-packages", "1.0.72", (idx) => ({
    published: {},
    distTags: Object.fromEntries(idx.packages.map(e => [e.name, { latest: "1.0.70" }])),
  }), { historical7: true });
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.equal(index.packages.length, 7);
  assert.equal(calls.filter(c => c[0] === "dist-tag" && c[1] === "add").length, 7);
  for (const entry of index.packages) {
    assert.equal(finalState.distTags[entry.name].latest, "1.0.72");
  }
}

// 4. Idempotent rerun: already published packages skip npm publish, lagging tags advance, up-to-date tags skip.
{
  const { result, calls, finalState, index } = runPublish("idempotent-catchup", "1.0.74", (idx) => {
    const published = {};
    const distTags = {};
    idx.packages.forEach((entry, i) => {
      published[entry.name + "@1.0.74"] = integrityFor(entry, "1.0.74");
      distTags[entry.name] = { latest: i < 4 ? "1.0.70" : "1.0.74" };
    });
    return { published, distTags };
  });
  assert.equal(result.status, 0, result.stderr + result.stdout);
  assert.equal(calls.filter(c => c[0] === "publish").length, 0, "already published packages must not republish");
  const distTagCalls = calls.filter(c => c[0] === "dist-tag" && c[1] === "add");
  assert.equal(distTagCalls.length, 4, "only lagging packages should advance dist-tag");
  for (let i = 0; i < 4; i++) {
    assert.ok(distTagCalls.some(c => c[2] === index.packages[i].name + "@1.0.74" && c[3] === "latest"));
  }
  for (const entry of index.packages) {
    assert.equal(finalState.distTags[entry.name].latest, "1.0.74");
  }
}

// 5a. Failure barrier: if one package fails publish, zero dist-tag adds happen for already-published packages.
{
  const { result, calls } = runPublish("fail-publish-barrier", "1.0.74", (idx) => ({
    published: {},
    distTags: Object.fromEntries(idx.packages.map(e => [e.name, { latest: "1.0.70" }])),
    failPublish: { [idx.packages[2].name + "@1.0.74"]: "E403" },
  }));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /npm error code E403/);
  assert.match(result.stderr, /publication failed/);
  assert.equal(calls.filter(c => c[0] === "dist-tag").length, 0);
}

// 5b. Failure barrier: if one package fails integrity verification, zero dist-tag adds happen.
{
  const { result, calls } = runPublish("fail-integrity-barrier", "1.0.74", (idx) => ({
    published: {},
    distTags: Object.fromEntries(idx.packages.map(e => [e.name, { latest: "1.0.70" }])),
    failVerify: { [idx.packages[2].name + "@1.0.74"]: "mismatch" },
  }));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /published package differs/);
  assert.equal(calls.filter(c => c[0] === "dist-tag").length, 0);
}

// 5c. Fail closed on unparseable current dist-tag (non-0.0.0-stage and empty string).
for (const [label, badTag] of [["invalid-semver", "1.0.70-rc.1"], ["empty-tag", ""]]) {
  const { result, calls } = runPublish("fail-bad-current-" + label, "1.0.74", (idx) => ({
    published: Object.fromEntries(idx.packages.map(e => [e.name + "@1.0.74", integrityFor(e, "1.0.74")])),
    distTags: Object.fromEntries(idx.packages.map((e, i) => [e.name, { latest: i === 0 ? badTag : "1.0.70" }])),
  }));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /refusing unsafe dist-tag latest transition/);
  assert.equal(calls.filter(c => c[0] === "dist-tag").length, 0);
}

// 5d. Fail closed when npm view dist-tags exits non-zero or returns non-object JSON.
for (const [label, mode, pattern] of [
  ["view-error", "E500", /cannot inspect dist-tags.*E500/],
  ["view-array", "array", /npm returned invalid dist-tags/],
  ["view-null", "null", /npm returned invalid dist-tags/],
  ["view-broken-json", "invalid-json", /npm returned invalid JSON/],
]) {
  const { result, calls } = runPublish("fail-" + label, "1.0.74", (idx) => ({
    published: Object.fromEntries(idx.packages.map(e => [e.name + "@1.0.74", integrityFor(e, "1.0.74")])),
    distTags: Object.fromEntries(idx.packages.map(e => [e.name, { latest: "1.0.70" }])),
    failViewDistTags: { [idx.packages[0].name]: mode },
  }));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, pattern);
  assert.equal(calls.filter(c => c[0] === "dist-tag").length, 0);
}

// 5e. Fail closed when npm dist-tag add exits non-zero, surfacing error code.
{
  const { result } = runPublish("fail-dist-tag-add", "1.0.74", (idx) => ({
    published: Object.fromEntries(idx.packages.map(e => [e.name + "@1.0.74", integrityFor(e, "1.0.74")])),
    distTags: Object.fromEntries(idx.packages.map(e => [e.name, { latest: "1.0.70" }])),
    failDistTagAdd: { [idx.packages[1].name + "@1.0.74"]: "E403" },
  }));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /dist-tag update failed.*E403/);
}
`
	if out, err := exec.Command(node, "-e", code, npmSplitFixtures(t), t.TempDir()).CombinedOutput(); err != nil {
		t.Fatalf("split publish dist-tag progression: %v\n%s", err, out)
	}
}
