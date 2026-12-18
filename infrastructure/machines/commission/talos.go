package commission

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
)

func (s *session) inspect(ready bool) (string, error) {
	id, err := s.boot()
	if err != nil {
		return "", err
	}
	for _, step := range []func() error{s.installed, s.hardware, s.storage, func() error { return s.status(ready) }, func() error { return s.etcd(ready) }} {
		if err := step(); err != nil {
			return "", err
		}
	}
	again, err := s.boot()
	if err != nil {
		return "", err
	}
	if id != again {
		return "", fmt.Errorf("%w, boot changed during observation", ErrIdentity)
	}
	if err := s.ctx.Err(); err != nil {
		return "", err
	}
	return id, nil
}

func (s *session) boot() (string, error) {
	r, err := one[struct{ BootID string }](s, boots, "boot-id")
	if err != nil {
		return "", err
	}
	if !intent.UUID(r.BootID) {
		return "", ErrEvidence
	}
	return r.BootID, nil
}

func (s *session) installed() error {
	raw, err := s.talos("version", "--json")
	if err != nil {
		return err
	}
	var server struct {
		Metadata struct{ Error, Status json.RawMessage }
		Version  struct{ Tag, OS, Arch string }
		Platform struct{ Name, Mode string }
		Features struct{ RBAC bool }
	}
	if !decode(raw, &server) || server.Metadata.Error != nil || server.Metadata.Status != nil {
		return ErrEvidence
	}
	if server.Version.Tag != artifacts.Version || server.Version.Arch != s.m.Arch || server.Version.OS != "linux" ||
		server.Platform.Name != "metal" || server.Platform.Mode != "metal" || !server.Features.RBAC {
		return fmt.Errorf("%w, Talos release, platform or RBAC", ErrIdentity)
	}
	st, err := one[struct{ Phase, Image, Error string }](s, install, "unattended-install")
	if err != nil {
		return err
	}
	release, err := artifacts.Select(artifacts.Version, s.m.Arch)
	if err != nil || st.Image != release.Installer {
		return fmt.Errorf("%w, installer image", ErrIdentity)
	}
	switch st.Phase {
	case "pending", "installing", "waiting-for-reboot":
		return fmt.Errorf("%w, awaiting the installed boot", ErrPending)
	case "installed":
		if st.Error != "" {
			return ErrEvidence
		}
	default:
		return fmt.Errorf("%w, installation did not complete", ErrEvidence)
	}
	r, err := one[string](s, roles, "machine-type")
	if err != nil {
		return err
	}
	if r != "controlplane" {
		return fmt.Errorf("%w, Talos role", ErrIdentity)
	}
	host, err := one[struct{ Hostname string }](s, hosts, "hostname")
	if err != nil {
		return err
	}
	if host.Hostname != s.m.Hostname {
		return fmt.Errorf("%w, hostname", ErrIdentity)
	}
	return nil
}

func (s *session) hardware() error {
	m := s.m
	si, err := one[struct{ UUID string }](s, info, "systeminformation")
	if err != nil {
		return err
	}
	if strings.ToLower(si.UUID) != m.Identity.UUID {
		return fmt.Errorf("%w, hardware UUID", ErrIdentity)
	}
	fw, err := s.talos("ls", "/sys/firmware")
	if err != nil {
		return err
	}
	entries := strings.Fields(string(fw))
	if len(entries) == 0 || entries[0] != "." || slices.Contains(entries, "efi") != (m.Firmware == "uefi") ||
		(m.Firmware == "bios" && (!slices.Contains(entries, "dmi") || !slices.Contains(entries, "acpi"))) {
		return fmt.Errorf("%w, firmware", ErrIdentity)
	}
	ifaces, err := list[struct{ HardwareAddr, OperationalState string }](s, links)
	if err != nil {
		return err
	}
	matches := 0
	for name, l := range ifaces {
		if strings.ToLower(l.HardwareAddr) == m.Identity.MAC {
			if name != m.Provisioning.Link || l.OperationalState != "up" {
				return fmt.Errorf("%w, uplink", ErrIdentity)
			}
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%w, MAC", ErrIdentity)
	}
	addresses, err := list[struct{ Address, LinkName string }](s, addrs)
	if err != nil {
		return err
	}
	matches = 0
	for id, a := range addresses {
		prefix, err := netip.ParsePrefix(a.Address)
		if err != nil || a.LinkName == "" {
			return ErrEvidence
		}
		if prefix.Addr().String() == m.Address {
			if a.LinkName != m.Provisioning.Link || id != a.LinkName+"/"+a.Address {
				return ErrIdentity
			}
			matches++
		}
	}
	if matches != 1 {
		return fmt.Errorf("%w, API address on uplink", ErrIdentity)
	}
	return nil
}

type disk struct {
	Path            string `json:"dev_path"`
	Size            int64
	Readonly, CDROM *bool
}
type volume struct{ Type, Phase, Location, ParentLocation, ErrorMessage string }
type mount struct {
	VolumeID, Requester, Target string
	Detached, ReadOnly          *bool
}

func partition(disk, path string) bool {
	if last := disk[len(disk)-1]; last >= '0' && last <= '9' {
		disk += "p"
	}
	index, ok := strings.CutPrefix(path, disk)
	n, err := strconv.Atoi(index)
	return ok && err == nil && n > 0 && n <= 128 && strconv.Itoa(n) == index
}

func (s *session) storage() error {
	want := s.m.Identity
	sd, err := one[struct{ DiskID, DevPath string }](s, system, "system-disk")
	if err != nil {
		return err
	}
	if sd.DevPath != want.Disk || sd.DiskID != filepath.Base(want.Disk) {
		return fmt.Errorf("%w, system disk", ErrIdentity)
	}
	ds, err := list[disk](s, disks)
	if err != nil {
		return err
	}
	d, ok := ds[sd.DiskID]
	if !ok || d.Path != want.Disk || d.Size != want.Bytes || !is(d.Readonly, false) || !is(d.CDROM, false) {
		return fmt.Errorf("%w, disk identity or capacity", ErrIdentity)
	}
	for id, d := range ds {
		if id != sd.DiskID && d.Path == want.Disk {
			return ErrEvidence
		}
	}
	vs, err := list[volume](s, volumes)
	if err != nil {
		return err
	}
	for _, id := range []string{"STATE", "EPHEMERAL", "ETCD"} {
		v, ok := vs[id]
		if v.ErrorMessage != "" || v.Phase == "failed" {
			return fmt.Errorf("%w, failed volume %s", ErrEvidence, id)
		}
		if !ok || v.Phase != "ready" {
			return fmt.Errorf("%w, volume %s", ErrPending, id)
		}
		if id == "ETCD" {
			if v.Type != "directory" {
				return ErrUnsafe
			}
		} else if v.Type != "partition" || !partition(want.Disk, v.Location) || (v.ParentLocation != "" && v.ParentLocation != want.Disk) {
			return fmt.Errorf("%w, volume %s", ErrIdentity, id)
		}
	}
	if vs["STATE"].Location == vs["EPHEMERAL"].Location {
		return ErrEvidence
	}
	ms, err := list[mount](s, mounts)
	if err != nil {
		return err
	}
	etcd, ok := ms["service/etcd-ETCD"]
	if !ok {
		return fmt.Errorf("%w, etcd mount", ErrPending)
	}
	if etcd.VolumeID != "ETCD" || etcd.Requester != "service/etcd" || etcd.Target != "/var/lib/etcd" ||
		!is(etcd.Detached, false) || !is(etcd.ReadOnly, false) {
		return ErrUnsafe
	}
	return nil
}

func (s *session) status(ready bool) error {
	t, err := one[struct{ Synced, SyncDisabled *bool }](s, clocks, "node")
	if err != nil {
		return err
	}
	if !is(t.SyncDisabled, false) || t.Synced == nil {
		return ErrEvidence
	}
	if !*t.Synced {
		return fmt.Errorf("%w, clock sync", ErrPending)
	}
	st, err := one[struct {
		Stage  string
		Status struct {
			Ready           *bool
			UnmetConditions []struct{ Name, Reason string }
		}
	}](s, status, "machine")
	if err != nil {
		return err
	}
	if (st.Stage != "booting" && st.Stage != "running") || st.Status.Ready == nil {
		return fmt.Errorf("%w, Talos stage", ErrEvidence)
	}
	if ready {
		if st.Stage != "running" || !*st.Status.Ready || len(st.Status.UnmetConditions) != 0 {
			return fmt.Errorf("%w, Talos health", ErrPending)
		}
		return nil
	}
	if *st.Status.Ready {
		return ErrUnsafe
	}
	// The controller computes this independently of the service table.
	// Require a normal missing-etcd condition before accepting Preparing.
	conditions := map[string]bool{}
	for _, condition := range st.Status.UnmetConditions {
		if conditions[condition.Name] || condition.Reason == "" {
			return ErrEvidence
		}
		conditions[condition.Name] = true
		switch condition.Name {
		case "time", "network":
			return fmt.Errorf("%w, Talos prerequisites", ErrPending)
		case "services":
			if !slices.Contains(strings.Split(condition.Reason, ", "), "etcd not running") {
				return ErrUnsafe
			}
		case "staticPods", "nodeReady":
		default:
			return ErrEvidence
		}
	}
	if !conditions["services"] {
		return ErrEvidence
	}
	return nil
}
