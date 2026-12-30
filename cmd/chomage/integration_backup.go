package main

import (
	"errors"
	"fmt"

	"github.com/theking90000/chomage/packages/git/editor"
)

func addBackup(w *wizard) error {
	key := id("packages", "Package", "backup")
	if _, err := w.Get(key); err == nil {
		return errors.New("Package/backup already exists. Declare Backup and Restore requests in the namespace of the claim")
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = "backup"
	fields, err := w.chart("backup")
	if err != nil {
		return err
	}
	fmt.Fprintln(w.out, "Backup runs cluster-wide. Declare a BackupRepository once and submit Backup or Restore requests in the namespace of each PVC.")
	return w.add(key, fields)
}

func doctorBackup(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", "backup"))
	if errors.Is(err, editor.ErrNotFound) {
		return nil
	}
	if err == nil && pkg.Spec()["chart"] != "backup" {
		return errors.New("unexpected Package/backup chart")
	}
	return err
}
