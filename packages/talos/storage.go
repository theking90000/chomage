package talos

import (
	"context"
	"errors"
	"fmt"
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

// ExistingPartition describes a single already formatted partition. No disk
// selector, provisioning or format directive is ever emitted.
type ExistingPartition struct {
	Name, PartitionUUID, FilesystemUUID string
	ReadOnly                            bool
}

func (p ExistingPartition) MountPath() string { return constants.UserVolumeMountPoint + "/" + p.Name }

// EditExistingVolume returns nil for a matching configuration. Reject
// conflicting documents even on withdrawal rather than overwriting them.
func EditExistingVolume(data []byte, p ExistingPartition, remove bool) ([]byte, error) {
	if !ValidUUID(p.PartitionUUID) || !ValidUUID(p.FilesystemUUID) {
		return nil, errors.New("invalid storage UUID")
	}
	cfg, err := configloader.NewFromBytes(data)
	if err != nil {
		return nil, errors.New("invalid Talos configuration")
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
	docs := cfg.Documents()
	for i, doc := range docs {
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

// PartitionState contains observation only. A matching directory alone is
// insufficient to establish the identity of the mounted filesystem.
type PartitionState struct {
	FilesystemUUID, Filesystem                            string
	Size                                                  uint64
	Mounted, Occupied, Protected, Ambiguous, MountPresent bool
}

func (c *Client) PartitionState(ctx context.Context, p ExistingPartition) (PartitionState, error) {
	return partitionState(ctx, c.api.COSI, p)
}

func partitionState(ctx context.Context, st state.CoreStateReader, p ExistingPartition) (PartitionState, error) {
	var out PartitionState
	system, err := safe.StateGetByID[*block.SystemDisk](ctx, st, block.SystemDiskID)
	if err != nil || system.Metadata().Phase() != resource.PhaseRunning || system.TypedSpec().DevPath == "" {
		return out, readError("system disk", err)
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
