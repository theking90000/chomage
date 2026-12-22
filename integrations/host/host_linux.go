// Package host provides filesystem operations for the CLI workstation.
package host

import "golang.org/x/sys/unix"

func RenameExclusive(dir int, from, to string) error {
	return unix.Renameat2(dir, from, dir, to, unix.RENAME_NOREPLACE)
}
