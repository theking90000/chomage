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
	w.stem = remoteStorage
	key := id("packages", "Package", remoteStorage)
	pkg, err := w.Get(key)
	switch {
	case errors.Is(err, editor.ErrNotFound):
		chart, err := w.chart(remoteStorage)
		if err != nil {
			return err
		}
		if err := w.add(key, chart); err != nil {
			return err
		}
		if !w.yes("Configure remote storage now?", true) {
			return w.err
		}
	case err != nil:
		return err
	case pkg.Spec()["chart"] != remoteStorage:
		return errors.New("unexpected Package/remote-storage chart")
	}
	w.beside = &key
	all, err := w.List()
	if err != nil {
		return err
	}
	reserved := infrastructureCredentials(all)
	var remotes, credentials []string
	for _, item := range all {
		name := item.ID().Name
		switch item.ID() {
		case id("storage", "RcloneRemote", name):
			remotes = append(remotes, name)
		case id("credentials", "Credential", name):
			if reserved[name] == "" {
				credentials = append(credentials, name)
			}
		}
	}
	slices.Sort(remotes)
	slices.Sort(credentials)
	var remote string
	if len(remotes) > 0 && !w.yes("Create a new RcloneRemote?", false) {
		remote = w.ask("RcloneRemote ("+strings.Join(remotes, ", ")+")", remotes[0])
		if !slices.Contains(remotes, remote) {
			return errors.New("select an existing RcloneRemote")
		}
	} else {
		remote = w.ask("New RcloneRemote name", "")
		if len(validation.IsDNS1123Subdomain(remote)) != 0 {
			return errors.New("invalid RcloneRemote name")
		}
		if slices.Contains(remotes, remote) {
			return fmt.Errorf("RcloneRemote/%s already exists", remote)
		}
		credential, section, err := w.rcloneConfig(remote, credentials)
		if err != nil {
			return err
		}
		if err := w.add(id("storage", "RcloneRemote", remote), spec{"remote": section, "credentialRef": spec{"name": credential}}); err != nil {
			return err
		}
		if !w.yes("Create a RemoteStorageClass now?", true) {
			return doctorRemoteStorage(w)
		}
	}
	name := w.ask("RemoteStorageClass name", "")
	parent := w.ask("Base path relative to the remote", "")
	policy := w.ask("Path policy (PerClaim or Shared)", "PerClaim")
	cache := w.ask("VFS cache mode (default, off, minimal, writes or full)", "default")
	if w.err != nil {
		return w.err
	}
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return errors.New("invalid RemoteStorageClass name")
	}
	fields := spec{"remoteRef": spec{"name": remote}, "basePath": parent, "pathPolicy": policy}
	if cache != "default" {
		fields["cacheMode"] = cache
	}
	if err := w.add(id("storage", "RemoteStorageClass", name), fields); err != nil {
		return err
	}
	return doctorRemoteStorage(w)
}

// Reusing a Credential needs only its reference. Do not unlock an identity
// or decrypt an existing file just to discover its section names.
func (w *wizard) rcloneConfig(remote string, credentials []string) (string, string, error) {
	if len(credentials) > 0 && !w.yes("Create a new Credential from rclone.conf?", true) {
		fmt.Fprintln(w.out, "Choose a Credential containing rclone.conf shared with the cluster operator. The CLI cannot verify encrypted contents or sharing.")
		name := w.ask("Existing Credential ("+strings.Join(credentials, ", ")+")", "")
		if !slices.Contains(credentials, name) {
			return "", "", fmt.Errorf("unknown Credential/%s", name)
		}
		section := w.ask("Remote section in rclone.conf", remote)
		return name, section, w.err
	}
	name := w.ask("New Credential name", "rclone-"+remote)
	if len(validation.IsDNS1123Subdomain(name)) != 0 {
		return "", "", errors.New("invalid Credential name")
	}
	if slices.Contains(credentials, name) {
		return "", "", fmt.Errorf("Credential/%s already exists", name)
	}
	cluster, err := w.cluster()
	if err != nil {
		return "", "", err
	}
	if cluster == "" {
		return "", "", errors.New("creating a Credential requires a Cluster and its operator key")
	}
	data, err := w.file("Path to rclone.conf")
	if err != nil {
		return "", "", err
	}
	defer clear(data)
	_, sections := config.Sections(data)
	if len(sections) == 0 {
		return "", "", errors.New("expected an unencrypted rclone.conf with a supported remote section and type")
	}
	if !w.yes("Share the entire file with the "+cluster+" cluster operator?", true) {
		return "", "", errors.New("Remote Storage requires an operator-shared Credential")
	}
	section := w.ask("Remote section ("+strings.Join(sections, ", ")+")", sections[0])
	if !slices.Contains(sections, section) {
		return "", "", errors.New("select a section from rclone.conf")
	}
	// Unlock selects the Identity file. Resume staging beside the Package.
	beside := w.beside
	defer func() { w.beside = beside }()
	if err := w.unlock(); err != nil {
		return "", "", err
	}
	if err := w.loadOperatorKey(cluster); err != nil {
		return "", "", err
	}
	return name, section, w.credential(name, data, w.shared()...)
}

// Use declared infrastructure references to exclude known non-rclone payloads.
// A Credential alone carries no information about its contents or recipients.
func infrastructureCredentials(all []editor.Resource) map[string]string {
	reserved := map[string]string{}
	for _, item := range all {
		key, sp := item.ID(), item.Spec()
		reserve := func(value any) {
			if name, _ := value.(string); name != "" {
				reserved[name] = key.Kind + "/" + key.Name
			}
		}
		switch key {
		case id("", "Cluster", key.Name):
			reserve(key.Name + "-operator")
			reserve(sp["secret"])
			reserve(sp["trustdToken"])
			reserve(sp["talosCA"])
		case id("packages", "Package", "chomage-operator"):
			reserve(operatorIdentity(sp))
		case id("git", "GitSync", key.Name), id("kubernetes", "KubernetesConfiguration", key.Name):
			reserve(sp["credentials"])
		case id("etcd", "EtcdConfiguration", key.Name):
			reserve(sp["ca"])
		case id("networking", "NetworkMember", key.Name):
			reserve(sp["key"])
		case id("", "Machine", key.Name):
			provisioning, _ := sp["provisioning"].(spec)
			ssh, _ := provisioning["ssh"].(spec)
			reserve(ssh["key"])
		}
	}
	return reserved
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
	reserved := infrastructureCredentials(all)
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
			if owner := reserved[key]; owner != "" {
				return fmt.Errorf("RcloneRemote/%s: Credential/%s is reserved for %s", name, key, owner)
			}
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
