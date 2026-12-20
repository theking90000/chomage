# Loaded only into the fixed handoff helper. Use a private environment block
# so neither grub.cfg nor Debian's next_entry/default needs to be changed.
def grub_script(args):
    require(re.fullmatch(rb"[A-Za-z0-9._=/+ -]+", args))
    return b"""set ch_dir="$prefix/chomage"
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
                if linux "$ch_dir/linux" """ + args + b"""; then
                    if initrd "$ch_dir/initrd"; then
                        boot
                    fi
                fi
            fi
        fi
    fi
fi
"""


def grub_boot(pin, args, kernel, initrd):
    require(grub_probe() == pin, "identity")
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
    store("entry", io.BytesIO(grub_script(args)))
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
