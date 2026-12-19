"""Exercise the actual CLI with two empty homes and one disposable password."""

import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile

import yaml

TOOL = Path(os.environ.get('BOOTSTRAP', Path(__file__).resolve().parents[1] / 'bin' / 'bootstrap')).resolve()


def example(kind, section=None):
    path = Path(__file__).resolve().parents[1] / "docs" / "resources" / f"{kind}.md"
    text = path.read_bytes()
    if section:
        _, header, text = text.partition(f"\n## {section}\n".encode())
        if not header:
            raise RuntimeError(f"Missing section {section} in {path.name}")
        text = text.partition(b"\n## ")[0]
    _, start, rest = text.partition(b"```yaml\n")
    body, end, _ = rest.partition(b"\n```")
    if not start or not end:
        raise RuntimeError(f"Missing YAML example in {path.name}")
    return body + b"\n"


def environment(home):
    home.mkdir(mode=0o700)
    return {
        "HOME": str(home), "PATH": os.environ["PATH"], "LC_ALL": "C",
        "XDG_CONFIG_HOME": str(home / ".config"),
        "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0",
        "GIT_ALLOW_PROTOCOL": "file",
    }


def invoke(cwd, env, *args, password=None, expect=0):
    options = dict(cwd=cwd, env=env.copy(), capture_output=True, timeout=60, stdin=subprocess.DEVNULL)
    if args[1:2] == ("init",):
        options.pop("stdin")
        options["input"] = b"y\n"
    if password is not None:
        read_fd, write_fd = os.pipe()
        with os.fdopen(write_fd, "wb") as stream:
            stream.write(password)
        options["pass_fds"] = (read_fd,)
        options["env"]["CHOMAGE_PASSPHRASE_FD"] = str(read_fd)
    try:
        result = subprocess.run(args, **options)
    finally:
        if password is not None:
            os.close(read_fd)
    if result.returncode != expect:
        raise RuntimeError(f"Unexpected exit {result.returncode} for {args[1] if len(args) > 1 else 'reconcile'}")
    if password and password in result.stdout + result.stderr:
        raise RuntimeError("Credential disclosed in command output")
    return result.stdout


def exercise(root):
    first = environment(root / "creator")
    second = environment(root / "restored")
    password = secrets.token_urlsafe(36).encode()
    source = root / "instance"
    source.mkdir(mode=0o700)
    stale = root / "creator/.config/chomage/instance"
    stale.mkdir(mode=0o700, parents=True)
    (stale / "ssh").write_bytes(b"old key must never be used")
    remote = "https://github.com/example/instance.git"
    args = ("init", "--no-push", "--name", "instance", "--repository", remote, "--recovery",
            "passphrase", "--dashboard-writer")
    output = invoke(source, {**first, "CHOMAGE_PASSPHRASE": password.decode()}, TOOL, "init",
                    "--no-push", "--repository", remote, "--dashboard-writer")
    if password in output:
        raise RuntimeError("Passphrase in initialization output")
    identities = invoke(source, first, "git", "log", "-1", "--format=%an <%ae>%n%cn <%ce>", "main")
    if identities != b"Chomage bootstrap <bootstrap@chomage.invalid>\n" * 2:
        raise RuntimeError("Unexpected initial identity in a fresh home")
    tree = invoke(source, first, "git", "ls-tree", "-r", "--name-only", "main").decode().splitlines()
    if tree != ["cluster.yaml", "keys.yaml"]:
        raise RuntimeError("The initial commit must contain exactly two YAML files")
    if invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Initialization left changes")
    if invoke(source, first, "git", "config", "--get", "branch.main.merge") != b"refs/heads/main\n":
        raise RuntimeError("No upstream for offline init")
    preview = json.loads(invoke(source, first, TOOL, "--plan", "--json", expect=2))
    if "checkpoint" in preview or not preview.get("next") or preview.get("observed") is not False:
        raise RuntimeError("The initial plan must explain enrollment without network or credentials")
    if invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Planning changed the instance")
    initial = invoke(source, first, "git", "rev-parse", "HEAD")
    empty_run = invoke(source, first, TOOL, expect=2)
    if b"chomage create machine" not in empty_run or b"diff --git" in empty_run:
        raise RuntimeError("Reconciliation tried to author a Machine")
    if invoke(source, first, "git", "rev-parse", "HEAD") != initial or invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Reconciliation changed the initial checkout")
    keyfile = source / "keys.yaml"
    keys = list(yaml.safe_load_all(keyfile.read_bytes()))
    by_name = {d["metadata"]["name"]: d["spec"] for d in keys if d["kind"] == "Key"}
    if len(keys) != len(by_name) or not {"sops", "recovery", "talos-ca", "kubernetes-ca", "etcd-ca"} <= by_name.keys():
        raise RuntimeError("Missing or repeated key resources")
    if not all(spec["encrypted"].startswith("-----BEGIN AGE ENCRYPTED FILE-----") for spec in by_name.values()):
        raise RuntimeError("Missing encrypted key material")
    public = {name: spec["publicKey"] for name, spec in by_name.items() if spec.get("publicKey", "").startswith("ssh-ed25519 ")}
    if set(public) != {"machine", "publisher", "flux", "dashboard"} or len(set(public.values())) != 4:
        raise RuntimeError("Unexpected or shared credentials")
    if not all(p.encode() in output for p in public.values()):
        raise RuntimeError("Missing operator instructions")
    if "PRIVATE KEY" in keyfile.read_text() or password in keyfile.read_bytes():
        raise RuntimeError("Unencrypted secrets in Git")
    print("Init produced only cluster.yaml and keys.yaml with four independent public keys.")
    replacement = root / "replacement"
    replacement.mkdir()
    invoke(replacement, first, TOOL, *args, password=password)
    new = {d["metadata"]["name"]: d["spec"].get("publicKey") for d in yaml.safe_load_all((replacement / "keys.yaml").read_bytes())}
    if set(new.values()) & set(public.values()) or sorted(p.name for p in stale.iterdir()) != ["ssh"] or (stale/"ssh").read_bytes()!=b"old key must never be used":
        raise RuntimeError("Initialization used or modified a stale workstation profile")
    print("Independent same-name reinitialization with a stale profile passed.")
    clone = root / "clone"
    invoke(root, second, "git", "clone", "--quiet", "--no-local", "--single-branch", "--branch", "main", source, clone)
    fresh = root / "restored/.config/chomage/instance"
    invoke(clone, second, TOOL, "recovery", "restore", password=secrets.token_urlsafe(36).encode(), expect=1)
    if fresh.exists():
        raise RuntimeError("Incorrect password partially restored the profile")
    keyfile = clone / "keys.yaml"
    original = keyfile.read_bytes()
    by_name["machine"]["publicKey"], by_name["flux"]["publicKey"] = public["flux"], public["machine"]
    keyfile.write_text(yaml.safe_dump_all(keys))
    invoke(clone, second, TOOL, "recovery", "restore", password=password, expect=1)
    if fresh.exists():
        raise RuntimeError("Public key substitution was ignored")
    merged = clone / "anywhere" / "mixed.yaml"
    merged.parent.mkdir()
    merged.write_bytes(b"---\n".join([original, example("machine"), (clone / "cluster.yaml").read_bytes()]))
    keyfile.unlink()
    (clone / "cluster.yaml").unlink()
    before = merged.read_bytes()
    index = (clone / ".git/index").read_bytes()
    rejected = subprocess.run([TOOL], cwd=clone, env=second, capture_output=True, stdin=subprocess.DEVNULL, timeout=10)
    if (rejected.returncode != 1 or b"clean main checkout" not in rejected.stderr
            or b"diff --git" in rejected.stdout + rejected.stderr
            or (clone / ".git/index").read_bytes() != index or merged.read_bytes() != before):
        raise RuntimeError("Uncommitted edits must stop reconciliation without touching Git")
    invoke(clone, second, TOOL, "--validate")
    preview = json.loads(invoke(clone, second, TOOL, "--plan", "--json", expect=2))
    if preview.get("observed") is not False or "beacon" not in preview.get("next", ""):
        raise RuntimeError("The offline plan missed the documented Machine")
    print("The documented Machine was discovered in a mixed stream without contacting a guest.")
    tunnel = example("tunnel")
    # Keep the workstation, public UDP and private node addresses distinct.
    tunnel = tunnel.replace(b"192.0.2.10:51820", b"203.0.113.31:51820")
    before += b"---\n" + tunnel
    merged.write_bytes(before)
    invoke(clone, second, TOOL, "--validate")
    public_plan = invoke(clone, second, TOOL, "--plan", expect=2)
    redacted = invoke(clone, second, TOOL, "--plan", "--json", expect=2)
    for address in [b"192.0.2.10", b"203.0.113.31:51820", b"10.68.0.1"]:
        if address not in public_plan or address in redacted:
            raise RuntimeError("Incorrect address role in the Tunnel plan")
    print("Management, public transport and cluster addresses verified without changing Machine.")
    before += b"---\n" + example("machine", "New worker")
    merged.write_bytes(before)
    invoke(clone, second, TOOL, "--validate")
    redacted = invoke(clone, second, TOOL, "--plan", "--json", expect=2)
    preview = json.loads(redacted)
    if preview.get("observed") is not False or "beacon" not in preview.get("next", ""):
        raise RuntimeError("The offline plan must enroll the hub before the documented worker")
    if any(address in redacted for address in (b"192.168.10.11", b"192.0.2.10", b"203.0.113.31", b"10.68.0.")):
        raise RuntimeError("Private topology in the machine-readable plan")
    print("The documented hub and LAN worker passed offline planning together.")
    checked = invoke(clone, {**second, "CHOMAGE_PASSPHRASE": password.decode()}, TOOL, "recovery", "check")
    if password in checked:
        raise RuntimeError("Passphrase in recovery output")
    if fresh.exists():
        raise RuntimeError("Read-only verification materialized credentials")
    invoke(clone, second, TOOL, "recovery", "restore", password=password)
    roles = {"machine":"ssh", "publisher":"git-writer", "dashboard":"dashboard-writer", "flux":"flux"}
    for role, name in roles.items():
        key = fresh / name
        if key.stat().st_mode & 0o077:
            raise RuntimeError("Weak client permissions")
        pem = key.read_bytes()
        if pem in output or pem in original:
            raise RuntimeError("Credential leak")
        if invoke(clone, second, "ssh-keygen", "-y", "-P", "", "-f", key).decode().split()[:2] != public[role].split():
            raise RuntimeError("Restored private key mismatched public key")
    if merged.read_bytes() != before:
        raise RuntimeError("Restore changed YAML")
    print("Renamed, nested and merged YAML resources verified after a fresh clone and one password.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="chomage-init-") as directory:
        exercise(Path(directory))
