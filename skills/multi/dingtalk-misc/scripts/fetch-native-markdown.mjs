#!/usr/bin/env node
import { spawn, execFileSync } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const DOCUMENT_DATA_URL = 'https://alidocs.dingtalk.com/api/document/data';
const NODE_URL_PREFIX = 'https://alidocs.dingtalk.com/i/nodes/';

function failure(code, message) {
  const error = new Error(message);
  error.code = code;
  return error;
}

export function isMainModule(importMetaUrl, argvPath) {
  if (!argvPath) return false;
  try {
    return fs.realpathSync(argvPath) === fs.realpathSync(fileURLToPath(importMetaUrl));
  } catch {
    return false;
  }
}

export async function withTimeout(promise, timeoutMs, onTimeout) {
  const guarded = Promise.resolve(promise);
  guarded.catch(() => {});
  let timer;
  const timeout = new Promise((resolve, reject) => {
    timer = setTimeout(() => {
      try {
        resolve(onTimeout());
      } catch (error) {
        reject(error);
      }
    }, timeoutMs);
  });
  try {
    return await Promise.race([guarded, timeout]);
  } finally {
    clearTimeout(timer);
  }
}

export function validateDocument(metadata, result) {
  const digest = verifyContent(metadata, result.content);
  if (result.sha256 !== digest.sha256) {
    throw failure('CONTENT_SHA256_MISMATCH', 'content SHA-256 differs from the Alidocs checkpoint metadata');
  }
  return digest;
}

export function handleCleanupError(primaryError, cleanupError) {
  if (!cleanupError) return;
  if (!primaryError) throw cleanupError;
  primaryError.cleanupError = cleanupError;
  primaryError.message += `; temporary profile cleanup also failed (${cleanupError.code || 'unknown'})`;
}

export async function removeTemporaryProfile(temporary) {
  let cleanupError;
  for (let attempt = 0; attempt < 50; attempt += 1) {
    try {
      fs.rmSync(temporary, { recursive: true, force: true });
      return null;
    } catch (error) {
      cleanupError = error;
      if (!['ENOTEMPTY', 'EBUSY'].includes(error.code)) break;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
  }
  return cleanupError;
}

export function assertSupportedPlatform(platform = process.platform) {
  if (platform !== 'linux') {
    throw failure('PLATFORM_UNSUPPORTED', 'this fallback is currently verified only on Linux with Chrome and the system keyring');
  }
}

export function assertNodeVersion(version = process.versions.node) {
  const major = Number(String(version).split('.')[0]);
  if (!Number.isInteger(major) || major < 22) {
    throw failure('NODE_VERSION_UNSUPPORTED', 'Node 22 or newer is required');
  }
}

export function normalizeNode(input) {
  const value = String(input || '').trim();
  if (/^[A-Za-z0-9]{20,80}$/.test(value)) return value;
  let url;
  try {
    url = new URL(value);
  } catch {
    throw failure('NODE_INVALID', 'node must be a node ID or an Alidocs node URL');
  }
  const match = url.pathname.match(/^\/i\/nodes\/([A-Za-z0-9]{20,80})\/?$/);
  if (url.protocol !== 'https:' || url.hostname !== 'alidocs.dingtalk.com' || !match) {
    throw failure('NODE_INVALID', 'only https://alidocs.dingtalk.com/i/nodes/<id> is supported');
  }
  return match[1];
}

export function parseMetadata(raw, expectedNode) {
  let envelope;
  try {
    envelope = JSON.parse(raw);
  } catch {
    throw failure('METADATA_INVALID', 'dws drive info did not return JSON');
  }
  const metadata = envelope?.result;
  if (envelope?.success !== true || !metadata || metadata.type !== 'FILE') {
    throw failure('METADATA_NOT_FILE', 'the target is not a readable Drive file');
  }
  if (String(metadata.extension || '').replace(/^\./, '').toLowerCase() !== 'md') {
    throw failure('METADATA_NOT_MARKDOWN', 'the web fallback only supports native .md files');
  }
  if (metadata.fileId !== expectedNode) {
    throw failure('METADATA_NODE_MISMATCH', 'Drive metadata does not contain the requested node identity');
  }
  if (metadata.status && metadata.status !== 'NORMAL') {
    throw failure('METADATA_NOT_NORMAL', 'the file is not in NORMAL state');
  }
  if (!Number.isInteger(metadata.fileSize) || metadata.fileSize < 0 || !metadata.md5) {
    throw failure('METADATA_INCOMPLETE', 'fileSize and md5 are required for byte verification');
  }
  return metadata;
}

export function assertDocumentStatus(status) {
  if (status === 401 || status === 403) {
    throw failure('WEB_SESSION_UNAUTHORIZED', 'the Alidocs web session cannot read this node');
  }
  if (status !== 200) throw failure('ALIDOCS_HTTP_ERROR', `Alidocs returned HTTP ${status}`);
}

export function assertNavigationResult(result) {
  if (result?.errorText) throw failure('ALIDOCS_NAVIGATION_FAILED', `cannot open the Alidocs document: ${result.errorText}`);
}

export function verifyContent(metadata, content) {
  const bytes = Buffer.from(content, 'utf8');
  if (bytes.length !== metadata.fileSize) {
    throw failure('CONTENT_SIZE_MISMATCH', `expected ${metadata.fileSize} bytes, received ${bytes.length}`);
  }
  const md5Bytes = createHash('md5').update(bytes).digest();
  const md5 = md5Bytes.toString('base64');
  const md5Hex = md5Bytes.toString('hex');
  const expectedMd5 = String(metadata.md5).trim();
  if (expectedMd5 !== md5 && expectedMd5.toLowerCase() !== md5Hex) {
    throw failure('CONTENT_MD5_MISMATCH', 'content MD5 differs from Drive metadata');
  }
  return {
    size: bytes.length,
    md5,
    sha256: createHash('sha256').update(bytes).digest('hex'),
  };
}

export function parseDocumentData(raw, status = 200) {
  assertDocumentStatus(status);
  let payload;
  try {
    payload = JSON.parse(raw);
  } catch {
    throw failure('ALIDOCS_RESPONSE_INVALID', 'Alidocs did not return JSON');
  }
  const content = payload?.data?.documentContent?.checkpoint?.content;
  if (payload?.isSuccess !== true || typeof content !== 'string') {
    throw failure('ALIDOCS_CONTENT_MISSING', `Alidocs returned no checkpoint content (errorCode=${payload?.errorCode || ''})`);
  }
  const sha256 = payload?.data?.fileMetaInfo?.extMeta?.markdownCollaboration?.initialContentSha256;
  if (typeof sha256 !== 'string' || !/^[0-9a-f]{64}$/i.test(sha256)) {
    throw failure('ALIDOCS_SHA256_MISSING', 'Alidocs returned no valid checkpoint SHA-256');
  }
  return { content, sha256: sha256.toLowerCase() };
}

export function writeOutput(output, content, overwrite = false) {
  const requested = path.resolve(output);
  let parent;
  try {
    parent = fs.realpathSync(path.dirname(requested));
  } catch {
    throw failure('OUTPUT_PARENT_MISSING', 'the output parent directory does not exist');
  }
  if (!fs.statSync(parent, { throwIfNoEntry: false })?.isDirectory()) {
    throw failure('OUTPUT_PARENT_MISSING', 'the output parent directory does not exist');
  }
  const destination = path.join(parent, path.basename(requested));
  const bytes = Buffer.from(content, 'utf8');
  const current = fs.lstatSync(destination, { throwIfNoEntry: false });
  if (current?.isSymbolicLink()) throw failure('OUTPUT_SYMLINK', 'refusing to write through a symbolic link');
  if (current) {
    if (!current.isFile()) throw failure('OUTPUT_NOT_FILE', 'the output exists and is not a regular file');
    let existing;
    try {
      existing = fs.readFileSync(destination);
    } catch (error) {
      throw failure('OUTPUT_READ_FAILED', `cannot read existing output (${error.code || 'unknown'})`);
    }
    if (existing.equals(bytes)) return { path: destination, unchanged: true };
    if (!overwrite) throw failure('OUTPUT_EXISTS', 'output differs and already exists; pass --overwrite to replace it');
  }
  const temporary = path.join(parent, `.${path.basename(destination)}.tmp-${process.pid}-${randomUUID()}`);
  let created = false;
  let renamed = false;
  try {
    fs.writeFileSync(temporary, bytes, { flag: 'wx', mode: 0o600 });
    created = true;
    fs.chmodSync(temporary, current ? current.mode & 0o777 : 0o600);
    fs.renameSync(temporary, destination);
    renamed = true;
  } catch (error) {
    throw failure('OUTPUT_WRITE_FAILED', `cannot write output (${error.code || 'unknown'})`);
  } finally {
    if (!renamed && created) fs.rmSync(temporary, { force: true });
  }
  return { path: destination, unchanged: false };
}

export function readMetadata(node, execFile = execFileSync) {
  let raw;
  try {
    raw = execFile('dws', ['drive', 'info', '--node', node, '--format', 'json'], {
      encoding: 'utf8',
      timeout: 30_000,
      maxBuffer: 4 * 1024 * 1024,
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  } catch (error) {
    const reason = error.code === 'ENOENT'
      ? 'dws was not found'
      : error.code === 'ETIMEDOUT' || error.killed === true || error.signal === 'SIGTERM'
        ? 'dws timed out'
        : `dws exited with status ${error.status ?? 'unknown'}`;
    throw failure('METADATA_READ_FAILED', `cannot read Drive metadata (${reason}); check dws installation and authentication`);
  }
  return parseMetadata(raw, node);
}

function copyProfileFile(source, destination) {
  if (fs.lstatSync(source).isSymbolicLink()) {
    throw failure('PROFILE_SYMLINK', 'browser session files must not be symbolic links');
  }
  fs.copyFileSync(source, destination);
}

export function cloneProfile(source, destination) {
  try {
    fs.mkdirSync(path.join(destination, 'Default'), { recursive: true, mode: 0o700 });
    copyProfileFile(path.join(source, 'Local State'), path.join(destination, 'Local State'));
    for (const name of ['Cookies', 'Preferences']) {
      copyProfileFile(path.join(source, 'Default', name), path.join(destination, 'Default', name));
    }
    for (const name of ['Local Storage', 'Network']) {
      const from = path.join(source, 'Default', name);
      if (fs.existsSync(from)) {
        fs.cpSync(from, path.join(destination, 'Default', name), {
          recursive: true,
          dereference: false,
          verbatimSymlinks: true,
          filter(sourcePath) {
            if (fs.lstatSync(sourcePath).isSymbolicLink()) {
              throw failure('PROFILE_SYMLINK', 'browser storage contains a symbolic link; refusing to copy it');
            }
            return true;
          },
          force: false,
          errorOnExist: true,
        });
      }
    }
  } catch (error) {
    if (error.code === 'PROFILE_SYMLINK') throw error;
    throw failure('PROFILE_INCOMPLETE', `cannot copy the Chrome web session (${error.code || 'unknown'}); check DWS_CHROME_PROFILE`);
  }
}

export function chromeEnvironment() {
  const environment = { TMPDIR: process.env.TMPDIR || os.tmpdir() };
  for (const name of [
    'HOME', 'PATH', 'USER', 'LOGNAME', 'SHELL', 'LANG', 'LC_ALL', 'LC_CTYPE',
    'DISPLAY', 'WAYLAND_DISPLAY', 'XAUTHORITY', 'XDG_RUNTIME_DIR', 'XDG_DATA_DIRS',
    'DBUS_SESSION_BUS_ADDRESS', 'GNOME_KEYRING_CONTROL',
  ]) {
    if (typeof process.env[name] === 'string') environment[name] = process.env[name];
  }
  return environment;
}

export class PipeTransport {
  constructor(child) {
    this.writer = child.stdio?.[3];
    this.reader = child.stdio?.[4];
    if (!this.writer || !this.reader) throw failure('CHROME_PIPE_FAILED', 'Chrome DevTools pipes are unavailable');
    this.listeners = { message: new Set(), close: new Set() };
    this.buffer = Buffer.alloc(0);
    this.closed = false;
    this.reader.on('data', (chunk) => {
      this.buffer = Buffer.concat([this.buffer, chunk]);
      let boundary;
      while ((boundary = this.buffer.indexOf(0)) !== -1) {
        const message = this.buffer.subarray(0, boundary).toString('utf8');
        this.buffer = this.buffer.subarray(boundary + 1);
        for (const handler of this.listeners.message) handler({ data: message });
      }
    });
    const notify = () => this.notifyClose();
    this.reader.on('end', notify);
    this.reader.on('close', notify);
    this.reader.on('error', notify);
    this.writer.on('error', notify);
    child.once('error', notify);
    child.once('exit', notify);
  }

  addEventListener(type, handler) {
    this.listeners[type].add(handler);
  }

  send(message) {
    this.writer.write(`${message}\0`);
  }

  close() {
    this.writer.destroy();
    this.reader.destroy();
    this.notifyClose();
  }

  notifyClose() {
    if (this.closed) return;
    this.closed = true;
    for (const handler of this.listeners.close) handler();
  }
}

export class Cdp {
  constructor(socket) {
    this.socket = socket;
    this.nextId = 0;
    this.sessionId = null;
    this.pending = new Map();
    this.onEvent = () => {};
    socket.addEventListener('message', (event) => {
      let message;
      try {
        message = JSON.parse(String(event.data));
      } catch {
        for (const pending of this.pending.values()) {
          clearTimeout(pending.timer);
          pending.reject(failure('CDP_INVALID_RESPONSE', 'DevTools returned malformed JSON'));
        }
        this.pending.clear();
        this.close();
        return;
      }
      if (message.id) {
        const pending = this.pending.get(message.id);
        if (!pending) return;
        this.pending.delete(message.id);
        clearTimeout(pending.timer);
        if (message.error) pending.reject(failure('CDP_ERROR', `${pending.method}: ${message.error.message}`));
        else pending.resolve(message.result || {});
      } else {
        this.onEvent(message.method, message.params || {});
      }
    });
    socket.addEventListener('close', () => {
      for (const pending of this.pending.values()) {
        clearTimeout(pending.timer);
        pending.reject(failure('CDP_CLOSED', 'DevTools disconnected'));
      }
      this.pending.clear();
    });
  }

  call(method, params = {}, timeoutMs = 20_000) {
    if (this.socket.closed) return Promise.reject(failure('CDP_CLOSED', 'DevTools disconnected'));
    const id = ++this.nextId;
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(failure('CDP_TIMEOUT', `${method} timed out`));
      }, timeoutMs);
      this.pending.set(id, { resolve, reject, timer, method });
      try {
        const message = { id, method, params };
        if (this.sessionId && !method.startsWith('Browser.')) message.sessionId = this.sessionId;
        this.socket.send(JSON.stringify(message));
      } catch (error) {
        clearTimeout(timer);
        this.pending.delete(id);
        reject(failure('CDP_SEND_FAILED', `cannot send ${method}: ${error.message}`));
      }
    });
  }

  close() {
    this.socket.close();
  }
}

export function createDocumentResponseTracker() {
  const watched = new Set();
  const pending = new Map();
  let resolveResponse;
  let rejectResponse;
  const promise = new Promise((resolve, reject) => {
    resolveResponse = resolve;
    rejectResponse = reject;
  });
  promise.catch(() => {});
  return {
    promise,
    onEvent(method, params) {
      const requestId = params.requestId;
      if (method === 'Network.requestWillBeSent' && params.request?.url === DOCUMENT_DATA_URL) {
        watched.add(requestId);
      } else if (method === 'Network.responseReceived' && (watched.has(requestId) || params.response?.url === DOCUMENT_DATA_URL)) {
        watched.add(requestId);
        const status = params.response.status;
        if (status >= 300 && status < 400) {
          watched.delete(requestId);
          pending.delete(requestId);
          rejectResponse(failure('ALIDOCS_HTTP_STATUS', `document data redirected with HTTP ${status}`));
          return;
        }
        pending.set(requestId, { requestId, status });
      } else if (method === 'Network.loadingFinished' && pending.has(requestId)) {
        const response = pending.get(requestId);
        watched.delete(requestId);
        pending.delete(requestId);
        resolveResponse(response);
      } else if (method === 'Network.loadingFailed' && watched.has(requestId)) {
        watched.delete(requestId);
        pending.delete(requestId);
        rejectResponse(failure('ALIDOCS_REQUEST_FAILED', 'the Alidocs document request failed'));
      }
    },
  };
}

export async function waitForDocumentResponse(tracker, childExit, timeoutMs = 75_000) {
  const exited = childExit.then(() => {
    throw failure('CHROME_EXITED', 'Chrome exited before the document response completed');
  });
  exited.catch(() => {});
  return withTimeout(Promise.race([tracker.promise, exited]), timeoutMs, () => {
    throw failure('ALIDOCS_RESPONSE_TIMEOUT', 'no document response; check the Alidocs web login');
  });
}

export async function readDocumentBody(cdp, response) {
  let body;
  try {
    body = await cdp.call('Network.getResponseBody', { requestId: response.requestId }, 75_000);
  } catch (error) {
    const reason = error?.code || error?.message || 'unknown';
    const wrapped = failure('ALIDOCS_RESPONSE_BODY_UNAVAILABLE', `document response body is unavailable after loading (${reason})`);
    wrapped.cause = error;
    throw wrapped;
  }
  if (typeof body?.body !== 'string') {
    throw failure('ALIDOCS_RESPONSE_INVALID', 'document response body is missing');
  }
  return body;
}

async function fetchFromWebSession(node, chromeBinary, profileSource) {
  const temporaryRoot = process.env.TMPDIR || os.tmpdir();
  const temporary = fs.mkdtempSync(path.join(temporaryRoot, 'hermes-dws-md-'));
  let child;
  let childExit;
  let cdp;
  let spawnError;
  let primaryError;
  try {
    cloneProfile(profileSource, temporary);
    child = spawn(chromeBinary, [
      '--remote-debugging-pipe',
      `--user-data-dir=${temporary}`,
      '--headless=new',
      '--disable-extensions',
      '--disable-background-networking',
      '--disable-component-update',
      '--disable-sync',
      '--disable-dev-shm-usage',
      '--no-first-run',
      '--no-default-browser-check',
      'about:blank',
    ], { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'], env: chromeEnvironment() });
    childExit = new Promise((resolve) => child.once('exit', () => resolve(true)));
    const spawnFailure = new Promise((_, reject) => {
      child.once('error', (error) => {
        spawnError = error;
        reject(failure('CHROME_START_FAILED', `cannot start Chrome: ${error.message}`));
      });
    });
    spawnFailure.catch(() => {});
    cdp = new Cdp(new PipeTransport(child));
    const tracker = createDocumentResponseTracker();
    cdp.onEvent = tracker.onEvent;
    try {
      await Promise.race([
        (async () => {
          const { targetId } = await cdp.call('Target.createTarget', { url: 'about:blank' });
          const attached = await cdp.call('Target.attachToTarget', { targetId, flatten: true });
          cdp.sessionId = attached.sessionId;
          await cdp.call('Network.enable');
        })(),
        spawnFailure,
      ]);
    } catch (error) {
      if (spawnError) throw failure('CHROME_START_FAILED', `cannot start Chrome: ${spawnError.message}`);
      if (child.exitCode !== null || child.signalCode) throw failure('CHROME_EXITED', 'Chrome exited before answering on its DevTools pipe');
      throw error;
    }
    await cdp.call('Page.enable');
    const navigation = await cdp.call('Page.navigate', { url: `${NODE_URL_PREFIX}${node}?doc_type=wiki_preview` });
    assertNavigationResult(navigation);
    const response = await waitForDocumentResponse(tracker, childExit);
    const body = await readDocumentBody(cdp, response);
    return parseDocumentData(body.base64Encoded ? Buffer.from(body.body, 'base64').toString('utf8') : body.body, response.status);
  } catch (error) {
    primaryError = error;
    throw error;
  } finally {
    if (cdp) {
      try {
        await withTimeout(cdp.call('Browser.close'), 5000, () => {
          throw failure('CDP_TIMEOUT', 'Browser.close timed out');
        });
      } catch {
        // The browser may close the DevTools socket before acknowledging.
      }
      cdp.close();
    }
    if (child && child.pid && child.exitCode === null && !child.signalCode) {
      const waitForExit = () => {
        if (child.exitCode !== null || child.signalCode) return Promise.resolve(true);
        return withTimeout(childExit, 10_000, () => false);
      };
      if (await waitForExit() === false) {
        child.kill('SIGTERM');
        if (await waitForExit() === false) {
          child.kill('SIGKILL');
          await waitForExit();
        }
      }
    }
    const cleanupError = await removeTemporaryProfile(temporary);
    handleCleanupError(primaryError, cleanupError);
  }
}

export function parseArgs(argv) {
  const options = { overwrite: false };
  for (let index = 0; index < argv.length; index += 1) {
    const argument = argv[index];
    if (argument === '--overwrite') options.overwrite = true;
    else if (['--node', '--output', '--chrome', '--profile'].includes(argument)) {
      const value = argv[++index];
      if (!value || value.startsWith('--')) throw failure('ARGUMENT_MISSING', `${argument} requires a value`);
      options[argument.slice(2)] = value;
    } else throw failure('ARGUMENT_UNKNOWN', `unknown argument: ${argument}`);
  }
  if (!options.node) throw failure('ARGUMENT_MISSING', '--node is required');
  return options;
}

async function main() {
  const options = parseArgs(process.argv.slice(2));
  assertSupportedPlatform();
  assertNodeVersion();
  const node = normalizeNode(options.node);
  const metadata = readMetadata(node);
  const result = await fetchFromWebSession(
    node,
    options.chrome || process.env.DWS_CHROME || 'google-chrome',
    options.profile || process.env.DWS_CHROME_PROFILE || path.join(os.homedir(), '.config', 'google-chrome'),
  );
  const digest = validateDocument(metadata, result);
  const output = options.output ? writeOutput(options.output, result.content, options.overwrite) : null;
  if (!output) process.stdout.write(result.content);
  const summary = {
    success: true,
    source: 'alidocs_web_session',
    node,
    name: metadata.name,
    ...digest,
    ...(output || {}),
  };
  process.stderr.write(`${JSON.stringify(summary)}\n`);
}

if (isMainModule(import.meta.url, process.argv[1])) {
  main().catch((error) => {
    process.stderr.write(`${JSON.stringify({ success: false, code: error.code || 'WEB_FALLBACK_FAILED', message: error.message })}\n`);
    process.exitCode = 1;
  });
}
