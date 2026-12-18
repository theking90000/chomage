package debian

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"go.yaml.in/yaml/v3"
)

func bootRequest() RAMBootRequest {
	return RAMBootRequest{
		Target: target(), Version: artifacts.Version, ExpectedBootID: sample(false)["boot"],
		AdminIPv4: netip.MustParsePrefix("198.51.100.40/32"),
	}
}

func bootSample(arm bool) sections {
	v := sample(arm)
	v["memory"] = "MemTotal: 2048000 kB\nMemAvailable: 1600000 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n"
	if arm {
		v["secureboot"] = "0"
	}
	return v
}

func TestOfflineOnly(t *testing.T) {
	host, key := syntheticKey(t)
	req := bootRequest()
	req.Target.HostKey = hostLine(host)
	req.CacheDir = t.TempDir()
	f, err := parse(req.Target, envelope(bootSample(false)))
	if err != nil {
		t.Fatal(err)
	}
	if err := BootRAM(t.Context(), req, key); !errors.Is(err, ErrInvalidTarget) {
		t.Fatal("unbound request reached the cache", err)
	}
	req, err = req.Pin(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := BootRAM(t.Context(), req, key); !errors.Is(err, ErrInvalidTarget) {
		t.Fatal("request without a reservation reached the cache", err)
	}
	req.VerifyReservation = func(context.Context) error { t.Fatal("missing assets consumed the reservation"); return nil }
	for _, tc := range []struct {
		name   string
		mutate func(*RAMBootRequest)
		want   error
	}{
		{"missing-kernel", func(*RAMBootRequest) {}, os.ErrNotExist},
		{"noncanonical-target", func(r *RAMBootRequest) { r.Target.User = "ssh-user" }, ErrInvalidTarget},
		{"unpinned-disk", func(r *RAMBootRequest) { r.Target.Identity.Disk = "" }, ErrInvalidTarget},
		{"unset-boot", func(r *RAMBootRequest) { r.ExpectedBootID = "" }, ErrInvalidTarget},
		{"unset-admin", func(r *RAMBootRequest) { r.AdminIPv4 = netip.Prefix{} }, ErrInvalidTarget},
		{"broad-admin", func(r *RAMBootRequest) { r.AdminIPv4 = netip.MustParsePrefix("198.51.100.0/24") }, ErrInvalidTarget},
		{"loopback-admin", func(r *RAMBootRequest) { r.AdminIPv4 = netip.MustParsePrefix("127.0.0.1/32") }, ErrInvalidTarget},
		{"same-admin", func(r *RAMBootRequest) { r.AdminIPv4 = netip.MustParsePrefix("192.0.2.10/32") }, ErrInvalidTarget},
		{"v6-admin", func(r *RAMBootRequest) { r.AdminIPv4 = netip.MustParsePrefix("2001:db8::1/128") }, ErrInvalidTarget},
		{"v6-target", func(r *RAMBootRequest) { r.Target.Address = "2001:db8::10" }, ErrInvalidTarget},
		{"unknown-version", func(r *RAMBootRequest) { r.Version = "latest" }, artifacts.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := req
			tc.mutate(&r)
			if err := BootRAM(t.Context(), r, key); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
		})
	}
}

func TestRetainLegacyNameOnlyOnOneInterface(t *testing.T) {
	req := bootRequest()
	host, _ := syntheticKey(t)
	req.Target.HostKey = hostLine(host)
	for _, link := range []string{"eth0", "ens3", "enp1s0"} {
		args, err := kernelArgs(req.Target.Arch, link, req.AdminIPv4)
		if err != nil || strings.Contains(args, " net.ifnames=0 ") != (link == "eth0") {
			t.Fatal("unexpected interface naming policy", link, err)
		}
	}
	v := bootSample(false)
	v["links"] = strings.Replace(v["links"], `{"ifname":"lo"`, `{"ifname":"eth1","addr_info":[]},{"ifname":"lo"`, 1)
	f, err := parse(req.Target, envelope(v))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = req.Pin(f); !errors.Is(err, ErrPrerequisite) {
		t.Fatal("legacy interface ambiguity was not detected before boot", err)
	}
}

func TestRAMPreflight(t *testing.T) {
	req := bootRequest()
	for _, arm := range []bool{false, true} {
		pin := req.Target
		if arm {
			pin.Arch, pin.Firmware = "arm64", "uefi"
		}
		f, err := parse(pin, envelope(bootSample(arm)))
		candidate := req
		candidate.Target = pin
		if err != nil || candidate.check(f, 900<<20) != nil {
			t.Fatal("expected supported Debian layout", err)
		}
		if arm {
			for _, state := range []string{"unknown", "enabled"} {
				f.SecureBoot = state
				if !errors.Is(candidate.check(f, 900<<20), ErrPrerequisite) {
					t.Fatal("unsafe UEFI boot admitted")
				}
			}
		}
	}
	for name, modify := range map[string]func(*Facts){
		"swap":              func(f *Facts) { f.SwapTotalBytes = 1 },
		"memory":            func(f *Facts) { f.AvailableBytes = 1 },
		"disabled":          func(f *Facts) { f.KexecDisabled = true },
		"loaded":            func(f *Facts) { f.KexecLoaded = true },
		"busy-guard":        func(f *Facts) { f.HandoffGuard = "1:42" },
		"missing-guard":     func(f *Facts) { f.HandoffGuard = "" },
		"pending-shutdown":  func(f *Facts) { f.BootIdle = false },
		"missing":           func(f *Facts) { f.KexecConfigured = false },
		"file-loading":      func(f *Facts) { f.KexecFileConfigured = false },
		"lockdown":          func(f *Facts) { f.Lockdown = "integrity" },
		"unknown-lockdown":  func(f *Facts) { f.Lockdown = "unknown" },
		"previous-install":  func(f *Facts) { f.Partitions[0].Label = "STATE" },
		"foreign-storage":   func(f *Facts) { f.ExtraStorage = true },
		"extra-partition":   func(f *Facts) { f.Partitions = append(f.Partitions, f.Partitions[0]) },
		"unrecognized-type": func(f *Facts) { f.Partitions[0].Type = uuid },
		"extra-mount":       func(f *Facts) { f.Partitions[0].Mountpoints = append(f.Partitions[0].Mountpoints, "/mnt") },
		"invalid-esp":       func(f *Facts) { f.Partitions[1].Filesystem = "ext4" },
	} {
		t.Run(name, func(t *testing.T) {
			f, err := parse(req.Target, envelope(bootSample(false)))
			if err != nil {
				t.Fatal(err)
			}
			modify(&f)
			if err := req.check(f, 900<<20); !errors.Is(err, ErrPrerequisite) {
				t.Fatal("unsafe preflight", err)
			}
		})
	}
	v := bootSample(false)
	v["disks"] = strings.Replace(v["disks"], `"ro":true`, `"ro":false`, 1)
	if f, err := parse(req.Target, envelope(v)); err != nil || !f.ExtraStorage {
		t.Fatal("missed another writable device")
	}
}

func TestApprovedBootCannotBeRetargeted(t *testing.T) {
	host, _ := syntheticKey(t)
	r := bootRequest()
	r.Target.HostKey = hostLine(host)
	read := func() Facts {
		f, err := parse(r.Target, envelope(bootSample(false)))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := read()
	req, err := r.Pin(f)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := req.Pin(f); !errors.Is(err, ErrInvalidTarget) {
		t.Fatal("allowed re-pinning")
	}
	for _, modify := range []func(*Facts){
		func(f *Facts) { f.Link.Routes[0].Metric++ },
		func(f *Facts) { f.Link.PrefixLength = 23 },
		func(f *Facts) { f.Partitions[0].UUID = uuid },
		func(f *Facts) { f.Partitions[0].Mountpoints[0] = "/mnt" },
		func(f *Facts) { f.MemoryBytes++ },
	} {
		changed := read()
		modify(&changed)
		if req.Preflight(changed) == nil {
			t.Fatal("approved observation changed")
		}
	}
	// Input slices must not alias the private baseline.
	f.Link.Routes[0].Metric++
	f.Partitions[0].Mountpoints[0] = "/mnt"
	latest := read()
	latest.AvailableBytes -= 256 << 20
	if err := req.Preflight(latest); err != nil {
		t.Fatal("changed the original baseline", err)
	}
	other, _ := syntheticKey(t)
	for _, modify := range []func(*RAMBootRequest){
		func(r *RAMBootRequest) { r.Target.HostKey = hostLine(other) },
		func(r *RAMBootRequest) { r.Target.Port = 2222 },
		func(r *RAMBootRequest) { r.Target.Link = "enp1s0" },
		func(r *RAMBootRequest) { r.Target.User = "debian" },
		func(r *RAMBootRequest) { r.AdminIPv4 = netip.MustParsePrefix("198.51.100.41/32") },
		func(r *RAMBootRequest) { r.ExpectedBootID = uuid },
	} {
		changed := req
		modify(&changed)
		if _, err := changed.Release(); !errors.Is(err, ErrIdentity) {
			t.Fatal("accepted a retargeted request", err)
		}
	}
}

func TestDebianCloudLayouts(t *testing.T) {
	host, _ := syntheticKey(t)
	for _, arm := range []bool{false, true} {
		// The package supports both Debian GPT layouts on either platform.
		// BIOS can have an ESP and UEFI can have a BIOS boot partition.
		v, layout := bootSample(arm), bootSample(!arm)
		for _, k := range []string{"root", "disks", "partitions"} {
			v[k] = layout[k]
		}
		req := bootRequest()
		req.Target.HostKey = hostLine(host)
		if arm {
			req.Target.Arch, req.Target.Firmware, req.Target.Link = "arm64", "uefi", "enp1s0"
			for _, k := range []string{"links", "routes4", "routes6"} {
				v[k] = strings.ReplaceAll(v[k], "eth0", "enp1s0")
			}
			v["links"] = strings.Replace(v["links"], `"prefixlen":24`, `"prefixlen":23`, 1)
			v["routes4"] = strings.Replace(v["routes4"], "192.0.2.0/24", "192.0.2.0/23", 1)
			v["disks"] = strings.Replace(v["disks"], `{"type":"rom","ro":true,"maj:min":"11:0"},`, "", 1)
			v["disks"] = strings.Replace(v["disks"], `"maj:min":"8:0"`, `"maj:min":"254:16","kname":"vdb","size":65536`, 1)
		}
		f, err := parse(req.Target, envelope(v))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = req.Pin(f); err != nil {
			t.Fatal("rejected supported layout", err)
		}
		if arm {
			v["secureboot"] = ""
			f, err = parse(req.Target, envelope(v))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = req.Pin(f); !errors.Is(err, ErrPrerequisite) {
				t.Fatal("assumed UEFI Secure Boot was disabled")
			}
		}
	}
}

func earlyConfig(t *testing.T, arch string) []byte {
	t.Helper()
	args, err := kernelArgs(arch, "eth0", bootRequest().AdminIPv4)
	if err != nil || len(args) > 1024 || strings.ContainsAny(args, "\n\r\x00") {
		t.Fatal("invalid command line", err)
	}
	for _, disallowed := range []string{"talos.config=", "talos.config.inline=", "talos.experimental=", "talos.reset=", "root=", "init=", "install=", "noefi", "lockdown="} {
		if strings.Contains(args, disallowed) {
			t.Fatal("unapproved kernel argument", disallowed)
		}
	}
	serial := "ttyS0"
	if arch == "arm64" {
		serial = "ttyAMA0"
	}
	if !strings.HasPrefix(args, "talos.platform=metal console="+serial+" console=tty0 talos.halt_if_installed=1 ") ||
		!strings.Contains(args, " module.sig_enforce=1 ") {
		t.Fatal("wrong platform or protections")
	}
	_, b64, ok := strings.Cut(args, " talos.config.early=")
	frame, err := base64.StdEncoding.Strict().DecodeString(b64)
	if !ok || err != nil || len(frame) < 10 || !bytes.Equal(frame[:5], []byte{0x28, 0xb5, 0x2f, 0xfd, 0x20}) ||
		int(frame[5]) != len(frame)-9 || frame[6]&7 != 1 || int(frame[6]>>3)+int(frame[7])*32 != len(frame)-9 || frame[8] != 0 {
		t.Fatal("incorrect Zstandard frame")
	}
	return frame
}

func TestEarlyFirewall(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		frame := earlyConfig(t, arch)
		decoder := yaml.NewDecoder(bytes.NewReader(frame[9:]))
		for _, want := range []map[string]any{
			{"apiVersion": "v1alpha1", "kind": "NetworkDefaultActionConfig", "ingress": "block"},
			{"apiVersion": "v1alpha1", "kind": "NetworkRuleConfig", "name": "maintenance",
				"portSelector": map[string]any{"protocol": "tcp", "ports": []any{50000}},
				"ingress":      []any{map[string]any{"subnet": "198.51.100.40/32"}}},
		} {
			var got map[string]any
			if err := decoder.Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("unexpected firewall document", err)
			}
		}
		if err := decoder.Decode(new(any)); err != io.EOF {
			t.Fatal("unexpected extra configuration", err)
		}
	}
}

// Exercise local parsers only. Commands run in a disposable directory with
// a clean environment. No ambient talosconfig, host access or network client.
func TestEarlyFirewallTools(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local zstd and talosctl")
	}
	dir := t.TempDir()
	run := func(bin string, input []byte, args ...string) []byte {
		t.Helper()
		path, err := exec.LookPath(bin)
		if err != nil {
			t.Skip("requires " + bin)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s failed, %v", bin, err)
		}
		return out
	}
	frame := earlyConfig(t, "amd64")
	decoded := run("zstd", frame, "-q", "-d", "-c")
	if !bytes.Equal(decoded, frame[9:]) {
		t.Fatal("Zstandard roundtrip failed")
	}
	if !bytes.Contains(run("talosctl", nil, "version", "--client"), []byte(artifacts.Version+"\n")) {
		t.Skip("requires Talos " + artifacts.Version)
	}
	run("talosctl", decoded, "validate", "--config", "/dev/stdin", "--mode", "metal", "--strict")
}

func TestEmbeddedHelper(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python 3.11+ for the synthetic helper tests")
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	run := func(bin string, args ...string) error {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C"}
		cmd.Stdin = strings.NewReader(helper)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("%s", out)
		}
		return err
	}
	if err := run("/bin/sh", "-n", "inspect.sh"); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"root", "debian"} {
		if err := run("/bin/sh", "-n", "-c", (Target{User: user}).command(helperProgram())); err != nil {
			t.Fatal("invalid fixed SSH command", err)
		}
	}
	if err := run(python, "-I", "-B", "-S", "testdata/helper.py"); err != nil {
		t.Fatal("isolated RAM handoff simulation failed", err)
	}
}
