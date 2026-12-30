package talos

import (
	"bytes"
	"testing"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/state/impl/inmem"
	"github.com/siderolabs/talos/pkg/machinery/resources/block"
)

func TestEditStorageVolume(t *testing.T) {
	host := []byte("apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: beacon\n")
	current, err := Build(host)
	if err != nil {
		t.Fatal(err)
	}
	for _, ro := range []bool{false, true} {
		p := StorageVolume{Name: "media", PartitionUUID: "12345678-1234-1234-1234-123456789abc", FilesystemUUID: "abcdef01-1234-1234-1234-123456789abc", ReadOnly: ro}
		change, err := EditStorageVolume(current, p, false)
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
		if edit, err := EditStorageVolume(change, p, false); edit != nil || err != nil {
			t.Fatal("unchanged", err)
		}
		other := p
		other.ReadOnly = !ro
		for _, remove := range []bool{false, true} {
			if _, err := EditStorageVolume(change, other, remove); err == nil {
				t.Fatal("replaced foreign config")
			}
		}
		restored, err := EditStorageVolume(change, p, true)
		if err != nil || !bytes.Equal(current, restored) {
			t.Fatal("withdrawal", err)
		}
	}
}

func TestStorageState(t *testing.T) {
	ctx := t.Context()
	p := StorageVolume{Name: "media", PartitionUUID: "12345678-1234-1234-1234-123456789abc", FilesystemUUID: "abcdef01-1234-1234-1234-123456789abc"}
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
	got, err := storageState(ctx, st, p)
	if err != nil || got.Mounted || got.MountPresent || !got.VolumePresent || got.Filesystem != "ext4" || got.Size != 4096 {
		t.Fatal(got, err)
	}
	mount := block.NewMountStatus(ns, "e-media")
	*mount.TypedSpec() = block.MountStatusSpec{Source: "/dev/sdb1", Target: "/var/mnt/media", Filesystem: block.FilesystemTypeEXT4}
	add(mount)
	got, err = storageState(ctx, st, p)
	if err != nil || !got.Mounted || got.Occupied || got.Protected || got.Ambiguous {
		t.Fatal(got, err)
	}
	p.ReadOnly = true
	got, err = storageState(ctx, st, p)
	if err != nil || got.Mounted {
		t.Fatal(got, err)
	}
	dup := block.NewDiscoveredVolume(ns, "sda1")
	*dup.TypedSpec() = *disk.TypedSpec()
	dup.TypedSpec().ParentDevPath = "/dev/sda"
	add(dup)
	got, err = storageState(ctx, st, p)
	if err != nil || !got.Ambiguous || !got.Protected {
		t.Fatal(got, err)
	}
}

func TestSystemStorageState(t *testing.T) {
	ctx := t.Context()
	st := inmem.NewState()
	ns := block.NamespaceName
	add := func(r resource.Resource) {
		t.Helper()
		if err := st.Create(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	system := block.NewSystemDisk(ns, block.SystemDiskID)
	system.TypedSpec().DevPath = "/dev/vda"
	add(system)
	parent := block.NewVolumeStatus(ns, "EPHEMERAL")
	*parent.TypedSpec() = block.VolumeStatusSpec{Phase: block.VolumePhaseReady, Type: block.VolumeTypePartition, MountLocation: "/dev/vda6", ParentLocation: "/dev/vda", Filesystem: block.FilesystemTypeXFS}
	add(parent)
	p := StorageVolume{Name: "data", System: true}
	if _, err := storageState(ctx, st, p); err == nil {
		t.Fatal("accepted missing /var")
	}
	backing := block.NewMountStatus(ns, "EPHEMERAL")
	*backing.TypedSpec() = block.MountStatusSpec{Source: "/dev/vda6", Target: "/var", Filesystem: block.FilesystemTypeXFS}
	add(backing)
	d := block.NewDiscoveredVolume(ns, "vda6")
	*d.TypedSpec() = block.DiscoveredVolumeSpec{DevPath: "/dev/vda6", Name: "xfs", Size: 4096, UUID: "abcdef01-1234-1234-1234-123456789abc"}
	add(d)
	got, err := storageState(ctx, st, p)
	if err != nil || got.Mounted || got.VolumePresent || got.Size != 4096 || got.FilesystemUUID != d.TypedSpec().UUID || got.Filesystem != "xfs" {
		t.Fatal(got, err)
	}
	vol := block.NewVolumeStatus(ns, "u-data")
	*vol.TypedSpec() = block.VolumeStatusSpec{Phase: block.VolumePhaseReady, Type: block.VolumeTypeDirectory}
	add(vol)
	got, err = storageState(ctx, st, p)
	if err != nil || got.MountPresent || !got.VolumePresent {
		t.Fatal("directory volume without mount", got, err)
	}
	m := block.NewMountStatus(ns, "u-data")
	m.TypedSpec().Target = "/var/mnt/data"
	add(m)
	got, err = storageState(ctx, st, p)
	if err != nil || !got.Mounted || !got.MountPresent {
		t.Fatal(got, err)
	}
	foreign := block.NewMountStatus(ns, "e-data")
	foreign.TypedSpec().Target = m.TypedSpec().Target
	add(foreign)
	got, err = storageState(ctx, st, p)
	if err != nil || !got.Occupied {
		t.Fatal(got, err)
	}
}

func TestSystemVolumeConflict(t *testing.T) {
	p := StorageVolume{Name: "data", System: true, FilesystemUUID: "abcdef01-1234-1234-1234-123456789abc"}
	current := []byte("apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: data\nvolumeType: directory\nmount:\n  owner: 1000\n")
	for _, remove := range []bool{false, true} {
		if _, err := EditStorageVolume(current, p, remove); err == nil {
			t.Fatal("accepted a custom directory configuration")
		}
	}
}
