package debian

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/applications/core/api"
)

// Partition describes a kernel-visible partition of the root disk. Offsets
// and capacities are in bytes, independent of the disk's logical sector size.
type Partition struct {
	Path           string   `json:"path"`
	Number         int      `json:"number"`
	StartBytes     int64    `json:"startBytes"`
	Bytes          int64    `json:"bytes"`
	Type           string   `json:"type"`
	UUID           string   `json:"uuid"`
	Label          string   `json:"label,omitempty"`
	Flags          string   `json:"flags,omitempty"`
	Filesystem     string   `json:"filesystem,omitempty"`
	FilesystemUUID string   `json:"filesystemUUID,omitempty"`
	Mountpoints    []string `json:"mountpoints,omitempty"`
	ReadOnly       bool     `json:"readOnly"`
}

type block struct {
	KName       string   `json:"kname"`
	Path        string   `json:"path"`
	Type        string   `json:"type"`
	Parent      string   `json:"pkname"`
	Device      string   `json:"maj:min"`
	Table       string   `json:"pttype"`
	TableID     string   `json:"ptuuid"`
	PartType    string   `json:"parttype"`
	PartID      string   `json:"partuuid"`
	Label       string   `json:"partlabel"`
	Flags       string   `json:"partflags"`
	Size        int64    `json:"size"`
	Sector      int64    `json:"log-sec"`
	Filesystem  string   `json:"fstype"`
	FSID        string   `json:"uuid"`
	Mountpoints []string `json:"mountpoints"`
	ReadOnly    *bool    `json:"ro"`
	Children    []block  `json:"children"`
}

var deviceID = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
var dosTable = regexp.MustCompile(`^(0x)?[0-9a-f]{8}$`)
var dosType = regexp.MustCompile(`^0x[0-9a-f]{1,2}$`)

func (d block) readOnlyOrEmptyROM(emptyROM string) bool {
	if d.ReadOnly == nil || len(d.Children) > 0 || d.Table != "" || d.Type != "disk" && d.Type != "rom" {
		return false
	}
	if *d.ReadOnly {
		return true
	}
	// A missing filesystem alone cannot distinguish an empty drive from a blank disc.
	return d.Type == "rom" && d.Parent == "" && d.KName != "" && d.Path == "/dev/"+d.KName &&
		deviceID.MatchString(d.Device) && d.TableID == "" && d.Filesystem == "" && d.FSID == "" &&
		!slices.ContainsFunc(d.Mountpoints, func(m string) bool { return m != "" }) &&
		slices.Contains(strings.Split(emptyROM, "\n"), d.KName+" "+d.Device)
}

func (f *Facts) rootDisk(raw, root string) (block, error) {
	var list struct {
		Devices []block `json:"blockdevices"`
	}
	if !deviceID.MatchString(root) || json.Unmarshal([]byte(raw), &list) != nil || len(list.Devices) == 0 {
		return block{}, fmt.Errorf("%w, block devices", ErrIncomplete)
	}
	var selected *block
	for i, disk := range list.Devices {
		if disk.Device == root {
			return block{}, fmt.Errorf("%w, root must be a plain disk partition", ErrUnsupported)
		}
		for _, part := range disk.Children {
			if part.Device != root {
				continue
			}
			if selected != nil || disk.Type != "disk" || part.Type != "part" || len(part.Children) > 0 {
				return block{}, fmt.Errorf("%w, ambiguous or layered root", ErrUnsupported)
			}
			selected = &list.Devices[i]
		}
	}
	if selected == nil {
		return block{}, fmt.Errorf("%w, no directly mounted root partition", ErrUnsupported)
	}
	for i := range list.Devices {
		d := &list.Devices[i]
		if d != selected && !d.readOnlyOrEmptyROM(f.emptyROM) {
			f.ExtraStorage = true
		}
	}
	return *selected, nil
}

type extent struct {
	number      int
	start, size int64
}

// Linux exports partition start and size in 512-byte units in sysfs. Verify
// these against lsblk to reject partial or changing disk inventories.
func extents(raw, disk string) (map[string]extent, error) {
	out := map[string]extent{}
	prefix := disk
	if tail := disk[len(disk)-1]; tail >= '0' && tail <= '9' {
		prefix += "p"
	}
	for line := range strings.SplitSeq(raw, "\n") {
		p := strings.Fields(line)
		if len(p) != 4 {
			return nil, ErrIncomplete
		}
		n, err := strconv.ParseUint(p[1], 10, 16)
		if err != nil || n == 0 {
			return nil, ErrIncomplete
		}
		if p[0] != prefix+p[1] {
			continue
		}
		start, e1 := strconv.ParseUint(p[2], 10, 54)
		size, e2 := strconv.ParseUint(p[3], 10, 54)
		if e1 != nil || e2 != nil || start == 0 || size == 0 || out[p[0]].number != 0 {
			return nil, ErrIncomplete
		}
		out[p[0]] = extent{int(n), int64(start) * 512, int64(size) * 512}
	}
	return out, nil
}

func (f *Facts) disk(t Target, v sections) error {
	f.emptyROM = v["emptyrom"]
	d, err := f.rootDisk(v["disks"], v["root"])
	if err != nil {
		return err
	}
	bad := fmt.Errorf("%w, root disk layout", ErrIncomplete)
	if !wholeDisk.MatchString(d.Path) || d.Path != "/dev/"+d.KName || d.Size < 2<<30 ||
		d.ReadOnly == nil || !deviceID.MatchString(d.Device) || d.Parent != "" {
		return bad
	}
	if t.Identity.Disk != "" && d.Path != t.Identity.Disk || t.Identity.Bytes != 0 && d.Size != t.Identity.Bytes {
		return fmt.Errorf("%w, root disk or capacity", ErrIdentity)
	}
	if *d.ReadOnly || (d.Sector != 512 && d.Sector != 4096) || d.Size%d.Sector != 0 {
		return fmt.Errorf("%w, disk geometry or access", ErrUnsupported)
	}
	f.Identity.Disk, f.Identity.Bytes = d.Path, d.Size
	f.TableUUID, f.LogicalSectorBytes = strings.ToLower(d.TableID), d.Sector
	switch d.Table {
	case "gpt":
		if !coreapi.UUID(f.TableUUID) {
			return bad
		}
		f.PartitionTable = "gpt"
	case "dos":
		if !dosTable.MatchString(f.TableUUID) || strings.TrimPrefix(f.TableUUID, "0x") == "00000000" {
			return bad
		}
		f.PartitionTable = "mbr"
	default:
		return fmt.Errorf("%w, require a GPT or MBR partition table", ErrUnsupported)
	}
	geometry, err := extents(v["partitions"], d.KName)
	if err != nil || len(geometry) != len(d.Children) {
		return bad
	}
	seen := map[string]bool{d.Device: true}
	for _, p := range d.Children {
		if p.Type != "part" || len(p.Children) != 0 {
			return fmt.Errorf("%w, layered block devices", ErrUnsupported)
		}
		e, ok := geometry[p.KName]
		partID, partType := strings.ToLower(p.PartID), strings.ToLower(p.PartType)
		if !ok || p.Parent != d.KName || p.Path != "/dev/"+p.KName || p.ReadOnly == nil ||
			!deviceID.MatchString(p.Device) || seen[p.Device] || seen[partID] ||
			p.Table != d.Table || !strings.EqualFold(p.TableID, d.TableID) || p.Sector != d.Sector ||
			e.size != p.Size || e.start > d.Size-e.size || e.start%d.Sector != 0 || e.size%d.Sector != 0 {
			return bad
		}
		if d.Table == "gpt" && (!coreapi.UUID(partID) || !coreapi.UUID(partType)) ||
			d.Table == "dos" && (!dosType.MatchString(partType) || partID != fmt.Sprintf("%s-%02x", strings.TrimPrefix(f.TableUUID, "0x"), e.number)) {
			return bad
		}
		if (p.Device == v["root"]) != slices.Contains(p.Mountpoints, "/") {
			return bad
		}
		if p.Device == v["root"] {
			if *p.ReadOnly || p.Filesystem == "" || p.FSID == "" {
				return bad
			}
			switch p.Filesystem {
			case "ext2", "ext3", "ext4", "xfs", "f2fs", "btrfs":
			default:
				return fmt.Errorf("%w, expected a plain Linux root filesystem", ErrUnsupported)
			}
			f.RootPartition = p.Path
		}
		seen[p.Device], seen[partID] = true, true
		delete(geometry, p.KName)
		f.Partitions = append(f.Partitions, Partition{
			Path: p.Path, Number: e.number, StartBytes: e.start, Bytes: e.size,
			Type: partType, UUID: partID, Label: p.Label, Flags: p.Flags,
			Filesystem: p.Filesystem, FilesystemUUID: p.FSID, ReadOnly: *p.ReadOnly,
			Mountpoints: slices.DeleteFunc(p.Mountpoints, func(s string) bool { return s == "" }),
		})
	}
	slices.SortFunc(f.Partitions, func(a, b Partition) int { return cmp.Compare(a.StartBytes, b.StartBytes) })
	var end int64
	for _, p := range f.Partitions {
		if p.StartBytes < end {
			return bad
		}
		end = p.StartBytes + p.Bytes
	}
	return nil
}
