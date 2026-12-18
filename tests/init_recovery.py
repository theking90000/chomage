"""Exercise the actual CLI with two empty homes and one disposable password."""

import os
from pathlib import Path
import secrets
import subprocess
import tempfile

TOOL = Path(__file__).resolve().parents[1] / "bin" / "bootstrap"


def environment(home):
    home.mkdir(mode=0o700)
    return {
        "HOME": str(home), "PATH": os.environ["PATH"], "LC_ALL": "C",
        "XDG_CONFIG_HOME": str(home / ".config"),
        "GIT_AUTHOR_NAME": "Chomage test", "GIT_AUTHOR_EMAIL": "test@example.org",
        "GIT_COMMITTER_NAME": "Chomage test", "GIT_COMMITTER_EMAIL": "test@example.org",
        "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0",
        "GIT_ALLOW_PROTOCOL": "file",
    }


def invoke(cwd, env, *args, password=None, expect=0):
    options = dict(cwd=cwd, env=env.copy(), capture_output=True, timeout=60, stdin=subprocess.DEVNULL)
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
        raise RuntimeError(f"Unexpected exit {result.returncode} for {args[1]}")
    if password and password in result.stdout + result.stderr:
        raise RuntimeError("Credential disclosed in command output")
    return result.stdout


def exercise(root):
    first = environment(root / "creator")
    second = environment(root / "restored")
    password = secrets.token_urlsafe(36).encode()
    source = root / "instance"
    source.mkdir(mode=0o700)
    output = invoke(source, first, TOOL, "init", "--non-interactive", "--no-push",
                    "--repository", "https://github.com/example/instance.git",
                    "--recovery", "passphrase", "--dashboard-writer", password=password)
    original = root / "creator/.config/chomage/instance"
    if (original / "ssh.pub").read_bytes() not in output:
        raise RuntimeError("Missing public machine key")
    if any((original / role).read_bytes() in output for role in ("ssh", "flux", "git-writer", "dashboard-writer")):
        raise RuntimeError("Leaked a private key")
    print("Initialized an empty checkout with a machine public key and separate Git roles.")
    tree = invoke(source, first, "git", "ls-tree", "-r", "--name-only", "main").decode().splitlines()
    print("Initial main files", ", ".join(tree))
    for role in ("ssh", "flux", "git-writer", "dashboard-writer"):
        path = "recovery/" + ("machine" if role == "ssh" else role) + ".pub"
        if path not in tree or invoke(source, first, "git", "show", "main:" + path) != (original / (role + ".pub")).read_bytes():
            raise RuntimeError("Missing or incorrect public enrollment key in Git")
    if "recovery/instance.age" not in tree or any(p.endswith(".agekey") for p in tree):
        raise RuntimeError("Unsafe recovery layout")
    if invoke(source, first, "git", "status", "--porcelain"):
        raise RuntimeError("Initialization left changes")
    clone = root / "clone"
    invoke(root, second, "git", "clone", "--quiet", "--no-local", "--single-branch", "--branch", "main", source, clone)
    fresh = root / "restored/.config/chomage/instance"
    invoke(clone, second, TOOL, "recovery", "restore", password=secrets.token_urlsafe(36).encode(), expect=1)
    if fresh.exists():
        raise RuntimeError("Incorrect password partially restored the profile")
    enrollment = clone / "recovery/machine.pub"
    public = enrollment.read_bytes()
    enrollment.write_bytes((clone / "recovery/flux.pub").read_bytes())
    invoke(clone, second, TOOL, "recovery", "restore", password=password, expect=1)
    if fresh.exists():
        raise RuntimeError("Restored despite mismatched public key")
    enrollment.write_bytes(public)
    invoke(clone, second, TOOL, "recovery", "restore", password=password)
    keys = {"ssh", "ssh.pub", "flux", "flux.pub", "git-writer", "git-writer.pub", "known_hosts", "dashboard-writer", "dashboard-writer.pub", "sops.agekey"}
    if {p.name for p in fresh.iterdir()} != keys or len({(fresh / role).read_bytes() for role in ("ssh.pub", "flux.pub", "git-writer.pub", "dashboard-writer.pub")}) != 4:
        raise RuntimeError("Unexpected or shared credentials")
    for item in keys:
        src, dst = original / item, fresh / item
        if src.read_bytes() != dst.read_bytes() or dst.stat().st_mode & 0o077:
            raise RuntimeError("Incorrect restored bytes or permissions")
    invoke(clone, second, TOOL, "--validate")
    if invoke(clone, second, "git", "status", "--porcelain"):
        raise RuntimeError("Restore changed Git files")
    print("Restored every operational credential from a fresh clone using only the password.")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="chomage-init-") as directory:
        exercise(Path(directory))
