# Only synthetic files under the test's private directory. No boot commands.
import hashlib
import io
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
from unittest.mock import patch, mock_open
from types import SimpleNamespace

root = Path.cwd()
source = Path(sys.argv[1])
exec((source / "grub.py").read_text())
exec((source / "grubboot.py").read_text())
GRUB = str(root / "grub")
STAGE = GRUB + "/chomage"
CUSTOM = GRUB + "/custom.cfg"
CHECK = shutil.which("grub-script-check") or shutil.which("grub2-script-check")
EDITENV = shutil.which("grub-editenv") or shutil.which("grub2-editenv")
SYSTEMCTL = "forbidden"
calls = []


def require(ok, *_):
    assert ok


def command(*args):
    if args[0] == SYSTEMCTL:
        assert args[1:] == ("--no-ask-password", "--no-block", "reboot")
        calls.append("reboot")
        return b""
    assert args[0] in (CHECK, EDITENV) and args[1].startswith(STAGE + "/")
    return subprocess.check_output(args, timeout=5)


def detect(arch, uefi, platform):
    def metadata(path):
        kind = stat.S_IFDIR if path in ("/boot", GRUB, GRUB + "/" + platform) else stat.S_IFREG
        return SimpleNamespace(st_mode=kind|0o755, st_uid=0, st_dev=1, st_size=1024)

    files = {GRUB + "/grub.cfg": b'  source ${config_directory}/custom.cfg\n',
             "/proc/cmdline": b"BOOT_IMAGE=/boot/vmlinuz"}
    def synthetic(path, *args):
        return mock_open(read_data=files[path])()

    with patch("builtins.open", synthetic), patch.object(os, "stat", metadata), \
         patch.object(os, "lstat", metadata), patch.object(os.path, "lexists", lambda p: p in files), \
         patch.object(os, "access", lambda *a: True), patch.object(os, "uname", lambda: SimpleNamespace(machine=arch)), \
         patch.object(os.path, "isdir", lambda p: p == "/sys/firmware/efi" and uefi), \
         patch.object(os, "statvfs", lambda p: SimpleNamespace(f_bavail=65536, f_frsize=4096, f_favail=20)), \
         patch.object(subprocess, "check_output", lambda *a, **k: b"ext4\n"):
        assert grub_probe() == hashlib.sha256(files[GRUB + "/grub.cfg"]).hexdigest()
        files[CUSTOM] = b"existing"
        assert grub_probe() == "none"
        files[GRUB + "/grubenv"] = b"next_entry=another\n"
        assert grub_probe() == "pending"


def verify():
    Path(GRUB).mkdir()
    pin = "a" * 64
    args = b"talos.platform=metal console=ttyS0 console=tty0"
    kernel, initrd = b"test-kernel", b"test-network-only"
    with patch.dict(globals(), grub_probe=lambda: pin), patch.object(os, "sync", lambda: None):
        grub_boot(pin, args, io.BytesIO(kernel), io.BytesIO(initrd))
    assert calls == ["reboot"] and grub_probe() == "pending"
    data = Path(CUSTOM).read_bytes()
    assert data.index(b"save_env") < data.index(b"hashsum") < data.index(args) < data.index(b"if initrd")
    assert b"set default=" not in data and b"next_entry" not in data
    for line, expected in zip((Path(STAGE) / "checksums").read_text().splitlines(), (kernel, initrd), strict=True):
        digest, name = line.split()
        assert (Path(STAGE) / name).read_bytes() == expected
        assert digest == hashlib.sha256(expected).hexdigest()

    def trusted(path, kind=stat.S_ISREG):
        return kind(os.lstat(path).st_mode)

    once = STAGE + "/once"
    assert spent_stage(trusted) is None  # armed
    command(EDITENV, once, "set", "ch_once=spent")
    spent = spent_stage(trusted)
    assert spent and spent_stage(trusted) == spent
    # A modified entry or a separate custom.cfg must never be replaced.
    Path(CUSTOM).write_bytes(data + b"# changed")
    assert spent_stage(trusted) is None
    Path(CUSTOM).write_bytes(data)
    Path(CUSTOM).rename(root / "original")
    Path(CUSTOM).write_bytes(data)
    assert spent_stage(trusted) is None
    (root / "original").replace(CUSTOM)
    spent = spent_stage(trusted)
    assert spent
    with patch.dict(globals(), grub_probe=lambda: spent_stage(trusted)), patch.object(os, "sync", lambda: None):
        grub_boot(spent, args, io.BytesIO(kernel), io.BytesIO(b"fresh-network"))
    assert calls == ["reboot", "reboot"]
    archive, = Path(GRUB).glob(".chomage-spent-*")
    assert (archive / "custom.cfg").read_bytes() == data
    assert (archive / "chomage/initrd").read_bytes() == initrd
    assert (Path(STAGE) / "initrd").read_bytes() == b"fresh-network"
    assert command(EDITENV, once, "list").strip() == b"ch_once=armed"
    assert spent_stage(trusted) is None


detect("x86_64", False, "i386-pc")
detect("x86_64", True, "x86_64-efi")
detect("aarch64", True, "arm64-efi")
if CHECK and EDITENV:
    verify()
