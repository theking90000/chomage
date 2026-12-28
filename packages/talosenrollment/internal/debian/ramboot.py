# Embedded, fixed Debian 13 helper. The SSH client sends a bounded manifest
# and binary images on stdin, followed by a separate handoff decision.
import ctypes
import io
import hashlib
import json
import os
import signal
import stat
import subprocess
import sys

SYSTEMCTL = "/usr/bin/systemctl"
GUARD = "/run/chomage-ram-boot"
MIB = 1 << 20
stream = sys.stdin.buffer


def require(condition, reason="prerequisite"):
    if not condition:
        print(reason, flush=True)
        raise SystemExit(1)


def field(manifest):
    line = stream.readline(1025)
    require(line.endswith(b"\n") and len(line) <= 1024 and b"\0" not in line)
    manifest.update(line)
    return line[:-1].decode("ascii")


def asset(manifest):
    size, digest = field(manifest).split()
    require(0 < int(size) <= 128*MIB and len(digest) == 64)
    return int(size), digest


def read(path, limit=4096):
    with open(path, "rb") as src:
        data = src.read(limit + 1)
    require(len(data) <= limit)
    return data


def command(*args):
    return subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, check=True, timeout=5).stdout


def network(server, name, mac, prefix, gateway):
    # All arguments to ip are fixed. Recheck the approved interface and
    # management route locally even after the client's final SSH inspection.
    links = json.loads(command("ip", "-j", "address", "show"))
    require(not any(dev["ifname"] == "uplink0" for dev in links), "identity")
    selected = [dev for dev in links if dev["ifname"] == name or dev.get("address") == mac or dev.get("permaddr") == mac]
    require(len(selected) == 1, "identity")
    dev = selected[0]
    require(dev["ifname"] == name and dev["address"] == mac and dev.get("permaddr", mac) == mac and dev["operstate"] == "UP"
            and {"UP", "LOWER_UP"} <= set(dev["flags"]), "identity")
    ips = [ip for link in links for ip in link.get("addr_info", []) if ip.get("local") == server]
    require(len(ips) == 1 and ips[0] in dev["addr_info"], "identity")
    ip = ips[0]
    require(ip["family"] == "inet" and ip["scope"] == "global" and ip["prefixlen"] == int(prefix)
            and not (ip.get("deprecated") or ip.get("tentative") or ip.get("dadfailed")), "identity")
    routes = json.loads(command("ip", "-j", "-4", "route", "show", "table", "main"))
    defaults = [r for r in routes if r.get("dst") in ("default", "0.0.0.0/0")]
    require(len(defaults) == 1, "identity")
    route = defaults[0]
    require(route["dev"] == name and route["gateway"] == gateway and route.get("prefsrc", server) == server
            and route.get("type", "unicast") == "unicast" and not route.get("nexthops")
            and not {"dead", "linkdown"}.intersection(route.get("flags", [])), "identity")


def preflight(boot, arch, needed, grub, secure):
    require(read("/proc/sys/kernel/random/boot_id").strip() == boot.encode(), "identity")
    require(os.uname().machine == {"amd64": "x86_64", "arm64": "aarch64"}[arch], "identity")
    if grub:
        require(grub_probe() == grub, "identity")
    else:
        require(read("/proc/sys/kernel/kexec_load_disabled").strip() == b"0")
    if not grub or os.path.exists("/sys/kernel/kexec_loaded"):
        require(read("/sys/kernel/kexec_loaded").strip() == b"0")
    require(b"[none]" in read("/sys/kernel/security/lockdown").split())
    if secure == "not-applicable":
        require(arch == "amd64" and not os.path.exists("/sys/firmware/efi"))
    else:
        require(secure in ("disabled", "absent"))
        require(read("/sys/firmware/efi/fw_platform_size").strip() == b"64", "identity")
        require(secure_boot() == secure, "identity")
    mem = {p[0]: int(p[1])*1024 for p in (line.split() for line in
           read("/proc/meminfo", 65536).splitlines()) if len(p) == 3 and p[2] == b"kB"}
    require(mem[b"MemAvailable:"] >= needed and mem[b"SwapTotal:"] == 0)
    require(command(SYSTEMCTL, "is-system-running") == b"running\n")
    require(not os.path.lexists("/run/systemd/shutdown/scheduled"))
    require(command(SYSTEMCTL, "show", "-p", "NJobs") == b"NJobs=0\n")
    action = "reboot" if grub else "kexec"
    for unit in (action + ".target", "systemd-" + action + ".service"):
        state = command(SYSTEMCTL, "show", "-p", "LoadState", "-p", "ActiveState",
                        "-p", "NeedDaemonReload", unit).splitlines()
        require(set(state) == {b"LoadState=loaded", b"ActiveState=inactive", b"NeedDaemonReload=no"})


def transfer(src, size, consume):
    while size:
        block = src.read(min(size, 256*1024))
        require(block, "integrity")
        consume(block)
        size -= len(block)


def stage(device, *parts):
    # Only an anonymous, read-only tmpfs descriptor survives. Verify each
    # segment independently, including the private initramfs extension.
    with os.fdopen(os.open("/run", os.O_TMPFILE | os.O_RDWR, 0o600), "wb") as dst:
        info = os.fstat(dst.fileno())
        require(info.st_dev == device and info.st_nlink == 0 and stat.S_ISREG(info.st_mode))
        total = 0
        for size, _ in parts:
            transfer(stream, size, dst.write)
            total += size
        dst.flush()
        src = open("/proc/self/fd/%d" % dst.fileno(), "rb")
    checked = os.fstat(src.fileno())
    require(os.path.samestat(info, checked) and checked.st_size == total, "integrity")
    hashes = []
    for size, digest in parts:
        check = hashlib.sha256()
        transfer(src, size, check.update)
        actual = check.hexdigest()
        require(actual == digest, "integrity")
        hashes.append(actual)
    src.seek(0)
    return src, hashes


def run():
    signal.alarm(300)
    os.umask(0o077)
    require(os.geteuid() == 0 and sys.version_info >= (3, 11) and ctypes.sizeof(ctypes.c_long) == 8)
    require(ctypes.CDLL(None).prctl(4, 0, 0, 0, 0) == 0)  # PR_SET_DUMPABLE, this process only.
    manifest = hashlib.sha256()
    fields = field(manifest).split()
    grub = fields.pop() if len(fields) == 12 else None
    if grub is not None:
        require(re.fullmatch("[0-9a-f]{64}", grub))
    boot, peer, server, port, arch, version, name, mac, prefix, gateway, secure = fields
    ssh = os.environ["SSH_CONNECTION"].split()
    require(len(ssh) == 4 and [ssh[0], ssh[2], ssh[3]] == [peer, server, port], "identity")
    kernel, initrd, tail = asset(manifest), asset(manifest), asset(manifest)
    args = field(manifest).encode("ascii")
    digest = manifest.hexdigest()
    total = kernel[0] + initrd[0] + tail[0]
    require(tail[0] <= 2*MIB and total < 128*MIB)
    if not grub:
        config = read("/boot/config-" + os.uname().release, MIB)
        require(b"CONFIG_KEXEC_FILE=y" in config.splitlines())
    require(command(SYSTEMCTL, "--version").split()[:2] == [b"systemd", b"257"])
    require(command("/usr/bin/findmnt", "-rn", "-o", "FSTYPE", "--target", "/run") == b"tmpfs\n")
    root = os.lstat("/run")
    require(stat.S_ISDIR(root.st_mode) and root.st_uid == 0 and not root.st_mode & 0o022)
    fs = os.statvfs("/run")
    require(fs.f_bavail * fs.f_frsize >= total + 32*MIB)
    preflight(boot, arch, 512*MIB + 3*total, grub, secure)
    network(server, name, mac, prefix, gateway)
    os.mkdir(GUARD, 0o700)
    lock = os.lstat(GUARD)
    require(stat.S_ISDIR(lock.st_mode) and lock.st_dev == root.st_dev
            and lock.st_uid == 0 and lock.st_mode & 0o7777 == 0o700)
    dispatched = False
    try:
        print("ready", "%d:%d" % (lock.st_dev, lock.st_ino), flush=True)
        k, (khash,) = stage(root.st_dev, kernel)
        i, (ihash, thash) = stage(root.st_dev, initrd, tail)
        print("verified", khash, ihash, thash, digest, flush=True)
        require(stream.readline(74) == b"handoff " + digest.encode("ascii") + b"\n" and stream.read(1) == b"")
        preflight(boot, arch, 512*MIB + 2*total, grub, secure)
        network(server, name, mac, prefix, gateway)
        if grub:
            require(os.path.samestat(lock, os.lstat(GUARD)))
            dispatched = True
            grub_boot(grub, args, k, i)
            print("queued", flush=True)
            return
        # Debian's stock systemd can use a preloaded kernel without any
        # installed kexec-tools. Use only KEXEC_FILE_LOAD, flags zero.
        # The failure path never falls back to the legacy load interface.
        call = ctypes.CDLL(None).syscall
        long = ctypes.c_long
        call.restype = long
        call.argtypes = [long, long, long, long, ctypes.c_char_p, long]
        nr = {"amd64": 320, "arm64": 294}[arch]
        require(read("/sys/kernel/kexec_loaded").strip() == b"0")
        require(os.path.samestat(lock, os.lstat(GUARD)))
        # Keep the guard through any failure from the first possible
        # kernel write onward. A new boot provides a fresh /run.
        dispatched = True
        require(call(nr, k.fileno(), i.fileno(), len(args)+1, args, 0) == 0)
        require(read("/sys/kernel/kexec_loaded").strip() == b"1")
        os.sync()
        require(read("/sys/kernel/kexec_loaded").strip() == b"1")
        command(SYSTEMCTL, "--no-ask-password", "--no-block", "kexec")
        print("queued", flush=True)
    finally:
        if not dispatched and os.path.samestat(lock, os.lstat(GUARD)):
            os.rmdir(GUARD)


if __name__ == "__main__":
    try:
        run()
    except Exception:
        # Never echo paths, peer addresses, inputs or command output.
        require(False)
