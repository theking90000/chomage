package talos

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/cosi-project/runtime/pkg/resource"
	"github.com/cosi-project/runtime/pkg/safe"
	"github.com/cosi-project/runtime/pkg/state"
	"github.com/siderolabs/talos/pkg/machinery/cel"
	"github.com/siderolabs/talos/pkg/machinery/cel/celenv"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	cfgblock "github.com/siderolabs/talos/pkg/machinery/config/types/block"
	"github.com/siderolabs/talos/pkg/machinery/constants"
	"github.com/siderolabs/talos/pkg/machinery/resources/block"
)

// StorageVolume selects a directory on EPHEMERAL or an existing partition.
// Neither source requests partitioning or formatting.
type StorageVolume struct {
	Name, PartitionUUID, FilesystemUUID string
	System, ReadOnly                    bool
}

func (p StorageVolume) MountPath() string { return constants.UserVolumeMountPoint + "/" + p.Name }

// EditStorageVolume returns nil for a matching configuration. Reject
// conflicting documents even on withdrawal rather than overwriting them.
func EditStorageVolume(data []byte, p StorageVolume, remove bool) ([]byte, error) {
	if !ValidUUID(p.FilesystemUUID) || (!p.System && !ValidUUID(p.PartitionUUID)) {
		return nil, errors.New("invalid storage UUID")
	}
	cfg, err := configloader.NewFromBytes(data)
	if err != nil {
		return nil, errors.New("invalid Talos configuration")
	}
	docs := cfg.Documents()
	if p.System {
		if p.ReadOnly || p.PartitionUUID != "" {
			return nil, errors.New("invalid system volume options")
		}
		desired := cfgblock.NewUserVolumeConfigV1Alpha1()
		desired.MetaName = p.Name
		desired.VolumeType = new(block.VolumeTypeDirectory)
		for i, doc := range docs {
			if other, ok := doc.(*cfgblock.ExistingVolumeConfigV1Alpha1); ok && other.Name() == p.Name {
				return nil, errors.New("existing volume already uses this name")
			}
			v, ok := doc.(*cfgblock.UserVolumeConfigV1Alpha1)
			if !ok || v.Name() != p.Name {
				continue
			}
			if !reflect.DeepEqual(v, desired) {
				return nil, errors.New("conflicting Talos user volume configuration")
			}
			if !remove {
				return nil, nil
			}
			return encode(slices.Delete(docs, i, i+1)...)
		}
		if remove {
			return nil, nil
		}
		return encode(append(docs, desired)...)
	}
	desired := cfgblock.NewExistingVolumeConfigV1Alpha1()
	desired.MetaName = p.Name
	selector := fmt.Sprintf(`!system_disk && !boot_disk.orValue(false) && volume.partition_uuid == "%s" && volume.uuid == "%s"`, p.PartitionUUID, p.FilesystemUUID)
	expr, err := cel.ParseBooleanExpression(selector, celenv.VolumeLocator())
	if err != nil {
		return nil, errors.New("invalid existing volume selector")
	}
	desired.VolumeDiscoverySpec.VolumeSelectorConfig.Match = expr
	desired.MountSpec.MountReadOnly = new(p.ReadOnly)
	for i, doc := range docs {
		if other, ok := doc.(*cfgblock.UserVolumeConfigV1Alpha1); ok && other.Name() == p.Name {
			return nil, errors.New("user volume already uses this name")
		}
		v, ok := doc.(*cfgblock.ExistingVolumeConfigV1Alpha1)
		if !ok || v.Name() != p.Name {
			continue
		}
		if v.VolumeDiscovery().VolumeSelector().String() != expr.String() || v.Mount().ReadOnly() != p.ReadOnly || !v.Mount().Secure() || v.Mount().DisableAccessTime() || v.TrimSpec != nil || v.ScrubSpec != nil {
			return nil, errors.New("conflicting Talos existing volume configuration")
		}
		if !remove {
			return nil, nil
		}
		return encode(slices.Delete(docs, i, i+1)...)
	}
	if remove {
		return nil, nil
	}
	return encode(append(docs, desired)...)
}

// StorageState contains observation only. A matching directory alone is
// insufficient to establish the identity of the mounted filesystem.
type StorageState struct {
	FilesystemUUID, Filesystem              string
	Size                                    uint64
	Mounted, Occupied, Protected, Ambiguous bool
	MountPresent, VolumePresent             bool
}

func (c *Client) StorageState(ctx context.Context, p StorageVolume) (StorageState, error) {
	return storageState(ctx, c.api.COSI, p)
}

func storageState(ctx context.Context, st state.CoreStateReader, p StorageVolume) (StorageState, error) {
	var out StorageState
	system, err := safe.StateGetByID[*block.SystemDisk](ctx, st, block.SystemDiskID)
	if err != nil || system.Metadata().Phase() != resource.PhaseRunning || system.TypedSpec().DevPath == "" {
		return out, readError("system disk", err)
	}
	if p.System {
		return systemStorageState(ctx, st, p, system.TypedSpec().DevPath)
	}
	boot, err := safe.StateGetByID[*block.BootDisk](ctx, st, block.BootDiskID)
	if err != nil || boot.Metadata().Phase() != resource.PhaseRunning {
		return out, readError("boot disk", err)
	}
	discovered, err := safe.StateListAll[*block.DiscoveredVolume](ctx, st)
	if err != nil {
		return out, readError("partition inventory", err)
	}
	var path string
	for v := range discovered.All() {
		d := v.TypedSpec()
		if !strings.EqualFold(d.PartitionUUID, p.PartitionUUID) {
			continue
		}
		if v.Metadata().Phase() != resource.PhaseRunning {
			return out, readError("partition discovery", nil)
		}
		if path != "" {
			out.Ambiguous = true
		}
		if d.Type != "partition" || d.ParentDevPath == "" || d.DevPath == "" || d.ParentDevPath == system.TypedSpec().DevPath || d.ParentDevPath == boot.TypedSpec().DevPath {
			out.Protected = true
		}
		path = d.DevPath
		out.FilesystemUUID = d.UUID
		out.Filesystem = d.Name
		out.Size = d.Size
	}
	volumes, err := safe.StateListAll[*block.VolumeStatus](ctx, st)
	if err != nil {
		return out, readError("volume status", err)
	}
	id := constants.ExistingVolumePrefix + p.Name
	ready := false
	for volume := range volumes.All() {
		v := volume.TypedSpec()
		if volume.Metadata().ID() != id {
			if path != "" && (v.Location == path || v.MountLocation == path) {
				out.Occupied = true
			}
			continue
		}
		out.VolumePresent = true
		ready = volume.Metadata().Phase() == resource.PhaseRunning && v.Phase == block.VolumePhaseReady && v.ErrorMessage == "" &&
			path != "" && v.Location == path && v.MountLocation == path && v.UUID == out.FilesystemUUID && v.PartitionUUID == p.PartitionUUID
	}
	mounts, err := safe.StateListAll[*block.MountStatus](ctx, st)
	if err != nil {
		return out, readError("mount status", err)
	}
	for mount := range mounts.All() {
		m := mount.TypedSpec()
		if mount.Metadata().ID() != id {
			if m.Target == p.MountPath() || path != "" && m.Source == path {
				out.Occupied = true
			}
			continue
		}
		out.MountPresent = true
		out.Mounted = ready && mount.Metadata().Phase() == resource.PhaseRunning && !m.Detached && m.Source == path &&
			m.Target == p.MountPath() && m.Filesystem.String() == out.Filesystem && m.ReadOnly == p.ReadOnly
	}
	return out, nil
}

// A directory volume has no device of its own. Verify its backing filesystem
// separately and use the parent size only as shared capacity.
func systemStorageState(ctx context.Context, st state.CoreStateReader, p StorageVolume, disk string) (StorageState, error) {
	var out StorageState
	parent, err := safe.StateGetByID[*block.VolumeStatus](ctx, st, constants.EphemeralPartitionLabel)
	if err != nil {
		return out, readError("EPHEMERAL volume", err)
	}
	v := parent.TypedSpec()
	if parent.Metadata().Phase() != resource.PhaseRunning || v.Phase != block.VolumePhaseReady || v.ErrorMessage != "" ||
		v.Type != block.VolumeTypePartition || v.MountLocation == "" || v.ParentLocation != "" && v.ParentLocation != disk {
		return out, errors.New("EPHEMERAL partition is not ready on the system disk")
	}
	backing, err := safe.StateGetByID[*block.MountStatus](ctx, st, constants.EphemeralPartitionLabel)
	if err != nil {
		return out, readError("EPHEMERAL mount", err)
	}
	m := backing.TypedSpec()
	if backing.Metadata().Phase() != resource.PhaseRunning || m.Detached || m.ReadOnly ||
		m.Source != v.MountLocation || m.Target != constants.EphemeralMountPoint || m.Filesystem != v.Filesystem {
		return out, errors.New("EPHEMERAL is not mounted writable at /var")
	}
	discovered, err := safe.StateListAll[*block.DiscoveredVolume](ctx, st)
	if err != nil {
		return out, readError("filesystem inventory", err)
	}
	for d := range discovered.All() {
		if d.TypedSpec().DevPath == m.Source && d.Metadata().Phase() == resource.PhaseRunning && d.TypedSpec().Name == m.Filesystem.String() {
			out.FilesystemUUID = d.TypedSpec().UUID
			out.Filesystem = d.TypedSpec().Name
			out.Size = d.TypedSpec().Size
			break
		}
	}
	if !ValidUUID(out.FilesystemUUID) || out.Size == 0 {
		return out, errors.New("cannot verify EPHEMERAL filesystem identity and size")
	}
	id := constants.UserVolumePrefix + p.Name
	vol, err := safe.StateGetByID[*block.VolumeStatus](ctx, st, id)
	if err != nil && !state.IsNotFoundError(err) {
		return out, readError("directory volume", err)
	}
	out.VolumePresent = err == nil
	mounts, err := safe.StateListAll[*block.MountStatus](ctx, st)
	if err != nil {
		return out, readError("mount status", err)
	}
	for mount := range mounts.All() {
		target := mount.TypedSpec()
		if mount.Metadata().ID() != id {
			if target.Target == p.MountPath() {
				out.Occupied = true
			}
			continue
		}
		out.MountPresent = true
		if !out.VolumePresent {
			continue
		}
		dir := vol.TypedSpec()
		out.Mounted = vol.Metadata().Phase() == resource.PhaseRunning && dir.Type == block.VolumeTypeDirectory && dir.Phase == block.VolumePhaseReady && dir.ErrorMessage == "" &&
			mount.Metadata().Phase() == resource.PhaseRunning && !target.Detached && !target.ReadOnly && target.Target == p.MountPath()
	}
	return out, nil
}
