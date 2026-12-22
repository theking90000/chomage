// Package host provides filesystem operations for the CLI workstation.
package host

import "golang.org/x/sys/unix"

func RenameExclusive(dir int, from, to string) error {
	return unix.RenameatxNp(dir, from, dir, to, unix.RENAME_EXCL)
}
