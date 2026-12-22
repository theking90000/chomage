package debian

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/applications/networking/plan"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/machines/debian/internal/embedded"
	"github.com/theking90000/chomage/infrastructure/machines/internal/partition"
)

// RAMBootRequest identifies exactly one previously observed Debian boot.
// The caller must authorize the interruption and destructive installation
// on the selected disk before invoking BootRAM.
type RAMBootRequest struct {
	Target         Target
	Version        string
	CacheDir       string
	ExpectedBootID string
	AdminIPv4      netip.Prefix // Single /32 observed by the destination SSH server.
	// MachineConfig is the validated, approved Talos configuration. Supply
	// it after Pin and clear it after BootRAM returns. Never serialize it.
	MachineConfig []byte `json:"-" yaml:"-"`
	// VerifyReservation must consume this invocation's fresh approval and
	// recheck the published revision while the exclusive guest guard is held.
	// BootRAM requires it. Read-only inspection and preflight do not call it.
	VerifyReservation func(context.Context) error
	// GRUB rechecks the reservation after boot, immediately before sending
	// the destructive configuration over a temporary private connection.
	Network       BootNetwork
	VerifyInstall func(context.Context) error
	Step          func(string)
	pins          *bootPins
}

// Keep a private copy of the exact evidence presented for authorization.
// The cache location is assigned later, after the operator has consented.
type bootPins struct {
	target  Target
	facts   Facts
	release artifacts.Release
	args    string
	network BootNetwork
}

var (
	ErrPrerequisite       = errors.New("Debian RAM boot prerequisites not met")
	ErrStaging            = errors.New("Talos RAM staging failed")
	ErrHandoffUnconfirmed = errors.New("Talos handoff may have started, verify out of band before any further action")
)

//go:embed ramboot.py
var handoff string

//go:embed grubboot.py
var grubBoot string

var helper = bootProbes + "\n" + grubBoot + "\n" + handoff

const (
	reserveBytes     = 512 << 20
	maxMachineConfig = 1 << 20
	maxExtension     = 2 << 20
	maxPayload       = 128 << 20
)

// Release resolves the same catalog entry for download and offline staging.
// Changing a pinned request's target or release invalidates it.
func (req RAMBootRequest) Release() (artifacts.Release, error) {
	if _, err := req.Target.validate(true); err != nil {
		return artifacts.Release{}, err
	}
	if !coreapi.UUID(req.ExpectedBootID) || !req.AdminIPv4.Addr().Is4() || req.AdminIPv4.Bits() != 32 ||
		!req.AdminIPv4.Addr().IsGlobalUnicast() || !netip.MustParseAddr(req.Target.Address).Is4() ||
		req.Target.Address == req.AdminIPv4.Addr().String() {
		return artifacts.Release{}, ErrInvalidTarget
	}
	release, err := artifacts.Select(req.Version, req.Target.Arch)
	if err != nil {
		return artifacts.Release{}, err
	}
	if p := req.pins; p != nil && (req.Network != p.network || req.Target != p.target || req.ExpectedBootID != p.facts.BootID ||
		req.AdminIPv4.Addr().String() != p.facts.SSHPeerIPv4 || release != p.release) {
		return artifacts.Release{}, ErrIdentity
	}
	return release, nil
}

// Pin returns a request bound to the initial verified observation. Call it
// before approval and reuse the result after downloading the assets. The
// request cannot be rebound to a different baseline or boot.
func (req RAMBootRequest) Pin(f Facts) (RAMBootRequest, error) {
	if req.pins != nil {
		return RAMBootRequest{}, ErrInvalidTarget
	}
	if err := req.Preflight(f); err != nil {
		return RAMBootRequest{}, err
	}
	args, err := bootArgs(req.Target, f)
	if err != nil {
		return RAMBootRequest{}, err
	}
	release, err := req.Release()
	if err != nil {
		return RAMBootRequest{}, err
	}
	f.Link.Routes = slices.Clone(f.Link.Routes)
	f.Link.Resolvers = slices.Clone(f.Link.Resolvers)
	f.Partitions = slices.Clone(f.Partitions)
	for i := range f.Partitions {
		f.Partitions[i].Mountpoints = slices.Clone(f.Partitions[i].Mountpoints)
	}
	if f.useGRUB() {
		n := req.Network
		if !n.Operator.Is4() || !n.Operator.IsPrivate() || !n.Node.Is4() || !n.Node.IsPrivate() ||
			n.Node == n.Operator || !n.Endpoint.Addr().Is4() || !n.Endpoint.Addr().IsGlobalUnicast() ||
			!networkplan.TunnelUDPPort(int(n.Endpoint.Port())) || n.Endpoint.Port() == 4789 {
			return RAMBootRequest{}, fmt.Errorf("%w, missing private GRUB boot network", ErrPrerequisite)
		}
	}
	req.pins = &bootPins{req.Target, f, release, args, req.Network}
	return req, nil
}

// Preflight checks previously inspected facts against the stock release
// size. It opens no connection or cache and never grants boot authority.
// BootRAM rechecks the machine including the extension size at handoff.
func (req RAMBootRequest) Preflight(f Facts) error {
	release, err := req.Release()
	if err != nil {
		return err
	}
	return req.check(f, reserveBytes+3*(release.Kernel.Size+release.Initramfs.Size))
}

// BootRAM boots the verified Talos kernel by the method pinned before
// approval. The configured boot can erase the disk. Verify the installed identity
// independently. Never repeat a handoff automatically, including after
// ErrHandoffUnconfirmed or a disconnected SSH session.
func BootRAM(ctx context.Context, req RAMBootRequest, privateKey []byte) error {
	transfer, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	release, err := req.Release()
	if err != nil {
		return err
	}
	if req.pins == nil || req.VerifyReservation == nil || req.UsesGRUB() && req.VerifyInstall == nil ||
		len(req.MachineConfig) > maxMachineConfig || len(bytes.TrimSpace(req.MachineConfig)) == 0 {
		return ErrInvalidTarget
	}
	kernel, err := artifacts.Open(transfer, req.CacheDir, release.Kernel)
	if err != nil {
		return err
	}
	defer kernel.Close()
	initrd, err := artifacts.Open(transfer, req.CacheDir, release.Initramfs)
	if err != nil {
		return err
	}
	defer initrd.Close()
	if req.UsesGRUB() {
		temporary, api, closePeer, err := req.temporaryNetwork()
		if err != nil {
			return err
		}
		defer closePeer()
		defer clear(temporary)
		err = req.stage(transfer, privateKey, release, kernel, initrd, temporary)
		if err != nil && !errors.Is(err, ErrHandoffUnconfirmed) {
			return err
		}
		wait, stop := context.WithTimeout(ctx, 5*time.Minute)
		defer stop()
		return req.configureGRUB(wait, api)
	}
	return req.stage(transfer, privateKey, release, kernel, initrd, req.MachineConfig)
}

func (req RAMBootRequest) stage(ctx context.Context, privateKey []byte, release artifacts.Release, kernel, initrd io.Reader, config []byte) error {
	tail, err := embedded.Build(ctx, config, release.Initramfs.Size)
	defer clear(tail)
	if err != nil {
		return fmt.Errorf("%w, embedded configuration: %w", ErrStaging, err)
	}
	return startRAM(ctx, req, privateKey, direct, release, kernel, initrd, tail)
}

// Talos v1.14.8 stops at a complete embedded configuration. If it finds
// no layer, the next source is talos.config.early. Supply only a constant
// deny-by-default rule there so a missing layer cannot open a public
// maintenance listener. Never put credentials or host pins on the cmdline.
func fallbackFirewall() string {
	const rule = "apiVersion: v1alpha1\nkind: NetworkDefaultActionConfig\ningress: block\n"
	// One RFC 8878 single-segment frame containing a final raw block.
	n := len(rule)
	frame := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x20, byte(n), byte(n<<3 | 1), byte(n >> 5), 0}
	return base64.StdEncoding.EncodeToString(append(frame, rule...))
}

func kernelArgs(arch string) (string, error) {
	serial := "ttyS0"
	if arch == "arm64" {
		serial = "ttyAMA0"
	} else if arch != "amd64" {
		return "", ErrUnsupported
	}
	return "talos.platform=metal console=" + serial + " console=tty0 talos.halt_if_installed=1 " +
		"init_on_alloc=1 slab_nomerge pti=on consoleblank=0 nvme_core.io_timeout=4294967295 " +
		"printk.devkmsg=on selinux=1 module.sig_enforce=1 proc_mem.force_override=never talos.config.early=" + fallbackFirewall(), nil
}

func (f Facts) useGRUB() bool { return len(f.grub) == 64 }

// UsesGRUB reports the method bound to this exact inventory before approval.
func (req RAMBootRequest) UsesGRUB() bool { return req.pins != nil && req.pins.facts.useGRUB() }

func bootArgs(t Target, f Facts) (string, error) {
	args, err := kernelArgs(t.Arch)
	if f.useGRUB() {
		// An early config would replace the temporary private network.
		// GRUB checks the entire combined archive before starting the kernel.
		args, _, _ = strings.Cut(args, " talos.config.early=")
	}
	return args, err
}

// Accept the Debian root and optional firmware partitions only.
func (f Facts) checkLayout() error {
	if f.ExtraStorage {
		return fmt.Errorf("%w, additional storage detected outside the Debian system disk, inspect lsblk -o NAME,TYPE,SIZE,RO,PTTYPE,FSTYPE,MOUNTPOINTS and check for loaded optical media", ErrPrerequisite)
	}
	var root, esp, bios bool
	for _, p := range f.Partitions {
		if p.ReadOnly || strings.EqualFold(p.Label, "STATE") {
			return fmt.Errorf("%w, read-only partition or existing Talos state", ErrPrerequisite)
		}
		role := partition.GPT(p.Type, f.Arch)
		if f.PartitionTable != "gpt" {
			switch p.Type {
			case "0x83":
				role = partition.Linux
			case "0xef":
				role = partition.EFI
			}
		}
		switch role {
		case partition.Linux:
			if root || p.Path != f.RootPartition || !slices.Equal(p.Mountpoints, []string{"/"}) {
				return fmt.Errorf("%w, expected one Linux partition mounted only at /", ErrPrerequisite)
			}
			root = true
		case partition.EFI:
			if esp || p.Filesystem != "vfat" || !slices.Equal(p.Mountpoints, []string{"/boot/efi"}) {
				return fmt.Errorf("%w, expected one FAT EFI partition mounted only at /boot/efi", ErrPrerequisite)
			}
			esp = true
		case partition.BIOS:
			if bios || p.Filesystem != "" || len(p.Mountpoints) != 0 {
				return fmt.Errorf("%w, expected one unmounted BIOS boot partition without a filesystem", ErrPrerequisite)
			}
			bios = true
		default:
			return fmt.Errorf("%w, unsupported type on partition %d for %s, inspect lsblk -o NAME,TYPE,SIZE,RO,FSTYPE,PARTTYPE,MOUNTPOINTS", ErrPrerequisite, p.Number, f.Arch)
		}
	}
	if !root || f.Firmware == "uefi" && !esp {
		return fmt.Errorf("%w, missing Linux root or required EFI partition", ErrPrerequisite)
	}
	return nil
}

func (req RAMBootRequest) check(f Facts, required int64) error {
	t := req.Target
	switch {
	case f.Arch != t.Arch || f.Firmware != t.Firmware || f.Identity != t.Identity ||
		f.Link.Address != t.Address || f.Link.MAC != t.Identity.MAC || f.Link.Name != t.Link ||
		f.SSHHostKey != t.HostKey || f.SSHUser != t.user() || f.SSHPort != t.port():
		return fmt.Errorf("%w, target or hardware pins", ErrIdentity)
	case f.OSID != "debian" || f.Version != "13" || f.Hypervisor != "kvm":
		return fmt.Errorf("%w, operating system or hypervisor", ErrUnsupported)
	case req.ExpectedBootID != f.BootID || req.AdminIPv4.Addr().String() != f.SSHPeerIPv4:
		return fmt.Errorf("%w, Debian boot or SSH source", ErrIdentity)
	case !f.Link.bootRoute() || f.MemoryBytes <= 0 || f.AvailableBytes > f.MemoryBytes ||
		f.SwapFreeBytes < 0 || f.SwapFreeBytes > f.SwapTotalBytes:
		return fmt.Errorf("%w, inconsistent link or memory observation", ErrIncomplete)
	}
	if err := f.checkLayout(); err != nil {
		return err
	}
	switch {
	case f.HandoffGuard != "clear" || !f.BootIdle:
		return fmt.Errorf("%w, unresolved handoff guard or system transition", ErrPrerequisite)
	case f.grub == "pending":
		return fmt.Errorf("%w, pending GRUB boot or previous /boot/grub/chomage staging, inspect the guest before another handoff", ErrPrerequisite)
	case f.SecureBoot == "enabled":
		return fmt.Errorf("%w, Secure Boot is enabled, this installer requires it off in the guest firmware", ErrPrerequisite)
	case f.Firmware == "bios" && f.SecureBoot != "not-applicable" ||
		f.Firmware == "uefi" && f.SecureBoot != "disabled" && f.SecureBoot != "absent":
		return fmt.Errorf("%w, cannot verify Secure Boot state, check the guest's EFI variables", ErrPrerequisite)
	case f.Lockdown != "none":
		return fmt.Errorf("%w, kernel lockdown is active or unknown, check /sys/kernel/security/lockdown", ErrPrerequisite)
	case f.KexecLoaded:
		return fmt.Errorf("%w, a kexec kernel is already loaded", ErrPrerequisite)
	case !f.useGRUB() && (!f.KexecConfigured || !f.KexecFileConfigured || f.KexecDisabled):
		return fmt.Errorf("%w, no usable GRUB one-shot or kexec file loading", ErrPrerequisite)
	case f.SwapTotalBytes != 0 || f.AvailableBytes < required:
		return fmt.Errorf("%w, swap or available memory", ErrPrerequisite)
	}
	if req.pins != nil {
		// MemAvailable is expected to change while staging the images.
		f.AvailableBytes = req.pins.facts.AvailableBytes
		if !reflect.DeepEqual(f, req.pins.facts) {
			return fmt.Errorf("%w, approved Debian inventory changed", ErrIdentity)
		}
	}
	return nil
}

// Dependencies are private to allow synthetic SSH tests without a live host,
// external network requests or an alternate public path for boot artifacts.
func startRAM(ctx context.Context, req RAMBootRequest, privateKey []byte, dial dialFunc, release artifacts.Release, kernel, initrd io.Reader, tail []byte) error {
	if req.pins == nil {
		return ErrInvalidTarget
	}
	args, err := bootArgs(req.Target, req.pins.facts)
	if err != nil {
		return err
	}
	if req.VerifyReservation == nil || req.Target != req.pins.target || release != req.pins.release ||
		release.Arch != req.Target.Arch || release.Version != req.Version || args != req.pins.args ||
		req.ExpectedBootID != req.pins.facts.BootID || req.AdminIPv4.Bits() != 32 || req.AdminIPv4.Addr().String() != req.pins.facts.SSHPeerIPv4 {
		return ErrInvalidTarget
	}
	k, i := release.Kernel, release.Initramfs
	if k.Size < 1 || i.Size < 1 || k.Size >= maxPayload || i.Size >= maxPayload || len(tail) == 0 || len(tail) > maxExtension {
		return ErrStaging
	}
	total := k.Size + i.Size + int64(len(tail))
	if total >= maxPayload {
		return ErrStaging
	}
	tailHash := fmt.Sprintf("%x", sha256.Sum256(tail))
	sent := false
	err = withSSH(ctx, req.Target, privateKey, true, dial, func(r remote) error {
		first, err := r.observe()
		if err != nil {
			return err
		}
		if err := req.check(first, reserveBytes+3*total); err != nil {
			return err
		}
		session, err := r.client.NewSession()
		if err != nil {
			return ErrStaging
		}
		defer session.Close()
		in, err := session.StdinPipe()
		if err != nil {
			return ErrStaging
		}
		defer in.Close()
		out, err := session.StdoutPipe()
		if err != nil {
			return ErrStaging
		}
		reply := bufio.NewReaderSize(out, 512)
		// Abort on any diagnostic from the helper. No remote output is logged.
		session.Stderr = &bounded{conn: r.conn, limit: 0}
		if session.Start(r.target.command(helperProgram())) != nil {
			return ErrStaging
		}
		link := req.pins.facts.Link
		var grub string
		if req.UsesGRUB() {
			grub = " " + req.pins.facts.grub
		}
		manifest := fmt.Sprintf("%s %s %s %d %s %s %s %s %d %s %s%s\n%d %s\n%d %s\n%d %s\n%s\n",
			req.ExpectedBootID, req.AdminIPv4.Addr(), req.Target.Address, req.Target.port(), req.Target.Arch, req.Version,
			link.Name, link.MAC, link.PrefixLength, link.Gateway, req.pins.facts.SecureBoot, grub, k.Size, k.SHA256, i.Size, i.SHA256, len(tail), tailHash, args)
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(manifest)))
		if _, err := io.WriteString(in, manifest); err != nil {
			return ErrStaging
		}
		line, err := readReply(reply)
		if err != nil {
			return err
		}
		guard, ready := strings.CutPrefix(line, "ready ")
		if !ready || !validGuard(guard) {
			return ErrStaging
		}
		if _, err := io.CopyN(in, kernel, k.Size); err != nil {
			return ErrStaging
		}
		if _, err := io.CopyN(in, initrd, i.Size); err != nil {
			return ErrStaging
		}
		if n, err := in.Write(tail); err != nil || n != len(tail) {
			return ErrStaging
		}
		if err := expect(reply, "verified "+k.SHA256+" "+i.SHA256+" "+tailHash+" "+digest); err != nil {
			return err
		}
		// The helper is blocked on an explicit final instruction. Check the
		// fresh reservation under its guard, then all inventory on a second
		// channel of the same pinned SSH session.
		if err := req.VerifyReservation(ctx); err != nil {
			return err
		}
		last, err := r.observe()
		if err != nil {
			return err
		}
		if last.HandoffGuard != guard {
			return fmt.Errorf("%w, handoff guard changed", ErrPrerequisite)
		}
		last.HandoffGuard = "clear" // Only our own verified guard may differ.
		if err := req.check(last, reserveBytes+2*total); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		sent = true
		if _, err := io.WriteString(in, "handoff "+digest+"\n"); err != nil || in.Close() != nil {
			return ErrHandoffUnconfirmed
		}
		if err := expect(reply, "queued"); err != nil {
			return err
		}
		if _, err := reply.ReadByte(); err != io.EOF || session.Wait() != nil {
			return ErrHandoffUnconfirmed
		}
		return nil
	})
	if err != nil && sent && !errors.Is(err, ErrHandoffUnconfirmed) {
		return errors.Join(ErrHandoffUnconfirmed, err)
	}
	return err
}

func expect(reply *bufio.Reader, want string) error {
	line, err := readReply(reply)
	if err != nil {
		return err
	}
	if line != want {
		return ErrStaging
	}
	return nil
}

func readReply(reply *bufio.Reader) (string, error) {
	line, err := reply.ReadSlice('\n')
	if err != nil {
		return "", ErrStaging
	}
	switch string(line) {
	case "identity\n":
		return "", ErrIdentity
	case "prerequisite\n":
		return "", ErrPrerequisite
	case "integrity\n":
		return "", artifacts.ErrIntegrity
	default:
		return string(line[:len(line)-1]), nil
	}
}

func helperProgram() string {
	return `/usr/bin/python3 -I -B -S -c '` + strings.ReplaceAll(helper, "'", `'\''`) + "'"
}
