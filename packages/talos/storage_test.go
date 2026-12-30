package talos

import (
	"bytes"
	"testing"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/state/impl/inmem"
	"github.com/siderolabs/talos/pkg/machinery/resources/block"
)

func TestEditExistingVolume(t *testing.T) {
	host := []byte("apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: beacon\n")
	current, err := Build(host)
	if err != nil {
		t.Fatal(err)
	}
	for _, ro := range []bool{false, true} {
		p := ExistingPartition{Name: "media", PartitionUUID: "12345678-1234-1234-1234-123456789abc", FilesystemUUID: "abcdef01-1234-1234-1234-123456789abc", ReadOnly: ro}
		change, err := EditExistingVolume(current, p, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"ExistingVolumeConfig", "!system_disk", "volume.partition_uuid", "volume.uuid", p.PartitionUUID, p.FilesystemUUID, "hostname: beacon"} {
			if !bytes.Contains(change, []byte(field)) {
				t.Fatalf("missing %s in %s", field, change)
			}
		}
		if bytes.Contains(change, []byte("provisioning")) {
			t.Fatal("unexpected provisioning")
		}
		if edit, err := EditExistingVolume(change, p, false); edit != nil || err != nil {
			t.Fatal("unchanged", err)
		}
		other := p
		other.ReadOnly = !ro
		for _, remove := range []bool{false, true} {
			if _, err := EditExistingVolume(change, other, remove); err == nil {
				t.Fatal("replaced foreign config")
			}
		}
		restored, err := EditExistingVolume(change, p, true)
		if err != nil || !bytes.Equal(current, restored) {
			t.Fatal("withdrawal", err)
		}
	}
}

func TestPartitionState(t *testing.T) {
	ctx := t.Context()
	p := ExistingPartition{Name: "media", PartitionUUID: "12345678-1234-1234-1234-123456789abc", FilesystemUUID: "abcdef01-1234-1234-1234-123456789abc"}
	st := inmem.NewState()
	add := func(r resource.Resource) {
		t.Helper()
		if err := st.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	ns := block.NamespaceName
	sys := block.NewSystemDisk(ns, block.SystemDiskID)
	sys.TypedSpec().DevPath = "/dev/sda"
	add(sys)
	boot := block.NewBootDisk(ns, block.BootDiskID)
	boot.TypedSpec().DevPath = "/dev/sda"
	add(boot)
	disk := block.NewDiscoveredVolume(ns, "sdb1")
	*disk.TypedSpec() = block.DiscoveredVolumeSpec{Type: "partition", DevPath: "/dev/sdb1", ParentDevPath: "/dev/sdb", PartitionUUID: p.PartitionUUID, UUID: p.FilesystemUUID, Name: "ext4", Size: 4096}
	add(disk)
	volume := block.NewVolumeStatus(ns, "e-media")
	*volume.TypedSpec() = block.VolumeStatusSpec{Phase: block.VolumePhaseReady, Location: "/dev/sdb1", MountLocation: "/dev/sdb1", PartitionUUID: p.PartitionUUID, UUID: p.FilesystemUUID}
	add(volume)
	got, err := partitionState(ctx, st, p)
	if err != nil || got.Mounted || got.MountPresent || got.Filesystem != "ext4" || got.Size != 4096 {
		t.Fatal(got, err)
	}
	mount := block.NewMountStatus(ns, "e-media")
	*mount.TypedSpec() = block.MountStatusSpec{Source: "/dev/sdb1", Target: "/var/mnt/media", Filesystem: block.FilesystemTypeEXT4}
	add(mount)
	got, err = partitionState(ctx, st, p)
	if err != nil || !got.Mounted || got.Occupied || got.Protected || got.Ambiguous {
		t.Fatal(got, err)
	}
	p.ReadOnly = true
	got, err = partitionState(ctx, st, p)
	if err != nil || got.Mounted {
		t.Fatal(got, err)
	}
	dup := block.NewDiscoveredVolume(ns, "sda1")
	*dup.TypedSpec() = *disk.TypedSpec()
	dup.TypedSpec().ParentDevPath = "/dev/sda"
	add(dup)
	got, err = partitionState(ctx, st, p)
	if err != nil || !got.Ambiguous || !got.Protected {
		t.Fatal(got, err)
	}
}
