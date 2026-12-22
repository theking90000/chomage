package debian

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
)

// Facts is an observation of one boot. Paths, network addresses and device
// identifiers are inventory data and should stay out of public diagnostics.
type Facts struct {
	OSID        string `json:"osID"`
	Version     string `json:"version"`
	Arch        string `json:"arch"`
	Firmware    string `json:"firmware"`
	Hypervisor  string `json:"hypervisor"`
	UUIDSource  string `json:"uuidSource"`
	BootID      string `json:"bootID"`
	SSHPeerIPv4 string `json:"sshPeerIPv4,omitempty"`
	// These pins come from the verified SSH transport, never from stdout.
	SSHHostKey          string           `json:"-"`
	SSHUser             string           `json:"-"`
	SSHPort             uint16           `json:"-"`
	ExtraStorage        bool             `json:"extraStorage,omitempty"`
	emptyROM            string           // Verified empty drives, pinned across handoff inspections.
	Identity            coreapi.Identity `json:"identity"`
	RootPartition       string           `json:"rootPartition"`
	PartitionTable      string           `json:"partitionTable"`
	TableUUID           string           `json:"tableUUID"`
	LogicalSectorBytes  int64            `json:"logicalSectorBytes"`
	Partitions          []Partition      `json:"partitions"`
	Link                Link             `json:"link"`
	MemoryBytes         int64            `json:"memoryBytes"`
	AvailableBytes      int64            `json:"availableBytes"`
	SwapTotalBytes      int64            `json:"swapTotalBytes"`
	SwapFreeBytes       int64            `json:"swapFreeBytes"`
	grub                string           // Digest of a usable GRUB configuration, "none" or "pending".
	KexecConfigured     bool             `json:"kexecConfigured"`
	KexecFileConfigured bool             `json:"kexecFileConfigured"`
	KexecLoaded         bool             `json:"kexecLoaded"`
	KexecDisabled       bool             `json:"kexecDisabled"`
	KexecTool           bool             `json:"kexecTool"`
	HandoffGuard        string           `json:"handoffGuard"` // "clear" or the root-owned guard's device and inode.
	BootIdle            bool             `json:"bootIdle"`     // Running, no scheduled shutdown or queued jobs.
	Lockdown            string           `json:"lockdown"`
	SecureBoot          string           `json:"secureBoot"`
}

var fields = []string{
	"os", "arch", "firmware", "virtualization", "kvm", "uuid", "boot",
	"ssh", "root", "disks", "emptyrom", "partitions", "links", "methods4", "resolvers", "routes4", "routes6", "memory",
	"kernel", "fileload", "loaded", "disabled", "tool", "guard", "idle", "lockdown", "secureboot", "grub",
}

type sections map[string]string

func decode(data []byte) (sections, error) {
	want := len(fields)*2 + 3
	parts := bytes.SplitN(data, []byte{0}, want+1)
	if len(data) > maxOutput || len(parts) != want || string(parts[0]) != "chomage-debian-v1" ||
		string(parts[want-2]) != "end" || len(parts[want-1]) != 0 {
		return nil, ErrIncomplete
	}
	values := make(sections, len(fields))
	for i, field := range fields {
		if string(parts[2*i+1]) != field {
			return nil, ErrIncomplete
		}
		values[field] = string(bytes.TrimSpace(parts[2*i+2]))
	}
	return values, nil
}

func parse(t Target, data []byte) (Facts, error) {
	v, err := decode(data)
	if err != nil {
		return Facts{}, err
	}
	var f Facts
	if err = f.platform(t, v); err != nil {
		return Facts{}, err
	}
	if err = f.sshPeer(t, v["ssh"]); err != nil {
		return Facts{}, err
	}
	if err = f.disk(t, v); err != nil {
		return Facts{}, err
	}
	if err = f.network(t, v); err != nil {
		return Facts{}, err
	}
	if !f.memory(v["memory"]) || !f.kernel(v) {
		return Facts{}, fmt.Errorf("%w, memory or kernel state", ErrIncomplete)
	}
	return f, nil
}

func (f *Facts) sshPeer(t Target, raw string) error {
	p := strings.Split(raw, " ")
	if len(p) != 4 || !coreapi.Address(p[0]) || !coreapi.Address(p[2]) {
		return fmt.Errorf("%w, SSH connection", ErrIncomplete)
	}
	for _, s := range []string{p[1], p[3]} {
		port, err := strconv.ParseUint(s, 10, 16)
		if err != nil || port == 0 || strconv.FormatUint(port, 10) != s {
			return fmt.Errorf("%w, SSH port", ErrIncomplete)
		}
	}
	if p[2] != t.Address || p[3] != strconv.Itoa(int(t.port())) {
		return fmt.Errorf("%w, SSH destination", ErrIdentity)
	}
	src, dst := netip.MustParseAddr(p[0]), netip.MustParseAddr(p[2])
	if src == dst || src.Is4() != dst.Is4() {
		return fmt.Errorf("%w, SSH source", ErrIncomplete)
	}
	if src.Is4() {
		f.SSHPeerIPv4 = src.String()
	}
	f.SSHHostKey, f.SSHUser, f.SSHPort = t.HostKey, t.user(), t.port()
	return nil
}

func (f *Facts) platform(t Target, v sections) error {
	os := map[string]string{}
	for line := range strings.SplitSeq(v["os"], "\n") {
		k, value, ok := strings.Cut(line, "=")
		if !ok || (k != "ID" && k != "VERSION_ID") || os[k] != "" || value == "" {
			return ErrIncomplete
		}
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		os[k] = value
	}
	f.OSID, f.Version = os["ID"], os["VERSION_ID"]
	f.Firmware, f.Hypervisor, f.BootID = v["firmware"], v["virtualization"], v["boot"]
	if f.OSID == "" || f.Version == "" || f.Firmware == "" || f.Hypervisor == "" || v["arch"] == "" || !coreapi.UUID(f.BootID) {
		return fmt.Errorf("%w, operating system or boot", ErrIncomplete)
	}
	switch v["arch"] {
	case "x86_64":
		f.Arch = "amd64"
	case "aarch64":
		f.Arch = "arm64"
	default:
		return fmt.Errorf("%w, CPU architecture", ErrUnsupported)
	}
	if t.Arch != "" && t.Arch != f.Arch || t.Firmware != "" && t.Firmware != f.Firmware {
		return fmt.Errorf("%w, architecture or firmware", ErrIdentity)
	}
	if f.Hypervisor == "qemu" && slices.Contains(strings.Fields(v["kvm"]), "kvm") {
		f.Hypervisor = "kvm"
	}
	switch {
	case f.OSID != "debian" || f.Version != "13":
		return fmt.Errorf("%w, require Debian 13", ErrUnsupported)
	case f.Hypervisor != "kvm":
		return fmt.Errorf("%w, require a KVM guest", ErrUnsupported)
	case !coreapi.SupportedFirmware(f.Arch, f.Firmware):
		return fmt.Errorf("%w, require 64-bit UEFI on amd64 or arm64, or BIOS on amd64", ErrUnsupported)
	}
	return f.hardwareUUID(v["uuid"], t.Identity.UUID)
}

func (f *Facts) hardwareUUID(raw, expected string) error {
	for line := range strings.SplitSeq(raw, "\n") {
		path, text, ok := strings.Cut(line, " ")
		if !ok || len(text) > 128 {
			return fmt.Errorf("%w, hardware UUID", ErrIncomplete)
		}
		source := "device-tree"
		switch path {
		case "/sys/class/dmi/id/product_uuid":
			source = "dmi"
		case "/sys/firmware/devicetree/base/product-uuid", "/sys/firmware/devicetree/base/system-uuid",
			"/sys/firmware/devicetree/base/vm,uuid", "/sys/firmware/devicetree/base/uuid":
		default:
			return ErrIncomplete
		}
		b, err := hex.DecodeString(text)
		if err != nil {
			return ErrIncomplete
		}
		id := strings.ToLower(strings.TrimRight(string(b), "\x00\r\n"))
		if len(b) == 16 && source == "device-tree" {
			id = fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
		}
		if !coreapi.UUID(id) {
			return fmt.Errorf("%w, hardware UUID", ErrIncomplete)
		}
		if expected != "" && id != expected || f.Identity.UUID != "" && id != f.Identity.UUID {
			return fmt.Errorf("%w, hardware UUID", ErrIdentity)
		}
		if f.Identity.UUID == "" {
			f.Identity.UUID, f.UUIDSource = id, source
		}
	}
	return nil
}

func (f *Facts) memory(raw string) bool {
	dst := map[string]*int64{
		"MemTotal:": &f.MemoryBytes, "MemAvailable:": &f.AvailableBytes,
		"SwapTotal:": &f.SwapTotalBytes, "SwapFree:": &f.SwapFreeBytes,
	}
	for line := range strings.SplitSeq(raw, "\n") {
		p := strings.Fields(line)
		if len(p) != 3 || dst[p[0]] == nil || p[2] != "kB" {
			return false
		}
		n, err := strconv.ParseUint(p[1], 10, 53)
		if err != nil {
			return false
		}
		*dst[p[0]] = int64(n) * 1024
		delete(dst, p[0])
	}
	return len(dst) == 0 && f.MemoryBytes > 0 && f.AvailableBytes <= f.MemoryBytes && f.SwapFreeBytes <= f.SwapTotalBytes
}

func (f *Facts) kernel(v sections) bool {
	f.grub = v["grub"]
	if f.grub != "none" && f.grub != "pending" {
		if digest, err := hex.DecodeString(f.grub); err != nil || len(digest) != 32 || hex.EncodeToString(digest) != f.grub {
			return false
		}
	}
	if v["kernel"] != "CONFIG_KEXEC=y" && v["kernel"] != "# CONFIG_KEXEC is not set" {
		return false
	}
	f.KexecConfigured = v["kernel"] == "CONFIG_KEXEC=y"
	switch v["fileload"] {
	case "CONFIG_KEXEC_FILE=y":
		f.KexecFileConfigured = true
	case "", "# CONFIG_KEXEC_FILE is not set":
	default:
		return false
	}
	f.HandoffGuard = v["guard"]
	if f.HandoffGuard != "clear" && !validGuard(f.HandoffGuard) {
		return false
	}
	for key, dst := range map[string]*bool{"loaded": &f.KexecLoaded, "disabled": &f.KexecDisabled, "tool": &f.KexecTool, "idle": &f.BootIdle} {
		if !f.KexecConfigured && v[key] == "" && (key == "loaded" || key == "disabled") {
			continue
		}
		if v[key] != "1" && v[key] != "0" {
			return false
		}
		*dst = v[key] == "1"
	}
	f.Lockdown = "unknown"
	for _, token := range strings.Fields(v["lockdown"]) {
		switch token {
		case "[none]", "[integrity]", "[confidentiality]":
			if f.Lockdown != "unknown" {
				return false
			}
			f.Lockdown = token[1 : len(token)-1]
		case "none", "integrity", "confidentiality":
		default:
			return false
		}
	}
	if v["lockdown"] != "" && f.Lockdown == "unknown" {
		return false
	}
	switch v["secureboot"] {
	case "":
		f.SecureBoot = "unknown"
		if f.Firmware == "bios" {
			f.SecureBoot = "not-applicable"
		}
	case "disabled", "enabled", "absent", "unknown":
		f.SecureBoot = v["secureboot"]
	default:
		return false
	}
	return v["secureboot"] == "" || f.Firmware == "uefi"
}

func validGuard(id string) bool {
	device, inode, ok := strings.Cut(id, ":")
	if !ok {
		return false
	}
	for _, field := range []string{device, inode} {
		n, err := strconv.ParseUint(field, 10, 64)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != field {
			return false
		}
	}
	return true
}
