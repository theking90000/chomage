package debian

import (
	"errors"
	"strings"
	"testing"
)

func TestEmptyOpticalDrive(t *testing.T) {
	const drive = `{"kname":"sr0","path":"/dev/sr0","type":"rom","ro":false,"maj:min":"11:0","mountpoints":[null]}`
	host, _ := syntheticKey(t)
	req := bootRequest()
	req.Target.HostKey = hostLine(host)
	read := func(device, empty string) Facts {
		t.Helper()
		v := bootSample(false)
		v["disks"] = strings.Replace(v["disks"], `{"type":"rom","ro":true,"maj:min":"11:0"}`, device, 1)
		v["disks"] = strings.Replace(v["disks"], `"maj:min":"8:0"`, `"maj:min":"8:0","fstype":"iso9660","size":376832`, 1)
		v["emptyrom"] = empty
		f, err := parse(req.Target, envelope(v))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	const empty = "sr0 11:0"
	f := read(drive, empty)
	pinned, err := req.Pin(f)
	if err != nil || f.Identity.Disk != "/dev/vda" {
		t.Fatal("empty drive blocked or changed the installation target", err)
	}
	for _, changed := range []Facts{
		read(drive, ""),
		read(drive, "sr0 11:1"),
		read(drive, "sr1 11:0"),
		read(strings.Replace(drive, `"rom"`, `"disk"`, 1), empty),
		read(strings.Replace(drive, `[null]`, `["/mnt"]`, 1), empty),
		read(strings.Replace(drive, `"ro":false`, `"ro":false,"fstype":"iso9660"`, 1), empty),
	} {
		if !errors.Is(pinned.Preflight(changed), ErrPrerequisite) {
			t.Fatal("accepted additional storage or unverified optical media")
		}
	}
	if err := pinned.Preflight(read(strings.Replace(drive, `"ro":false`, `"ro":true`, 1), "")); !errors.Is(err, ErrIdentity) {
		t.Fatal("lost the no-disc observation after approval", err)
	}
}

func TestCloudImageRootTypes(t *testing.T) {
	const (
		amd64 = "4f68bce3-e8cd-4db1-96e7-fbcaf984b709"
		arm64 = "b921b045-1df0-41c3-af44-4c6f280d3fae"
	)
	host, _ := syntheticKey(t)
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			req := bootRequest()
			req.Target.HostKey = hostLine(host)
			want, other := amd64, arm64
			if arch == "arm64" {
				req.Target.Arch, req.Target.Firmware = arch, "uefi"
				want, other = other, want
			}
			v := bootSample(arch == "arm64")
			v["disks"] = strings.ReplaceAll(v["disks"], linuxType, strings.ToUpper(want))
			f, err := parse(req.Target, envelope(v))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := req.Pin(f); err != nil {
				t.Fatal("matching architecture was rejected", err)
			}
			for j, p := range f.Partitions {
				if p.Path == f.RootPartition {
					f.Partitions[j].Type = other
				}
			}
			if err := req.Preflight(f); !errors.Is(err, ErrPrerequisite) || !strings.Contains(err.Error(), "unsupported type on partition") {
				t.Fatal("mismatched architecture was accepted or not explained", err)
			}
		})
	}
}

func TestOVHDebianLayout(t *testing.T) {
	host, _ := syntheticKey(t)
	req := bootRequest()
	req.Target.HostKey = hostLine(host)
	f, err := parse(req.Target, envelope(bootSample(false)))
	if err != nil {
		t.Fatal(err)
	}
	// Conventional Debian cloud GPT. Numeric order differs from disk order.
	req.Target.Identity.Disk, req.Target.Identity.Bytes = "/dev/sda", 40<<30
	f.Identity, f.RootPartition = req.Target.Identity, "/dev/sda1"
	f.Partitions = []Partition{
		{Path: "/dev/sda14", Number: 14, StartBytes: 1 << 20, Bytes: 3 << 20, Type: biosType},
		{Path: "/dev/sda15", Number: 15, StartBytes: 4 << 20, Bytes: 124 << 20, Type: efiType, Filesystem: "vfat", Mountpoints: []string{"/boot/efi"}},
		{Path: "/dev/sda1", Number: 1, StartBytes: 128 << 20, Bytes: (40 << 30) - (129 << 20), Type: "4f68bce3-e8cd-4db1-96e7-fbcaf984b709", Filesystem: "ext4", Mountpoints: []string{"/"}},
	}
	if _, err := req.Pin(f); err != nil {
		t.Fatal("supported image failed preflight", err)
	}
	f.Partitions = append(f.Partitions, Partition{Path: "/dev/sda2", Number: 2, Type: linuxType, Filesystem: "ext4", Mountpoints: []string{"/data"}})
	if err := req.Preflight(f); !errors.Is(err, ErrPrerequisite) {
		t.Fatal("an additional data partition was accepted")
	}
}
