package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/machines/internal/partition"
)

// Explicit readiness plus a positively identified partitioned disk are
// required. An empty successful SystemDisks list alone is insufficient.
func (cl client) storage(ctx context.Context, f *Facts) error {
	state, err := cl.single(ctx, ready, "discovered-volumes-status")
	if err != nil {
		return err
	}
	if state["ready"] != true {
		return fmt.Errorf("%w, volume discovery incomplete", ErrUnsafe)
	}
	found, err := cl.list(ctx, disks)
	if err != nil {
		return err
	}
	device := cl.target.Identity.Disk
	name := strings.TrimPrefix(device, "/dev/")
	for id, d := range found {
		if !devicePath(id, d) || number(d, "size") < 0 {
			return fmt.Errorf("%w, disk path or size", ErrObservation)
		}
		if id != name && d["readonly"] != true {
			return fmt.Errorf("%w, unexpected writable or unclassified disk", ErrUnsafe)
		}
	}
	d := found[name]
	if d == nil || d["dev_path"] != device || number(d, "size") != cl.target.Identity.Bytes {
		return fmt.Errorf("%w, installation disk or capacity", ErrIdentity)
	}
	if d["readonly"] != false || d["cdrom"] != false || d["secondary_disks"] != nil {
		return fmt.Errorf("%w, selected disk is not an ordinary writable device", ErrUnsafe)
	}
	f.Identity.Disk, f.Identity.Bytes = text(d, "dev_path"), number(d, "size")
	probed, err := cl.list(ctx, volumes)
	if err != nil {
		return err
	}
	count, err := checkVolumes(probed, name, cl.target.Arch, f.Identity.Bytes)
	if err != nil {
		return err
	}
	// The list contains only specs keyed by device name. JSON orders the
	// map keys, so a change in discovery order cannot invalidate approval.
	inventory, err := json.Marshal(probed)
	if err != nil {
		return ErrObservation
	}
	f.volumesDigest = sha256.Sum256(inventory)
	f.Partitions = count
	installed, err := cl.list(ctx, systemDisks)
	if err != nil {
		return err
	}
	if len(installed) != 0 {
		return fmt.Errorf("%w, existing Talos system disk", ErrUnsafe)
	}
	return nil
}

func devicePath(id string, d object) bool {
	return !strings.ContainsAny(id, "/\x00") && id != "." && id != ".." && d["dev_path"] == "/dev/"+id
}

func checkVolumes(items map[string]object, name, arch string, capacity int64) (int, error) {
	disk := items[name]
	if disk["type"] != "disk" || disk["parent"] != nil || number(disk, "size") != capacity ||
		!slices.Contains([]string{"gpt", "dos", "mbr"}, text(disk, "name")) {
		return 0, fmt.Errorf("%w, missing or inconsistent partition table", ErrObservation)
	}
	type span struct{ start, end int64 }
	var regions []span
	linux := false
	seen := map[partition.Role]bool{}
	for id, v := range items {
		if !devicePath(id, v) {
			return 0, fmt.Errorf("%w, invalid volume path", ErrObservation)
		}
		for _, field := range []string{"name", "label", "partition_label"} {
			raw, exists := v[field]
			label, ok := raw.(string)
			if exists && !ok {
				return 0, ErrObservation
			}
			switch strings.ToUpper(strings.TrimSpace(label)) {
			case "META", "TALOS", "TALOSMETA", "STATE", "EPHEMERAL", "ETCD", "IMAGECACHE":
				return 0, fmt.Errorf("%w, existing Talos volume", ErrUnsafe)
			}
		}
		if id == name {
			continue
		}
		parent := text(v, "parent")
		if v["type"] != "partition" {
			if parent == name || v["parent_dev_path"] == disk["dev_path"] {
				return 0, fmt.Errorf("%w, unexpected secondary volume", ErrUnsafe)
			}
			continue
		}
		if parent == "" || v["parent_dev_path"] != "/dev/"+parent {
			return 0, fmt.Errorf("%w, missing or inconsistent partition parent", ErrObservation)
		}
		index := number(v, "partition_index")
		prefix := parent
		if parent[len(parent)-1] >= '0' && parent[len(parent)-1] <= '9' {
			prefix += "p"
		}
		if index <= 0 || prefix+strconv.FormatInt(index, 10) != id {
			return 0, fmt.Errorf("%w, inconsistent partition path", ErrObservation)
		}
		if parent != name {
			continue
		}
		start, size := number(v, "offset"), number(v, "size")
		if start <= 0 || size <= 0 || start > capacity-size ||
			start%512 != 0 || size%512 != 0 {
			return 0, fmt.Errorf("%w, inconsistent partition", ErrObservation)
		}
		if disk["name"] == "gpt" && !intent.UUID(strings.ToLower(text(v, "partition_uuid"))) {
			return 0, fmt.Errorf("%w, incomplete partition identity", ErrObservation)
		}
		for _, r := range regions {
			if start < r.end && start+size > r.start {
				return 0, fmt.Errorf("%w, overlapping partitions", ErrUnsafe)
			}
		}
		regions = append(regions, span{start, start + size})
		if disk["name"] == "gpt" {
			role := partition.GPT(text(v, "partition_type"), arch)
			if role == partition.Unknown || seen[role] {
				return 0, fmt.Errorf("%w, unrecognized or duplicate GPT role on partition %d", ErrUnsafe, index)
			}
			seen[role] = true
			linux = linux || role == partition.Linux
		} else {
			// Talos exposes GPT type UUIDs only. For MBR, retain the
			// filesystem check in addition to the earlier Debian inspection.
			linux = linux || slices.Contains([]string{"ext2", "ext3", "ext4", "xfs", "btrfs", "f2fs"}, text(v, "name"))
		}
	}
	if !linux {
		return 0, fmt.Errorf("%w, no existing Linux partition", ErrUnsafe)
	}
	return len(regions), nil
}
