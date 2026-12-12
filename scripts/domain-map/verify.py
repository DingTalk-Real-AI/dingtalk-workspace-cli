#!/usr/bin/env python3
"""Run from the repository root after make build. Requires Python 3 and openssl."""
import datetime
import http.client
import json
import os
from pathlib import Path
import ssl
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlsplit

class Quiet(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, status, data):
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(data)

class Upstream(Quiet):
    def do_GET(self):
        self.reply(200, json.dumps({"received": self.path}).encode())

class Gateway(Quiet):
    def do_GET(self):
        start = time.monotonic()
        conn = http.client.HTTPConnection(*self.server.upstream, timeout=3)
        try:
            conn.request("GET", self.path)
            response = conn.getresponse()
            status, body = response.status, response.read()
        finally:
            conn.close()
        # Only the fixed synthetic query below may be logged verbatim.
        url = urlsplit(self.path)
        event = dict(timestamp=datetime.datetime.now(datetime.timezone.utc).isoformat(),
                     method="GET", inbound_host=self.headers["Host"], inbound_path=url.path,
                     raw_query=url.query if url.query == "demo=a%2Fb" else "[redacted]",
                     mapped_upstream="loopback-mock", status=status,
                     latency_ms=round((time.monotonic()-start)*1000, 2))
        for h in ("Authorization", "x-user-access-token", "x-acs-dingtalk-access-token"):
            if h in self.headers:
                event[h] = "[present]"
        self.server.events.append(event)
        print(json.dumps(event), flush=True)
        self.reply(status, body)

class Sink(Quiet):
    def do_CONNECT(self):
        self.server.events.append(self.path)
        self.reply(403, b'{}')

def serve(handler, context=None):
    server = ThreadingHTTPServer(("127.0.0.1", 0), handler)
    if context:
        server.socket = context.wrap_socket(server.socket, server_side=True)
    server.events = []
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server

def verify(folder):
    root = Path(folder)
    cert, key = root/"cert.pem", root/"key.pem"
    conf = root/"openssl.cnf"
    conf.write_text("[req]\ndistinguished_name=dn\nx509_extensions=ext\nprompt=no\n[dn]\nCN=localhost\n[ext]\nsubjectAltName=IP:127.0.0.1\nbasicConstraints=critical,CA:TRUE\n")
    subprocess.run(["openssl","req","-new","-x509","-nodes","-newkey","rsa:2048","-days","1",
                    "-config",str(conf),"-keyout",str(key),"-out",str(cert)],check=True,stderr=subprocess.DEVNULL)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(cert,key)
    upstream, gateway, sink = serve(Upstream), serve(Gateway,ctx), serve(Sink)
    gateway.upstream = upstream.server_address
    authority = "127.0.0.1:%d" % gateway.server_port
    config = root/"domain-map.json"
    env = dict(HOME=folder, PATH=os.environ["PATH"], DWS_CONFIG_DIR=folder,
               DWS_DOMAIN_MAP_ENABLED="1", DWS_DOMAIN_MAP_STRICT="1",
               DWS_PROXY="http://127.0.0.1:%d"%sink.server_port, DWS_CA_BUNDLE=str(cert))
    def run(*args, success=True):
        proc = subprocess.run([str(Path("./dws").resolve()),*args],cwd=folder,env=env,capture_output=True,text=True,timeout=30)
        print((proc.stdout+proc.stderr).replace("dummy-demo-token","[redacted]"),flush=True)
        assert (proc.returncode==0)==success, proc.returncode
        return proc.stdout+proc.stderr
    target="https://api.dingtalk.com/v1.0/contact/users/me"
    api=["api","GET","/v1.0/contact/users/me","--params",'{"demo":"a/b"}',"--token","dummy-demo-token"]
    def write_mapping(mapping):
        config.write_text(json.dumps(mapping))
        if os.name != "nt":
            os.chmod(config, 0o600)

    try:
        for value,prefix in [(authority,""),("https://"+authority+"/api","/api")]:
            write_mapping({"api.dingtalk.com": value})
            run("config","network","show","--effective")
            run("config","network","explain","--url",target)
            result=run(*api)
            assert prefix+"/v1.0/contact/users/me?demo=a%2Fb" in result
            assert gateway.events[-1]["raw_query"]=="demo=a%2Fb"
        write_mapping({})
        assert "strict denied" in run(*api,success=False)
        assert not sink.events
        env["DWS_DOMAIN_MAP_ENABLED"]="0"
        run(*api,success=False)
        assert sink.events==["api.dingtalk.com:443"] and len(gateway.events)==2
        print("PASS: disabled lookup used the original host via the local CONNECT recorder.")
    finally:
        for server in (gateway,upstream,sink):
            server.shutdown()
            server.server_close()

if __name__=="__main__":
    with tempfile.TemporaryDirectory() as folder:
        verify(folder)
