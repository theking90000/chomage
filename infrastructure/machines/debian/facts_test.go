package debian

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/theking90000/chomage/configuration/intent"
)

const uuid = "e637fcec-94c6-40da-8eac-a2d819180051"
const table = "bee842bc-5686-4b9e-b8dd-438a919271b3"
const linuxType = "0fc63daf-8483-4772-8e79-3d69d8477de4"
const efiType = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
const biosType = "21686148-6449-6e6f-744e-656564454649"

func target() Target {
	return Target{
		Address: "192.0.2.10", Arch: "amd64", Firmware: "bios", Link: "eth0",
		Identity: intent.Identity{UUID: uuid, MAC: "02:00:00:00:00:10", Disk: "/dev/vda", Bytes: 10 << 30},
	}
}

func envelope(v sections) []byte {
	var buf bytes.Buffer
	buf.WriteString("chomage-debian-v1\x00")
	for _, k := range fields {
		buf.WriteString(k + "\x00" + v[k] + "\x00")
	}
	buf.WriteString("end\x00")
	return buf.Bytes()
}

func sample(arm bool) sections {
	v := sections{
		"os": "VERSION_ID=\"13\"\nID=debian\n", "arch": "x86_64", "firmware": "bios",
		"virtualization": "kvm", "kvm": "kvm",
		"uuid":    "/sys/class/dmi/id/product_uuid " + hex.EncodeToString([]byte(strings.ToUpper(uuid)+"\n")),
		"boot":    "d5c695bc-21d7-4321-98ca-494630a44f59",
		"ssh":     "198.51.100.40 30100 192.0.2.10 22",
		"links":   `[{"ifname":"lo","addr_info":[]},{"ifname":"eth0","operstate":"UP","mtu":1500,"flags":["UP","LOWER_UP"],"address":"02:00:00:00:00:10","addr_info":[{"family":"inet","local":"192.0.2.10","prefixlen":24,"scope":"global"},{"family":"inet6","local":"2001:db8::10","prefixlen":64,"scope":"global"}]}]`,
		"routes4": `[{"dst":"default","gateway":"192.0.2.1","dev":"eth0","metric":100,"flags":["onlink"]},{"dst":"192.0.2.0/24","dev":"eth0","prefsrc":"192.0.2.10"},{"dst":"198.51.100.5","dev":"eth0","gateway":"192.0.2.1"},{"dst":"10.1.0.0/24","dev":"other"}]`,
		"routes6": `[{"dst":"default","gateway":"fe80::1","dev":"eth0","metric":1024,"flags":["onlink"],"expires":500,"nhid":19}]`,
		"memory":  "MemTotal: 1048576 kB\nMemAvailable: 524288 kB\nSwapTotal: 2048 kB\nSwapFree: 1024 kB\n",
		"grub":    "none", "kernel": "CONFIG_KEXEC=y", "fileload": "CONFIG_KEXEC_FILE=y", "loaded": "0", "disabled": "0", "tool": "0", "guard": "clear", "idle": "1",
		"lockdown": "[none] integrity confidentiality", "secureboot": "",
	}
	var partitions []string
	add := func(n int, start, size int64, kind, fs, mount string) {
		name := fmt.Sprintf("vda%d", n)
		pid := fmt.Sprintf("37bd2660-055b-4497-ac62-cf1083e1%04d", n)
		entries := "null"
		if mount != "" {
			entries = fmt.Sprintf("%q", mount)
		}
		if mount == "/" {
			v["root"] = fmt.Sprintf("254:%d", n)
		}
		v["partitions"] += fmt.Sprintf("%s %d %d %d\n", name, n, start, size)
		partitions = append(partitions, fmt.Sprintf(`{"kname":%q,"path":"/dev/%s","type":"part","pkname":"vda","maj:min":"254:%d","pttype":"gpt","ptuuid":%q,"parttype":%q,"partuuid":%q,"partflags":null,"size":%d,"log-sec":512,"fstype":%q,"uuid":"33c5f371","mountpoints":[%s],"ro":false}`, name, name, n, table, kind, pid, size*512, fs, entries))
	}
	if arm {
		v["arch"], v["firmware"], v["kvm"] = "aarch64", "uefi", ""
		add(1, 2048, 2048, biosType, "", "")
		add(2, 4096, 131072, efiType, "vfat", "/boot/efi")
		add(3, 135168, 8388608, linuxType, "ext4", "/")
	} else {
		add(1, 2048, 8388608, linuxType, "ext4", "/")
		add(15, 8390656, 1048576, efiType, "vfat", "/boot/efi")
	}
	v["disks"] = fmt.Sprintf(`{"blockdevices":[{"type":"rom","ro":true,"maj:min":"11:0"},{"type":"disk","ro":true,"maj:min":"8:0"},{"kname":"vda","path":"/dev/vda","type":"disk","maj:min":"254:0","pttype":"gpt","ptuuid":%q,"log-sec":512,"size":10737418240,"ro":false,"children":[%s]}]}`, table, strings.Join(partitions, ","))
	return v
}

func TestProfiles(t *testing.T) {
	for _, arm := range []bool{false, true} {
		pin := target()
		root, count := "/dev/vda1", 2
		if arm {
			pin.Arch, pin.Firmware = "arm64", "uefi"
			root, count = "/dev/vda3", 3
		}
		f, err := parse(pin, envelope(sample(arm)))
		if err != nil {
			t.Fatal(err)
		}
		if f.OSID != "debian" || f.Version != "13" || f.Arch != pin.Arch || f.Firmware != pin.Firmware || f.Hypervisor != "kvm" || f.Identity != pin.Identity || f.UUIDSource != "dmi" || f.SSHPeerIPv4 != "198.51.100.40" || f.ExtraStorage {
			t.Fatal("wrong platform identity")
		}
		if f.RootPartition != root || f.PartitionTable != "gpt" || f.TableUUID != table || f.LogicalSectorBytes != 512 || len(f.Partitions) != count || f.Partitions[0].StartBytes != 1<<20 {
			t.Fatal("did not preserve the full root disk layout")
		}
		if f.MemoryBytes != 1<<30 || f.AvailableBytes != 512<<20 || f.SwapTotalBytes != 2<<20 || f.SwapFreeBytes != 1<<20 || !f.KexecConfigured || !f.KexecFileConfigured || f.KexecLoaded || f.KexecDisabled || f.KexecTool || f.Lockdown != "none" {
			t.Fatal("incorrect kernel or memory state")
		}
		if f.Link.Address != pin.Address || f.Link.Name != "eth0" || f.Link.MTU != 1500 || f.Link.otherLinks || f.Link.PrefixLength != 24 || f.Link.Gateway != "192.0.2.1" || f.Link.MAC != pin.Identity.MAC || len(f.Link.Routes) != 4 {
			t.Fatal("wrong active network")
		}
		if arm && f.SecureBoot != "unknown" || !arm && f.SecureBoot != "not-applicable" {
			t.Fatal("inferred Secure Boot from absent evidence")
		}
	}
}

func TestStaticIPv4Inspection(t *testing.T) {
	host, _ := syntheticKey(t)
	req := bootRequest()
	req.Target.HostKey = hostLine(host)
	v := bootSample(false)
	v["methods4"] = "lo loopback\neth1 dhcp\neth0 static"
	v["resolvers"] = "127.0.0.53\n192.0.2.53\n192.0.2.53\n198.51.100.53"
	v["routes4"] = `[{"dst":"default","gateway":"203.0.113.1","dev":"eth0","flags":["onlink"]}]`
	f, err := parse(req.Target, envelope(v))
	if err != nil || !f.Link.StaticIPv4 || f.Link.PrefixLength != 24 || f.Link.Gateway != "203.0.113.1" ||
		!reflect.DeepEqual(f.Link.Resolvers, []netip.Addr{netip.MustParseAddr("192.0.2.53"), netip.MustParseAddr("198.51.100.53")}) {
		t.Fatal("missing verified static uplink", err)
	}
	pinned, err := req.Pin(f)
	if err != nil {
		t.Fatal(err)
	}
	f.Link.Resolvers[0] = netip.MustParseAddr("192.0.2.54")
	if !errors.Is(pinned.Preflight(f), ErrIdentity) {
		t.Fatal("resolver changes escaped the approved inventory")
	}
	v["methods4"] = "eth0 dhcp\neth1 static"
	f, err = parse(req.Target, envelope(v))
	if err != nil || f.Link.StaticIPv4 || len(f.Link.Resolvers) != 0 || !errors.Is(pinned.Preflight(f), ErrIdentity) {
		t.Fatal("changed DHCP behavior or allowed a mode change", err)
	}
	v["methods4"] = "eth0 static\neth0 dhcp"
	assertFailure(t, req.Target, envelope(v), ErrUnsupported)
	v["methods4"] = "eth0 static"
	v["resolvers"] = "127.0.0.53"
	assertFailure(t, req.Target, envelope(v), ErrUnsupported)
	v["resolvers"] = "192.0.2.53"
	v["links"] = strings.Replace(v["links"], `"prefixlen":24`, `"prefixlen":24,"dynamic":true`, 1)
	assertFailure(t, req.Target, envelope(v), ErrUnsupported)
}

func TestDeviceTreeAndIPv6(t *testing.T) {
	v := sample(true)
	v["uuid"] = "/sys/firmware/devicetree/base/vm,uuid " + strings.ReplaceAll(uuid, "-", "")
	v["virtualization"], v["kvm"] = "qemu", "kvm"
	v["secureboot"], v["lockdown"] = "1", "none [integrity] confidentiality"
	v["loaded"], v["disabled"], v["tool"] = "1", "1", "1"
	pin := Target{Address: "2001:db8::10"}
	v["ssh"] = "2001:db8::1 30100 2001:db8::10 22"
	f, err := parse(pin, envelope(v))
	if err != nil {
		t.Fatal(err)
	}
	if f.Identity.UUID != uuid || f.UUIDSource != "device-tree" || f.SecureBoot != "enabled" || f.Lockdown != "integrity" || !f.KexecDisabled || !f.KexecLoaded || !f.KexecTool || f.Link.PrefixLength != 64 || f.Link.Gateway != "fe80::1" {
		t.Fatal("wrong device-tree, IPv6 or firmware facts")
	}
	v["routes6"] = `[{"dst":"default","gateway":"fe80::1","dev":"eth0","metric":2,"expires":8,"nhid":72}]`
	g, err := parse(pin, envelope(v))
	if err != nil || !reflect.DeepEqual(f, g) {
		t.Fatal("volatile route metadata changed the observation")
	}
}

func TestPlainMBR(t *testing.T) {
	v := sample(false)
	var d struct {
		Devices []block `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(v["disks"]), &d); err != nil {
		t.Fatal(err)
	}
	parent := &d.Devices[2]
	parent.Table, parent.TableID = "dos", "1456cdef"
	parent.Children = parent.Children[:1]
	child := &parent.Children[0]
	child.Table, child.TableID, child.PartType, child.PartID = "dos", parent.TableID, "0x83", "1456cdef-01"
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	v["disks"] = string(b)
	v["partitions"], _, _ = strings.Cut(v["partitions"], "\n")
	f, err := parse(target(), envelope(v))
	if err != nil || f.PartitionTable != "mbr" || len(f.Partitions) != 1 || f.Partitions[0].Bytes != 4<<30 {
		t.Fatal("MBR root", err)
	}
}

func assertFailure(t *testing.T, pin Target, data []byte, want error) {
	t.Helper()
	f, err := parse(pin, data)
	if !errors.Is(err, want) || !reflect.DeepEqual(f, Facts{}) || strings.Contains(err.Error(), "DO-NOT-PRINT") {
		t.Fatalf("wanted sanitized %v, got %v", want, err)
	}
}

func TestEveryHardwarePin(t *testing.T) {
	for name, modify := range map[string]func(*Target){
		"uuid":         func(t *Target) { t.Identity.UUID = table },
		"mac":          func(t *Target) { t.Identity.MAC = "02:00:00:00:00:ff" },
		"link":         func(t *Target) { t.Link = "enp1s0" },
		"disk":         func(t *Target) { t.Identity.Disk = "/dev/vdb" },
		"capacity":     func(t *Target) { t.Identity.Bytes = 20 << 30 },
		"address":      func(t *Target) { t.Address = "192.0.2.12" },
		"firmware":     func(t *Target) { t.Firmware = "uefi" },
		"architecture": func(t *Target) { t.Arch = "arm64" },
	} {
		t.Run(name, func(t *testing.T) {
			pin := Target{Address: target().Address}
			modify(&pin)
			assertFailure(t, pin, envelope(sample(false)), ErrIdentity)
		})
	}
}

func TestRejectUnsafeSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name, key, before, after string
		want                     error
	}{
		{"missing-ssh", "ssh", "198.51.100.40", "", ErrIncomplete},
		{"bad-client-port", "ssh", "30100", "0", ErrIncomplete},
		{"wrong-server-address", "ssh", "192.0.2.10", "192.0.2.11", ErrIdentity},
		{"wrong-server-port", "ssh", "22", "2222", ErrIdentity},
		{"client-family", "ssh", "198.51.100.40", "2001:db8::1", ErrIncomplete},
		{"wrong-os", "os", "debian", "DO-NOT-PRINT", ErrUnsupported},
		{"obsolete", "os", "13", "12", ErrUnsupported},
		{"wrong-hypervisor", "virtualization", "kvm", "docker", ErrUnsupported},
		{"arm-bios", "arch", "x86_64", "aarch64", ErrUnsupported},
		{"missing-id", "uuid", "/sys/class/dmi/id/product_uuid", "DO-NOT-PRINT", ErrIncomplete},
		{"missing-kernel", "kernel", "CONFIG_KEXEC=y", "", ErrIncomplete},
		{"ambiguous-file-load", "fileload", "CONFIG_KEXEC_FILE=y", "CONFIG_KEXEC_FILE=y\nCONFIG_KEXEC_FILE=n", ErrIncomplete},
		{"missing-idle", "idle", "1", "", ErrIncomplete},
		{"missing-guard", "guard", "clear", "", ErrIncomplete},
		{"invalid-guard", "guard", "clear", "1:01", ErrIncomplete},
		{"invalid-inode", "guard", "clear", "1:0", ErrIncomplete},
		{"invalid-device", "guard", "clear", "1:2:3", ErrIncomplete},
		{"missing-boot", "boot", "d5c69", "oops", ErrIncomplete},
		{"malformed-memory", "memory", "1024", "999999", ErrIncomplete},
		{"ambiguous-lockdown", "lockdown", "integrity", "[integrity]", ErrIncomplete},
		{"root-not-partition", "root", "254:1", "254:0", ErrUnsupported},
		{"layered", "disks", `"type":"part"`, `"type":"crypt"`, ErrUnsupported},
		{"partition-missing", "partitions", "vda15", "vdb15", ErrIncomplete},
		{"partition-overlap", "partitions", "8390656", "4096", ErrIncomplete},
		{"partition-truncated", "partitions", "8388608", "8388607", ErrIncomplete},
		{"readonly-root", "disks", `"ro":false`, `"ro":true`, ErrUnsupported},
		{"down", "links", "LOWER_UP", "DOWN", ErrIncomplete},
		{"wrong-prefix", "links", "24", "90", ErrIncomplete},
		{"zero-prefix", "links", "24", "0", ErrIncomplete},
		{"trusted-virtual-link", "links", "eth0", "siderolink", ErrIncomplete},
		{"duplicate-mac", "links", `"ifname":"lo"`, `"ifname":"eth1","address":"02:00:00:00:00:10"`, ErrIdentity},
		{"other-interface-default", "routes4", `"dev":"eth0"`, `"dev":"eth1"`, ErrUnsupported},
		{"duplicate-default", "routes4", `"dst":"192.0.2.0/24"`, `"dst":"0.0.0.0/0","gateway":"192.0.2.1"`, ErrUnsupported},
		{"different-default-source", "routes4", `"metric":100`, `"prefsrc":"192.0.2.11"`, ErrUnsupported},
		{"inactive-default", "routes4", "onlink", "linkdown", ErrUnsupported},
		{"self-gateway", "routes4", `"gateway":"192.0.2.1"`, `"gateway":"192.0.2.10"`, ErrUnsupported},
		{"bad-route", "routes4", "192.0.2.1", "DO-NOT-PRINT", ErrIncomplete},
		{"no-gateway", "routes4", "default", "203.0.113.1", ErrIncomplete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := sample(false)
			v[tc.key] = strings.Replace(v[tc.key], tc.before, tc.after, 1)
			assertFailure(t, Target{Address: target().Address}, envelope(v), tc.want)
		})
	}
	v := sample(false)
	v["uuid"] += "\n/sys/firmware/devicetree/base/uuid " + hex.EncodeToString([]byte(table))
	assertFailure(t, target(), envelope(v), ErrIdentity)
	b := envelope(sample(false))
	for _, broken := range [][]byte{nil, b[:len(b)-1], append(b, 'x'), bytes.Repeat([]byte{0}, maxOutput+1), append([]byte("banner"), b...)} {
		assertFailure(t, target(), broken, ErrIncomplete)
	}
}
