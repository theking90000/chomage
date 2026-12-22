"""Exercise the actual CLI with two empty homes and one disposable password."""

import base64
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile

import yaml

TOOL = Path(os.environ.get('BOOTSTRAP', Path(__file__).resolve().parents[1] / 'bin' / 'bootstrap')).resolve()
APPLICATIONS = (Path(__file__).resolve().parents[1] / "distribution" / "applications.txt").read_text().splitlines()


def example(kind, section=None):
    path = Path(__file__).resolve().parents[1] / "docs" / "resources" / "core" / f"{kind}.md"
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
    output = invoke(source, first, TOOL, "init",
                    "--no-push", "--repository", remote, password=password)
    if password in output:
        raise RuntimeError("Passphrase in initialization output")
    identities = invoke(source, first, "git", "log", "-1", "--format=%an <%ae>%n%cn <%ce>", "main")
    if identities != b"Chomage bootstrap <bootstrap@chomage.invalid>\n" * 2:
        raise RuntimeError("Unexpected initial identity in a fresh home")
    tree = invoke(source, first, "git", "ls-tree", "-r", "--name-only", "main").decode().splitlines()
    if tree != ["cluster.yaml", "keys.yaml", "registry-chomage.yaml"]:
        raise RuntimeError("Expected the Cluster, encrypted Keys and default Registry")
    cluster = yaml.safe_load((source / "cluster.yaml").read_bytes())
    registry = yaml.safe_load((source / "registry-chomage.yaml").read_bytes())
    if (cluster["kind"] != "Cluster" or "trust" in cluster["spec"]
            or registry["kind"] != "Registry" or registry["metadata"]["name"] != "chomage"
            or {"registry", "charts"}.intersection(cluster["spec"])):
        raise RuntimeError("Unexpected initial platform resources")
    validation = json.loads(invoke(source, first, TOOL, "--validate", "--json"))
    if validation != {"valid": True, "draft": True, "ready": False}:
        raise RuntimeError("The initial instance must validate before it is ready to install")
    if invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Initialization left changes")
    if invoke(source, first, "git", "config", "--get", "branch.main.merge") != b"refs/heads/main\n":
        raise RuntimeError("No upstream for offline init")
    preview = json.loads(invoke(source, first, TOOL, "--plan", "--json", expect=2))
    if "checkpoint" in preview or "chomage create registry" not in preview.get("next", "") or preview.get("observed") is not False:
        raise RuntimeError("The initial plan must explain release selection without network or credentials")
    if invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Planning changed the instance")
    initial = invoke(source, first, "git", "rev-parse", "HEAD")
    empty_run = invoke(source, first, TOOL, expect=2)
    if b"Application/chomage" not in empty_run or b"diff --git" in empty_run:
        raise RuntimeError("Reconciliation must request a release without proposing a Git edit")
    if invoke(source, first, "git", "rev-parse", "HEAD") != initial or invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Reconciliation changed the initial checkout")
    keyfile = source / "keys.yaml"
    keys = list(yaml.safe_load_all(keyfile.read_bytes()))
    by_name = {d["metadata"]["name"]: d["spec"] for d in keys if d["kind"] == "Key"}
    required = {"master", "operator", "talos-ca", "kubernetes-ca", "etcd-ca", "recovery-wireguard",
                "machine", "git-reader", "git-bootstrap", "git-host"}
    if ("git-writer" in by_name) != ("editor" in APPLICATIONS):
        raise RuntimeError("The Git writer must follow the editor selection")
    if len(keys) != len(by_name) or not required <= by_name.keys():
        raise RuntimeError("Missing or repeated key resources")
    for spec in by_name.values():
        if set(spec) != {"type", "encrypted"} or not base64.b64decode(spec["encrypted"], validate=True).startswith(b"age-encryption.org/v1\n"):
            raise RuntimeError("Expected a single binary age file per key")
    public = {line for line in output.splitlines() if line.startswith(b"ssh-ed25519 ")}
    if len(public) != (4 if "editor" in APPLICATIONS else 3) or password in keyfile.read_bytes() or b"PRIVATE KEY" in output:
        raise RuntimeError("Unsafe credential output")

    clone = root / "clone"
    invoke(root, second, "git", "clone", "--quiet", "--no-local", "--single-branch", "--branch", "main", source, clone)
    invoke(clone, second, TOOL, "recovery", "check", password=secrets.token_urlsafe(36).encode(), expect=1)
    result = invoke(clone, second, TOOL, "recovery", "check", password=password)
    if not public.issubset(result.splitlines()) or invoke(clone, second, "git", "status", "--porcelain"):
        raise RuntimeError("Recovery changed the checkout or failed to derive the same public keys")

    keyfile = clone / "keys.yaml"
    original = keyfile.read_bytes()
    # Verify the SSH roles as well as their recipients.
    for left, right in [("machine", "git-bootstrap"), ("git-reader", "git-writer")]:
        if right not in by_name:
            continue
        a, b = by_name[left], by_name[right]
        a["encrypted"], b["encrypted"] = b["encrypted"], a["encrypted"]
        keyfile.write_text(yaml.safe_dump_all(keys))
        invoke(clone, second, TOOL, "recovery", "check", password=password, expect=1)
        a["encrypted"], b["encrypted"] = b["encrypted"], a["encrypted"]
    mixed = clone / "anywhere" / "mixed.yaml"
    mixed.parent.mkdir()
    mixed.write_bytes(b"---\n".join([original, example("machine"), (clone / "cluster.yaml").read_bytes()]))
    keyfile.unlink()
    (clone / "cluster.yaml").unlink()
    before = mixed.read_bytes()
    invoke(clone, second, TOOL, "--validate")
    invoke(clone, second, TOOL, "recovery", "check", password=password)
    if mixed.read_bytes() != before or (root / "restored/.config/chomage").exists():
        raise RuntimeError("Recovery rewrote YAML or created a persistent profile")
    print("Fresh clone, one password, stable keys, rejected role substitution and mixed YAML verified.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="chomage-init-") as directory:
        exercise(Path(directory))
