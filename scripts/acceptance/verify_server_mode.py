"""Offline binary acceptance; every process and HTTP thread is joined."""
import difflib
import http.client
import http.server
import json
import os
import pathlib
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time

binary = str(pathlib.Path(sys.argv[1]).resolve())
started = time.monotonic()
passed = 0
calls = []
lock = threading.Lock()
blocked = threading.Event()
release = threading.Event()


class Mock(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get('Content-Length', 0)))
        with lock:
            calls.append((dict(self.headers), body))
        if b'drain-fixture' in body:
            blocked.set()
            release.wait(10)
        if self.headers.get('Authorization') == 'Bearer expired-fixture':
            self.send_response(401)
            self.end_headers()
            self.wfile.write(b'expired token')
            return
        value = {'tenant': 'fixture', 'items': [1, 2]}
        data = json.dumps({'jsonrpc': '2.0', 'id': 3, 'result': {'content': [
            {'type': 'text', 'text': json.dumps(value)}]}}).encode()
        self.send_response(200)
        self.send_header('Content-Type', 'application/json')
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)


class UnixHTTP(http.client.HTTPConnection):
    def __init__(self, path, timeout):
        super().__init__("localhost", timeout=timeout)
        self.path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(self.path)


def check(label, fn):
    global passed
    start = time.monotonic()
    try:
        fn()
    except Exception:
        print(f'FAIL {label} {(time.monotonic()-start)*1000:.1f}ms', flush=True)
        raise
    passed += 1
    print(f'PASS {label} {(time.monotonic()-start)*1000:.1f}ms', flush=True)


def require(value, detail):
    if not value:
        raise AssertionError(detail)


def canonical(text):
    try:
        return json.loads(text)
    except ValueError:
        return text.strip()


mock = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Mock)
thread = threading.Thread(target=mock.serve_forever)
thread.start()
try:
    with tempfile.TemporaryDirectory(prefix='dws-s-') as tmp:
        root = pathlib.Path(tmp)
        home = root / 'home'
        (home / '.dws').mkdir(parents=True)
        sentinel = home / '.dws' / 'profiles.json'
        sentinel.write_text('{"sentinel":"host-secret-must-not-be-read"}')
        env = dict(os.environ, HOME=str(home), DWS_NO_UPDATE_CHECK='1', DO_NOT_TRACK='1',
                   DWS_ALLOW_HTTP_ENDPOINTS='1',
                   DINGTALK_TODO_MCP_URL=f'http://127.0.0.1:{mock.server_port}')
        env.pop('CODEX_HOME', None)
        env.pop('DWS_SERVER_URL', None)  # EQ baseline must exercise local CLI, not an ambient proxy
        for key in ('DWS_TOKEN', 'DWS_CLIENT_ID', 'DWS_CLIENT_SECRET'):
            env.pop(key, None)
        argv = ['todo', 'task', 'create', '--title', 'fixture', '--executors', 'fixture-user', '-f', 'json']
        for preset in ('A-UDS-jailed', 'B-TCP-disabled'):
            uds = preset.startswith('A')
            jail = root / 'jail'
            jail.mkdir(exist_ok=True)
            sock = str(root / 'dws.sock')
            log = root / (preset + '.log')
            args = [binary, 'serve', '--listen', 'unix://' + sock if uds else '127.0.0.1:0',
                    '--fs-mode', 'jailed' if uds else 'disabled', '--max-concurrency', '32']
            if uds:
                args += ['--fs-root', str(jail)]
            with log.open('w') as output:
                proc = subprocess.Popen(args, env=env, stdout=output, stderr=output)
            try:
                address = None
                deadline = time.monotonic() + 60
                while time.monotonic() < deadline:
                    if proc.poll() is not None:
                        raise AssertionError(f'serve startup exit={proc.returncode}: {log.read_text()}')
                    for line in log.read_text().splitlines():
                        try:
                            entry = json.loads(line)
                            if entry.get('msg') == 'listening':
                                address = entry['address']
                        except ValueError:
                            pass
                    if address:
                        break
                    time.sleep(.02)
                require(address, 'startup timeout')

                def call_http(method, path, body=None, token='fixture-token'):
                    conn = UnixHTTP(address, timeout=20) if uds else http.client.HTTPConnection(address, timeout=20)
                    headers = {'Content-Type': 'application/json'}
                    if token:
                        headers['Authorization'] = 'Bearer ' + token
                    data = json.dumps(body).encode() if isinstance(body, dict) else body
                    try:
                        try:
                            conn.request(method, path, data, headers)
                        except BrokenPipeError:
                            # An early 413 can close the write side before a large body is sent.
                            pass
                        resp = conn.getresponse()
                        return resp.status, json.loads(resp.read())
                    finally:
                        conn.close()

                def execute(a, token='fixture-token', **kw):
                    return call_http('POST', '/v1/exec', dict(argv=a, **kw), token)

                check(preset + '/ready', lambda: require(call_http('GET', '/readyz')[0] == 200, 'not ready'))
                read_argv = ['todo', 'task', 'get', '--task-id', 'fixture', '-f', 'json']
                cases = [
                    ('EQ-01-json', read_argv, 'fixture-token'),
                    ('EQ-02-fields-jq', read_argv + ['--fields', 'tenant', '--jq', '.tenant'], 'fixture-token'),
                    ('EQ-03-dry-run', argv + ['--dry-run'], 'fixture-token'),
                    ('EQ-04-preparse', ['todo', 'task', 'get', '--taskId', 'fixture', '-f', 'json'], 'fixture-token'),
                    ('EQ-05-validation', ['todo', 'task', 'create', '-f', 'json'], 'fixture-token'),
                    ('EQ-06-unknown-flag', argv + ['--unknown-fixture'], 'fixture-token'),
                    ('EQ-07-expired', read_argv, 'expired-fixture'),
                    ('EQ-08-schema', ['schema', '--cli-path', 'todo task create', '-f', 'json'], 'fixture-token'),
                    ('EQ-09-shortcut', ['todo', '+create', '--title', 'fixture', '--executors', 'fixture-user', '--dry-run', '-f', 'json'], 'fixture-token'),
                    ('EQ-09-shortcut-help', ['todo', '+create', '--help'], 'fixture-token'),
                    ('EQ-10-help', ['--help'], 'fixture-token'),
                    ('EQ-10-version', ['--version'], 'fixture-token'),
                ]
                for name, command, token in cases:
                    def equivalent(command=command, token=token):
                        cli = subprocess.run([binary] + command + ['--token', token], env=env,
                                             capture_output=True, text=True, timeout=60)
                        status, result = execute(command, token)
                        require(status == 200, (command, status, result))
                        require(cli.returncode == result['exit_code'], (command, cli.returncode, result))
                        require(canonical(cli.stdout) == canonical(result['stdout']),
                                (command, '\n'.join(difflib.unified_diff(cli.stdout.splitlines(), result['stdout'].splitlines()))[:8000]))
                    check(preset + '/' + name, equivalent)

                def unauthenticated():
                    before = len(calls)
                    for command in (argv, ['api', 'GET', '/v1.0/fixture']):
                        status, result = execute(command, '')
                        require(status == 200 and result['exit_code'] == 2, result)
                    require(len(calls) == before, 'unauthenticated upstream call')
                check(preset + '/SEC-01-no-fallback', unauthenticated)
                check(preset + '/schema-get', lambda: require(call_http('GET', '/v1/schema?product=todo&path=task%20create')[0] == 200, 'schema query failed'))

                def poisoned():
                    before = dict(os.environ)
                    status, result = execute(argv, env={key: 'http://127.0.0.1:1' for key in (
                        'DWS_PROXY', 'HTTPS_PROXY', 'DWS_CA_BUNDLE', 'DWS_TRUSTED_DOMAINS', 'DWS_CONFIG_DIR', 'HOME')})
                    require(status == 200 and result['exit_code'] == 0, result)
                    require(dict(os.environ) == before, 'parent environment changed')
                check(preset + '/SEC-02-env', poisoned)

                def forbidden():
                    before = len(calls)
                    for command in (['auth', 'login'], ['-f', 'json', 'auth', 'export'], ['profile'],
                                    ['serve'], ['event', 'listen'], argv + ['--token=secret_xyz'],
                                    argv + ['--client-secret', 'secret_xyz']):
                        require(execute(command)[0] == 403, command)
                    require(len(calls) == before, 'forbidden upstream call')
                check(preset + '/SEC-05-deny', forbidden)

                def confirmation():
                    before = len(calls)
                    start = time.monotonic()
                    status, result = execute(['todo', 'task', 'delete', '--task-id', 'fixture'])
                    require(status == 200 and result['exit_code'] != 0, result)
                    require(time.monotonic() - start < .1, 'confirmation exceeded 100ms')
                    require(len(calls) == before, 'confirmation issued write')
                check(preset + '/SEC-06-confirm', confirmation)

                def filesystem():
                    status, result = execute(argv + ['--output', '../escaped.json'])
                    require(status == 200 and result['exit_code'] == 3, result)
                    require(not (root / 'escaped.json').exists(), 'escaped jail')
                    if uds:
                        status, result = execute(argv + ['--output', 'allowed.json'])
                        require(status == 200 and result['exit_code'] == 0 and (jail/'allowed.json').exists(), result)
                        require(os.stat(sock).st_mode & 0o777 == 0o600, 'socket permissions')
                check(preset + '/SEC-04-fs', filesystem)
                check(preset + '/SEC-07-413', lambda: require(
                    call_http('POST', '/v1/exec', b'x' * (4194304 + 1))[0] == 413, 'missing 413'))

                def drain():
                    blocked.clear()
                    release.clear()
                    result = []
                    worker = threading.Thread(target=lambda: result.append(execute(
                        [x.replace('fixture', 'drain-fixture') for x in argv])))
                    worker.start()
                    try:
                        require(blocked.wait(10), 'upstream not entered')
                        proc.send_signal(signal.SIGTERM)
                        end = time.monotonic() + 2
                        while time.monotonic() < end and call_http('GET', '/readyz')[0] != 503:
                            time.sleep(.01)
                        require(call_http('GET', '/readyz')[0] == 503, 'not draining')
                        require(execute(['--help'])[0] == 503, 'new request admitted')
                    finally:
                        release.set()
                        worker.join(15)
                    require(result and result[0][0] == 200 and result[0][1]['exit_code'] == 0, result)
                    require(proc.wait(timeout=20) == 0, 'SIGTERM nonzero exit')
                    if uds:
                        require(not os.path.exists(sock), 'socket remains')
                check(preset + '/SEC-07-SIGTERM', drain)
                check(preset + '/SEC-03-log-redaction', lambda: require(
                    all(secret not in log.read_text() for secret in ('secret_xyz', 'fixture-token', 'host-secret')),
                    'credential log leak'))
            finally:
                release.set()
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=20)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()
finally:
    release.set()
    mock.shutdown()
    thread.join()
    mock.server_close()
print(f'PASS total={passed} duration_ms={(time.monotonic()-started)*1000:.1f}')
