package main

import (
	"errors"
	"fmt"

	"github.com/theking90000/chomage/applications/backup/config"
	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

func addBackup(w *wizard) error {
	w.stem = "backup"
	key := id("packages", "Package", "backup")
	pkg, err := w.Get(key)
	switch {
	case errors.Is(err, editor.ErrNotFound):
		fields, err := w.chart("backup")
		if err != nil {
			return err
		}
		if err = w.add(key, fields); err != nil {
			return err
		}
		if !w.yes("Configure a BackupRepository now?", true) {
			return w.err
		}
	case err != nil:
		return err
	case pkg.Spec()["chart"] != "backup":
		return errors.New("unexpected Package/backup chart")
	}
	w.beside = &key
	defaultName := "primary"
	if _, err := w.Get(id("backup", "BackupRepository", defaultName)); err == nil {
		defaultName = ""
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	name := w.ask("BackupRepository name", defaultName)
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid BackupRepository name")
	}
	repo := id("backup", "BackupRepository", name)
	if _, err := w.Get(repo); err == nil {
		return fmt.Errorf("BackupRepository/%s already exists", name)
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	endpoint := w.ask("Restic repository URL (s3:https://host/bucket/path)", "")
	if !config.ValidEndpoint(endpoint) {
		return errors.New("expected an HTTPS S3 repository URL without credentials, query or fragment")
	}
	initialize := w.yes("Initialize the Restic repository if missing?", false)
	if w.err != nil {
		return w.err
	}
	credential, err := backupCredential(w, name)
	if err != nil {
		return err
	}
	fields := spec{"url": endpoint, "credentialRef": spec{"name": credential}}
	if initialize {
		fields["initialize"] = true
	}
	return w.add(repo, fields)
}

func doctorBackup(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", "backup"))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if pkg != nil && pkg.Spec()["chart"] != "backup" {
		return errors.New("unexpected Package/backup chart")
	}
	all, err := w.List()
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.ID() != id("backup", "BackupRepository", r.ID().Name) {
			continue
		}
		if pkg == nil {
			return errors.New("install Package/backup with chomage add backup")
		}
		endpoint, _ := r.Spec()["url"].(string)
		if !config.ValidEndpoint(endpoint) {
			return fmt.Errorf("BackupRepository/%s: invalid repository URL", r.ID().Name)
		}
		ref, _ := r.Spec()["credentialRef"].(spec)
		name, _ := ref["name"].(string)
		if _, err := w.Get(id("credentials", "Credential", name)); err != nil {
			return fmt.Errorf("BackupRepository/%s: check Credential/%s: %w", r.ID().Name, name, err)
		}
	}
	return nil
}
