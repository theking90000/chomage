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


def grub_probe():
    if os.path.lexists(STAGE):
        return "pending"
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
    if os.path.lexists(CUSTOM) or not os.access(GRUB, os.W_OK):
        return "none"
    platform = "arm64-efi" if os.uname().machine == "aarch64" else "i386-pc"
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
    return hashlib.sha256(data).hexdigest()
