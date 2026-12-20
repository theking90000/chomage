# Shared by read-only inventory and the isolated handoff helper. No writes
# during inspection, including to the real GRUB environment block.
import hashlib
import os
import re
import stat
import subprocess

GRUB = "/boot/grub"
STAGE = GRUB + "/chomage"
CUSTOM = GRUB + "/custom.cfg"
EDITENV = "/usr/bin/grub-editenv"
CHECK = "/usr/bin/grub-script-check"


# Only this hook, linked to our entry, can belong to a spent boot.
ARGS = rb"[A-Za-z0-9._=/+ -]+"
ENTRY = b"""set ch_dir="$prefix/chomage"
set ch_once=off
load_env -f "$ch_dir/once" ch_once
if [ "$ch_once" = armed ]; then
    set ch_once=spent
    if save_env -f "$ch_dir/once" ch_once; then
        set ch_once=off
        load_env -f "$ch_dir/once" ch_once
        if [ "$ch_once" = spent ]; then
            echo 'Chomage: verifying Talos boot images'
            insmod gcry_sha256
            insmod hashsum
            if hashsum --hash sha256 --check "$ch_dir/checksums" --prefix "$ch_dir"; then
                echo 'Chomage: starting Talos'
                if linux "$ch_dir/linux" @ARGS@; then
                    if initrd "$ch_dir/initrd"; then
                        boot
                    fi
                fi
            fi
        fi
    fi
fi
"""


def spent_stage(trusted):
    names = {"linux", "initrd", "checksums", "entry", "once"}
    if (not trusted(STAGE, stat.S_ISDIR) or os.lstat(STAGE).st_mode & 0o077
            or set(os.listdir(STAGE)) != names or not trusted(CUSTOM)):
        return None
    pin = hashlib.sha256()
    for name in sorted(names):
        path = STAGE + "/" + name
        if not trusted(path):
            return None
        info = os.lstat(path)
        if info.st_nlink != (2 if name == "entry" else 1):
            return None
        pin.update(str((name, info.st_ino, info.st_size, info.st_ctime_ns)).encode())
    if not os.path.samefile(CUSTOM, STAGE + "/entry"):
        return None
    with open(CUSTOM, "rb") as src:
        entry = src.read(4097)
    if len(entry) > 4096 or not re.fullmatch(re.escape(ENTRY).replace(b"@ARGS@", ARGS), entry):
        return None
    with open(STAGE + "/once", "rb") as src:
        flag = src.read(1025)
    if len(flag) != 1024 or not re.fullmatch(rb"# GRUB Environment Block\n(#[^\n]*\n)*ch_once=spent\n#+", flag):
        return None
    pin.update(entry)
    pin.update(flag)
    return pin.digest()


def grub_probe():
    staged = os.path.lexists(STAGE)
    result = grub_config(staged)
    return "pending" if staged and result == "none" else result


def grub_config(staged):
    if not os.path.isfile(GRUB + "/grub.cfg"):
        return "none"
    device = os.stat("/").st_dev

    def trusted(path, kind=stat.S_ISREG):
        s = os.lstat(path)
        return kind(s.st_mode) and s.st_dev == device and s.st_uid == 0 and not s.st_mode & 0o022

    for directory in ("/boot", GRUB):
        if not trusted(directory, stat.S_ISDIR):
            return "none"
    env = GRUB + "/grubenv"
    if os.path.lexists(env):
        if not trusted(env) or os.stat(env).st_size != 1024:
            return "none"
        with open(env, "rb") as src:
            if re.search(rb"^next_entry=.+$", src.read(1024), re.M):
                return "pending"
    previous = b""
    if staged:
        try:
            previous = spent_stage(trusted)
        except OSError:
            return "pending"
        if not previous:
            return "pending"
    elif os.path.lexists(CUSTOM):
        return "none"
    if not os.access(GRUB, os.W_OK):
        return "none"
    platform = {
        ("x86_64", False): "i386-pc",
        ("x86_64", True): "x86_64-efi",
        ("aarch64", True): "arm64-efi",
    }.get((os.uname().machine, os.path.isdir("/sys/firmware/efi")))
    if not platform:
        return "none"
    modules = GRUB + "/" + platform
    try:
        if not trusted(modules, stat.S_ISDIR):
            return "none"
        for name in ("linux", "loadenv", "hashsum", "gcry_sha256"):
            if not trusted(modules + "/" + name + ".mod"):
                return "none"
        for tool in (EDITENV, CHECK):
            if not trusted(tool) or not os.access(tool, os.X_OK):
                return "none"
    except FileNotFoundError:
        return "none"
    cfg = GRUB + "/grub.cfg"
    if not trusted(cfg) or os.stat(cfg).st_size > 2**20:
        return "none"
    with open(cfg, "rb") as src:
        data = src.read(2**20)
    # Debian's 41_custom sources an optional sibling of grub.cfg.
    if not re.search(rb'^[ \t]*source[ \t]+"?\$(?:\{config_directory\}|prefix)/custom\.cfg"?[ \t]*$', data, re.M):
        return "none"
    with open("/proc/cmdline", "rb") as src:
        if not any(x.startswith(b"BOOT_IMAGE=") for x in src.read().split()):
            return "none"
    fs = os.statvfs(GRUB)
    if fs.f_bavail * fs.f_frsize < 160 << 20 or fs.f_favail < 10:
        return "none"
    if subprocess.check_output(["/usr/bin/findmnt", "-rn", "-o", "FSTYPE", "--target", GRUB],
                               stderr=subprocess.DEVNULL, timeout=5).strip() != b"ext4":
        return "none"
    return hashlib.sha256(data + previous).hexdigest()
