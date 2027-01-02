package linuxhost

import (
	"fmt"
	"slices"
	"strings"
)

type Role uint8

const (
	Unknown Role = iota
	Linux
	EFI
	BIOS
)

// GPT accepts the generic Linux data type and the Discoverable Partitions
// Specification's root type for the observed CPU. A filesystem signature
// alone cannot identify the intended partition.
// https://uapi-group.org/specifications/specs/discoverable_partitions_specification/
func GPT(id, arch string) Role {
	switch strings.ToLower(id) {
	case "0fc63daf-8483-4772-8e79-3d69d8477de4":
		return Linux
	case "4f68bce3-e8cd-4db1-96e7-fbcaf984b709":
		if arch == "amd64" {
			return Linux
		}
	case "b921b045-1df0-41c3-af44-4c6f280d3fae":
		if arch == "arm64" {
			return Linux
		}
	case "c12a7328-f81f-11d2-ba4b-00a0c93ec93b":
		return EFI
	case "21686148-6449-6e6f-744e-656564454649":
		return BIOS
	}
	return Unknown
}

// Accept the Linux root and optional firmware partitions only.
func (f Facts) checkLayout() error {
	if f.ExtraStorage {
		return fmt.Errorf("%w, additional storage detected outside the Linux system disk, inspect lsblk -o NAME,TYPE,SIZE,RO,PTTYPE,FSTYPE,MOUNTPOINTS and check for loaded optical media", ErrPrerequisite)
	}
	var root, esp, bios bool
	for _, p := range f.Partitions {
		if p.ReadOnly || strings.EqualFold(p.Label, "STATE") {
			return fmt.Errorf("%w, read-only partition or existing Talos state", ErrPrerequisite)
		}
		role := GPT(p.Type, f.Arch)
		if f.PartitionTable != "gpt" {
			switch p.Type {
			case "0x83":
				role = Linux
			case "0xef":
				role = EFI
			}
		}
		switch role {
		case Linux:
			if root || p.Path != f.RootPartition || !slices.Equal(p.Mountpoints, []string{"/"}) {
				return fmt.Errorf("%w, expected one Linux partition mounted only at /", ErrPrerequisite)
			}
			root = true
		case EFI:
			if esp || p.Filesystem != "vfat" || !slices.Equal(p.Mountpoints, []string{"/boot/efi"}) {
				return fmt.Errorf("%w, expected one FAT EFI partition mounted only at /boot/efi", ErrPrerequisite)
			}
			esp = true
		case BIOS:
			if bios || p.Filesystem != "" || len(p.Mountpoints) != 0 {
				return fmt.Errorf("%w, expected one unmounted BIOS boot partition without a filesystem", ErrPrerequisite)
			}
			bios = true
		default:
			return fmt.Errorf("%w, unsupported type on partition %d for %s, inspect lsblk -o NAME,TYPE,SIZE,RO,FSTYPE,PARTTYPE,MOUNTPOINTS", ErrPrerequisite, p.Number, f.Arch)
		}
	}
	if !root || f.Firmware == "uefi" && !esp {
		return fmt.Errorf("%w, missing Linux root or required EFI partition", ErrPrerequisite)
	}
	return nil
}
