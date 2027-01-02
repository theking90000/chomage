package embedded

import (
	"encoding/binary"
	"strings"
)

// SquashFS v4, as defined in squashfs-tools/squashfs_fs.h. The configuration fits
// in one 1 MiB block. Store every block verbatim so no compressor, temporary
// file, fragment table or external process ever receives the plaintext.
func squash(config []byte) []byte {
	const header = 96
	const alignment = 4096
	const rawBlock = 1 << 24
	const noFragment = 0xffffffff
	names := strings.Split(configPath, "/")
	root := len(names) + 1
	var inodes, dirs, attr, attrID, ids record
	// Extended regular inode. UID, GID and xattr index are all zero.
	inodes.short(9, 0400, 0, 0)
	inodes.word(0, len(names))
	inodes.long(header, len(config), 0)
	inodes.word(1, noFragment, 0, 0, rawBlock|len(config))

	// Write the single-child directories from the leaf to the root. Both
	// tables fit in one metadata block, so all block numbers are zero.
	childOffset, childType := 0, 2
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		entry := len(dirs)
		dirs.word(0, 0, i+1)
		dirs.short(childOffset, 0, childType, len(name)-1)
		dirs = append(dirs, name...)
		number, parent, links := i, i-1, 3
		if i == len(names)-1 {
			links = 2
		}
		if i == 1 {
			parent = root
		}
		if i == 0 {
			number, parent = root, root+1
		}
		childOffset, childType = len(inodes), 1
		inodes.short(1, 0755, 0, 0)
		inodes.word(0, number, 0, links)
		// SquashFS includes three virtual bytes for the dot entries.
		inodes.short(len(dirs)-entry+3, entry)
		inodes.word(parent)
	}

	ids.word(0)
	attr.short(2, len("selinux")) // security namespace
	attr = append(attr, "selinux"...)
	attr.word(len(stateLabel))
	attr = append(attr, stateLabel...)
	attrID.long(0)
	attrID.word(1, len("security.selinux")+1+len(stateLabel))

	// Reserve space for the metadata and padding in the same allocation.
	image := make(record, header, len(config)+2*alignment)
	image = append(image, config...)
	inodeStart := image.metadata(inodes)
	dirStart := image.metadata(dirs)
	idBlock := image.metadata(ids)
	idIndex := len(image)
	image.long(idBlock)
	attrStart := image.metadata(attr)
	attrBlock := image.metadata(attrID)
	attrIndex := len(image)
	image.long(attrStart)
	image.word(1, 0)
	image.long(attrBlock)

	super := image[:0:header]
	super = append(super, "hsqs"...)
	super.word(root, 0, maxConfig, 0)
	// Zstandard type, 2^20 block size, raw blocks, no fragments, one ID.
	super.short(6, 20, 0x133, 1, 4, 0)
	super.long(childOffset, len(image), idIndex, attrIndex, inodeStart, dirStart, idBlock, -1)

	// The loop device drops partial sectors. Pad the file like mksquashfs
	// after recording the unpadded bytes_used in the superblock.
	return image[:(len(image)+alignment-1)&^(alignment-1)]
}

type record []byte

func (r *record) short(values ...int) {
	for _, v := range values {
		*r = binary.LittleEndian.AppendUint16(*r, uint16(v))
	}
}

func (r *record) word(values ...int) {
	for _, v := range values {
		*r = binary.LittleEndian.AppendUint32(*r, uint32(v))
	}
}

func (r *record) long(values ...int) {
	for _, v := range values {
		*r = binary.LittleEndian.AppendUint64(*r, uint64(v))
	}
}

func (r *record) metadata(data record) int {
	start := len(*r)
	r.short(0x8000 | len(data))
	*r = append(*r, data...)
	return start
}
