#!/usr/bin/env node
"use strict";

// Additional data-only packages, anchored by the official main manifest.
const fs = require("fs");
const path = require("path");
const crypto = require("crypto");

const prefix = "dingtalk-workspace-cli";

// Historical templates can include the archive without declaring its split.
const hasOpenHarmony = main => `${prefix}-openharmony-arm64` in (main.optionalDependencies || {});

function splitAssets(main) {
  const platforms = [
    ["darwin", "arm64", "darwin", "arm64"], ["darwin", "amd64", "darwin", "x64"],
    ["linux", "arm64", "linux", "arm64"], ["linux", "amd64", "linux", "x64"],
    ...(!main || hasOpenHarmony(main) ? [["openharmony", "arm64", "openharmony", "arm64"]] : []),
    ["windows", "arm64", "win32", "arm64"], ["windows", "amd64", "win32", "x64"],
  ];
  const assets = platforms.map(([goos, goarch, os, cpu]) => ({
    file: `dws-${goos}-${goarch}.${goos === "windows" ? "zip" : "tar.gz"}`,
    suffix: `${os}-${cpu}`, os, cpu,
  }));
  assets.push({ file: "dws-skills.zip", suffix: "skills" });
  return assets;
}

function releaseAssets(dist, main, onlyPresent = false) {
  const assets = splitAssets(main);
  const checksumText = fs.readFileSync(path.join(dist, "checksums.txt"), "utf8");
  const hashes = checksumText.trim().split(/\r?\n/).map(line => line.trim().split(/\s+/));
  return assets.filter(asset => !onlyPresent || fs.existsSync(path.join(dist, asset.file))).map(asset => {
    const data = fs.readFileSync(path.join(dist, asset.file));
    const sha256 = crypto.createHash("sha256").update(data).digest("hex");
    const matches = hashes.filter(([, filename]) => filename === asset.file);
    if (matches.length !== 1 || sha256 !== matches[0][0].toLowerCase()) throw new Error(`checksum mismatch: ${asset.file}`);
    return { ...asset, data, sha256 };
  });
}

function anchorMain(dist) {
  const filename = path.join(dist, "npm", prefix, "package.json");
  const manifest = JSON.parse(fs.readFileSync(filename, "utf8"));
  // Frozen releases without the capability marker must pack byte-for-byte as
  // before. Never retrofit new metadata into an already published version.
  if (!Object.prototype.hasOwnProperty.call(manifest, "dwsUpgrade")) return false;
  if (manifest.dwsUpgrade.format !== 1 || manifest.dwsUpgrade.edition !== "public") throw new Error("unsupported main upgrade manifest");
  manifest.dwsUpgrade.assets = Object.fromEntries(releaseAssets(dist, manifest, true).map(asset =>
    [asset.file, { sha256: asset.sha256, size: asset.data.length }]));
  // Keep the fallback anchors, but never request versions we won't publish.
  if (process.env.DWS_STAGE_NPM_SPLITS !== "1") delete manifest.optionalDependencies;
  fs.writeFileSync(filename, JSON.stringify(manifest, null, 2) + "\n");
  return true;
}

// Standalone staging of raw release assets has no frozen main template.
function readMain(dist) {
  const file = path.join(dist, "npm", prefix, "package.json");
  return fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, "utf8")) : null;
}

function stage(dist, version) {
  if (!/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-beta\.[1-9]\d*)?$/.test(version)) {
    throw new Error("only public stable and beta versions can be staged");
  }
  const registry = "https://registry.npmjs.org";
  const main = readMain(dist);
  const prepared = releaseAssets(dist, main);
  // Validate every input before replacing any previous staging output.
  const root = path.join(dist, "npm-split");
  if (main && !hasOpenHarmony(main)) fs.rmSync(path.join(root, "openharmony-arm64"), { recursive: true, force: true });
  fs.mkdirSync(root, { recursive: true });
  const packages = [];
  for (const asset of prepared) {
    const name = `${prefix}-${asset.suffix}`;
    const dir = path.join(root, asset.suffix);
    fs.rmSync(dir, { recursive: true, force: true });
    fs.mkdirSync(path.join(dir, "assets"), { recursive: true });
    fs.writeFileSync(path.join(dir, "assets", asset.file), asset.data);
    fs.writeFileSync(path.join(dir, "assets", "checksums.txt"), `${asset.sha256}  ${asset.file}\n`);
    const manifest = {
      name, version, description: `DWS upgrade resource: ${asset.suffix}`,
      license: "Apache-2.0", files: ["assets"],
      repository: { type: "git", url: "git+https://github.com/DingTalk-Real-AI/dingtalk-workspace-cli.git" },
      ...(asset.os ? { os: [asset.os], cpu: [asset.cpu] } : {}),
      publishConfig: { registry, access: "public" },
      dwsUpgrade: { format: 1, edition: "public", asset: asset.file, sha256: asset.sha256, size: asset.data.length },
    };
    fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify(manifest, null, 2) + "\n");
    packages.push({ name, directory: asset.suffix, asset: asset.file, sha256: asset.sha256, size: asset.data.length });
  }
  const index = { format: 1, version, prefix, registry, edition: "public", packages };
  fs.writeFileSync(path.join(root, "index.json"), JSON.stringify(index, null, 2) + "\n");
  return index;
}

if (require.main === module) {
  try {
    const [dist, rawVersion, mode] = process.argv.slice(2);
    if (!dist || !rawVersion) throw new Error("usage: stage-npm-splits.cjs <dist> <version>");
    const version = rawVersion.replace(/^v/, "");
    if (mode === "--main") {
      if (!anchorMain(path.resolve(dist))) {
        process.stdout.write("Historical main package: preserving manifest and skipping split publication\n");
      } else if (process.env.DWS_STAGE_NPM_SPLITS === "1") {
        stage(path.resolve(dist), version);
      }
    } else {
      const index = stage(path.resolve(dist), version);
      process.stdout.write(`Staged ${index.packages.length} split packages for ${version}\n`);
    }
  } catch (error) { process.stderr.write(error.message + "\n"); process.exitCode = 1; }
}
module.exports = { stage, anchorMain, splitAssets, readMain };
