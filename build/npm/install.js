#!/usr/bin/env node

"use strict";

const fs = require("node:fs");
const crypto = require("node:crypto");
const zlib = require("node:zlib");
const os = require("os");
const path = require("path");
const childProcess = require("child_process");

// Exact vercel-labs/skills registry at the reference revision: 76 Agent IDs,
// including canonical-direct and no-global-directory entries. The resolver
// below intentionally deduplicates shared effective roots only after this
// authoritative enumeration has been classified.
const UPSTREAM_AGENTS = [
  ["aider-desk", false, ".aider-desk/skills"],
  ["amp", true, ".config/agents/skills"],
  ["antigravity", true, ".gemini/antigravity/skills"],
  ["antigravity-cli", true, ".gemini/antigravity-cli/skills"],
  ["astrbot", false, ".astrbot/data/skills"],
  ["autohand-code", false, ".autohand/skills"],
  ["augment", false, ".augment/skills"], ["bob", false, ".bob/skills"],
  ["claude-code", false, ".claude/skills"], ["openclaw", false, ".openclaw/skills"],
  ["cline", true, ".agents/skills"], ["codearts-agent", false, ".codeartsdoer/skills"],
  ["codebuddy", false, ".codebuddy/skills"], ["codemaker", false, ".codemaker/skills"],
  ["codestudio", false, ".codestudio/skills"], ["codex", true, ".codex/skills"],
  ["command-code", false, ".commandcode/skills"], ["continue", false, ".continue/skills"],
  ["cortex", false, ".snowflake/cortex/skills"], ["crush", false, ".config/crush/skills"],
  ["cursor", true, ".cursor/skills"], ["deepagents", true, ".deepagents/agent/skills"],
  ["devin", false, ".config/devin/skills"], ["dexto", true, ".agents/skills"],
  ["droid", false, ".factory/skills"], ["eve", false, null],
  ["firebender", true, ".firebender/skills"], ["forgecode", false, ".forge/skills"],
  ["gemini-cli", true, ".gemini/skills"], ["github-copilot", true, ".copilot/skills"],
  ["goose", false, ".config/goose/skills"], ["grok", false, ".grok/skills"],
  ["hermes-agent", false, ".hermes/skills"], ["inference-sh", false, ".inferencesh/skills"],
  ["jazz", false, ".jazz/skills"], ["junie", false, ".junie/skills"],
  ["iflow-cli", false, ".iflow/skills"], ["kilo", false, ".kilocode/skills"],
  ["kimchi", false, ".config/kimchi/harness/skills"], ["kimi-code-cli", true, ".agents/skills"],
  ["kiro-cli", false, ".kiro/skills"], ["kode", false, ".kode/skills"],
  ["lingma", false, ".lingma/skills"], ["loaf", true, ".agents/skills"],
  ["mcpjam", false, ".mcpjam/skills"], ["minimax-code", false, ".minimax/skills"],
  ["mistral-vibe", false, ".vibe/skills"], ["moxby", false, ".moxby/skills"],
  ["mux", false, ".mux/skills"], ["opencode", true, ".config/opencode/skills"],
  ["openhands", false, ".openhands/skills"], ["ona", false, ".ona/skills"],
  ["pi", false, ".pi/agent/skills"], ["qoder", false, ".qoder/skills"],
  ["qoder-cn", false, ".qoder-cn/skills"], ["qwen-code", false, ".qwen/skills"],
  ["replit", true, ".config/agents/skills"], ["reasonix", false, ".reasonix/skills"],
  ["rovodev", false, ".rovodev/skills"], ["roo", false, ".roo/skills"],
  ["tabnine-cli", false, ".tabnine/agent/skills"], ["terramind", false, ".terramind/skills"],
  ["tinycloud", false, ".tinycloud/skills"], ["trae", false, ".trae/skills"],
  ["trae-cn", false, ".trae-cn/skills"], ["warp", true, ".agents/skills"],
  ["windsurf", false, ".codeium/windsurf/skills"], ["zed", true, ".agents/skills"],
  ["zcode", false, ".zcode/skills"], ["zencoder", false, ".zencoder/skills"],
  ["zenflow", false, ".zencoder/skills"], ["neovate", false, ".neovate/skills"],
  ["pochi", false, ".pochi/skills"], ["promptscript", true, null],
  ["adal", false, ".adal/skills"], ["universal", true, ".config/agents/skills"],
].map(([id, universal, agentDir]) => ({ id, universal, agentDir }));

// Paths emitted by beta.6 or older DWS installers that do not correspond to
// the upstream registry. They are cleanup-only migration targets.
const LEGACY_UNIVERSAL_AGENT_DIRS = [
  ".github/skills", ".windsurf/skills", ".cline/skills", ".amp/skills",
];

function openClawSkillsDir(homeDir) {
  for (const name of [".openclaw", ".clawdbot", ".moltbot"]) {
    const root = path.join(homeDir, name);
    if (fs.existsSync(root)) return path.join(root, "skills");
  }
  return path.join(homeDir, ".openclaw", "skills");
}

function resolvedAgentTargets(homeDir) {
  const xdgConfigHome = (process.env.XDG_CONFIG_HOME || "").trim() || path.join(homeDir, ".config");
  const workbuddyConfig = (process.env.WORKBUDDY_CONFIG_DIR || "").replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
  const targets = [
    ...UPSTREAM_AGENTS.filter(({ agentDir }) => agentDir && agentDir !== ".agents/skills"),
    // DWS compatibility targets absent from upstream's registry.
    { id: "dws-qoderwork", agentDir: ".qoderwork/skills", universal: false, extension: true },
    { id: "dws-workbuddy", agentDir: ".workbuddy/skills", universal: false, extension: true },
    ...LEGACY_UNIVERSAL_AGENT_DIRS.map((agentDir) => ({ agentDir, universal: true, legacy: true })),
  ].map((target) => {
    const { agentDir } = target;
    let baseDir = path.join(homeDir, agentDir);
    if (agentDir === ".workbuddy/skills" && workbuddyConfig) {
      baseDir = path.join(workbuddyConfig, "skills");
    } else if (agentDir === ".claude/skills" && (process.env.CLAUDE_CONFIG_DIR || "").trim()) {
      baseDir = path.join(process.env.CLAUDE_CONFIG_DIR.trim(), "skills");
    } else if (agentDir === ".codex/skills" && (process.env.CODEX_HOME || "").trim()) {
      baseDir = path.join(process.env.CODEX_HOME.trim(), "skills");
    } else if (agentDir === ".hermes/skills" && (process.env.HERMES_HOME || "").trim()) {
      baseDir = path.join(process.env.HERMES_HOME.trim(), "skills");
    } else if (agentDir === ".autohand/skills" && (process.env.AUTOHAND_HOME || "").trim()) {
      baseDir = path.join(process.env.AUTOHAND_HOME.trim(), "skills");
    } else if (agentDir === ".grok/skills" && (process.env.GROK_HOME || "").trim()) {
      baseDir = path.join(process.env.GROK_HOME.trim(), "skills");
    } else if (agentDir === ".vibe/skills" && (process.env.VIBE_HOME || "").trim()) {
      baseDir = path.join(process.env.VIBE_HOME.trim(), "skills");
    } else if (agentDir === ".openclaw/skills") {
      baseDir = openClawSkillsDir(homeDir);
    } else if (agentDir.startsWith(".config/")) {
      baseDir = path.join(xdgConfigHome, agentDir.slice(".config/".length));
    }
    return { ...target, baseDir };
  });
  const seen = new Set();
  return targets.filter((target) => {
    let key = path.resolve(target.baseDir);
    if (process.platform === "win32") key = key.toLowerCase();
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

function agentTargetDetected(target) {
  const parent = path.dirname(target.baseDir);
  switch (target.id) {
    case "kimchi":
    case "tabnine-cli":
      return fs.existsSync(path.dirname(parent));
    case "zcode":
      return fs.existsSync(parent) || fs.existsSync("/Applications/ZCode.app");
    case "minimax-code":
      return fs.existsSync(parent) || fs.existsSync("/Applications/MiniMax Code.app");
    default:
      return fs.existsSync(parent);
  }
}

const PLATFORM_MAP = {
  "darwin-x64": "dws-darwin-amd64.tar.gz",
  "darwin-arm64": "dws-darwin-arm64.tar.gz",
  "linux-x64": "dws-linux-amd64.tar.gz",
  "linux-arm64": "dws-linux-arm64.tar.gz",
  "win32-x64": "dws-windows-amd64.zip",
  "win32-arm64": "dws-windows-arm64.zip",
  "openharmony-arm64": "dws-openharmony-arm64.tar.gz",
};

function ensureCleanDir(dir) {
  fs.rmSync(dir, { recursive: true, force: true });
  fs.mkdirSync(dir, { recursive: true });
}

// backupStamp returns the UTC timestamp used for backup directory names,
// matching the shell installers' `date -u +%Y%m%d-%H%M%S` layout.
function backupStamp() {
  const d = new Date();
  const pad = (n) => String(n).padStart(2, "0");
  return (
    `${d.getUTCFullYear()}${pad(d.getUTCMonth() + 1)}${pad(d.getUTCDate())}` +
    `-${pad(d.getUTCHours())}${pad(d.getUTCMinutes())}${pad(d.getUTCSeconds())}`
  );
}

// SKILL_BACKUP_KEEP bounds ~/.dws/skill-backups/ growth: only the newest
// stamped backup directories are kept. Mirrors skillBackupKeep and
// pruneSkillBackups in internal/upgrade/paths.go so every installer surface
// applies the same retention.
const SKILL_BACKUP_KEEP = 5;

// Backup roots this process created are never pruned: an in-flight
// transaction still needs them to roll back.
const currentRunBackupRoots = new Set();

// Ownership marker: every stamp root DWS creates carries .dws-skill-backup
// with exactly these bytes — the same bytes internal/upgrade/paths.go,
// install.sh, and the PowerShell installers write. A stamp-shaped name alone
// is not ownership proof, so pruning only deletes directories whose marker
// content matches byte-for-byte (cross-surface exact-LF contract; a
// PowerShell writer's hypothetical CRLF is normalized away on that surface,
// while every writer here emits LF).
const SKILL_BACKUP_MARKER_FILE = ".dws-skill-backup";
const SKILL_BACKUP_MARKER_BODY = "dws skill backup v1\n";

// writeSkillBackupMarker stamps a freshly created stamp root as DWS-owned.
function writeSkillBackupMarker(root) {
  fs.writeFileSync(path.join(root, SKILL_BACKUP_MARKER_FILE), SKILL_BACKUP_MARKER_BODY);
}

// skillBackupRootUsable reports whether a stamp root may be written into:
// either it does not exist yet (this transaction creates it fresh) or its
// ownership marker already verifies. A stamp-shaped directory created by
// anyone else must never be adopted — writing our marker into it would turn
// its foreign contents into prunable DWS backups.
function skillBackupRootUsable(root) {
  if (!pathExistsLexicallySync(root)) return true;
  // A root this very process created is ours by construction and stays
  // reusable even when its marker cannot be re-verified mid-run (for
  // example a permission failure after the first payload moved in).
  if (currentRunBackupRoots.has(root)) return true;
  return isProvenSkillBackupRoot(root);
}

// isProvenSkillBackupRoot reports whether a stamp root carries the ownership
// marker with the exact expected bytes; anything else is foreign data.
function isProvenSkillBackupRoot(root) {
  try {
    return fs.readFileSync(path.join(root, SKILL_BACKUP_MARKER_FILE), "utf8") === SKILL_BACKUP_MARKER_BODY;
  } catch {
    return false;
  }
}

// skillBackupStampPattern matches only directory names DWS itself writes:
// UTC YYYYmmdd-HHMMSS, with an optional -N collision suffix. Any other entry
// in the backup root is foreign (user data, unrelated tooling) and must be
// left untouched, so pruning is restricted to names it can prove DWS created.
const skillBackupStampPattern = /^[0-9]{8}-[0-9]{6}(-[0-9]+)?$/;

function isSkillBackupStamp(name) {
  return skillBackupStampPattern.test(name);
}

// pruneSkillBackups removes the oldest stamped backup directories once more
// than SKILL_BACKUP_KEEP remain. Only directories whose names match the DWS
// backup stamp format AND whose ownership marker verifies are candidates;
// unknown or unmarked directories are foreign data — preserved and never
// counted against SKILL_BACKUP_KEEP. Stamps sort lexicographically in
// chronological order (`YYYYmmdd-HHMMSS`), so name order is age order.
function pruneSkillBackups(homeDir) {
  const root = path.join(homeDir, ".dws", "skill-backups");
  let entries;
  try {
    entries = fs.readdirSync(root, { withFileTypes: true });
  } catch (err) {
    if (err && (err.code === "ENOENT" || err.code === "ENOTDIR")) return;
    throw err;
  }
  const names = entries
    .filter((entry) => entry.isDirectory() && isSkillBackupStamp(entry.name))
    .filter((entry) => isProvenSkillBackupRoot(path.join(root, entry.name)))
    .map((entry) => entry.name)
    .sort((a, b) => Buffer.from(a).compare(Buffer.from(b)));
  let excess = names.length - SKILL_BACKUP_KEEP;
  for (const name of names) {
    if (excess <= 0) break;
    const candidate = path.join(root, name);
    if (currentRunBackupRoots.has(candidate)) continue;
    fs.rmSync(candidate, { recursive: true, force: true });
    excess -= 1;
  }
}

function pathExistsLexicallySync(target) {
  try {
    fs.lstatSync(target);
    return true;
  } catch (err) {
    if (err && err.code === "ENOENT") return false;
    throw err;
  }
}

function copyPathLexicallySync(src, dest) {
  const info = fs.lstatSync(src, { bigint: true });
  if (info.isDirectory()) {
    fs.mkdirSync(dest, { mode: 0o700 });
    for (const name of fs.readdirSync(src)) {
      copyPathLexicallySync(path.join(src, name), path.join(dest, name));
    }
    fs.chmodSync(dest, Number(info.mode & 0o777n));
    return;
  }
  if (info.isSymbolicLink()) {
    fs.symlinkSync(fs.readlinkSync(src), dest);
    return;
  }
  if (!info.isFile()) {
    throw new Error(`unsupported special Skill path ${src} (mode=${info.mode.toString(8)})`);
  }
  copyExclusiveSkillFileSync(src, dest, info, false);
}

function restoreDirectoryModesSync(modes, chmodFn) {
  const failures = [];
  for (let i = modes.length - 1; i >= 0; i -= 1) {
    const item = modes[i];
    try {
      if (pathExistsLexicallySync(item.path)) chmodFn(item.path, item.mode);
    } catch (err) {
      failures.push(`restore source directory mode ${item.path}: ${err.message}`);
    }
  }
  if (failures.length > 0) throw new Error(failures.join("; "));
}

function prepareTreeRemovalSync(root, chmodFn) {
  const modes = [];
  const visit = (target) => {
    const info = fs.lstatSync(target);
    if (!info.isDirectory()) return;
    const mode = info.mode & 0o777;
    if ((mode & 0o700) !== 0o700) {
      chmodFn(target, mode | 0o700);
      modes.push({ path: target, mode });
    }
    for (const name of fs.readdirSync(target)) visit(path.join(target, name));
  };
  try {
    visit(root);
    return modes;
  } catch (err) {
    try {
      restoreDirectoryModesSync(modes, chmodFn);
    } catch (restoreErr) {
      throw new Error(`${err.message}; ${restoreErr.message}`);
    }
    throw err;
  }
}

function makeTreeWritableBestEffortSync(root) {
  try {
    const info = fs.lstatSync(root);
    if (!info.isDirectory()) return;
    try { fs.chmodSync(root, 0o700); } catch {}
    let names = [];
    try { names = fs.readdirSync(root); } catch {}
    for (const name of names) makeTreeWritableBestEffortSync(path.join(root, name));
  } catch {}
}

function removePublishedSourceSync(src, removeFn, chmodFn) {
  const modes = prepareTreeRemovalSync(src, chmodFn);
  try {
    removeFn(src);
    if (pathExistsLexicallySync(src)) throw new Error("source still exists after removal");
  } catch (err) {
    try {
      restoreDirectoryModesSync(modes, chmodFn);
    } catch (restoreErr) {
      throw new Error(`${err.message}; ${restoreErr.message}`);
    }
    throw err;
  }
}

function fileDigestSync(file) {
  return streamSkillFileSync(file, fs.lstatSync(file, { bigint: true }));
}

function verifyPathCopySync(src, dest) {
  const srcInfo = fs.lstatSync(src);
  const destInfo = fs.lstatSync(dest);
  const srcType = srcInfo.mode & fs.constants.S_IFMT;
  const destType = destInfo.mode & fs.constants.S_IFMT;
  if (srcType !== destType) {
    throw new Error(`Skill path type mismatch: ${src} != ${dest}`);
  }
  if (srcInfo.isDirectory()) {
    if ((srcInfo.mode & 0o777) !== (destInfo.mode & 0o777)) {
      throw new Error(`Skill directory mode mismatch: ${src} != ${dest}`);
    }
    const bytewise = (left, right) => Buffer.from(left).compare(Buffer.from(right));
    const srcNames = fs.readdirSync(src).sort(bytewise);
    const destNames = fs.readdirSync(dest).sort(bytewise);
    if (srcNames.length !== destNames.length || srcNames.some((name, index) => name !== destNames[index])) {
      throw new Error(`Skill directory entries mismatch: ${src} != ${dest}`);
    }
    for (const name of srcNames) {
      verifyPathCopySync(path.join(src, name), path.join(dest, name));
    }
    return;
  }
  if (srcInfo.isSymbolicLink()) {
    if (fs.readlinkSync(src) !== fs.readlinkSync(dest)) {
      throw new Error(`Skill symlink target mismatch: ${src} != ${dest}`);
    }
    return;
  }
  if (!srcInfo.isFile()) {
    throw new Error(`unsupported special Skill path ${src} (mode=${srcInfo.mode.toString(8)})`);
  }
  if ((srcInfo.mode & 0o777) !== (destInfo.mode & 0o777)) {
    throw new Error(`Skill file mode mismatch: ${src} != ${dest}`);
  }
  if (srcInfo.size !== destInfo.size) {
    throw new Error(`Skill file size mismatch: ${src} != ${dest}`);
  }
  if (fileDigestSync(src) !== fileDigestSync(dest)) {
    throw new Error(`Skill file digest mismatch: ${src} != ${dest}`);
  }
}

// removeClaimIfEmptySync deletes a claimed destination only while it holds no
// entries. A foreign entry that appeared after the claim must never be
// removed: the rollback has no ownership proof for it.
function removeClaimIfEmptySync(destination) {
  try {
    fs.rmdirSync(destination);
  } catch (err) {
    if (err && (err.code === "ENOTEMPTY" || err.code === "EEXIST" || err.code === "EPERM")) {
      return;
    }
    throw err;
  }
}

function destinationExistsError(destination) {
  return Object.assign(new Error(`Skill move destination already exists: ${destination}`), { code: "EEXIST" });
}

function sameEntry(left, right) {
  return left.dev === right.dev && left.ino === right.ino;
}

function assertDirectoryClaimSync(destination, claim) {
  const live = fs.lstatSync(destination, { bigint: true });
  if (!live.isDirectory() || !sameEntry(live, claim)) throw destinationExistsError(destination);
  return live;
}

// The parent only records a child after the source has been removed. On
// failure retract it here, without deleting a concurrent replacement.
function retractChildSync(destination, published, cause) {
  try {
    if (!published) throw new Error("missing creation identity");
    const live = fs.lstatSync(destination, { bigint: true, throwIfNoEntry: false });
    if (!live) return;
    if (!sameEntry(live, published)) throw new Error("destination identity changed");
    fs.unlinkSync(destination);
  } catch (err) {
    throw new AggregateError([cause, err], `${cause.message}; retract failed for ${destination}: ${err.message}`);
  }
}

function assertMoveSourceSync(source, original, live = fs.lstatSync(source, { bigint: true })) {
  if (!sameEntry(original, live) || original.isFile() !== live.isFile() ||
      original.isDirectory() !== live.isDirectory() || original.isSymbolicLink() !== live.isSymbolicLink()) {
    throw new Error(`Skill move source identity changed: ${source}`);
  }
  if (original.isFile() && (live.size !== original.size || live.mtimeNs !== original.mtimeNs)) {
    throw new Error(`Skill move source content changed: ${source}`);
  }
}

// Use the same bounded, no-follow read for copying and for verification.
// The second read must open the path again, even when size and mtime match.
function streamSkillFileSync(source, original, output) {
  const input = fs.openSync(source, fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK);
  try {
    assertMoveSourceSync(source, original, fs.fstatSync(input, { bigint: true }));
    assertMoveSourceSync(source, original);
    const hash = crypto.createHash("sha256");
    const buffer = Buffer.allocUnsafe(64 * 1024);
    let written = 0n;
    for (;;) {
      const count = fs.readSync(input, buffer, 0, buffer.length, null);
      if (!count) break;
      const bytes = buffer.subarray(0, count);
      hash.update(bytes);
      if (output) {
        written += BigInt(count);
        // The final write can report an error after committing its bytes.
        // Keep the digest across it, the EOF read, final stat and close.
        if (written >= original.size) output.copiedSHA256 = hash.copy().digest("hex");
        fs.writeFileSync(output.fd, bytes);
      }
    }
    const digest = hash.digest("hex");
    if (output) output.copiedSHA256 = digest;
    assertMoveSourceSync(source, original, fs.fstatSync(input, { bigint: true }));
    return digest;
  } finally {
    fs.closeSync(input);
  }
}

// A verified publication can be the only remaining copy. Only an actual
// failed unlink, followed by fresh proof of both names, permits retraction.
function unlinkMovedSourceSync(source, destination, published, confirm) {
  try {
    confirm();
  } catch (err) {
    throw new Error(`Skill move state uncertain: retained ${destination}: ${err.message}`);
  }
  try {
    fs.unlinkSync(source);
  } catch (err) {
    try {
      confirm();
    } catch (changed) {
      throw new AggregateError([err, changed],
        `Skill move state uncertain: ${err.message}; retained ${destination}: ${changed.message}`);
    }
    retractChildSync(destination, published, err);
    throw err;
  }
}

function finishFileMoveSync(source, destination, original, published, digest) {
  unlinkMovedSourceSync(source, destination, published, () => {
    assertMoveSourceSync(destination, published);
    if (published.size !== original.size || streamSkillFileSync(destination, published) !== digest) {
      throw new Error(`Skill move destination content changed: ${destination}`);
    }
    if (streamSkillFileSync(source, original) !== digest) {
      throw new Error(`Skill move source content changed: ${source}`);
    }
    assertMoveSourceSync(destination, published);
    assertMoveSourceSync(source, original);
  });
}

// The exclusive create is the ownership witness. Flush and close inside the
// rollback boundary: a delayed write error must never consume the source.
function copyExclusiveSkillFileSync(source, destination, original, move) {
  let fd;
  try {
    fd = fs.openSync(destination, "wx", 0o600);
  } catch (err) {
    if (err.code === "EEXIST") throw destinationExistsError(destination);
    throw err;
  }
  const output = { fd };
  let published, live;
  try {
    try {
      published = fs.fstatSync(fd, { bigint: true });
      streamSkillFileSync(source, original, output);
      fs.fchmodSync(fd, Number(original.mode & 0o777n));
      fs.fsyncSync(fd);
    } catch (err) {
      // Retry a transient fstat only against the original descriptor.
      if (!published) published = fs.fstatSync(fd, { bigint: true });
      throw err;
    } finally {
      fs.closeSync(fd);
    }
    live = fs.lstatSync(destination, { bigint: true });
    if (!sameEntry(published, live)) throw new Error(`Skill move destination identity changed: ${destination}`);
  } catch (err) {
    // A late sync or close error can coincide with losing the source.
    if (move && output.copiedSHA256) {
      try {
        if (streamSkillFileSync(source, original) !== output.copiedSHA256) throw new Error("source content changed");
        assertMoveSourceSync(source, original);
      } catch (changed) {
        throw new AggregateError([err, changed],
          `Skill move state uncertain: ${err.message}; retained ${destination}: ${changed.message}`);
      }
    }
    retractChildSync(destination, published, err);
    throw err;
  }
  if (move) finishFileMoveSync(source, destination, original, live, output.copiedSHA256);
  return live; // The full staging tree is verified by the caller for a copy.
}

// Unlinking children needs write access to their parent. Never chmod a
// source by name: a replacement could redirect both the grant and restore.
function withWritableSkillDirSync(dir, expected, action, removedOnSuccess = false) {
  if (process.platform === "win32" || (expected.mode & 0o200n)) return action();
  const fd = fs.openSync(dir, fs.constants.O_RDONLY | fs.constants.O_DIRECTORY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK);
  try {
    const held = fs.fstatSync(fd, { bigint: true });
    if (!held.isDirectory() || !sameEntry(expected, held)) throw new Error(`Skill move directory changed: ${dir}`);
    const mode = Number(held.mode & 0o7777n);
    fs.fchmodSync(fd, mode | 0o200);
    let result;
    try {
      result = action();
    } catch (err) {
      try {
        fs.fchmodSync(fd, mode);
      } catch (restoreErr) {
        throw new AggregateError([err, restoreErr],
          `Skill move state uncertain: ${err.message}; restoring ${dir} failed: ${restoreErr.message}`);
      }
      throw err;
    }
    if (!removedOnSuccess) fs.fchmodSync(fd, mode);
    return result;
  } finally {
    fs.closeSync(fd);
  }
}

// moveChildIntoClaimNoClobberSync moves one staged child into the claimed
// destination through an atomic no-clobber primitive: directories recursively
// claim with mkdir, files use link or exclusive copy, and symlinks are
// recreated with fs.symlinkSync. Every primitive fails with EEXIST when the
// destination entry was taken concurrently, so no step can replace a foreign
// object the way a plain rename would.
function moveChildIntoClaimNoClobberSync(source, destination, fns, expected) {
  const sourceStat = fs.lstatSync(source, { bigint: true });
  if (expected && !sameEntry(expected, sourceStat)) throw new Error(`Skill move source identity changed: ${source}`);
  if (sourceStat.isDirectory()) {
    return withWritableSkillDirSync(source, sourceStat, () => {
      try {
        fns.mkdirFn(destination);
      } catch (err) {
        if (err && err.code === "EEXIST") throw destinationExistsError(destination);
        throw err;
      }
      const claim = fs.lstatSync(destination, { bigint: true });
      const moved = moveChildrenIntoClaimSync(source, destination, claim, sourceStat, fns);
      // The recursive move leaves an emptied shell at the source. rmdirSync
      // only deletes an empty directory, so clearing the shell keeps the
      // single-move outcome the parent's rollback expects; a shell that gained
      // a concurrent entry fails the removal and retracts the publication
      // instead of silently discarding it.
      try {
        assertMoveSourceSync(source, sourceStat);
        fs.rmdirSync(source);
      } catch (err) {
        const rollbackErr = moveChildrenBackOutOfClaimSync(source, destination, claim, sourceStat, moved, fns);
        throw new Error(
          `Skill move state uncertain; source shell ${source} removal failed: ${err.message}` +
            (rollbackErr ? `; rollback failed: ${rollbackErr.message}` : ""),
        );
      }
      return { identity: claim, children: moved };
    }, true);
  }
  if (sourceStat.isSymbolicLink()) {
    const target = fs.readlinkSync(source);
    try {
      fns.symlinkFn(target, destination);
    } catch (err) {
      if (err && err.code === "EEXIST") throw destinationExistsError(destination);
      throw err;
    }
    const published = fs.lstatSync(destination, { bigint: true });
    if (!published.isSymbolicLink() || fs.readlinkSync(destination) !== target) throw destinationExistsError(destination);
    unlinkMovedSourceSync(source, destination, published, () => {
      assertMoveSourceSync(destination, published);
      assertMoveSourceSync(source, sourceStat);
      if (fs.readlinkSync(source) !== target || fs.readlinkSync(destination) !== target) {
        throw new Error("Skill move link target changed");
      }
    });
    return { identity: published, linkTarget: target };
  }
  if (sourceStat.isFile()) {
    const copy = () => ({ identity: copyExclusiveSkillFileSync(source, destination, sourceStat, true) });
    if (process.platform === "openharmony") return copy();
    // Hard links share bytes, so compare against a digest from before linking.
    const digest = streamSkillFileSync(source, sourceStat);
    try {
      fns.linkFn(source, destination);
    } catch (err) {
      if (err.code === "EEXIST") throw destinationExistsError(destination);
      // EXDEV belongs to movePathRecoverablySync's verified tree transaction.
      if (!["EPERM", "EACCES", "ENOTSUP", "EOPNOTSUPP", "ENOSYS", "EROFS"].includes(err.code)) throw err;
      return copy();
    }
    finishFileMoveSync(source, destination, sourceStat, sourceStat, digest);
    return { identity: sourceStat };
  }
  throw new Error(`unsupported Skill path type for no-replace move: ${source}`);
}

// Keep the original witnesses when a nested directory finishes. Checking
// only its inode would miss replacement of a descendant before parent commit.
function verifyMovedChildSync(file, child) {
  assertMoveSourceSync(file, child.identity);
  if (child.linkTarget !== undefined && fs.readlinkSync(file) !== child.linkTarget) {
    throw new Error(`Skill link target changed: ${file}`);
  }
  if (child.children) verifyMovedChildrenSync(file, child.children);
}

function verifyMovedChildrenSync(destination, moved) {
  const names = new Set(fs.readdirSync(destination));
  for (const child of moved) {
    const file = path.join(destination, child.name);
    if (!names.delete(child.name)) throw new Error(`missing Skill move entry: ${file}`);
    verifyMovedChildSync(file, child);
  }
  if (names.size) throw destinationExistsError(destination);
}

// Only roll back the children we moved, while their parent is still our
// original claim. A replacement directory belongs to another writer.
function moveChildrenBackOutOfClaimSync(source, destination, claim, sourceStat, moved, fns) {
  let firstErr = null;
  try {
    const live = assertDirectoryClaimSync(destination, claim);
    // A failed rmdir can follow the final chmod of the destination.
    withWritableSkillDirSync(destination, live, () => {
      for (let i = moved.length - 1; i >= 0; i -= 1) {
        try {
          assertDirectoryClaimSync(destination, claim);
          assertMoveSourceSync(source, sourceStat);
          const { name, identity } = moved[i];
          const from = path.join(destination, name);
          const to = path.join(source, name);
          verifyMovedChildSync(from, moved[i]);
          if (pathExistsLexicallySync(to)) throw destinationExistsError(to);
          // A reverse EXDEV must use the same verified staging transaction.
          movePathRecoverablySync(from, to, { renameFn: fns.renameFn, expected: identity });
        } catch (err) {
          firstErr = firstErr || err;
        }
      }
    });
    assertDirectoryClaimSync(destination, claim);
    removeClaimIfEmptySync(destination);
  } catch (err) {
    firstErr = firstErr || err;
  }
  return firstErr;
}

// moveChildrenIntoClaimSync populates an already-claimed destination from the
// staged source. The claim must still be empty when it runs (a concurrent
// writer landing between the claim and here aborts the publication with the
// destination retained), every child moves through an atomic no-clobber
// primitive, and a live re-read catches a different-named foreign entry that
// landed mid-move. If a completed tree no longer matches the move records,
// leave it for inspection instead of moving foreign entries into the source.
function moveChildrenIntoClaimSync(source, destination, claim, sourceStat, fns, modeMask = 0o777n) {
  assertDirectoryClaimSync(destination, claim);
  if (fs.readdirSync(destination).length) throw destinationExistsError(destination);
  const moved = [];
  let confirming = false;
  try {
    const entries = fs.readdirSync(source);
    for (const name of entries) {
      assertDirectoryClaimSync(destination, claim);
      assertMoveSourceSync(source, sourceStat);
      const child = moveChildIntoClaimNoClobberSync(path.join(source, name), path.join(destination, name), fns);
      moved.push({ name, ...child });
    }
    assertDirectoryClaimSync(destination, claim);
    fns.chmodFn(destination, Number(sourceStat.mode & modeMask));
    assertDirectoryClaimSync(destination, claim);
    confirming = true;
    verifyMovedChildrenSync(destination, moved);
    assertDirectoryClaimSync(destination, claim);
    return moved;
  } catch (failure) {
    let err = failure;
    if (confirming) {
      err = new Error(`Skill move state uncertain: cannot confirm children of ${destination}: ${failure.message}`);
      // Leave a missing or replaced child in place for inspection. An
      // extra sibling or a scan error allows our verified entries back.
      if (!failure.code || failure.code === "ENOENT") throw err;
    }
    const rollbackErr = moveChildrenBackOutOfClaimSync(source, destination, claim, sourceStat, moved, fns);
    if (rollbackErr) {
      throw new AggregateError([err, rollbackErr], `${err.message}; rollback failed: ${rollbackErr.message}`);
    }
    throw err;
  }
}

function defaultClaimFns(renameFn) {
  return {
    mkdirFn: (target) => fs.mkdirSync(target, { mode: 0o700 }),
    renameFn,
    linkFn: fs.linkSync,
    symlinkFn: fs.symlinkSync,
    chmodFn: fs.chmodSync,
  };
}

// Node has no portable atomic no-replace directory rename. Detect a
// foreign read-only subtree before touching any sibling, without following
// links. All per-entry identity and exclusive-create checks still apply.
function checkSkillDirMoveAccessSync(dir, uid) {
  const stat = fs.lstatSync(dir, { bigint: true });
  if (!stat.isDirectory()) return;
  if (stat.uid !== uid && !(stat.mode & 0o222n)) {
    throw Object.assign(new Error(
      `Read-only directory ${dir} belongs to another user. The original Skill is intact. Ask the owner to move it.`
    ), { code: "EACCES" });
  }
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) checkSkillDirMoveAccessSync(path.join(dir, entry.name), uid);
  }
}

function renamePathNoReplaceSync(source, destination, renameFn, expected) {
  const uid = process.geteuid?.();
  if (uid) checkSkillDirMoveAccessSync(source, BigInt(uid));
  return moveChildIntoClaimNoClobberSync(source, destination, defaultClaimFns(renameFn), expected).identity;
}

function recordSkillPathPublicationSync(destination) {
  const stat = fs.lstatSync(destination, { bigint: true });
  return {
    destination,
    device: stat.dev.toString(),
    inode: stat.ino.toString(),
    fingerprint: skillPathFingerprint(destination),
  };
}

function retractUnconfirmedSkillPublicationSync(src, dest, publication, cause, options = {}) {
  try {
    rollbackPublishedSkillPath(publication, {
      quarantineRenameFn: options.quarantineRenameFn,
      restoreRenameFn: options.restoreRenameFn || options.renameFn,
      removeFn: options.removeFn,
    });
  } catch (retractErr) {
    throw new Error(`Skill move state uncertain: ${cause.message}; failed to retract ${dest}: ${retractErr.message}; source ${src} and dest ${dest} retained`);
  }
  throw new Error(`Skill move failed, dest retracted, source retained (${src}): ${cause.message}`);
}

function movePathRecoverablySync(src, dest, options = {}) {
  const renameFn = options.renameFn || ((source, target) => renamePathNoReplaceSync(source, target, undefined, options.expected));
  const copyFn = options.copyFn || copyPathLexicallySync;
  const verifyFn = options.verifyFn || verifyPathCopySync;
  const removeFn = options.removeFn || ((target) => fs.rmSync(target, { recursive: true, force: true }));
  const mkdirTempFn = options.mkdirTempFn || fs.mkdtempSync;
  const chmodFn = options.chmodFn || fs.chmodSync;
  if (pathExistsLexicallySync(dest)) {
    throw new Error(`move destination already exists: ${dest}`);
  }
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  // Detect different volumes before moving any child, including on systems
  // such as OpenHarmony where there is no link syscall to report EXDEV.
  const original = fs.lstatSync(src, { bigint: true });
  if (options.expected) assertMoveSourceSync(src, options.expected, original);
  if (original.dev === fs.statSync(path.dirname(dest), { bigint: true }).dev) {
    try {
      renameFn(src, dest);
      return;
    } catch (err) {
      if (err.code !== "EXDEV") throw err;
    }
  }
  assertMoveSourceSync(src, original);

  const stageRoot = mkdirTempFn(path.join(path.dirname(dest), `.${path.basename(dest)}.cross-device-`));
  const stage = path.join(stageRoot, "payload");
  let stageCleaned = false;
  let destOccupied = false;
  try {
    copyFn(src, stage);
    verifyFn(src, stage);
    const originalFingerprint = skillPathFingerprint(stage);
    const stageInfo = fs.lstatSync(stage);
    const stageMode = stageInfo.mode & 0o777;
    if (stageInfo.isDirectory()) chmodFn(stage, stageMode | 0o700);
    // Dest publication is always no-replace. The injected renameFn is the
    // same-volume EXDEV probe; using it here would re-open a replacing
    // rename on Windows (MOVEFILE_REPLACE_EXISTING).
    renamePathNoReplaceSync(stage, dest, options.renameFn);
    destOccupied = true;
    let publication;
    try {
      publication = recordSkillPathPublicationSync(dest);
    } catch (recErr) {
      if (!pathExistsLexicallySync(dest)) throw recErr;
      throw new Error(`Skill move state uncertain: published dest ${dest} could not be recorded: ${recErr.message}; source ${src} and dest ${dest} retained`);
    }
    try {
      if (stageInfo.isDirectory()) {
        chmodFn(dest, stageMode);
        publication = recordSkillPathPublicationSync(dest);
      }
      makeTreeWritableBestEffortSync(stageRoot);
      removeFn(stageRoot);
      stageCleaned = true;
      verifyFn(src, dest);
      assertMoveSourceSync(src, original);
    } catch (postErr) {
      // A failed final comparison can mean that the source disappeared
      // after staging. Do not retract the only verified tree in that case.
      try {
        assertMoveSourceSync(src, original);
        if (skillPathFingerprint(src) !== originalFingerprint) throw new Error("source content changed");
        assertMoveSourceSync(src, original);
      } catch (changed) {
        throw new AggregateError([postErr, changed],
          `Skill move state uncertain: ${postErr.message}; retained ${dest}: ${changed.message}`);
      }
      retractUnconfirmedSkillPublicationSync(src, dest, publication, postErr, {
        removeFn,
      });
    }
    try {
      removePublishedSourceSync(src, removeFn, chmodFn);
    } catch (err) {
      throw new Error(`verified target published but source removal failed; both copies retained (${src}, ${dest}): ${err.message}`);
    }
    if (pathExistsLexicallySync(src)) {
      throw new Error(`verified target published but source still exists; both copies retained (${src}, ${dest})`);
    }
  } catch (err) {
    if (!stageCleaned) {
      try {
        makeTreeWritableBestEffortSync(stageRoot);
        removeFn(stageRoot);
        stageCleaned = true;
      } catch (cleanupErr) {
        if (!destOccupied) {
          throw new Error(`${err.message}; cross-device staging cleanup failed: ${cleanupErr.message}`);
        }
      }
    }
    throw err;
  }
}

function skillMoveOptions(options = {}) {
  return {
    renameFn: options.renameFn,
    copyFn: options.backupCopyFn,
    verifyFn: options.backupVerifyFn,
    removeFn: options.backupRemoveFn,
    mkdirTempFn: options.backupMkdirTempFn,
  };
}

// backupAndRemoveSkillDir moves dir into <homeDir>/.dws/skill-backups/
// <stamp>/<rel-or-basename> instead of destroying it (non-interactive
// installs cannot confirm, so removals must stay reversible). Missing paths
// are a no-op success. On any backup failure the directory is left in place
// and an error is returned so callers cannot silently delete data.
function backupAndRemoveSkillDir(homeDir, dir, backups = null, options = {}) {
  try {
    fs.lstatSync(dir);
  } catch (err) {
    if (err && err.code === "ENOENT") return "";
    throw err;
  }
  const rel = path.relative(homeDir, dir);
  const name =
    rel && rel !== "." && !rel.startsWith("..") && !path.isAbsolute(rel)
      ? rel.split(path.sep).join("-")
      : path.basename(dir);
  const stamp = (options.backupStampFn || backupStamp)();
  const backupRoot = path.join(homeDir, ".dws", "skill-backups");
  let targetRoot = path.join(backupRoot, stamp);
  let target = path.join(targetRoot, name);
  // Bump not only when the payload path is taken but also when the stamp
  // root exists without a verified ownership marker: a same-second foreign
  // directory must never be stamped DWS-owned and made prunable. A
  // marker-verified root from this run's same second stays reusable.
  for (let i = 1; pathExistsLexicallySync(target) || !skillBackupRootUsable(targetRoot); i++) {
    if (i > 1000) {
      throw new Error(`backup directory collision limit exceeded; source retained: ${dir}`);
    }
    targetRoot = path.join(backupRoot, `${stamp}-${i}`);
    target = path.join(targetRoot, name);
  }
  try {
    fs.mkdirSync(targetRoot, { recursive: true });
    // Stamp ownership immediately after creating the stamp root and before
    // the skill directory moves into it, so an interrupted backup can never
    // leave an unmarked (never-prunable) stamp behind.
    writeSkillBackupMarker(targetRoot);
  } catch (err) {
    // Never leave an empty unowned stamp root behind. rmdirSync removes an
    // empty root but deliberately fails on a non-empty one, so a pre-existing
    // root holding foreign data is never destroyed.
    try {
      fs.rmdirSync(targetRoot);
    } catch {
      // Non-empty pre-existing root: foreign data stays.
    }
    console.warn(`⚠️  备份失败，保留原目录 ${dir}: ${err.message}`);
    throw new Error(`failed to back up Skill directory ${dir}: ${err.message}`);
  }
  try {
    movePathRecoverablySync(dir, target, options);
  } catch (err) {
    console.warn(`⚠️  备份失败，保留原目录 ${dir}: ${err.message}`);
    throw new Error(`failed to back up Skill directory ${dir}: ${err.message}`);
  }
  if (backups) {
    backups.push({ original: dir, backup: target });
  }
  currentRunBackupRoots.add(targetRoot);
  // Keep the backup root bounded. The backup itself already succeeded, so a
  // prune failure is only a warning (matches Go's best-effort prune call).
  try {
    pruneSkillBackups(homeDir);
  } catch (err) {
    console.warn(`⚠️  旧备份清理失败（备份本身已成功）: ${err.message}`);
  }
  console.log(`  × 已备份并移除 ${dir} → ${target}`);
  return target;
}

// Resolution can find another installation's optional dependency higher up
// the tree. Only use the exact version. Its assets must pass both checks.
function verifiedAsset(suffix, filename) {
  const name = `dingtalk-workspace-cli-${suffix}`;
  const main = JSON.parse(fs.readFileSync(path.join(__dirname, "package.json"), "utf8"));
  let manifestPath;
  try {
    manifestPath = require.resolve(`${name}/package.json`);
  } catch (err) {
    if (err.code !== "MODULE_NOT_FOUND") throw err;
  }
  const anchor = main.dwsUpgrade?.assets?.[filename];
  if (manifestPath) {
    const split = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
    if (split.name !== name || !anchor) {
      throw new Error(`unexpected or unanchored npm package: ${name}`);
    }
    if (split.version !== main.version) manifestPath = undefined;
  }
  const dir = path.join(manifestPath ? path.dirname(manifestPath) : __dirname, "assets");
  const archive = path.join(dir, filename);
  if (!fs.existsSync(archive)) {
    throw new Error(`missing ${suffix === "skills" ? "skills" : "platform"} archive: ${archive}`);
  }
  const lines = fs.readFileSync(path.join(dir, "checksums.txt"), "utf8").split(/\r?\n/);
  const hashes = lines.map(line => line.match(/^([a-fA-F0-9]{64})\s+\*?(\S+)\s*$/))
    .filter(match => match && match[2] === filename);
  if (hashes.length !== 1) throw new Error(`missing or duplicate SHA256 for ${filename}`);
  const data = fs.readFileSync(archive);
  const sha256 = crypto.createHash("sha256").update(data).digest("hex");
  if (sha256 !== hashes[0][1].toLowerCase() ||
      (anchor && (anchor.sha256 !== sha256 || anchor.size !== data.length))) {
    throw new Error(`SHA256 mismatch for ${filename}`);
  }
  return data;
}

// Only ordinary files and directories are ever materialized, under a fresh
// root. Reject Windows drive/UNC paths, alternate streams and dot aliases on
// every host. Exclusive creation also rejects duplicate or aliased entries.
const MAX_EXPANDED_BYTES = 512 * 1024 * 1024;
function writeArchiveEntry(root, name, directory, data, mode) {
  if (!name || /^[\\/]/.test(name) || /[\\:\x00-\x1f]/.test(name)) {
    throw new Error(`unsafe archive path: ${name}`);
  }
  const parts = name.split("/").filter(part => part && part !== ".");
  if (parts.some(part => /^[. ]+$/.test(part) || (process.platform === "win32" &&
      (/[. ]$/.test(part) || /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)/i.test(part)))) ||
      (!directory && (!parts.length || name.endsWith("/")))) {
    throw new Error(`unsafe archive path: ${name}`);
  }
  const dest = path.join(root, ...parts);
  if (directory) {
    if (data.length) throw new Error("unexpected directory payload");
    fs.mkdirSync(dest, { recursive: true });
    return;
  }
  fs.mkdirSync(path.dirname(dest), { recursive: true });
  fs.writeFileSync(dest, data, { flag: "wx", mode: 0o600 });
  fs.chmodSync(dest, mode & 0o111 ? 0o755 : 0o644);
}

function tarString(field) {
  const nul = field.indexOf(0);
  return field.toString("utf8", 0, nul < 0 ? field.length : nul);
}

function tarNumber(field) {
  const value = tarString(field).trim();
  if (!/^[0-7]+$/.test(value)) throw new Error("invalid tar octal field");
  return parseInt(value, 8);
}

// PAX lengths count bytes including the length prefix and terminating LF.
function readPax(data, attrs) {
  for (let i = 0; i < data.length;) {
    const space = data.indexOf(32, i);
    if (space <= i) throw new Error("invalid PAX length");
    const length = data.toString("utf8", i, space);
    const end = i + Number(length);
    if (!/^[1-9]\d*$/.test(length) || end <= space + 2 || end > data.length || data[end - 1] !== 10) {
      throw new Error("invalid PAX record");
    }
    const record = data.toString("utf8", space + 1, end - 1);
    const equals = record.indexOf("=");
    if (equals <= 0) throw new Error("invalid PAX attribute");
    const key = record.slice(0, equals);
    const value = record.slice(equals + 1);
    if (key === "linkpath" || key.startsWith("GNU.sparse.")) throw new Error("unsupported PAX entry");
    if (key === "path") attrs.path = value;
    if (key === "size") {
      if (!/^\d+$/.test(value)) throw new Error("invalid PAX size");
      attrs.size = Number(value);
    }
    i = end;
  }
}

function tarPrefix(header) {
  const magic = header.toString("latin1", 257, 263);
  if (magic !== "ustar\0" && magic !== "ustar ") return "";
  // Old GNU headers use the prefix area for atime and ctime. Some writers
  // used GNU magic with a ustar prefix instead. Only interpret this area as
  // a path when it cannot be a pair of GNU timestamps.
  if (header.toString("latin1", 257, 265) === "ustar  \0") {
    const isTime = field => field[0] === 0x80 || field[0] === 0xff || /^[0-7 ]*$/.test(tarString(field));
    if (isTime(header.subarray(345, 357)) && isTime(header.subarray(357, 369))) return "";
  }
  return tarString(header.subarray(345, 500));
}

function extractTarGz(compressed, root) {
  const tar = zlib.gunzipSync(compressed, { maxOutputLength: MAX_EXPANDED_BYTES });
  const global = {};
  let next = {};
  for (let i = 0; i + 512 <= tar.length;) {
    const header = tar.subarray(i, i + 512);
    if (header.every(byte => byte === 0)) {
      if (tar.subarray(i).some(byte => byte !== 0)) throw new Error("trailing tar data");
      return;
    }
    const checksum = header.reduce((sum, byte, offset) =>
      sum + (offset >= 148 && offset < 156 ? 32 : byte), 0);
    if (tarNumber(header.subarray(148, 156)) !== checksum) throw new Error("tar header checksum mismatch");
    const type = String.fromCharCode(header[156]);
    const metadata = ["x", "g", "L"].includes(type);
    if (!metadata && !["0", "\0", "5"].includes(type)) throw new Error("unsupported tar link or special entry");
    const size = tarNumber(header.subarray(124, 136));
    const length = metadata ? size : (next.size ?? global.size ?? size);
    i += 512;
    if (!Number.isSafeInteger(length) || length > tar.length - i) throw new Error("truncated tar entry");
    const data = tar.subarray(i, i + length);
    i += Math.ceil(length / 512) * 512;
    if (type === "x" || type === "g") {
      readPax(data, type === "g" ? global : next);
    } else if (type === "L") {
      next.path = tarString(data);
    } else {
      const prefix = tarPrefix(header);
      const name = (prefix ? prefix + "/" : "") + tarString(header.subarray(0, 100));
      writeArchiveEntry(root, next.path ?? global.path ?? name, type === "5", data, tarNumber(header.subarray(100, 108)));
      next = {};
    }
  }
  throw new Error("truncated tar archive");
}

// IEEE CRC32 (also on Node 16, where zlib has no crc32 helper).
const CRC_TABLE = Uint32Array.from({ length: 256 }, (_, n) => {
  for (let i = 0; i < 8; i++) n = (n >>> 1) ^ ((n & 1) ? 0xedb88320 : 0);
  return n;
});

function crc32(data) {
  let crc = 0xffffffff;
  for (const byte of data) crc = CRC_TABLE[(crc ^ byte) & 255] ^ (crc >>> 8);
  return (crc ^ 0xffffffff) >>> 0;
}

function checkZipExtra(extra) {
  for (let i = 0; i < extra.length;) {
    if (extra.length - i < 4) throw new Error("truncated ZIP extra field header");
    const id = extra.readUInt16LE(i);
    const size = extra.readUInt16LE(i + 2);
    i += 4 + size;
    // PKWARE Unix and ASi Unix may carry link targets after the fixed fields.
    if (i > extra.length || id === 1 || (id === 0x000d && size > 12) || (id === 0x756e && size > 14)) {
      throw new Error("unsupported ZIP extra field or link");
    }
  }
}

// The central directory supplies sizes even with a trailing data descriptor.
// The local header may have a different extra-field length, so use its own
// lengths to find the payload and compare both names before writing.
function extractZip(zip, root) {
  let end = zip.length - 22;
  while (end >= Math.max(0, zip.length - 22 - 0xffff)) {
    if (zip.readUInt32LE(end) === 0x06054b50 && end + 22 + zip.readUInt16LE(end + 20) === zip.length) break;
    end--;
  }
  if (end < Math.max(0, zip.length - 22 - 0xffff) || zip.readUInt32LE(end + 4) !== 0 ||
      zip.readUInt16LE(end + 8) !== zip.readUInt16LE(end + 10)) throw new Error("invalid ZIP end record");
  const count = zip.readUInt16LE(end + 10);
  const central = zip.readUInt32LE(end + 16);
  if (central + zip.readUInt32LE(end + 12) !== end || count === 0xffff) throw new Error("invalid ZIP directory");
  let pos = central;
  let expanded = 0;
  for (let i = 0; i < count; i++) {
    if (pos + 46 > end || zip.readUInt32LE(pos) !== 0x02014b50) throw new Error("invalid ZIP entry");
    const flags = zip.readUInt16LE(pos + 8);
    const method = zip.readUInt16LE(pos + 10);
    const crc = zip.readUInt32LE(pos + 16);
    const packed = zip.readUInt32LE(pos + 20);
    const size = zip.readUInt32LE(pos + 24);
    const nameLength = zip.readUInt16LE(pos + 28);
    const nameEnd = pos + 46 + nameLength;
    const extraEnd = nameEnd + zip.readUInt16LE(pos + 30);
    const mode = zip.readUInt16LE(pos + 40);
    const local = zip.readUInt32LE(pos + 42);
    const raw = zip.subarray(pos + 46, nameEnd);
    const utf8 = raw.toString("utf8");
    const name = flags & 0x800 || Buffer.from(utf8).equals(raw) ? utf8 : raw.toString("latin1");
    const kind = mode & 0o170000;
    const directory = name.endsWith("/") || kind === 0o040000;
    if (kind && kind !== (directory ? 0o040000 : 0o100000)) throw new Error("unsupported ZIP link or special entry");
    if ((flags & ~0x80e) || (method !== 0 && method !== 8) || zip.readUInt16LE(pos + 34) !== 0) {
      throw new Error("unsupported ZIP flags or compression");
    }
    pos = extraEnd + zip.readUInt16LE(pos + 32);
    if (pos > end || local + 30 > central || zip.readUInt32LE(local) !== 0x04034b50 ||
        zip.readUInt16LE(local + 6) !== flags || zip.readUInt16LE(local + 8) !== method ||
        zip.readUInt16LE(local + 26) !== nameLength || !raw.equals(zip.subarray(local + 30, local + 30 + nameLength))) {
      throw new Error("invalid ZIP local header");
    }
    if (!(flags & 8) && (zip.readUInt32LE(local + 14) !== crc || zip.readUInt32LE(local + 18) !== packed ||
        zip.readUInt32LE(local + 22) !== size)) throw new Error("inconsistent ZIP sizes or CRC32");
    const extra = local + 30 + nameLength;
    const start = extra + zip.readUInt16LE(local + 28);
    expanded += size;
    if (start + packed > central || expanded > MAX_EXPANDED_BYTES) throw new Error("invalid ZIP bounds");
    checkZipExtra(zip.subarray(nameEnd, extraEnd));
    checkZipExtra(zip.subarray(extra, start));
    const bytes = zip.subarray(start, start + packed);
    const data = method === 0 ? bytes : zlib.inflateRawSync(bytes, { maxOutputLength: Math.max(1, size) });
    if (data.length !== size || crc32(data) !== crc) throw new Error(`ZIP size or CRC32 mismatch: ${name}`);
    writeArchiveEntry(root, name, directory, data, mode);
  }
  if (pos !== end) throw new Error("inconsistent ZIP directory length");
}

function findBinary(root) {
  const entries = fs.readdirSync(root, { withFileTypes: true });
  for (const entry of entries) {
    const entryPath = path.join(root, entry.name);
    if (entry.isDirectory()) {
      const nested = findBinary(entryPath);
      if (nested) {
        return nested;
      }
      continue;
    }
    if (entry.name === "dws" || entry.name === "dws.exe") {
      return entryPath;
    }
  }
  return "";
}

function extractArchive(filename, data, destDir) {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "dws-npm-bin-"));
  try {
    if (filename.endsWith(".tar.gz")) extractTarGz(data, tmpDir);
    else extractZip(data, tmpDir);

    const binaryPath = findBinary(tmpDir);
    if (!binaryPath) {
      throw new Error(`dws binary not found in archive ${filename}`);
    }

    ensureCleanDir(destDir);
    const targetName = process.platform === "win32" ? "dws.exe" : "dws";
    const targetPath = path.join(destDir, targetName);
    fs.copyFileSync(binaryPath, targetPath);
    if (process.platform !== "win32") {
      fs.chmodSync(targetPath, 0o755);
    }
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

function copyChildren(srcDir, destDir) {
  fs.mkdirSync(destDir, { recursive: true });
  for (const entry of fs.readdirSync(srcDir)) {
    fs.cpSync(path.join(srcDir, entry), path.join(destDir, entry), { recursive: true, force: true });
  }
}

// publishCacheAtomically prepares a complete sibling tree before replacing a
// cache. If copying or publishing fails, the previous cache stays available.
// copyFn is injectable so the failure contract can be tested without relying
// on platform-specific permission behavior.
function publishCacheAtomically(sourceDir, cacheDir, copyFn = copyChildren) {
  const cacheParent = path.dirname(cacheDir);
  const cacheName = path.basename(cacheDir);
  fs.mkdirSync(cacheParent, { recursive: true });

  const stagedDir = fs.mkdtempSync(path.join(cacheParent, `.${cacheName}.tmp-`));
  let rollbackDir = "";
  let published = false;
  try {
    copyFn(sourceDir, stagedDir);

    if (fs.existsSync(cacheDir)) {
      rollbackDir = fs.mkdtempSync(path.join(cacheParent, `.${cacheName}.old-`));
      fs.rmSync(rollbackDir, { recursive: true, force: true });
      fs.renameSync(cacheDir, rollbackDir);
    }

    try {
      fs.renameSync(stagedDir, cacheDir);
      published = true;
    } catch (publishErr) {
      if (rollbackDir) {
        try {
          fs.renameSync(rollbackDir, cacheDir);
          rollbackDir = "";
        } catch (restoreErr) {
          throw new Error(
            `failed to publish cache ${cacheDir}: ${publishErr.message}; ` +
              `failed to restore previous cache from ${rollbackDir}: ${restoreErr.message}`,
          );
        }
      }
      throw publishErr;
    }

    if (rollbackDir) {
      try {
        fs.rmSync(rollbackDir, { recursive: true, force: true });
      } catch (cleanupErr) {
        console.warn(
          `⚠️  New cache is active, but old cache cleanup failed at ${rollbackDir}: ${cleanupErr.message}`,
        );
      }
      rollbackDir = "";
    }
  } finally {
    if (!published) {
      fs.rmSync(stagedDir, { recursive: true, force: true });
    }
  }
}

// multiTreeHasSkills mirrors multi_tree_has_skills in scripts/install.sh and
// Test-MultiTreeHasSkills in scripts/install.ps1: true only when the multi
// bundle carries at least one product skill (a subdir with SKILL.md). An
// empty or corrupt tree must fail before any installed Skill is changed.
function multiTreeHasSkills(dir) {
  if (!fs.existsSync(dir) || !fs.statSync(dir).isDirectory()) {
    return false;
  }
  return fs
    .readdirSync(dir, { withFileTypes: true })
    .some((e) => e.isDirectory() && fs.existsSync(path.join(dir, e.name, "SKILL.md")));
}

const MANAGED_SKILL_DIGEST_SCOPE = "skill-directory-v1";
// Frozen exact names shipped before centralized ownership metadata. Retired
// names stay here so old installs can be migrated without treating every
// dingtalk-* directory as DWS-owned.
const LEGACY_OFFICIAL_MULTI_SKILLS = new Set([
  "dingtalk-agoal", "dingtalk-aiapp", "dingtalk-aisearch", "dingtalk-aitable",
  "dingtalk-attendance", "dingtalk-calendar", "dingtalk-chat", "dingtalk-contact",
  "dingtalk-dev", "dingtalk-devapp", "dingtalk-devdoc", "dingtalk-ding",
  "dingtalk-doc", "dingtalk-drive", "dingtalk-event", "dingtalk-hrbrain",
  "dingtalk-live", "dingtalk-mail", "dingtalk-markdown", "dingtalk-minutes",
  "dingtalk-misc", "dingtalk-oa", "dingtalk-pat", "dingtalk-profile",
  "dingtalk-report", "dingtalk-shared", "dingtalk-sheet", "dingtalk-skill",
  "dingtalk-todo", "dingtalk-wiki", "dws-shared",
]);

function skillStateDir(homeDir) {
  return (process.env.DWS_CONFIG_DIR || "").trim() || path.join(homeDir, ".dws");
}

function readManagedSkillNames(homeDir) {
  try {
    const state = JSON.parse(fs.readFileSync(path.join(skillStateDir(homeDir), "skills-state.json"), "utf8"));
    return new Set((state.managed_skills || []).map((record) => record.name).filter(Boolean));
  } catch (_) {
    return new Set();
  }
}

function isManagedMultiSkillDir(dir, managedNames) {
  const name = path.basename(dir);
  return LEGACY_OFFICIAL_MULTI_SKILLS.has(name) || managedNames.has(name);
}

function retireManagedSkillRoot(homeDir, baseDir, managedNames, options = {}) {
  const moveOptions = skillMoveOptions(options);
  const victims = [path.join(baseDir, "dws")];
  if (fs.existsSync(baseDir)) {
    for (const entry of fs.readdirSync(baseDir, { withFileTypes: true })) {
      if ((entry.isDirectory() || entry.isSymbolicLink()) && isManagedMultiSkillDir(path.join(baseDir, entry.name), managedNames)) {
        victims.push(path.join(baseDir, entry.name));
      }
    }
  }
  const backups = [];
  try {
    for (const victim of victims) {
      backupAndRemoveSkillDir(homeDir, victim, backups, moveOptions);
    }
  } catch (err) {
    const restoreErrors = [];
    for (let i = backups.length - 1; i >= 0; i -= 1) {
      try {
        fs.mkdirSync(path.dirname(backups[i].original), { recursive: true });
        movePathRecoverablySync(backups[i].backup, backups[i].original, moveOptions);
      } catch (restoreErr) {
        restoreErrors.push(`${backups[i].original}: ${restoreErr.message}`);
      }
    }
    if (restoreErrors.length > 0) {
      throw new Error(`${err.message}; Agent-root rollback failed: ${restoreErrors.join("; ")}`);
    }
    throw err;
  }
}

function samePhysicalDir(left, right) {
  try {
    const leftReal = fs.realpathSync(left);
    const rightReal = fs.realpathSync(right);
    return process.platform === "win32" ? leftReal.toLowerCase() === rightReal.toLowerCase() : leftReal === rightReal;
  } catch (_) {
    return false;
  }
}

function writeSkillFingerprintField(hash, value) {
  const bytes = Buffer.from(String(value), "utf8");
  hash.update(String(bytes.length), "utf8");
  hash.update(":", "utf8");
  hash.update(bytes);
}

function skillPathFingerprint(target) {
  const hash = crypto.createHash("sha256");
  const visit = (current) => {
    const stat = fs.lstatSync(current, { bigint: true });
    writeSkillFingerprintField(hash, Number(stat.mode & 0o170000n));
    writeSkillFingerprintField(hash, Number(stat.mode & 0o777n));
    if (stat.isDirectory()) {
      const names = fs.readdirSync(current).sort((a, b) => Buffer.from(a).compare(Buffer.from(b)));
      writeSkillFingerprintField(hash, names.length);
      for (const name of names) {
        writeSkillFingerprintField(hash, name);
        visit(path.join(current, name));
      }
      return;
    }
    if (stat.isSymbolicLink()) {
      writeSkillFingerprintField(hash, fs.readlinkSync(current));
      return;
    }
    if (stat.isFile()) {
      writeSkillFingerprintField(hash, stat.size.toString());
      hash.update(fs.readFileSync(current));
      return;
    }
    throw new Error(`unsupported Skill path type: ${current}`);
  };
  visit(target);
  return hash.digest("hex");
}

function skillPublicationMatches(target, publication) {
  const stat = fs.lstatSync(target, { bigint: true });
  return stat.dev.toString() === publication.device
    && stat.ino.toString() === publication.inode
    && skillPathFingerprint(target) === publication.fingerprint;
}

function removeSkillPathLexically(target) {
  const stat = fs.lstatSync(target);
  if (stat.isDirectory() && !stat.isSymbolicLink()) {
    fs.rmSync(target, { recursive: true, force: true });
  } else {
    fs.unlinkSync(target);
  }
}

function skillPathExistsLexically(target) {
  try {
    fs.lstatSync(target);
    return true;
  } catch (err) {
    if (err && err.code === "ENOENT") return false;
    throw err;
  }
}

function rollbackPublishedSkillPath(publication, options = {}) {
  // Prove ownership at dest first. Quarantining before that check would move
  // a concurrent replacement off its original path; if the later match fails
  // and restore cannot republish, user data stays hidden under .rollback-*.
  // Quarantine itself is a same-inode rename — a no-replace mkdir-claim
  // would mint a new identity and make this transaction's own dest look
  // foreign. A post-quarantine mismatch is restored with no-replace.
  const quarantineRenameFn = options.quarantineRenameFn || fs.renameSync;
  const restoreRenameFn = options.restoreRenameFn || options.renameFn || ((source, target) => renamePathNoReplaceSync(source, target));
  const removeFn = options.removeFn || removeSkillPathLexically;
  const destination = publication.destination;
  const quarantineRoot = fs.mkdtempSync(path.join(path.dirname(destination), `.${path.basename(destination)}.rollback-`));
  const quarantine = path.join(quarantineRoot, "payload");
  const cleanupRoot = () => {
    try {
      fs.rmSync(quarantineRoot, { recursive: true, force: true });
    } catch (cleanupErr) {
      throw new Error(`failed to clean Skill rollback quarantine ${quarantineRoot}: ${cleanupErr.message}`);
    }
  };
  try {
    if (!skillPublicationMatches(destination, publication)) {
      cleanupRoot();
      throw new Error(`refusing to delete non-transaction Skill ${destination}: concurrent object identity changed`);
    }
  } catch (err) {
    if (err && err.code === "ENOENT") {
      // ENOENT from the fingerprint walk means the destination itself is
      // gone only when it no longer exists lexically; a concurrently removed
      // CHILD produces the same error and must fall through to the refusal
      // below instead of skipping rollback.
      if (!pathExistsLexicallySync(destination)) {
        cleanupRoot();
        return;
      }
    }
    if (String(err.message || "").startsWith("refusing to delete non-transaction Skill")
        || String(err.message || "").startsWith("failed to clean Skill rollback quarantine")) {
      throw err;
    }
    cleanupRoot();
    throw new Error(`refusing to delete unverifiable Skill ${destination}: ${err.message}`);
  }

  try {
    quarantineRenameFn(destination, quarantine);
  } catch (err) {
    cleanupRoot();
    if (err && err.code === "ENOENT") return;
    throw new Error(`failed to quarantine published Skill ${destination}: ${err.message}`);
  }
  let owned = false;
  try {
    owned = skillPublicationMatches(quarantine, publication);
  } catch (err) {
    try {
      restoreRenameFn(quarantine, destination);
    } catch (restoreErr) {
      throw new Error(`refusing to delete non-transaction Skill ${destination}: ${err.message}; concurrent object retained at ${quarantine}; restore failed: ${restoreErr.message}`);
    }
    cleanupRoot();
    throw new Error(`refusing to delete non-transaction Skill ${destination}: ${err.message}`);
  }
  if (!owned) {
    try {
      restoreRenameFn(quarantine, destination);
    } catch (restoreErr) {
      throw new Error(`refusing to delete non-transaction Skill ${destination}: concurrent object identity changed; concurrent object retained at ${quarantine}; restore failed: ${restoreErr.message}`);
    }
    cleanupRoot();
    throw new Error(`refusing to delete non-transaction Skill ${destination}: concurrent object identity changed`);
  }
  removeFn(quarantine);
  cleanupRoot();
}

// A plain rename could replace a different empty directory after mkdir.
// Publish children exclusively and retain the original claim as the witness.
function publishSkillDirNoReplace(staged, destination, options = {}) {
  const fns = {
    mkdirFn: options.publishMkdirFn || ((target) => fs.mkdirSync(target, { mode: 0o700 })),
    renameFn: options.publishRenameFn,
    linkFn: options.publishLinkFn || fs.linkSync,
    symlinkFn: options.publishSymlinkFn || fs.symlinkSync,
    chmodFn: options.publishChmodFn || fs.chmodSync,
  };
  const sourceStat = fs.lstatSync(staged, { bigint: true });
  const fingerprint = skillPathFingerprint(staged);
  try {
    fns.mkdirFn(destination);
  } catch (err) {
    if (err && err.code === "EEXIST") {
      throw Object.assign(new Error(`Skill publish destination already exists: ${destination}`), { code: "EEXIST" });
    }
    throw err;
  }
  const claim = fs.lstatSync(destination, { bigint: true });
  withWritableSkillDirSync(staged, sourceStat, () =>
    moveChildrenIntoClaimSync(staged, destination, claim, sourceStat, fns, 0o7777n));
  return { destination, device: claim.dev.toString(), inode: claim.ino.toString(), fingerprint };
}

// Publish a staged canonical link by creating the link directly at the
// destination. Link creation is the atomic no-replace primitive on every
// platform: the kernel refuses with EEXIST when anything — file, symlink, or
// directory — already occupies the path, and unlike a rename (which Windows
// performs with MOVEFILE_REPLACE_EXISTING) or `ln -P source target` (which
// links INTO a directory that appeared at the target) it has no
// check-then-publish window and never treats the destination as a container.
// Staging still proves beforehand that links can be created on this
// filesystem, before any victim moves. The publication identity is captured
// from the destination after creation — no primitive carries the staged
// inode across this publish — and confirmation re-reads the live path, so a
// concurrent replacement surfaces before the publication enters the rollback
// list instead of being recorded as owned.
function publishCanonicalLinkNoReplace(staged, destination, options = {}) {
  const linkTarget = fs.readlinkSync(staged);
  const linkType = process.platform === "win32" ? "junction" : "dir";
  const symlinkFn = options.publishSymlinkFn || fs.symlinkSync;
  try {
    symlinkFn(linkTarget, destination, linkType);
  } catch (err) {
    if (err && err.code === "EEXIST") {
      throw Object.assign(new Error(`Skill publish destination already exists: ${destination}`), { code: "EEXIST" });
    }
    throw err;
  }
  let publication;
  try {
    publication = recordSkillPathPublicationSync(destination);
  } catch (recErr) {
    if (!skillPathExistsLexically(destination)) throw recErr;
    throw new Error(`Skill publish state uncertain: dest ${destination} occupied but unrecorded: ${recErr.message}`);
  }
  let destStat;
  try {
    destStat = fs.lstatSync(destination, { bigint: true });
  } catch (err) {
    throw new Error(`published Skill identity changed before confirmation: ${destination}: ${err.message}`);
  }
  if (!destStat.isSymbolicLink() || fs.readlinkSync(destination) !== linkTarget) {
    // Dest is not the link this transaction created. Leave the occupant.
    throw new Error(`published Skill identity changed before confirmation: ${destination}`);
  }
  const sameInode = publication
    && destStat.dev.toString() === publication.device
    && destStat.ino.toString() === publication.inode;
  if (!publication || !sameInode || !skillPublicationMatches(destination, publication)) {
    if (sameInode) {
      try {
        rollbackPublishedSkillPath(publication);
      } catch (retractErr) {
        throw new Error(`Skill publish state uncertain: published dest ${destination} confirmation failed; retract failed: ${retractErr.message}`);
      }
    }
    throw new Error(`published Skill identity changed before confirmation: ${destination}`);
  }
  return publication;
}

function publishCanonicalLinksAtomically(homeDir, canonicalBase, baseDir, names, victims, options = {}) {
  const moveOptions = skillMoveOptions(options);
  const publishRemoveFn = options.publishRemoveFn || removeSkillPathLexically;
  const rollbackRenameFn = options.rollbackRenameFn || ((source, target) => renamePathNoReplaceSync(source, target));
  // Injectable so the Windows junction type and absolute link target can be
  // asserted from a non-Windows host.
  const symlinkFn = options.symlinkFn || fs.symlinkSync;
  fs.mkdirSync(baseDir, { recursive: true });
  const realBaseDir = fs.realpathSync(baseDir);
  const stageRoot = fs.mkdtempSync(path.join(baseDir, ".dws-link-set.tmp-"));
  const staged = [];
  const backups = [];
  const published = [];
  const correctLinks = new Set();
  const restore = () => {
    const restoreErrors = [];
    for (let i = published.length - 1; i >= 0; i -= 1) {
      try {
        rollbackPublishedSkillPath(published[i], { restoreRenameFn: rollbackRenameFn, removeFn: publishRemoveFn });
      } catch (err) {
        restoreErrors.push(`remove ${published[i].destination}: ${err.message}`);
      }
    }
    for (let i = backups.length - 1; i >= 0; i -= 1) {
      try {
        fs.mkdirSync(path.dirname(backups[i].original), { recursive: true });
        movePathRecoverablySync(backups[i].backup, backups[i].original, moveOptions);
      } catch (err) {
        restoreErrors.push(`restore ${backups[i].original} from ${backups[i].backup}: ${err.message}`);
      }
    }
    if (restoreErrors.length > 0) {
      throw new Error(restoreErrors.join("; "));
    }
  };
  try {
    for (const name of names) {
      const target = path.join(canonicalBase, name);
      const dest = path.join(baseDir, name);
      if (samePhysicalDir(dest, target)) {
        correctLinks.add(path.resolve(dest));
        continue;
      }
      const stagedPath = path.join(stageRoot, name);
      const realTarget = fs.realpathSync(target);
      const linkTarget = process.platform === "win32" ? realTarget : path.relative(realBaseDir, realTarget);
      symlinkFn(linkTarget, stagedPath, process.platform === "win32" ? "junction" : "dir");
      staged.push({ staged: stagedPath, dest: path.join(baseDir, name) });
    }
    const seen = new Set();
    for (const victim of victims) {
      const normalized = path.resolve(victim);
      if (seen.has(normalized) || correctLinks.has(normalized)) continue;
      seen.add(normalized);
      backupAndRemoveSkillDir(homeDir, victim, backups, moveOptions);
    }
    for (const item of staged) {
      const publication = publishCanonicalLinkNoReplace(item.staged, item.dest, options);
      published.push(publication);
    }
  } catch (err) {
    try {
      restore();
    } catch (restoreErr) {
      throw new Error(`${err.message}; rollback failed: ${restoreErr.message}`);
    }
    throw err;
  } finally {
    fs.rmSync(stageRoot, { recursive: true, force: true });
  }
}

function skillDirectoryDigest(dir) {
  const files = [];
  const visit = (current, prefix) => {
    for (const entry of fs.readdirSync(current, { withFileTypes: true })) {
      const rel = prefix ? `${prefix}/${entry.name}` : entry.name;
      const full = path.join(current, entry.name);
      if (entry.isDirectory()) {
        visit(full, rel);
      } else {
        files.push({ rel, full });
      }
    }
  };
  visit(dir, "");
  files.sort((a, b) => Buffer.from(a.rel).compare(Buffer.from(b.rel)));
  const hash = crypto.createHash("sha256");
  for (const file of files) {
    hash.update(file.rel, "utf8");
    hash.update(Buffer.from([0]));
    hash.update(fs.readFileSync(file.full));
    hash.update(Buffer.from([0]));
  }
  return `sha256:${hash.digest("hex")}`;
}

// Publish a complete multi-skill set as one transaction. The entire new set
// is staged before any Agent-visible directory moves. If a later backup or
// publish fails, every partial publication is removed and all old directories
// are restored from their exact backup paths.
function publishManagedMultiSkillSetAtomically(
  homeDir,
  multiRoot,
  baseDir,
  skills,
  victims,
  options = {},
) {
  const copyFn = options.copyFn || copyChildren;
  const removeFn = options.removeFn || ((dir) => fs.rmSync(dir, { recursive: true, force: true }));
  const rollbackRenameFn = options.rollbackRenameFn || ((source, target) => renamePathNoReplaceSync(source, target));
  const moveOptions = skillMoveOptions(options);
  fs.mkdirSync(baseDir, { recursive: true });
  const stageRoot = fs.mkdtempSync(path.join(baseDir, ".dws-multi-set.tmp-"));
  const staged = [];
  const backups = [];
  const published = [];

  const restore = () => {
    const restoreErrors = [];
    for (let i = published.length - 1; i >= 0; i -= 1) {
      try {
        rollbackPublishedSkillPath(published[i], { restoreRenameFn: rollbackRenameFn, removeFn });
      } catch (err) {
        restoreErrors.push(`remove ${published[i].destination}: ${err.message}`);
      }
    }
    for (let i = backups.length - 1; i >= 0; i -= 1) {
      const item = backups[i];
      try {
        fs.mkdirSync(path.dirname(item.original), { recursive: true });
        movePathRecoverablySync(item.backup, item.original, moveOptions);
      } catch (err) {
        restoreErrors.push(`restore ${item.original} from ${item.backup}: ${err.message}`);
      }
    }
    if (restoreErrors.length > 0) {
      throw new Error(restoreErrors.join("; "));
    }
  };

  try {
    for (const name of skills) {
      const stagedDir = path.join(stageRoot, name);
      copyFn(path.join(multiRoot, name), stagedDir);
      staged.push({ staged: stagedDir, dest: path.join(baseDir, name) });
    }

    const seen = new Set();
    for (const victim of victims) {
      const normalized = path.resolve(victim);
      if (seen.has(normalized)) {
        continue;
      }
      seen.add(normalized);
      backupAndRemoveSkillDir(homeDir, victim, backups, moveOptions);
    }

    for (const item of staged) {
      const publication = publishSkillDirNoReplace(item.staged, item.dest, options);
      if (!skillPublicationMatches(item.dest, publication)) {
        let live = null;
        try {
          live = fs.lstatSync(item.dest, { bigint: true });
        } catch (_) {
          live = null;
        }
        if (live && live.dev.toString() === publication.device && live.ino.toString() === publication.inode) {
          try {
            rollbackPublishedSkillPath(publication, { restoreRenameFn: rollbackRenameFn, removeFn });
          } catch (retractErr) {
            throw new Error(`Skill publish state uncertain: dest ${item.dest} confirmation failed; retract failed: ${retractErr.message}`);
          }
        }
        throw new Error(`published Skill identity changed before confirmation: ${item.dest}`);
      }
      published.push(publication);
    }
  } catch (err) {
    try {
      restore();
    } catch (restoreErr) {
      throw new Error(`${err.message}; rollback failed: ${restoreErr.message}`);
    }
    throw err;
  } finally {
    removeFn(stageRoot);
  }
}

function writeSkillsState(homeDir, multiRoot, skills, multiTargets) {
  const version = process.env.npm_package_version || process.env.DWS_PACKAGE_VERSION || "unknown";
  const managedSkills = [...skills].sort().map((name) => ({
    name,
    version,
    source: "npm-postinstall",
    digest: skillDirectoryDigest(path.join(multiRoot, name)),
    digest_scope: MANAGED_SKILL_DIGEST_SCOPE,
  }));
  const state = {
    version,
    official_skills: [...skills].sort(),
    updated_skills: [...skills].sort(),
    managed_skills: managedSkills,
    multi_targets: multiTargets,
    updated_at: new Date().toISOString(),
  };
  const stateDir = skillStateDir(homeDir);
  fs.mkdirSync(stateDir, { recursive: true });
  const stage = fs.mkdtempSync(path.join(stateDir, ".skills-state.tmp-"));
  const stagedFile = path.join(stage, "skills-state.json");
  const statePath = path.join(stateDir, "skills-state.json");
  const rollbackPath = path.join(stage, "skills-state.previous.json");
  let movedPrevious = false;
  let preserveRecovery = false;
  try {
    fs.writeFileSync(stagedFile, `${JSON.stringify(state, null, 2)}\n`, "utf8");
    if (fs.existsSync(statePath)) {
      fs.renameSync(statePath, rollbackPath);
      movedPrevious = true;
    }
    try {
      fs.renameSync(stagedFile, statePath);
    } catch (err) {
      if (movedPrevious && !fs.existsSync(statePath)) {
        try {
          fs.renameSync(rollbackPath, statePath);
          movedPrevious = false;
        } catch (restoreErr) {
          preserveRecovery = true;
          throw new Error(
            `publish skills state failed: ${err.message}; restore also failed: ${restoreErr.message}; previous state retained at ${rollbackPath}`,
          );
        }
      }
      throw err;
    }
  } finally {
    if (!preserveRecovery) {
      fs.rmSync(stage, { recursive: true, force: true });
    }
  }
}

// Publish each product Skill, backing up the old dws/ entry and stale managed
// Skills as part of the same per-target transaction.
function installMultiSkillsToHomes(multiRoot) {
  const homeDir = os.homedir();
  const skills = fs
    .readdirSync(multiRoot, { withFileTypes: true })
    .filter((e) => e.isDirectory() && fs.existsSync(path.join(multiRoot, e.name, "SKILL.md")))
    .map((e) => e.name);
  if (skills.length === 0) {
    throw new Error(`no product skills found under ${multiRoot}`);
  }
  const skillSet = new Set(skills);
  const managedNames = readManagedSkillNames(homeDir);
  let installed = 0;
  let attempted = 0;
  let failed = 0;

  const installToBase = (baseDir) => {
    fs.mkdirSync(baseDir, { recursive: true });
    const victims = [path.join(baseDir, "dws")];
    // Include the old dws/ entry and stale managed Skills in
    // the same transaction as every replaced bundled skill.
    for (const entry of fs.readdirSync(baseDir, { withFileTypes: true })) {
      if (
        (entry.isDirectory() || entry.isSymbolicLink()) &&
        (LEGACY_OFFICIAL_MULTI_SKILLS.has(entry.name) || managedNames.has(entry.name)) &&
        !skillSet.has(entry.name)
      ) {
        victims.push(path.join(baseDir, entry.name));
      }
    }
    for (const name of skills) {
      victims.push(path.join(baseDir, name));
    }
    try {
      publishManagedMultiSkillSetAtomically(homeDir, multiRoot, baseDir, skills, victims);
    } catch (err) {
      console.warn(`⚠️  跳过 ${baseDir}（multi 集合发布失败，已回滚）: ${err.message}`);
      return false;
    }
    return true;
  };

  const canonicalBase = path.join(homeDir, ".agents", "skills");
  const multiTargets = [];
  const record = (base, method) => multiTargets.push({
    path: fs.realpathSync(base), method, canonical: fs.realpathSync(canonicalBase),
  });
  attempted += 1;
  if (installToBase(canonicalBase)) {
    installed += 1;
    record(canonicalBase, "copy");
  } else failed += 1;

  if (installed > 0) {
    for (const target of resolvedAgentTargets(homeDir)) {
      const { agentDir, baseDir, universal } = target;
      if (!agentTargetDetected(target) || samePhysicalDir(baseDir, canonicalBase)) continue;
      attempted += 1;
      if (universal) {
        // Cleanup-only migration: nothing is
        // installed in a universal root, so a retire failure must not fail an
        // otherwise complete install. Go records the same case as a failed
        // directory yet still returns success for the run.
        try {
          retireManagedSkillRoot(homeDir, baseDir, managedNames);
        } catch (err) {
          console.warn(`⚠️  Agent Skill 旧副本迁移失败（不影响本次安装）${baseDir}: ${err.message}`);
        }
        continue;
      }
      if (process.platform === "openharmony") {
        if (installToBase(baseDir)) {
          record(baseDir, "copy");
          installed += 1;
        } else failed += 1;
        continue;
      }
      const victims = [path.join(baseDir, "dws")];
      if (fs.existsSync(baseDir)) {
        for (const entry of fs.readdirSync(baseDir, { withFileTypes: true })) {
          if (
            (entry.isDirectory() || entry.isSymbolicLink()) &&
            (LEGACY_OFFICIAL_MULTI_SKILLS.has(entry.name) || managedNames.has(entry.name)) &&
            !skillSet.has(entry.name)
          ) victims.push(path.join(baseDir, entry.name));
        }
      }
      for (const name of skills) victims.push(path.join(baseDir, name));
      try {
        publishCanonicalLinksAtomically(homeDir, canonicalBase, baseDir, skills, victims);
        installed += 1;
        record(baseDir, "link");
      } catch (linkErr) {
        if (installToBase(baseDir)) {
          record(baseDir, "copy");
          console.log(`ℹ️  ${baseDir} 已自动使用兼容方式安装，可正常使用`);
          installed += 1;
        } else failed += 1;
      }
    }
  }
  if (installed === 0) {
    throw new Error("未安装任何 multi Skill：所有检测到的 Agent 目标均失败");
  }
  if (failed > 0) {
    throw new Error(`有 ${failed} 个 Agent 目标安装 multi Skill 失败`);
  }
  writeSkillsState(homeDir, multiRoot, skills, multiTargets);
  console.log(`✅ DWS Skills 安装完成`);
  console.log(`   统一安装位置：${canonicalBase}`);
  console.log(`   已自动适配本机上检测到的 Agent`);
  console.log(`ℹ️  下一步：请重启已打开的 Agent，使新 Skills 生效`);
}

function validateSkillMode(value, option) {
  const mode = value.trim().toLowerCase();
  if (mode === "mono") {
    throw new Error(`${option}: mono mode has been retired. The multi Skill set is installed by default.`);
  }
  if (mode !== "" && mode !== "multi") {
    throw new Error(`Invalid ${option}='${value}'. Use multi.`);
  }
}

function validateSkillModeOptions() {
  if (process.env.DWS_NO_SKILLS === "1") {
    return;
  }
  validateSkillMode(process.env.DWS_SKILL_MODE || "", "DWS_SKILL_MODE");
  const args = process.argv.slice(2);
  for (let i = 0; i < args.length; i += 1) {
    const arg = args[i];
    if (arg === "--skill-mode") {
      validateSkillMode(args[i + 1] || "", "--skill-mode");
      i += 1;
    } else if (arg.startsWith("--skill-mode=")) {
      validateSkillMode(arg.slice("--skill-mode=".length), "--skill-mode");
    }
  }
}

// Refresh the optional local cache only after validating the multi tree.
function cacheUserSkills(extractedSkillsRoot, publishFn = publishCacheAtomically, homeDir = os.homedir()) {
  const multiSource = path.join(extractedSkillsRoot, "multi");
  if (!multiTreeHasSkills(multiSource)) {
    return;
  }

  const cacheDir = path.join(homeDir, ".dws", "skills", "multi");
  try {
    publishFn(multiSource, cacheDir);
  } catch (err) {
    console.warn(
      `⚠️  Multi Skill cache refresh failed at ${cacheDir}; the CLI is installed. ` +
        `Run 'dws skill setup' to refresh Skills: ${err.message}`,
    );
  }
}

function main() {
  validateSkillModeOptions();
  const packageRoot = __dirname;
  const vendorDir = path.join(packageRoot, "vendor");
  const skillsStaging = path.join(packageRoot, "share", "skills");
  const platform = `${process.platform}-${process.arch}`;
  const assetName = PLATFORM_MAP[platform];
  if (!assetName) {
    throw new Error(`unsupported platform: ${process.platform}/${process.arch}`);
  }

  const binaryData = verifiedAsset(platform, assetName);
  const skillsData = process.env.DWS_NO_SKILLS === "1" ? null : verifiedAsset("skills", "dws-skills.zip");
  extractArchive(assetName, binaryData, vendorDir);

  if (process.env.DWS_NO_SKILLS === "1") {
    console.log("DWS_NO_SKILLS=1 — skipping bundled Skill extraction, installation, state, and cache updates.");
    return;
  }

  ensureCleanDir(skillsStaging);
  extractZip(skillsData, skillsStaging);

  const multiRoot = path.join(skillsStaging, "multi");
  if (!multiTreeHasSkills(multiRoot)) {
    throw new Error("No installable multi Skills found in dws-skills.zip.");
  }
  installMultiSkillsToHomes(multiRoot);
  cacheUserSkills(skillsStaging);
  const binary = path.join(vendorDir, process.platform === "win32" ? "dws.exe" : "dws");
  childProcess.spawnSync(binary, ["skill", "sync-installed"], { stdio: "ignore", timeout: 15000 });
}

if (require.main === module) {
  main();
}

module.exports = {
  UPSTREAM_AGENTS,
  resolvedAgentTargets,
  agentTargetDetected,
  isSkillBackupStamp,
  pruneSkillBackups,
  backupAndRemoveSkillDir,
  copyPathLexicallySync,
  movePathRecoverablySync,
  publishCacheAtomically,
  cacheUserSkills,
  publishCanonicalLinksAtomically,
  publishManagedMultiSkillSetAtomically,
  recordSkillPathPublicationSync,
  rollbackPublishedSkillPath,
  verifyPathCopySync,
};
