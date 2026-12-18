// Package partition shares disk type recognition between the Debian and
// Talos maintenance observations. Both still check their own evidence.
package partition

import "strings"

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
