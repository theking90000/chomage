"""One CLI, two private instances, an authenticated loopback registry and local Git."""

import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
from pathlib import Path
import secrets
import ssl
import subprocess
import tarfile
import tempfile
import threading

import pexpect
import yaml

from init_recovery import TOOL, environment, invoke

PREFIX = "/v2/mirror/team/releases/chomage/"
BUNDLE = Path(__file__).resolve().parents[1] / "applications/chomage/release"


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def manifest(version, layer):
    return json.dumps({
        "schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
        "annotations": {"org.opencontainers.image.revision": version + "@sha1:" + "0" * 40},
        "config": {"mediaType": "application/vnd.cncf.flux.config.v1+json", "size": 2, "digest": digest(b"{}")},
        "layers": [{"mediaType": "application/vnd.cncf.flux.content.v1.tar+gzip",
                    "size": len(layer), "digest": digest(layer)}],
    }).encode()


class Registry(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        server = self.server
        server.requests += 1
        if self.headers.get("Authorization") != server.auth:
            self.send_response(401)
            self.send_header("WWW-Authenticate", 'Basic realm="fixture"')
            self.end_headers()
            return
        headers = {}
        media = "application/json"
        if self.path == PREFIX + "tags/list":
            headers["Link"] = f'<{PREFIX}tags/list?last=1.9.9>; rel="next"'
            data = b'{"tags":["1.9.9","latest","9.0.0-rc.1"]}'
        elif self.path == PREFIX + "tags/list?last=1.9.9":
            data = json.dumps({"tags": [server.version, "2", "3.0.0"]}).encode()
        elif self.path.startswith(PREFIX + "manifests/"):
            ref = self.path.split("/")[-1]
            media = "application/vnd.oci.image.manifest.v1+json"
            # The higher stable tag is a valid Flux artifact without the required resources.
            for version, layer in [(server.version, server.layer), ("3.0.0", server.empty)]:
                data = manifest(version, layer)
                if ref == (version if self.command == "HEAD" else digest(data)):
                    break
            else:
                self.send_error(404)
                return
        elif self.path == PREFIX + "blobs/" + digest(server.layer):
            data = server.layer
        elif self.path == PREFIX + "blobs/" + digest(server.empty):
            data = server.empty
        else:
            self.send_error(404)
            return
        self.send_response(200)
        for key, value in headers.items():
            self.send_header(key, value)
        self.send_header("Content-Type", media)
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Docker-Content-Digest", digest(data))
        self.end_headers()
        if self.command == "GET":
            self.wfile.write(data)


def archive(files):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as tar:
        for path in files:
            tar.add(path, arcname=path.name)
    return stream.getvalue()


def exercise(root, server):
    token = secrets.token_urlsafe(24).encode()
    server.auth = "Basic " + base64.b64encode(b"reader:" + token).decode()
    server.layer = archive(BUNDLE.glob("*.yaml"))
    server.empty = archive([])
    server.requests = 0
    cert, key = root / "cert.pem", root / "key.pem"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                    "-subj", "/CN=localhost", "-addext", "subjectAltName=IP:127.0.0.1",
                    "-keyout", key, "-out", cert], check=True, stderr=subprocess.DEVNULL)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(cert, key)
    server.socket = tls.wrap_socket(server.socket, server_side=True)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    # Only Git packet transport is replaced. No external SSH connections.
    ssh = root / "ssh"
    ssh.write_text("""#!/bin/sh
for arg do
    case "$arg" in
      "git-upload-pack '/example/instance.git'") exec git-upload-pack "$HOME/server.git" ;;
      "git-receive-pack '/example/instance.git'") exec git-receive-pack "$HOME/server.git" ;;
    esac
done
exit 1
""")
    ssh.chmod(0o700)

    def edit(answer=None, login=False, change=None, denied=False):
        child = pexpect.spawn(str(TOOL), ["create", "registry"], cwd=str(work),
                              env=dict(env, CHOMAGE_PASSPHRASE=password.decode()), timeout=30)
        transcript = io.BytesIO()
        child.logfile_read = transcript
        child.expect_exact(b"[chomage] ")
        child.sendline()
        if login:
            child.expect_exact(b"Pull username")
            child.sendline(b"reader")
            child.expect_exact(b"Read-only registry token or password ")
            child.sendline(secrets.token_urlsafe(24).encode() if denied else token)
        if answer:
            child.expect_exact(b"[y/N] ")
            if change:
                change()
            child.sendline(answer)
        child.expect(pexpect.EOF)
        child.close()
        output = transcript.getvalue()
        assert token not in output and server.auth.encode() not in output
        assert output.count(b"Commit and push main") == int(bool(answer))
        assert child.exitstatus == int(denied or answer == b"n" or change is not None)

    instances = []
    for version in ("1.9.9", "1.10.0"):
        server.version = version
        home = root / version
        env = environment(home)
        env.update(PATH=str(root) + ":" + env["PATH"], SSL_CERT_FILE=str(cert))
        password = secrets.token_urlsafe(36).encode()
        work, remote = home / "work", home / "server.git"
        invoke(home, env, TOOL, "init", "work", "--no-push", "--repository",
               "https://github.com/example/instance.git", password=password)
        registry = work / "registry-chomage.yaml"
        registry.write_text(registry.read_text().replace("ghcr.io/theking90000/chomage",
                            f"127.0.0.1:{server.server_port}/mirror/team  # keep"))
        invoke(work, env, "git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
               "commit", "-am", "Select local mirror")
        invoke(home, env, "git", "clone", "--bare", work, remote)
        cluster = work / "cluster.yaml"
        original, previous = registry.read_bytes(), cluster.read_bytes()
        if not instances:
            edit(login=True, denied=True)
            assert registry.read_bytes() == original and cluster.read_bytes() == previous
            edit(b"n", login=True)
            edit(b"y", login=True, change=lambda: cluster.write_bytes(previous + b"# concurrent edit\n"))
            assert cluster.read_bytes() == previous + b"# concurrent edit\n"
            cluster.write_bytes(previous)
            assert not invoke(work, env, "git", "status", "--porcelain")
            assert registry.read_bytes() == original
            assert invoke(remote, env, "git", "rev-parse", "main") == invoke(work, env, "git", "rev-parse", "HEAD")
        edit(b"y", login=True)
        assert invoke(remote, env, "git", "rev-list", "--count", "main") == b"3\n"
        assert invoke(remote, env, "git", "rev-parse", "main") == invoke(work, env, "git", "rev-parse", "HEAD")
        assert b"# keep" in registry.read_bytes() and token not in registry.read_bytes()
        _, app = yaml.safe_load_all(cluster.read_bytes())
        assert app["spec"] == {"package": "chomage", "version": version,
                               "digest": digest(manifest(version, server.layer))}
        if not instances:
            # Retry a missing pin using the committed credential without touching its ciphertext.
            encrypted = registry.read_bytes()
            cluster.write_bytes(previous)
            invoke(work, env, "git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                   "commit", "-am", "Keep only the credential")
            invoke(work, env, "git", "push", remote, "main")
            invoke(work, env, "git", "update-ref", "refs/remotes/origin/main", "HEAD")
            edit(b"y")
            assert registry.read_bytes() == encrypted
        instances.append((work, remote, env, password, cluster.read_bytes()))

    server.shutdown()
    server.server_close()
    calls = server.requests
    for work, remote, env, password, pinned in instances:
        head = invoke(remote, env, "git", "rev-parse", "main")
        edit()
        assert (work / "cluster.yaml").read_bytes() == pinned
        assert invoke(remote, env, "git", "rev-parse", "main") == head
        assert not invoke(work, env, "git", "status", "--porcelain")
        restored = work.parent / "restored"
        fresh = environment(work.parent / "fresh")
        invoke(root, fresh, "git", "clone", remote, restored)
        invoke(restored, fresh, TOOL, "--validate")
        invoke(restored, fresh, TOOL, "recovery", "check", password=password)
    assert server.requests == calls
    print("Two releases, one binary, reviewed Git edits, credential reuse and offline recovery verified.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory, ThreadingHTTPServer(("127.0.0.1", 0), Registry) as fixture:
        exercise(Path(directory), fixture)
