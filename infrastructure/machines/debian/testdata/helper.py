# Execute only the embedded helper's function definitions. There is no
# executable entry point, host filesystem, subprocess or kernel loader
# available to those functions. The protocol is driven entirely in memory.
import ast
import builtins
import hashlib
import io
import json
import re
import sys
from types import SimpleNamespace as Obj
from unittest.mock import Mock

source = ast.parse(sys.stdin.read())
functions = [node for node in source.body if isinstance(node, ast.FunctionDef)]
code = compile(ast.Module(body=functions, type_ignores=[]), "<test>", "exec")
safe = {name: vars(builtins)[name] for name in
        ("SystemExit", "set", "len", "int", "min", "any", "FileNotFoundError", "OSError")}
MIB = 1 << 20
KERNEL, INITRD, TAIL = b"kernel\0", b"rd\xff", b"\0private-config\xff\n"
ARGS = b"talos.platform=metal"


class File(io.BytesIO):
    def __init__(self, fd, data):
        super().__init__(data)
        self.fd = fd

    def fileno(self):
        return self.fd


def simulate(arch, mode, uefi):
    calls, files, replies = [], {}, []
    loaded = False
    boot = b"synthetic"
    command = "/usr/bin/systemctl"
    secure = b"disabled" if uefi else b"not-applicable"
    if mode.startswith("absent"):
        secure = b"absent"
    stdin = (b"synthetic 198.51.100.40 192.0.2.10 22 " + arch.encode()
             + b" v1.14.8 eth0 02:00:00:00:00:10 24 192.0.2.1 " + secure + b"\n")
    if mode == "grub":
        stdin = stdin[:-1] + b" " + b"a"*64 + b"\n"
    hashes = []
    for image in (KERNEL, INITRD, TAIL):
        size = len(image)
        if image == TAIL and mode == "empty-tail":
            size = 0
        if image == TAIL and mode == "large-tail":
            size = 2*MIB + 1
        if image == INITRD and mode == "large-total":
            size = 128*MIB - len(KERNEL) - len(TAIL)
        hashes.append(hashlib.sha256(image).hexdigest())
        stdin += b"%d %s\n" % (size, hashes[-1].encode())
    stdin += ARGS + b"\n"
    digest = hashlib.sha256(stdin).hexdigest().encode()
    if mode == "tampered-args":
        stdin = stdin.replace(ARGS, b"talos.platform=changed")
    expected = hashlib.sha256(stdin).hexdigest()
    stdin += KERNEL + INITRD + TAIL
    if mode != "missing-decision":
        stdin += b"handoff " + digest + b"\n"
    if mode == "extra-byte":
        stdin += b"!"

    def read(path, *args):
        if path.endswith("boot_id"):
            return b"other" if mode == "new-boot" and len(replies) == 2 else boot
        return {
            "/proc/sys/kernel/kexec_load_disabled": b"0",
            "/sys/kernel/kexec_loaded": b"1" if loaded or mode == "busy" or (mode == "late-load" and len(replies) == 2) else b"0",
            "/sys/firmware/efi/fw_platform_size": b"32" if mode == "efi32" else b"64",
            "/sys/kernel/security/lockdown": b"[none] integrity confidentiality",
            "/proc/meminfo": b"MemAvailable: 1550000 kB\nSwapTotal: 0 kB\n",
            "/boot/config-fake": b"CONFIG_KEXEC_FILE=y\n" if mode != "no-support" else b"",
        }[path]

    def invoke(*args):
        if args == ("ip", "-j", "address", "show"):
            addr = {"local":"192.0.2.10", "family":"inet", "prefixlen":24, "scope":"global"}
            link = {"ifname":"eth0", "address":"02:00:00:00:00:10", "operstate":"UP",
                    "flags":["UP","LOWER_UP"], "addr_info":[addr]}
            if len(replies) == 2:
                if mode == "changed-link":
                    link["ifname"] = "eth1"
                if mode == "changed-prefix":
                    addr["prefixlen"] = 23
                if mode == "changed-mac":
                    link["address"] = "02:00:00:00:00:20"
            return json.dumps([link]).encode()
        if args == ("ip", "-j", "-4", "route", "show", "table", "main"):
            route = {"dst":"default","dev":"eth0","gateway":"192.0.2.1"}
            if len(replies) == 2 and mode == "changed-gateway":
                route["gateway"] = "192.0.2.5"
            return json.dumps([route,route] if mode == "duplicate-default" else [route]).encode()
        if args == (command, "--no-ask-password", "--no-block", "kexec"):
            assert loaded and calls == ["load", "sync"]
            calls.append("queue")
            if mode == "rejected-queue":
                raise OSError()
            return b""
        if args[0] == "/usr/bin/findmnt":
            return b"tmpfs\n" if mode != "disk" else b"ext4\n"
        assert args[0] == command
        if args[1:] == ("show", "-p", "NJobs"):
            if mode == "unknown-jobs":
                return b""
            return b"NJobs=1\n" if mode == "pending" or (mode == "late-job" and len(replies) == 2) else b"NJobs=0\n"
        if args[1] == "show":
            return b"LoadState=loaded\nActiveState=inactive\nNeedDaemonReload=no\n"
        return {"--version": b"systemd 257", "is-system-running": b"running\n"}[args[1]]

    def open_writer(path, flags, perm):
        assert path == "/run" and flags == 3 and perm == 0o600
        fd = len(files) + 10
        files[fd] = File(fd, b"")
        return fd

    root = "/sys/firmware/efi/efivars"
    guid = "-8be4df61-93ca-11d2-aa0d-00e098032b8c"
    variables = {"BootCurrent" + guid: bytes(6), "BootOrder" + guid: bytes(8)}
    if mode == "absent-empty":
        variables.clear()
    if mode == "absent-partial":
        variables["SetupMode" + guid] = bytes(5)
    if mode == "absent-malformed":
        variables["BootOrder" + guid] = bytes(5)

    def findmnt(args, **kwargs):
        assert args == ["/usr/bin/findmnt", "-rn", "-o", "FSTYPE,FSROOT", "--mountpoint", root]
        return b"efivarfs /subdir\n" if mode == "absent-mount" else b"efivarfs /\n"

    def open_reader(path, access):
        if path.startswith(root + "/"):
            assert access == "rb"
            name = path.removeprefix(root + "/")
            if name != "SecureBoot" + guid:
                return io.BytesIO(variables[name])
            if mode == "absent-denied":
                raise PermissionError()
            if secure == b"absent" and not (mode == "absent-changed" and len(replies) == 2):
                raise FileNotFoundError()
            if mode == "enabled":
                return io.BytesIO(bytes(4) + b"\x01")
            return io.BytesIO(bytes(4 if mode == "unknown-efi" else 5))
        assert path.startswith("/proc/self/fd/") and access == "rb"
        fd = int(path.rsplit("/", 1)[1])
        data = files[fd].getvalue()
        if fd == 11 and mode == "stored-initrd":
            data = b"!" + data[1:]
        if fd == 11 and mode == "stored-tail":
            data = data[:-1] + b"!"
        files[fd] = File(fd, data)
        return files[fd]

    def fstat(fd):
        return Obj(st_dev=1, st_nlink=0, st_mode=1, st_ino=fd, st_size=len(files[fd].getvalue()))

    def load(nr, kernel, initrd, size, args, flags):
        nonlocal loaded
        assert nr == {"amd64": 320, "arm64": 294}[arch] and flags == 0
        assert files[kernel].read() == KERNEL and files[initrd].read() == INITRD + TAIL
        assert args == ARGS and size == len(args) + 1 and not loaded
        calls.append("load")
        if mode == "rejected-load":
            return -1
        loaded = True
        return 0

    def lstat(path):
        if path == "/run":
            return Obj(st_dev=1, st_mode=0o755, st_uid=0)
        assert path == "/run/test" and os.mkdir.called
        inode = 43 if mode == "replaced-guard" and len(replies) >= 2 else 42
        return Obj(st_dev=1, st_ino=inode, st_mode=0o700, st_uid=0)

    def scheduled(path):
        assert path == "/run/systemd/shutdown/scheduled"
        return mode == "scheduled" or (mode == "late-shutdown" and len(replies) == 2)

    os = Obj(open=open_writer, O_TMPFILE=1, O_RDWR=2, fdopen=lambda fd, _: files[fd],
             fstat=fstat, path=Obj(samestat=lambda a, b: a.st_ino == b.st_ino, exists=lambda p: p == "/sys/firmware/efi" and uefi,
                                   lexists=scheduled),
             umask=Mock(), geteuid=lambda: 0, mkdir=Mock(), rmdir=Mock(),
             sync=lambda: calls.append("sync"),
             environ={"SSH_CONNECTION": "198.51.100.40 30100 192.0.2.10 22"},
             statvfs=lambda _: Obj(f_bavail=0 if mode == "full" else 128*MIB, f_frsize=1),
             lstat=lstat, listdir=lambda _: variables,
             uname=lambda: Obj(machine={"amd64":"x86_64", "arm64":"aarch64"}[arch], release="fake"))
    if mode == "wrong-peer":
        os.environ["SSH_CONNECTION"] = "198.51.100.41 30100 192.0.2.10 22"
    if mode == "concurrent":
        os.mkdir.side_effect = FileExistsError()
    if mode == "tampered":
        stdin = stdin.replace(KERNEL, b"X" * len(KERNEL))
    if mode == "tampered-tail":
        stdin = stdin.replace(TAIL, b"X" * len(TAIL))

    def respond(*args, **_):
        assert "private-config" not in repr(args)
        if args[0] == "verified":
            assert args[1:] == (*hashes, expected)
        replies.append(args[0])

    def prctl(*args):
        assert args == (4, 0, 0, 0, 0)
        return -1 if mode == "dumpable" else 0

    env = dict(__builtins__=safe, SYSTEMCTL=command, GUARD="/run/test", MIB=MIB,
               subprocess=Obj(check_output=findmnt, DEVNULL=None, SubprocessError=RuntimeError),
               stream=io.BytesIO(stdin), os=os, sys=Obj(version_info=(3, 13)), hashlib=hashlib, json=json,
               signal=Obj(alarm=Mock()), open=open_reader, stat=Obj(S_ISREG=lambda _: True, S_ISDIR=lambda _: True),
               ctypes=Obj(sizeof=lambda _: 8, c_long=None, c_char_p=None,
                          CDLL=lambda _: Obj(prctl=prctl, syscall=Mock(side_effect=load))),
               print=respond)
    exec(code, env)
    def stage_grub(pin, args, kernel, initrd):
        assert pin == "a"*64 and args == ARGS
        assert kernel.read() == KERNEL and initrd.read() == INITRD + TAIL
        assert not loaded
        calls.append("grub")

    env.update(read=read, command=invoke, re=re, grub_probe=lambda: "a"*64, grub_boot=stage_grub)
    try:
        env["run"]()
        assert mode in ("ok", "grub", "absent") and replies == ["ready", "verified", "queued"]
    except SystemExit as exc:
        assert mode not in ("ok", "grub", "absent", "rejected-queue") and exc.code == 1
    except FileExistsError:
        assert mode == "concurrent"
    except OSError:
        assert mode == "rejected-queue"
    expected = {"grub": ["grub"], "ok": ["load", "sync", "queue"], "rejected-load": ["load"],
                "rejected-queue": ["load", "sync", "queue"]}
    expected["absent"] = expected["ok"]
    assert calls == expected.get(mode, []), mode
    if mode == "absent-changed":
        assert replies == ["ready", "verified", "identity"]
    if mode in ("empty-tail", "large-tail", "large-total", "dumpable"):
        assert not os.mkdir.called and not files and replies == ["prerequisite"]
    if mode in ("stored-tail", "stored-initrd", "tampered-tail", "tampered"):
        assert replies == ["ready", "integrity"]
    own = os.mkdir.called and mode not in ("concurrent", "replaced-guard")
    assert os.rmdir.called == (own and not calls), mode


for case in ("ok", "grub", "rejected-load", "rejected-queue", "missing-decision", "extra-byte",
             "empty-tail", "large-tail", "large-total", "stored-initrd", "stored-tail", "tampered-tail", "dumpable",
             "pending", "unknown-jobs", "scheduled", "late-job", "late-shutdown", "late-load", "concurrent", "replaced-guard",
             "changed-link", "changed-mac", "changed-prefix", "changed-gateway", "duplicate-default", "tampered-args",
             "wrong-peer", "new-boot", "full", "disk", "no-support", "busy", "tampered"):
    simulate("amd64", case, False)
    simulate("arm64", case, True)
for case in ("ok", "grub", "efi32", "unknown-efi", "enabled", "absent", "absent-changed", "absent-denied",
             "absent-mount", "absent-empty", "absent-partial", "absent-malformed"):
    simulate("amd64", case, True)
    simulate("arm64", case, True)
