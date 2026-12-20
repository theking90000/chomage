#!/bin/sh
# Read-only Debian discovery. The SSH client supplies a fixed PATH and locale.
# NUL separators frame named sections. No parameters or user paths are used.
set -eu
printf 'chomage-debian-v1\000os\000'
awk -F= '/^(ID|VERSION_ID)=/ { print }' /etc/os-release
printf '\000arch\000'
uname -m
printf '\000firmware\000'
if [ ! -d /sys/firmware/efi ]; then
    printf bios
elif [ "$(cat /sys/firmware/efi/fw_platform_size)" = 64 ]; then
    printf uefi
else
    printf unsupported
fi
printf '\000virtualization\000'
systemd-detect-virt || :
printf '\000kvm\000'
lscpu | awk -F: '/^Hypervisor vendor:/ && $2 ~ /^[[:space:]]*KVM[[:space:]]*$/ { print "kvm" }'
if [ -r /sys/firmware/devicetree/base/hypervisor/compatible ]; then
    tr '\000' '\n' < /sys/firmware/devicetree/base/hypervisor/compatible | awk '/^linux,kvm$/ { print "kvm" }'
fi
printf '\000uuid\000'
for file in /sys/class/dmi/id/product_uuid \
    /sys/firmware/devicetree/base/product-uuid \
    /sys/firmware/devicetree/base/system-uuid \
    /sys/firmware/devicetree/base/vm,uuid \
    /sys/firmware/devicetree/base/uuid
do
    [ -r "$file" ] || continue
    printf '%s ' "$file"
    od -An -v -tx1 -N64 "$file" | tr -d ' \n'
    printf '\n'
done
printf '\000boot\000'
cat /proc/sys/kernel/random/boot_id
printf '\000ssh\000'
# Confirm the sshd-reported tuple is an established socket. On the host,
# "src" means the server and "dst" means the client, including through NAT.
case ${SSH_CONNECTION-} in
    ''|*[!0-9a-fA-F.:\ ]*) exit 1 ;;
esac
set -f
set -- $SSH_CONNECTION
set +f
[ "$#" -eq 4 ]
src=$3 dst=$1
case "$src" in *:*) src="[$src]" ;; esac
case "$dst" in *:*) dst="[$dst]" ;; esac
ss -Htn state established src "$src" sport = ":$4" dst "$dst" dport = ":$2" |
    awk 'END { exit (NR != 1) }'
printf '%s' "$SSH_CONNECTION"
printf '\000root\000'
findmnt -rn -o MAJ:MIN --target /
printf '\000disks\000'
lsblk --json --bytes --output NAME,KNAME,PATH,TYPE,PKNAME,MAJ:MIN,PTTYPE,PTUUID,PARTTYPE,PARTUUID,PARTLABEL,PARTFLAGS,SIZE,LOG-SEC,FSTYPE,UUID,MOUNTPOINTS,RO
printf '\000emptyrom\000'
# A virtual CD drive can report RO=0 even without a disc. Only report
# positive no-disc evidence, bound to the device we actually opened.
if [ -x /usr/bin/python3 ]; then
    /usr/bin/python3 -I -B -S - <<'PY'
import fcntl, os, re, stat

# linux/cdrom.h
CDROM_DRIVE_STATUS, CDSL_CURRENT, CDS_NO_DISC = 0x5326, 0x7fffffff, 1
for name in sorted(os.listdir("/sys/class/block")):
    if not re.fullmatch(r"sr[0-9]+", name):
        continue
    try:
        fd = os.open("/dev/" + name, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
        try:
            dev = os.fstat(fd)
            if stat.S_ISBLK(dev.st_mode) and fcntl.ioctl(fd, CDROM_DRIVE_STATUS, CDSL_CURRENT) == CDS_NO_DISC:
                print(name, f"{os.major(dev.st_rdev)}:{os.minor(dev.st_rdev)}")
        finally:
            os.close(fd)
    except OSError:
        continue
PY
fi
printf '\000partitions\000'
for part in /sys/class/block/*/partition; do
    [ -r "$part" ] || continue
    dir=${part%/partition}
    read -r number < "$part"
    read -r start < "$dir/start"
    read -r size < "$dir/size"
    printf '%s %s %s %s\n' "${dir##*/}" "$number" "$start" "$size"
done
printf '\000links\000'
ip -j address show
printf '\000methods4\000'
# Emit only interface names and IPv4 methods, never options or hooks.
for file in /etc/network/interfaces /etc/network/interfaces.d/*; do
    [ -f "$file" ] || continue
    awk '$1 == "iface" && $3 == "inet" { print $2, $4 }' "$file"
done
printf '\000resolvers\000'
if [ -r /etc/resolv.conf ]; then
    awk '$1 == "nameserver" { print $2 }' /etc/resolv.conf
fi
printf '\000routes4\000'
ip -j -4 route show table main
printf '\000routes6\000'
if [ -e /proc/net/if_inet6 ]; then ip -j -6 route show table main; else printf '[]'; fi
printf '\000memory\000'
awk '/^(MemTotal|MemAvailable|SwapTotal|SwapFree):/ { print }' /proc/meminfo
printf '\000kernel\000'
config="/boot/config-$(uname -r)"
if [ -r "$config" ]; then
    awk '/^(CONFIG_KEXEC=|# CONFIG_KEXEC is not set$)/ { print }' "$config"
elif [ -r /proc/config.gz ]; then
    gzip -dc /proc/config.gz | awk '/^(CONFIG_KEXEC=|# CONFIG_KEXEC is not set$)/ { print }'
fi
printf '\000fileload\000'
# The handoff helper requires this exact running kernel config file.
if [ -r "$config" ]; then
    awk '/^(CONFIG_KEXEC_FILE=|# CONFIG_KEXEC_FILE is not set$)/ { print }' "$config"
fi
printf '\000loaded\000'
if [ -r /sys/kernel/kexec_loaded ]; then cat /sys/kernel/kexec_loaded; fi
printf '\000disabled\000'
if [ -r /proc/sys/kernel/kexec_load_disabled ]; then cat /proc/sys/kernel/kexec_load_disabled; fi
printf '\000tool\000'
if command -v kexec >/dev/null 2>&1; then printf 1; else printf 0; fi
printf '\000guard\000'
# A guard can represent an in-flight or uncertain handoff. Never clear it.
guard=/run/chomage-ram-boot
if [ -e "$guard" ] || [ -L "$guard" ]; then
    [ ! -L "$guard" ] && [ -d "$guard" ] || exit 1
    [ "$(stat -c '%u:%a' "$guard")" = 0:700 ]
    stat -c '%d:%i' "$guard"
else
    printf clear
fi
printf '\000idle\000'
scheduled=/run/systemd/shutdown/scheduled
if [ ! -e "$scheduled" ] && [ ! -L "$scheduled" ] &&
    systemctl is-system-running --quiet &&
    jobs=$(systemctl show -p NJobs) && [ "$jobs" = NJobs=0 ]
then printf 1; else printf 0; fi
printf '\000lockdown\000'
if [ -r /sys/kernel/security/lockdown ]; then cat /sys/kernel/security/lockdown; fi
printf '\000secureboot\000'
/usr/bin/python3 -I -B -S - <<'PYBOOT'
# BOOT_PROBES
if os.path.isdir("/sys/firmware/efi"):
    print(secure_boot())
print("\0grub\0", end="")
print(grub_probe())
PYBOOT
printf '\000end\000'
