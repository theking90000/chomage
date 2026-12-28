# Shared by Debian inventory and both checks in the handoff helper.
import os
import subprocess


def secure_boot():
    root = "/sys/firmware/efi/efivars"
    guid = "-8be4df61-93ca-11d2-aa0d-00e098032b8c"
    try:
        mount = subprocess.check_output(
            ["/usr/bin/findmnt", "-rn", "-o", "FSTYPE,FSROOT", "--mountpoint", root],
            stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5)
        if mount.strip() != b"efivarfs /":
            return "unknown"
        try:
            var = open(root + "/SecureBoot" + guid, "rb")
        except FileNotFoundError:
            # Some virtual firmware omits Secure Boot entirely. Require a populated,
            # readable store and reject partial or contradictory evidence.
            names = set(os.listdir(root))
            if not {"BootCurrent" + guid, "BootOrder" + guid} <= names:
                return "unknown"
            if any(name + guid in names for name in ("SecureBoot", "SetupMode", "PK", "KEK")):
                return "unknown"
            with open(root + "/BootCurrent" + guid, "rb") as current:
                if len(current.read(7)) != 6:
                    return "unknown"
            with open(root + "/BootOrder" + guid, "rb") as order:
                size = len(order.read(4097))
                if size < 6 or size > 4096 or size % 2:
                    return "unknown"
            return "absent"
        # efivarfs prefixes the one-byte SecureBoot value with four attribute bytes.
        with var:
            data = var.read(6)
        if len(data) == 5 and data[4] in (0, 1):
            return "enabled" if data[4] else "disabled"
    except (OSError, subprocess.SubprocessError):
        pass
    return "unknown"
