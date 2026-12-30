package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/theking90000/chomage/packages/talos"
)

func (w *wizard) addStoragePool() error {
	all, err := w.List()
	if err != nil {
		return err
	}
	var machines []string
	for _, item := range all {
		if item.ID() == id("", "Machine", item.ID().Name) {
			machines = append(machines, item.ID().Name)
		}
	}
	if len(machines) == 0 {
		return errors.New("declare a Machine with chomage machine add first")
	}
	slices.Sort(machines)
	host := w.ask("Machine ("+strings.Join(machines, ", ")+")", "")
	if !slices.Contains(machines, host) {
		return errors.New("select an existing Machine")
	}
	name := w.ask("StoragePool name", "")
	if len(validation.IsDNS1123Label(name)) != 0 {
		return errors.New("use a lowercase DNS label for the pool name")
	}
	pool := spec{"machine": host}
	switch strings.ToLower(w.ask("Storage source (system or existing)", "")) {
	case "system":
		if len(name) > 34 {
			return errors.New("system pool names must be at most 34 characters")
		}
		pool["system"] = spec{}
		fmt.Fprintf(w.out, "Use /var/mnt/%s on %s. Space is shared with Kubernetes. A Talos reset can erase the data.\n", name, host)
	case "existing":
		fmt.Fprintln(w.out, "Use partition_uuid from talosctl get discoveredvolumes -o yaml on the selected machine. System and boot disks are excluded.")
		uuid := strings.ToLower(w.ask("Existing partition UUID (PARTUUID)", ""))
		if !talos.ValidUUID(uuid) {
			return errors.New("invalid partition UUID")
		}
		fmt.Fprintln(w.out, "A writable Talos mount can change the filesystem root owner to root and permissions to 0755.")
		ro := w.yes("Mount read-only?", false)
		pool["existing"] = spec{"partitionUUID": uuid}
		pool["readOnly"] = ro
		fmt.Fprintf(w.out, "Mount partition %s on %s at /var/mnt/%s (readOnly=%t).\n", uuid, host, name, ro)
	default:
		return errors.New("choose system or existing")
	}
	if w.err != nil {
		return w.err
	}
	w.stem = "storage"
	if err := w.add(id("storage", "StoragePool", name), pool); err != nil {
		return err
	}
	return w.checkStoragePools()
}

func (w *wizard) checkStoragePools() error {
	all, err := w.List()
	if err != nil {
		return err
	}
	owners := map[string]string{}
	for _, item := range all {
		name := item.ID().Name
		if item.ID() != id("storage", "StoragePool", name) {
			continue
		}
		host, _ := item.Spec()["machine"].(string)
		if _, err := w.Get(id("", "Machine", host)); err != nil {
			return fmt.Errorf("StoragePool/%s: check Machine/%s: %w", name, host, err)
		}
		sp := item.Spec()
		_, system := sp["system"]
		_, existing := sp["existing"]
		if system == existing {
			return fmt.Errorf("StoragePool/%s: choose exactly one of system or existing", name)
		}
		ro, valid := sp["readOnly"].(bool)
		if _, present := sp["readOnly"]; present && !valid {
			return fmt.Errorf("StoragePool/%s: readOnly must be boolean", name)
		}
		if system {
			options, ok := sp["system"].(spec)
			if !ok || len(options) != 0 || ro || len(name) > 34 || len(validation.IsDNS1123Label(name)) != 0 {
				return fmt.Errorf("StoragePool/%s: use system: {} with a DNS label of at most 34 characters and no readOnly mount", name)
			}
			continue
		}
		partition, _ := item.Spec()["existing"].(spec)
		uuid, _ := partition["partitionUUID"].(string)
		if len(validation.IsDNS1123Label(name)) != 0 || !talos.ValidUUID(uuid) || uuid != strings.ToLower(uuid) {
			return fmt.Errorf("StoragePool/%s: invalid pool name or partition UUID", name)
		}
		key := host + "/" + uuid
		if previous := owners[key]; previous != "" {
			return fmt.Errorf("StoragePool/%s and StoragePool/%s select the same partition on %s", previous, name, host)
		}
		owners[key] = name
	}
	return nil
}
