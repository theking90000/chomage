"""One CLI, two private instances, an authenticated loopback registry and local Git."""

import base64
import gzip
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
from pathlib import Path
import re
import secrets
import ssl
import subprocess
import tarfile
import tempfile
import threading

import pexpect
import yaml

from init_recovery import APPLICATIONS, TOOL, environment, invoke

PREFIX = "/v2/mirror/team/releases/chomage/"
ROOT = Path(__file__).resolve().parents[1] / "distribution"


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def manifest(version, layer):
    return json.dumps({
        "schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json",
        "annotations": {"org.opencontainers.image.version": version,
                        "org.opencontainers.image.revision": "main@sha1:" + "0" * 40},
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
            data = json.dumps({"tags": ["2", *server.layers]}).encode()
        elif self.path.startswith(PREFIX + "manifests/"):
            ref = self.path.split("/")[-1]
            media = "application/vnd.oci.image.manifest.v1+json"
            if self.command == "HEAD":
                server.resolved.append(ref)
            for version, layer in server.layers.items():
                data = manifest(version, layer)
                if ref == (version if self.command == "HEAD" else digest(data)):
                    break
            else:
                self.send_error(404)
                return
        elif self.path.startswith(PREFIX + "blobs/"):
            for data in server.layers.values():
                if self.path == PREFIX + "blobs/" + digest(data):
                    break
            else:
                self.send_error(404)
                return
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


def archive(component=None, kind=None, **changes):
    stream = io.BytesIO()
    with tarfile.open(fileobj=stream, mode="w:gz") as tar:
        schemas = [path for owner in APPLICATIONS for path in (ROOT.parent / "applications" / owner / "crds").glob("*.yaml")]
        components = [ROOT.parent / "applications" / app["application"] / "releases" / (name + ".yaml")
                      for app in json.loads((ROOT / "components.json").read_text())
                      if app["application"] in APPLICATIONS for name in app["images"]]
        for path in [*components, *schemas]:
            # Supply deterministic fixture digests in place of release inputs.
            data = re.sub(rb"__[A-Z_]+_DIGEST__", lambda match: digest(match[0]).encode(), path.read_bytes())
            if path.stem == component:
                docs = list(yaml.safe_load_all(data))
                spec = next(doc["spec"] for doc in docs if doc["kind"] == kind)
                if component and "chart" in spec and "source" in changes:
                    spec["chart"]["spec"].update(changes.pop("source"))
                for key, value in changes.items():
                    if isinstance(value, dict):
                        spec[key].update(value)
                    else:
                        spec[key] = value
                data = yaml.safe_dump_all(docs).encode()
            name = f"components/{path.name}"
            if path in schemas:
                name = f"crds/{yaml.safe_load(data)['metadata']['name']}.yaml"
            entry = tarfile.TarInfo(name)
            entry.size = len(data)
            tar.addfile(entry, io.BytesIO(data))
    return stream.getvalue()


def exercise(root, server):
    token = secrets.token_urlsafe(24).encode()
    server.auth = "Basic " + base64.b64encode(b"reader:" + token).decode()
    server.layers = {
        "1.9.9": archive(),
        "2.5.0": (archive("editor", "HelmRelease", values={"binding": "wrong"}) if "editor" in APPLICATIONS
                  else archive("network", "HelmRelease", values={"workloadNamespace": "wrong"})),
        "3.0.0": archive("operator", "HelmRelease", source={"url": "oci://other.invalid/chart"}),
        "4.0.0": archive("operator", "HelmRelease", suspend=True),
        "5.0.0": archive("access", "HelmRelease", source={"suspend": True}),
        "6.0.0": archive("machines", "CustomResourceDefinition", scope="Cluster"),
    }
    server.resolved = []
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

    def edit(answer=None, login=False, change=None, denied=False, broken=False, policy=False):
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
        if login or answer:
            child.expect_exact(b"Look for the first Chomage release in this registry? [y/N] ")
            child.sendline(b"y")
        if answer and "updater" in APPLICATIONS:
            child.expect_exact(b"Create an UpdatePolicy to check for Chomage updates? [y/N] ")
            child.sendline(b"y" if policy else b"")
            if policy:
                child.expect_exact(b"Stable versions")
                child.sendline(b"patch")
                child.expect_exact(b"Check interval [12h] ")
                child.sendline()
                child.expect_exact(b"Mode (Notify or Automatic) [Notify] ")
                child.sendline(b"Automatic")
                child.expect_exact(b"(UpdatePolicy.spec.allowPlatformUpdate)? [y/N] ")
                child.sendline(b"y")
                child.expect_exact(b"(Cluster.spec.operator.selfUpdate)? [y/N] ")
                child.sendline(b"y")
        if answer:
            child.expect_exact(b"Commit and push main")
            child.expect_exact(b"[y/N] ")
            if change:
                change()
            child.sendline(answer)
        child.expect(pexpect.EOF)
        child.close()
        output = transcript.getvalue()
        assert token not in output and server.auth.encode() not in output
        assert output.count(b"Commit and push main") == int(bool(answer))
        if broken:
            assert b"cannot verify release 7.0.0" in output and b"cannot read the release archive" in output
            assert b"diff --git" not in output
        assert child.exitstatus == int(broken or denied or answer == b"n" or change is not None)

    instances = []
    for version in ("1.9.9", "1.10.0"):
        if version == "1.10.0":
            server.layers[version] = archive("operator", "HelmRelease", suspend=False,
                                             targetNamespace="chomage-system")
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
            # Each truncated tar has a valid gzip checksum and matching OCI digests.
            raw = gzip.decompress(server.layers[version])
            head = invoke(work, env, "git", "rev-parse", "HEAD")
            for truncated in (raw[:100], raw[:512 + 10]):
                server.layers["7.0.0"] = gzip.compress(truncated)
                server.resolved.clear()
                edit(login=True, broken=True)
                assert server.resolved == ["7.0.0"]
                assert not invoke(work, env, "git", "status", "--porcelain")
                assert invoke(work, env, "git", "rev-parse", "HEAD") == head
                assert invoke(remote, env, "git", "rev-parse", "main") == head
            del server.layers["7.0.0"]
            edit(login=True, denied=True)
            assert registry.read_bytes() == original and cluster.read_bytes() == previous
            edit(b"n", login=True)
            edit(b"y", login=True, change=lambda: cluster.write_bytes(previous + b"# concurrent edit\n"))
            assert cluster.read_bytes() == previous + b"# concurrent edit\n"
            cluster.write_bytes(previous)
            assert not invoke(work, env, "git", "status", "--porcelain")
            assert registry.read_bytes() == original
            assert invoke(remote, env, "git", "rev-parse", "main") == invoke(work, env, "git", "rev-parse", "HEAD")
        server.resolved.clear()
        edit(b"y", login=True, policy=bool(instances))
        assert server.resolved == ["6.0.0", "5.0.0", "4.0.0", "3.0.0", "2.5.0", version]
        assert invoke(remote, env, "git", "rev-list", "--count", "main") == b"3\n"
        assert invoke(remote, env, "git", "rev-parse", "main") == invoke(work, env, "git", "rev-parse", "HEAD")
        assert b"# keep" in registry.read_bytes() and token not in registry.read_bytes()
        declaration, app, *policies = yaml.safe_load_all(cluster.read_bytes())
        assert "updater" not in declaration["spec"]
        if instances and "updater" in APPLICATIONS:
            assert declaration["spec"]["operator"]["selfUpdate"] is True
            policy, = policies
            assert policy["kind"] == "UpdatePolicy" and policy["metadata"]["name"] == "chomage"
            assert policy["spec"] == {"applications": ["chomage"], "track": {"semver": "patch"},
                                      "interval": "12h", "mode": "Automatic", "allowPlatformUpdate": True}
        else:
            assert not policies
        assert app["spec"] == {"package": {"registry": "chomage", "name": "releases/chomage"}, "version": version,
                               "digest": digest(manifest(version, server.layers[version]))}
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
