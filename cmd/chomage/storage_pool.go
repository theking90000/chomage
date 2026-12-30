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
	fmt.Fprintln(w.out, "Use partition_uuid from talosctl get discoveredvolumes -o yaml on the selected machine. System and boot disks are excluded.")
	uuid := strings.ToLower(w.ask("Existing partition UUID (PARTUUID)", ""))
	if !talos.ValidUUID(uuid) {
		return errors.New("invalid partition UUID")
	}
	fmt.Fprintln(w.out, "A writable Talos mount can change the filesystem root owner to root and permissions to 0755.")
	ro := w.yes("Mount read-only?", false)
	if w.err != nil {
		return w.err
	}
	w.stem = "storage"
	if err := w.add(id("storage", "StoragePool", name), spec{"machine": host, "existing": spec{"partitionUUID": uuid}, "readOnly": ro}); err != nil {
		return err
	}
	if err := w.checkStoragePools(); err != nil {
		return err
	}
	fmt.Fprintf(w.out, "Mount partition %s on %s at /var/mnt/%s (readOnly=%t).\n", uuid, host, name, ro)
	return nil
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
		existing, _ := item.Spec()["existing"].(spec)
		uuid, _ := existing["partitionUUID"].(string)
		if len(validation.IsDNS1123Label(name)) != 0 || !talos.ValidUUID(uuid) || uuid != strings.ToLower(uuid) {
			return fmt.Errorf("StoragePool/%s: invalid pool name or partition UUID", name)
		}
		if _, err := w.Get(id("", "Machine", host)); err != nil {
			return fmt.Errorf("StoragePool/%s: check Machine/%s: %w", name, host, err)
		}
		key := host + "/" + uuid
		if previous := owners[key]; previous != "" {
			return fmt.Errorf("StoragePool/%s and StoragePool/%s select the same partition on %s", previous, name, host)
		}
		owners[key] = name
	}
	return nil
}
