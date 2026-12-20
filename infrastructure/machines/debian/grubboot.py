# Loaded only into the fixed handoff helper.
import tempfile


def grub_boot(pin, args, kernel, initrd):
    require(re.fullmatch(ARGS, args))
    entry = ENTRY.replace(b"@ARGS@", args)
    staged = os.path.lexists(STAGE)
    require(grub_probe() == pin, "identity")
    if staged:
        # A fresh approval on Debian covers a fresh boot. Preserve the
        # exact spent hook and images, never rearm the old environment.
        with open(CUSTOM, "rb") as src:
            require(src.read(4097) == entry, "identity")
        archive = tempfile.mkdtemp(prefix=".chomage-spent-", dir=GRUB)
        os.rename(CUSTOM, archive + "/custom.cfg")
        os.rename(STAGE, archive + "/chomage")
    os.mkdir(STAGE, 0o700)

    def store(name, src):
        path = STAGE + "/" + name
        digest = hashlib.sha256()
        with open(path, "xb") as dst:
            for chunk in iter(lambda: src.read(256*1024), b""):
                digest.update(chunk)
                dst.write(chunk)
            dst.flush()
            os.fsync(dst.fileno())
        with open(path, "rb") as checked:
            require(hashlib.file_digest(checked, "sha256").digest() == digest.digest(), "integrity")
        return digest.hexdigest()

    checksums = store("linux", kernel) + "  linux\n" + store("initrd", initrd) + "  initrd\n"
    store("checksums", io.BytesIO(checksums.encode("ascii")))
    store("entry", io.BytesIO(entry))
    command(CHECK, STAGE + "/entry")
    once = STAGE + "/once"
    command(EDITENV, once, "create")
    command(EDITENV, once, "set", "ch_once=armed")
    require(command(EDITENV, once, "list").strip() == b"ch_once=armed")
    os.sync()
    # Atomic publication, failing if another party supplied custom.cfg.
    os.link(STAGE + "/entry", CUSTOM)
    os.sync()
    command(SYSTEMCTL, "--no-ask-password", "--no-block", "reboot")
