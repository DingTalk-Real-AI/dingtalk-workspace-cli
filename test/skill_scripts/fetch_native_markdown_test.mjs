import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { PassThrough } from 'node:stream';
import test from 'node:test';
import { pathToFileURL } from 'node:url';

import {
  Cdp,
  PipeTransport,
  assertDocumentStatus,
  assertNavigationResult,
  assertNodeVersion,
  assertSupportedPlatform,
  chromeEnvironment,
  cloneProfile,
  createDocumentResponseTracker,
  handleCleanupError,
  isMainModule,
  normalizeNode,
  parseArgs,
  parseDocumentData,
  parseMetadata,
  readMetadata,
  readDocumentBody,
  removeTemporaryProfile,
  validateDocument,
  verifyContent,
  waitForDocumentResponse,
  withTimeout,
  writeOutput,
} from '../../skills/multi/dingtalk-misc/scripts/fetch-native-markdown.mjs';

const NODE = '9E05BDRVQyP0zMgyfZrp1rgdV63zgkYA';
const CONTENT = '# Title\n\nbody\n';
const BYTES = Buffer.from(CONTENT, 'utf8');
const MD5 = createHash('md5').update(BYTES).digest('base64');
const SHA256 = createHash('sha256').update(BYTES).digest('hex');

function metadataResult(overrides = {}) {
  return {
    type: 'FILE',
    extension: 'md',
    fileId: NODE,
    fileSize: BYTES.length,
    md5: MD5,
    name: 'sample.md',
    status: 'NORMAL',
    ...overrides,
  };
}

function metadataEnvelope(overrides) {
  return { success: true, result: metadataResult(overrides) };
}

function documentBody(content = CONTENT, sha256 = SHA256) {
  return JSON.stringify({
    isSuccess: true,
    data: {
      documentContent: { checkpoint: { content }, deltas: { list: [] } },
      fileMetaInfo: { extMeta: { markdownCollaboration: { initialContentSha256: sha256 } } },
      accessToken: 'must-not-be-output',
    },
  });
}

function temporaryDirectory(t) {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), 'dws-md-test-'));
  t.after(() => fs.rmSync(directory, { recursive: true, force: true }));
  return directory;
}

test('fails closed on platforms outside the verified Linux browser path', () => {
  assert.doesNotThrow(() => assertSupportedPlatform('linux'));
  assert.throws(() => assertSupportedPlatform('win32'), { code: 'PLATFORM_UNSUPPORTED' });
  assert.throws(() => assertSupportedPlatform('darwin'), { code: 'PLATFORM_UNSUPPORTED' });
});

test('requires the documented Node major version explicitly', () => {
  assert.doesNotThrow(() => assertNodeVersion('22.0.0'));
  assert.doesNotThrow(() => assertNodeVersion('24.1.0'));
  assert.throws(() => assertNodeVersion('20.19.0'), { code: 'NODE_VERSION_UNSUPPORTED' });
  assert.throws(() => assertNodeVersion('invalid'), { code: 'NODE_VERSION_UNSUPPORTED' });
});

test('normalizes only an Alidocs node URL or a full node ID', () => {
  assert.equal(normalizeNode(`https://alidocs.dingtalk.com/i/nodes/${NODE}?doc_type=wiki_preview`), NODE);
  assert.equal(normalizeNode(NODE), NODE);
  assert.equal(normalizeNode('A'.repeat(20)), 'A'.repeat(20));
  assert.equal(normalizeNode('B'.repeat(80)), 'B'.repeat(80));
  for (const value of [
    `http://alidocs.dingtalk.com/i/nodes/${NODE}`,
    `https://example.invalid/i/nodes/${NODE}`,
    `https://alidocs.dingtalk.com/i/nodes/${NODE}/extra`,
    'short',
    'A'.repeat(19),
    'B'.repeat(81),
    'not a node URL',
  ]) {
    assert.throws(() => normalizeNode(value), { code: 'NODE_INVALID' });
  }
});

test('accepts only consistent native Markdown file metadata', () => {
  assert.equal(parseMetadata(JSON.stringify(metadataEnvelope()), NODE).name, 'sample.md');
  const normalized = metadataEnvelope({ extension: '.MD' });
  assert.equal(parseMetadata(JSON.stringify(normalized), NODE).name, 'sample.md');
  assert.throws(() => parseMetadata('{', NODE), { code: 'METADATA_INVALID' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ type: 'DOC' })), NODE), { code: 'METADATA_NOT_FILE' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ extension: 'pdf' })), NODE), { code: 'METADATA_NOT_MARKDOWN' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ status: 'DELETED' })), NODE), { code: 'METADATA_NOT_NORMAL' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ fileId: 'another-node' })), NODE), { code: 'METADATA_NODE_MISMATCH' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ fileId: undefined })), NODE), { code: 'METADATA_NODE_MISMATCH' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ md5: undefined })), NODE), { code: 'METADATA_INCOMPLETE' });
  assert.throws(() => parseMetadata(JSON.stringify({ success: false, result: metadataResult() }), NODE), { code: 'METADATA_NOT_FILE' });
  assert.throws(() => parseMetadata(JSON.stringify({ success: true, result: null }), NODE), { code: 'METADATA_NOT_FILE' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ fileSize: '14' })), NODE), { code: 'METADATA_INCOMPLETE' });
  assert.throws(() => parseMetadata(JSON.stringify(metadataEnvelope({ fileSize: -1 })), NODE), { code: 'METADATA_INCOMPLETE' });
});

test('reads Drive metadata through the bounded dws command and maps failures', () => {
  const metadata = readMetadata(NODE, (command, args, options) => {
    assert.equal(command, 'dws');
    assert.deepEqual(args, ['drive', 'info', '--node', NODE, '--format', 'json']);
    assert.equal(options.timeout, 30_000);
    assert.equal(options.maxBuffer, 4 * 1024 * 1024);
    return JSON.stringify(metadataEnvelope());
  });
  assert.equal(metadata.name, 'sample.md');
  for (const [code, message] of [['ENOENT', /dws was not found/], ['ETIMEDOUT', /dws timed out/]]) {
    assert.throws(() => readMetadata(NODE, () => {
      throw Object.assign(new Error(code), { code });
    }), (error) => {
      assert.equal(error.code, 'METADATA_READ_FAILED');
      assert.match(error.message, message);
      return true;
    });
  }
  for (const timeoutError of [{ killed: true }, { signal: 'SIGTERM' }]) {
    assert.throws(() => readMetadata(NODE, () => { throw timeoutError; }), /dws timed out/);
  }
});

test('distinguishes web-session rejection from transport success', () => {
  assert.doesNotThrow(() => assertDocumentStatus(200));
  assert.throws(() => assertDocumentStatus(401), { code: 'WEB_SESSION_UNAUTHORIZED' });
  assert.throws(() => assertDocumentStatus(403), { code: 'WEB_SESSION_UNAUTHORIZED' });
  assert.throws(() => assertDocumentStatus(302), { code: 'ALIDOCS_HTTP_ERROR' });
  assert.throws(() => assertDocumentStatus(503), { code: 'ALIDOCS_HTTP_ERROR' });
});

test('reports navigation failure without waiting for a document response', () => {
  assert.doesNotThrow(() => assertNavigationResult({ frameId: 'frame' }));
  assert.throws(() => assertNavigationResult({ errorText: 'net::ERR_NAME_NOT_RESOLVED' }), { code: 'ALIDOCS_NAVIGATION_FAILED' });
});

test('extracts checkpoint content without leaking response credentials', () => {
  const result = parseDocumentData(documentBody());
  assert.deepEqual(result, { content: CONTENT, sha256: SHA256 });
  assert.deepEqual(parseDocumentData(documentBody(CONTENT, SHA256.toUpperCase())), { content: CONTENT, sha256: SHA256 });
  assert.equal(JSON.stringify(result).includes('must-not-be-output'), false);
  assert.throws(() => parseDocumentData('{'), { code: 'ALIDOCS_RESPONSE_INVALID' });
  assert.throws(() => parseDocumentData(documentBody(), 401), { code: 'WEB_SESSION_UNAUTHORIZED' });
  assert.throws(() => parseDocumentData(JSON.stringify({ isSuccess: false, errorCode: 'forbidden' }), 200), { code: 'ALIDOCS_CONTENT_MISSING' });
  assert.throws(() => parseDocumentData(documentBody({ text: CONTENT })), { code: 'ALIDOCS_CONTENT_MISSING' });
  assert.throws(() => parseDocumentData(documentBody(CONTENT, null)), { code: 'ALIDOCS_SHA256_MISSING' });
  assert.throws(() => parseDocumentData(documentBody(CONTENT, 'not-a-digest')), { code: 'ALIDOCS_SHA256_MISSING' });
});

test('verifies Drive MD5, byte size and checkpoint SHA-256 independently', () => {
  assert.deepEqual(verifyContent(metadataResult(), CONTENT), { size: BYTES.length, md5: MD5, sha256: SHA256 });
  assert.deepEqual(verifyContent(metadataResult({ fileSize: 0, md5: '1B2M2Y8AsgTpgAmY7PhCfg==' }), ''), {
    size: 0,
    md5: '1B2M2Y8AsgTpgAmY7PhCfg==',
    sha256: 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855',
  });
  assert.deepEqual(validateDocument(metadataResult(), { content: CONTENT, sha256: SHA256 }), { size: BYTES.length, md5: MD5, sha256: SHA256 });
  assert.deepEqual(verifyContent(metadataResult({ md5: createHash('md5').update(BYTES).digest('hex').toUpperCase() }), CONTENT), {
    size: BYTES.length,
    md5: MD5,
    sha256: SHA256,
  });
  assert.throws(() => verifyContent(metadataResult(), `${CONTENT}X`), { code: 'CONTENT_SIZE_MISMATCH' });
  const changed = CONTENT.replace('Title', 'Other');
  assert.equal(changed.length, CONTENT.length);
  assert.throws(() => verifyContent(metadataResult(), changed), { code: 'CONTENT_MD5_MISMATCH' });
  assert.throws(() => validateDocument(metadataResult(), { content: CONTENT, sha256: '0'.repeat(64) }), { code: 'CONTENT_SHA256_MISMATCH' });
  const unicode = '# 标题\n';
  const unicodeBytes = Buffer.byteLength(unicode, 'utf8');
  assert.equal(verifyContent(metadataResult({ fileSize: unicodeBytes, md5: createHash('md5').update(unicode).digest('base64') }), unicode).size, unicodeBytes);
  assert.throws(() => verifyContent(metadataResult({ fileSize: 0 }), CONTENT), { code: 'CONTENT_SIZE_MISMATCH' });
});

test('writes atomically and protects existing output and symlinks', (t) => {
  const directory = temporaryDirectory(t);
  const output = path.join(directory, 'doc.md');
  assert.throws(() => writeOutput(path.join(directory, 'missing', 'doc.md'), CONTENT), { code: 'OUTPUT_PARENT_MISSING' });
  assert.throws(() => writeOutput(directory, CONTENT), { code: 'OUTPUT_NOT_FILE' });
  fs.writeFileSync(output, 'KEEP-ME');
  fs.chmodSync(output, 0o640);
  assert.throws(() => writeOutput(output, CONTENT), { code: 'OUTPUT_EXISTS' });
  assert.equal(fs.readFileSync(output, 'utf8'), 'KEEP-ME');
  assert.equal(writeOutput(output, CONTENT, true).unchanged, false);
  assert.equal(fs.statSync(output).mode & 0o777, 0o640);
  assert.equal(writeOutput(output, CONTENT).unchanged, true);
  const fresh = path.join(directory, 'fresh.md');
  writeOutput(fresh, CONTENT);
  assert.equal(fs.readFileSync(fresh, 'utf8'), CONTENT);
  assert.equal(fs.statSync(fresh).mode & 0o777, 0o600);
  const link = path.join(directory, 'link.md');
  fs.symlinkSync(output, link);
  assert.throws(() => writeOutput(link, CONTENT, true), { code: 'OUTPUT_SYMLINK' });
  assert.equal(fs.readdirSync(directory).some((name) => name.includes('.tmp-')), false);
});

test('canonicalizes a symlinked output parent but still rejects a symlinked destination', (t) => {
  const directory = temporaryDirectory(t);
  const realParent = path.join(directory, 'real-parent');
  const linkedParent = path.join(directory, 'linked-parent');
  fs.mkdirSync(realParent);
  fs.symlinkSync(realParent, linkedParent);
  const written = writeOutput(path.join(linkedParent, 'result.md'), CONTENT);
  assert.equal(written.path, path.join(fs.realpathSync(realParent), 'result.md'));
  assert.equal(fs.readFileSync(path.join(realParent, 'result.md'), 'utf8'), CONTENT);
  const linkedOutput = path.join(realParent, 'linked.md');
  fs.symlinkSync(path.join(realParent, 'result.md'), linkedOutput);
  assert.throws(() => writeOutput(linkedOutput, CONTENT, true), { code: 'OUTPUT_SYMLINK' });
});

test('maps an unreadable existing output to a structured error', (t) => {
  const directory = temporaryDirectory(t);
  const output = path.join(directory, 'doc.md');
  fs.writeFileSync(output, 'KEEP-ME');
  const originalRead = fs.readFileSync;
  try {
    fs.readFileSync = () => {
      throw Object.assign(new Error('simulated read failure'), { code: 'EACCES' });
    };
    assert.throws(() => writeOutput(output, CONTENT, true), { code: 'OUTPUT_READ_FAILED' });
  } finally {
    fs.readFileSync = originalRead;
  }
  assert.equal(fs.readFileSync(output, 'utf8'), 'KEEP-ME');
});

test('removes the temporary output when rename fails', (t) => {
  const directory = temporaryDirectory(t);
  const originalRename = fs.renameSync;
  try {
    fs.renameSync = () => {
      throw Object.assign(new Error('simulated rename failure'), { code: 'EPERM' });
    };
    assert.throws(() => writeOutput(path.join(directory, 'doc.md'), CONTENT), { code: 'OUTPUT_WRITE_FAILED' });
  } finally {
    fs.renameSync = originalRename;
  }
  assert.deepEqual(fs.readdirSync(directory), []);
});

test('does not delete a pre-existing temporary file when creation fails', (t) => {
  const directory = temporaryDirectory(t);
  const originalWrite = fs.writeFileSync;
  const originalRemove = fs.rmSync;
  let removed = false;
  try {
    fs.writeFileSync = () => {
      throw Object.assign(new Error('simulated collision'), { code: 'EEXIST' });
    };
    fs.rmSync = () => {
      removed = true;
    };
    assert.throws(() => writeOutput(path.join(directory, 'doc.md'), CONTENT), { code: 'OUTPUT_WRITE_FAILED' });
  } finally {
    fs.writeFileSync = originalWrite;
    fs.rmSync = originalRemove;
  }
  assert.equal(removed, false);
  assert.deepEqual(fs.readdirSync(directory), []);
});

test('rejects an option that consumes another option as its value', () => {
  assert.deepEqual(parseArgs(['--node', NODE, '--overwrite']), { node: NODE, overwrite: true });
  assert.deepEqual(parseArgs(['--node', NODE, '--chrome', '/opt/chrome', '--profile', '/tmp/profile']), {
    node: NODE,
    overwrite: false,
    chrome: '/opt/chrome',
    profile: '/tmp/profile',
  });
  assert.throws(() => parseArgs(['--node']), { code: 'ARGUMENT_MISSING' });
  assert.throws(() => parseArgs(['--node', NODE, '--output', '--overwrite']), { code: 'ARGUMENT_MISSING' });
  assert.throws(() => parseArgs(['--node', NODE, '--unknown']), { code: 'ARGUMENT_UNKNOWN' });
});

test('recognizes the main module through a symbolic link', (t) => {
  const directory = temporaryDirectory(t);
  const real = path.join(directory, 'real.mjs');
  const link = path.join(directory, 'link.mjs');
  fs.writeFileSync(real, '');
  fs.symlinkSync(real, link);
  assert.equal(isMainModule(pathToFileURL(real).href, link), true);
  assert.equal(isMainModule(pathToFileURL(real).href, path.join(directory, 'missing.mjs')), false);
  assert.equal(isMainModule(pathToFileURL(real).href, undefined), false);
});

test('copies only the browser state needed for the web session', (t) => {
  const directory = temporaryDirectory(t);
  const source = path.join(directory, 'source');
  const destination = path.join(directory, 'destination');
  fs.mkdirSync(path.join(source, 'Default', 'Network'), { recursive: true });
  fs.mkdirSync(path.join(source, 'Default', 'Local Storage'), { recursive: true });
  fs.writeFileSync(path.join(source, 'Local State'), '{}');
  for (const name of ['Cookies', 'Preferences', 'History']) fs.writeFileSync(path.join(source, 'Default', name), name);
  fs.writeFileSync(path.join(source, 'Default', 'Network', 'state'), 'network');
  fs.writeFileSync(path.join(source, 'Default', 'Local Storage', 'state'), 'local');
  cloneProfile(source, destination);
  assert.equal(fs.readFileSync(path.join(destination, 'Local State'), 'utf8'), '{}');
  assert.equal(fs.readFileSync(path.join(destination, 'Default', 'Cookies'), 'utf8'), 'Cookies');
  assert.equal(fs.readFileSync(path.join(destination, 'Default', 'Network', 'state'), 'utf8'), 'network');
  assert.equal(fs.readFileSync(path.join(destination, 'Default', 'Local Storage', 'state'), 'utf8'), 'local');
  assert.equal(fs.existsSync(path.join(destination, 'Default', 'History')), false);
});

test('rejects symlinked browser storage instead of carrying links into the temporary profile', (t) => {
  const directory = temporaryDirectory(t);
  const source = path.join(directory, 'source');
  const destination = path.join(directory, 'destination');
  fs.mkdirSync(path.join(source, 'Default', 'Network'), { recursive: true });
  fs.writeFileSync(path.join(source, 'Local State'), '{}');
  fs.writeFileSync(path.join(source, 'Default', 'Cookies'), 'Cookies');
  fs.writeFileSync(path.join(source, 'Default', 'Preferences'), '{}');
  const outside = path.join(directory, 'outside');
  fs.writeFileSync(outside, 'outside');
  fs.symlinkSync(outside, path.join(source, 'Default', 'Network', 'linked-state'));
  assert.throws(() => cloneProfile(source, destination), { code: 'PROFILE_SYMLINK' });
  assert.equal(fs.existsSync(path.join(destination, 'Default', 'Network', 'linked-state')), false);
});

test('rejects symbolic links for each top-level browser session file', (t) => {
  const directory = temporaryDirectory(t);
  const outside = path.join(directory, 'outside');
  fs.writeFileSync(outside, 'outside');
  for (const name of ['Local State', 'Cookies', 'Preferences']) {
    const source = path.join(directory, `source-${name}`);
    const destination = path.join(directory, `destination-${name}`);
    fs.mkdirSync(path.join(source, 'Default'), { recursive: true });
    fs.writeFileSync(path.join(source, 'Local State'), '{}');
    fs.writeFileSync(path.join(source, 'Default', 'Cookies'), 'Cookies');
    fs.writeFileSync(path.join(source, 'Default', 'Preferences'), '{}');
    const target = name === 'Local State' ? path.join(source, name) : path.join(source, 'Default', name);
    fs.rmSync(target);
    fs.symlinkSync(outside, target);
    assert.throws(() => cloneProfile(source, destination), { code: 'PROFILE_SYMLINK' });
  }
});

test('passes only browser-required environment values to Chrome', () => {
  const previous = process.env.DWS_TEST_SECRET;
  const previousTmpdir = process.env.TMPDIR;
  process.env.DWS_TEST_SECRET = 'must-not-pass';
  process.env.TMPDIR = '/tmp/dws-chrome-temp';
  try {
    const environment = chromeEnvironment();
    assert.equal(environment.DWS_TEST_SECRET, undefined);
    assert.equal(environment.TMPDIR, '/tmp/dws-chrome-temp');
    if (process.env.DBUS_SESSION_BUS_ADDRESS) {
      assert.equal(environment.DBUS_SESSION_BUS_ADDRESS, process.env.DBUS_SESSION_BUS_ADDRESS);
    }
  } finally {
    if (previous === undefined) delete process.env.DWS_TEST_SECRET;
    else process.env.DWS_TEST_SECRET = previous;
    if (previousTmpdir === undefined) delete process.env.TMPDIR;
    else process.env.TMPDIR = previousTmpdir;
  }
});

test('maps missing browser session files to a structured profile error', (t) => {
  const directory = temporaryDirectory(t);
  assert.throws(() => cloneProfile(path.join(directory, 'missing'), path.join(directory, 'destination')), { code: 'PROFILE_INCOMPLETE' });
});

test('uses NUL-framed pipe messages without opening a DevTools TCP port', (t) => {
  const writer = new PassThrough();
  const reader = new PassThrough();
  const child = { stdio: [null, null, null, writer, reader], once() {} };
  const transport = new PipeTransport(child);
  const cdp = new Cdp(transport);
  t.after(() => { cdp.close(); });
  const result = cdp.call('Network.enable');
  result.catch(() => {});
  const rawCommand = writer.read();
  assert.equal(rawCommand[rawCommand.length - 1], 0);
  const command = JSON.parse(rawCommand.subarray(0, -1).toString('utf8'));
  const response = `${JSON.stringify({ id: command.id, result: { ok: true } })}\0`;
  reader.write(response.slice(0, 5));
  reader.write(response.slice(5));
  return result.then((value) => {
    assert.deepEqual(value, { ok: true });
    cdp.sessionId = 'session-1';
    const second = cdp.call('Page.enable');
    second.catch(() => {});
    const secondCommand = JSON.parse(writer.read().subarray(0, -1).toString('utf8'));
    assert.equal(secondCommand.sessionId, 'session-1');
    reader.write(`${JSON.stringify({ id: secondCommand.id, result: {} })}\0`);
    return second;
  }).then(() => {
    let closes = 0;
    transport.addEventListener('close', () => { closes += 1; });
    transport.close();
    transport.close();
    assert.equal(closes, 1);
    return assert.rejects(cdp.call('Runtime.evaluate', {}, 50), { code: 'CDP_CLOSED' });
  });
});

test('tracks final document responses by request ID and rejects redirects', async () => {
  const tracker = createDocumentResponseTracker();
  tracker.onEvent('Network.responseReceived', { requestId: 'two', response: { url: 'https://example.invalid/', status: 200 } });
  tracker.onEvent('Network.loadingFinished', { requestId: 'two' });
  tracker.onEvent('Network.responseReceived', { requestId: 'one', response: { url: 'https://alidocs.dingtalk.com/api/document/data', status: 200 } });
  tracker.onEvent('Network.loadingFinished', { requestId: 'one' });
  assert.deepEqual(await tracker.promise, { requestId: 'one', status: 200 });
  const redirected = createDocumentResponseTracker();
  const rejected = assert.rejects(redirected.promise, { code: 'ALIDOCS_HTTP_STATUS' });
  redirected.onEvent('Network.responseReceived', { requestId: 'three', response: { url: 'https://alidocs.dingtalk.com/api/document/data', status: 302 } });
  await rejected;
});

test('propagates a tracked document request failure', async () => {
  const tracker = createDocumentResponseTracker();
  const rejected = assert.rejects(tracker.promise, { code: 'ALIDOCS_REQUEST_FAILED' });
  tracker.onEvent('Network.responseReceived', { requestId: 'one', response: { url: 'https://alidocs.dingtalk.com/api/document/data', status: 200 } });
  tracker.onEvent('Network.loadingFailed', { requestId: 'one' });
  await rejected;
});

test('rejects a target request that fails before response headers arrive', async () => {
  const tracker = createDocumentResponseTracker();
  const rejected = assert.rejects(tracker.promise, { code: 'ALIDOCS_REQUEST_FAILED' });
  tracker.onEvent('Network.requestWillBeSent', { requestId: 'asset', request: { url: 'https://alidocs.dingtalk.com/favicon.ico' } });
  tracker.onEvent('Network.loadingFailed', { requestId: 'asset' });
  tracker.onEvent('Network.requestWillBeSent', { requestId: 'early', request: { url: 'https://alidocs.dingtalk.com/api/document/data' } });
  tracker.onEvent('Network.loadingFailed', { requestId: 'early' });
  await rejected;
});

test('races the document response against browser exit', async () => {
  const waiting = createDocumentResponseTracker();
  await assert.rejects(waitForDocumentResponse(waiting, Promise.resolve(), 1000), { code: 'CHROME_EXITED' });
  const completed = createDocumentResponseTracker();
  completed.onEvent('Network.responseReceived', { requestId: 'doc', response: { url: 'https://alidocs.dingtalk.com/api/document/data', status: 200 } });
  completed.onEvent('Network.loadingFinished', { requestId: 'doc' });
  let releaseExit;
  const childExit = new Promise((resolve) => { releaseExit = resolve; });
  const response = await waitForDocumentResponse(completed, childExit, 1000);
  assert.equal(response.requestId, 'doc');
  releaseExit();
  await new Promise((resolve) => setTimeout(resolve, 20));
});

test('observes a tracked request rejection that arrives after the response timeout', async () => {
  const tracker = createDocumentResponseTracker();
  await assert.rejects(withTimeout(tracker.promise, 5, () => {
    throw Object.assign(new Error('deadline'), { code: 'TEST_TIMEOUT' });
  }), { code: 'TEST_TIMEOUT' });
  tracker.onEvent('Network.responseReceived', { requestId: 'late', response: { url: 'https://alidocs.dingtalk.com/api/document/data', status: 200 } });
  tracker.onEvent('Network.loadingFailed', { requestId: 'late' });
  await new Promise((resolve) => setTimeout(resolve, 20));
});

test('observes a tracker rejection even when its promise is abandoned', async () => {
  const tracker = createDocumentResponseTracker();
  tracker.onEvent('Network.responseReceived', { requestId: 'late', response: { url: 'https://alidocs.dingtalk.com/api/document/data', status: 200 } });
  tracker.onEvent('Network.loadingFailed', { requestId: 'late' });
  await new Promise((resolve) => setTimeout(resolve, 20));
});

test('bounds response-body reads and maps CDP body failures explicitly', async () => {
  const calls = [];
  const body = await readDocumentBody({
    async call(method, params, timeout) {
      calls.push({ method, params, timeout });
      return { body: 'raw markdown', base64Encoded: false };
    },
  }, { requestId: 'doc-1' });
  assert.equal(body.body, 'raw markdown');
  assert.deepEqual(calls, [{ method: 'Network.getResponseBody', params: { requestId: 'doc-1' }, timeout: 75_000 }]);
  await assert.rejects(readDocumentBody({ async call() { throw new Error('evicted'); } }, { requestId: 'doc-2' }), (error) => {
    assert.equal(error.code, 'ALIDOCS_RESPONSE_BODY_UNAVAILABLE');
    assert.match(error.message, /evicted/);
    assert.equal(error.cause?.message, 'evicted');
    return true;
  });
  await assert.rejects(readDocumentBody({ async call() { return { base64Encoded: true }; } }, { requestId: 'doc-3' }), {
    code: 'ALIDOCS_RESPONSE_INVALID',
  });
});

test('clears timeout handles after both settlement paths', () => {
  const moduleUrl = new URL('../../skills/multi/dingtalk-misc/scripts/fetch-native-markdown.mjs', import.meta.url).href;
  const program = `
    import { withTimeout } from '${moduleUrl}';
    await withTimeout(Promise.resolve('ok'), 60_000, () => 'timeout');
    try {
      await withTimeout(new Promise(() => {}), 10, () => {
        throw Object.assign(new Error('deadline'), { code: 'TEST_TIMEOUT' });
      });
    } catch (error) {
      if (error.code !== 'TEST_TIMEOUT') throw error;
    }
  `;
  execFileSync(process.execPath, ['--input-type=module', '--eval', program], {
    timeout: 5000,
    stdio: 'pipe',
  });
});

test('keeps a later rejection observed after the timeout wins', async () => {
  let rejectLater;
  const late = new Promise((_, reject) => { rejectLater = reject; });
  await assert.rejects(withTimeout(late, 5, () => {
    throw Object.assign(new Error('deadline'), { code: 'TEST_TIMEOUT' });
  }), { code: 'TEST_TIMEOUT' });
  rejectLater(new Error('late failure'));
  await new Promise((resolve) => setTimeout(resolve, 20));
});

test('preserves the primary error when profile cleanup also fails', () => {
  const primary = Object.assign(new Error('primary'), { code: 'PRIMARY_ERROR' });
  const cleanup = Object.assign(new Error('cleanup'), { code: 'EBUSY' });
  assert.doesNotThrow(() => handleCleanupError(primary, cleanup));
  assert.equal(primary.code, 'PRIMARY_ERROR');
  assert.equal(primary.cleanupError, cleanup);
  assert.match(primary.message, /primary.*EBUSY/);
  assert.throws(() => handleCleanupError(null, cleanup), { code: 'EBUSY' });
  assert.doesNotThrow(() => handleCleanupError(null, null));
});

test('returns non-retryable cleanup errors without masking the primary error', async () => {
  const originalRm = fs.rmSync;
  let calls = 0;
  try {
    fs.rmSync = () => {
      calls += 1;
      throw Object.assign(new Error('denied'), { code: 'EPERM' });
    };
    const cleanup = await removeTemporaryProfile('/unused-profile-path');
    assert.equal(cleanup.code, 'EPERM');
    assert.equal(calls, 1);
    const primary = Object.assign(new Error('primary'), { code: 'PRIMARY_ERROR' });
    assert.doesNotThrow(() => handleCleanupError(primary, cleanup));
    assert.equal(primary.code, 'PRIMARY_ERROR');
  } finally {
    fs.rmSync = originalRm;
  }
});

test('retries transient profile cleanup failures until removal succeeds', async (t) => {
  const directory = temporaryDirectory(t);
  const target = path.join(directory, 'profile');
  fs.mkdirSync(target);
  const originalRm = fs.rmSync;
  let calls = 0;
  try {
    fs.rmSync = (...args) => {
      calls += 1;
      if (calls < 3) throw Object.assign(new Error('busy'), { code: 'ENOTEMPTY' });
      return originalRm(...args);
    };
    assert.equal(await removeTemporaryProfile(target), null);
  } finally {
    fs.rmSync = originalRm;
  }
  assert.equal(calls, 3);
  assert.equal(fs.existsSync(target), false);
});

test('rejects pending CDP calls with a structured error for malformed JSON', async () => {
  const listeners = new Map();
  const socket = {
    closed: false,
    addEventListener(type, handler) {
      listeners.set(type, handler);
    },
    send() {},
    close() {
      this.closed = true;
    },
  };
  const cdp = new Cdp(socket);
  const pending = cdp.call('Network.test');
  const rejected = assert.rejects(pending, { code: 'CDP_INVALID_RESPONSE' });
  listeners.get('message')({ data: 'not-json' });
  await rejected;
  assert.equal(socket.closed, true);
  assert.equal(cdp.pending.size, 0);
});

test('maps a closed CDP socket send to a structured error', async () => {
  const socket = {
    addEventListener() {},
    send() {
      throw new Error('socket is closed');
    },
    close() {},
  };
  const cdp = new Cdp(socket);
  await assert.rejects(cdp.call('Network.test'), { code: 'CDP_SEND_FAILED' });
  assert.equal(cdp.pending.size, 0);
});

test('resolves CDP results and rejects pending calls on close', async () => {
  const listeners = new Map();
  const socket = {
    addEventListener(type, handler) {
      listeners.set(type, handler);
    },
    send() {},
    close() {},
  };
  const cdp = new Cdp(socket);
  const result = cdp.call('Network.test');
  listeners.get('message')({ data: JSON.stringify({ id: 1, result: { ok: true } }) });
  assert.deepEqual(await result, { ok: true });
  const pending = cdp.call('Network.next');
  const rejected = assert.rejects(pending, { code: 'CDP_CLOSED' });
  listeners.get('close')();
  await rejected;
});
