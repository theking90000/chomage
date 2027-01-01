package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/theking90000/chomage/applications/remote-storage/config"
	"github.com/theking90000/chomage/packages/git/editor"
	"k8s.io/apimachinery/pkg/util/validation"
)

const remoteStorage = "remote-storage"

func addRemoteStorage(w *wizard) error {
	key := id("packages", "Package", remoteStorage)
	if _, err := w.Get(key); err == nil {
		return w.addRemoteClass()
	} else if !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	w.stem = remoteStorage
	pkg, err := w.chart(remoteStorage)
	if err != nil {
		return err
	}
	return w.add(key, pkg)
}

func (w *wizard) addRcloneRemote() error {
	name := w.ask("RcloneRemote name", "")
	section := w.ask("Remote section in rclone.conf", name)
	credential := w.ask("Existing operator-shared Credential containing rclone.conf", "")
	if w.err != nil {
		return w.err
	}
	if len(validation.IsDNS1123Subdomain(name)) != 0 || !config.ValidRemote(section) {
		return errors.New("invalid RcloneRemote name or section")
	}
	w.stem = remoteStorage
	if err := w.add(id("storage", "RcloneRemote", name), spec{"remote": section, "credentialRef": spec{"name": credential}}); err != nil {
		return err
	}
	return doctorRemoteStorage(w)
}

func (w *wizard) addRemoteClass() error {
	all, err := w.List()
	if err != nil {
		return err
	}
	var names []string
	for _, item := range all {
		if item.ID() == id("storage", "RcloneRemote", item.ID().Name) {
			names = append(names, item.ID().Name)
		}
	}
	if len(names) == 0 {
		return errors.New("connect a remote with chomage storage remote add first")
	}
	slices.Sort(names)
	remote := w.ask("RcloneRemote ("+strings.Join(names, ", ")+")", names[0])
	name := w.ask("RemoteStorageClass name", "")
	parent := w.ask("Base path relative to the remote", "")
	policy := w.ask("Path policy (PerClaim or Shared)", "PerClaim")
	if w.err != nil {
		return w.err
	}
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid RemoteStorageClass name")
	}
	w.stem = remoteStorage
	if err := w.add(id("storage", "RemoteStorageClass", name), spec{"remoteRef": spec{"name": remote}, "basePath": parent, "pathPolicy": policy}); err != nil {
		return err
	}
	return doctorRemoteStorage(w)
}

func doctorRemoteStorage(w *wizard) error {
	pkg, err := w.Get(id("packages", "Package", remoteStorage))
	if err != nil && !errors.Is(err, editor.ErrNotFound) {
		return err
	}
	if pkg != nil && pkg.Spec()["chart"] != remoteStorage {
		return errors.New("unexpected Package/remote-storage chart")
	}
	all, err := w.List()
	if err != nil {
		return err
	}
	for _, item := range all {
		name := item.ID().Name
		sp := item.Spec()
		var ref editor.ID
		switch item.ID() {
		case id("storage", "RcloneRemote", name):
			section, _ := sp["remote"].(string)
			if !config.ValidRemote(section) {
				return fmt.Errorf("RcloneRemote/%s: invalid remote section", name)
			}
			credential, _ := sp["credentialRef"].(spec)
			key, _ := credential["name"].(string)
			ref = id("credentials", "Credential", key)
		case id("storage", "RemoteStorageClass", name):
			parent, _ := sp["basePath"].(string)
			policy, _ := sp["pathPolicy"].(string)
			cache, ok := sp["cacheMode"].(string)
			if !config.ValidClass(parent, policy, cache) || (!ok && sp["cacheMode"] != nil) {
				return fmt.Errorf("RemoteStorageClass/%s: check relative basePath, pathPolicy and cacheMode", name)
			}
			remote, _ := sp["remoteRef"].(spec)
			key, _ := remote["name"].(string)
			ref = id("storage", "RcloneRemote", key)
		default:
			continue
		}
		if pkg == nil {
			return errors.New("declare Package/remote-storage with chomage add remote-storage first")
		}
		if _, err := w.Get(ref); err != nil {
			return fmt.Errorf("%s/%s: check %s/%s: %w", item.ID().Kind, name, ref.Kind, ref.Name, err)
		}
	}
	return nil
}
