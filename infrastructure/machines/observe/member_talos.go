package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/theking90000/chomage/applications/core/api"
	"github.com/theking90000/chomage/infrastructure/bootstrap/artifacts"
	"github.com/theking90000/chomage/infrastructure/bootstrap/instance"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

func memberResource[T any](ctx context.Context, r reader, ip, kind, namespace, id string) (T, error) {
	var zero T
	items, err := get[T](ctx, r, ip, kind)
	if err != nil {
		return zero, err
	}
	if len(items) != 1 {
		return zero, errShape
	}
	md := items[0].Metadata
	if md.ID != id || md.Type != kind || md.Namespace != namespace || md.Phase != "running" {
		return zero, errShape
	}
	return items[0].Spec, nil
}

func memberBoot(ctx context.Context, r reader, ip string) (string, error) {
	v, err := memberResource[struct{ BootID string }](ctx, r, ip, "BootIDs.runtime.talos.dev", "runtime", "boot-id")
	if err != nil {
		return "", err
	}
	if !coreapi.UUID(v.BootID) {
		return "", errShape
	}
	return v.BootID, nil
}

func localEtcdID(ctx context.Context, r reader, ip string) (uint64, error) {
	v, err := memberResource[struct{ MemberID string }](ctx, r, ip, "EtcdMembers.etcd.talos.dev", "etcd", "local")
	if err != nil {
		return 0, errMembers
	}
	id, err := strconv.ParseUint(v.MemberID, 16, 64)
	if err != nil || id == 0 || fmt.Sprintf("%016x", id) != v.MemberID {
		return 0, errMembers
	}
	return id, nil
}

func memberVoters(ctx context.Context, r reader, c instance.Config, name, hostname, joining string) (map[string]uint64, error) {
	ip := c.NodeAddress(name)
	id, err := localEtcdID(ctx, r, ip)
	if err != nil {
		return nil, err
	}
	expected := map[string]string{}
	var pending string
	for _, plane := range c.ControlPlanes() {
		host := c.Machines[plane].NodeHostname(plane)
		if plane == name {
			host = hostname
		}
		if expected[host] != "" {
			return nil, errMembers
		}
		expected[host] = c.NodeAddress(plane)
		if plane == joining {
			pending = host
		}
	}
	ids, err := voterIDs(ctx, r, ip, expected, pending)
	if ids[hostname] != id {
		return nil, errMembers
	}
	return ids, err
}

func memberVersion(ctx context.Context, r reader, ip, arch, version string) error {
	found, err := platformArch(ctx, r, ip, version)
	if err != nil {
		return err
	}
	if found != arch {
		return fmt.Errorf("%w, Talos architecture", errMembers)
	}
	return nil
}

func platformArch(ctx context.Context, r reader, ip, version string) (string, error) {
	b, err := r.talos(ctx, ip, serverQuery)
	if err != nil {
		return "", err
	}
	var server struct {
		Metadata struct {
			Hostname      string
			Error, Status json.RawMessage
		}
		Version  struct{ Tag, OS, Arch string }
		Platform struct{ Name, Mode string }
		Features struct{ RBAC bool }
	}
	if json.Unmarshal(b, &server) != nil || server.Metadata.Error != nil || server.Metadata.Status != nil ||
		server.Metadata.Hostname != "" && server.Metadata.Hostname != ip || !server.Features.RBAC ||
		server.Version.Tag != version || (server.Version.Arch != "amd64" && server.Version.Arch != "arm64") || server.Version.OS != "linux" ||
		server.Platform.Name != "metal" || server.Platform.Mode != "metal" {
		return "", fmt.Errorf("%w, Talos release or platform", errMembers)
	}
	return server.Version.Arch, nil
}

func installedMember(ctx context.Context, r reader, ip, arch, version string) error {
	s, err := memberResource[struct{ Phase, Image, Error string }](ctx, r, ip,
		"UnattendedInstallStatuses.runtime.talos.dev", "runtime", "unattended-install")
	if err != nil {
		return err
	}
	release, err := artifacts.Select(version, arch)
	if err != nil || s.Image != release.Installer || s.Error != "" {
		return fmt.Errorf("%w, member installer", errMembers)
	}
	switch s.Phase {
	case "pending", "installing", "waiting-for-reboot":
		return ErrJoinPending
	case "installed":
		return nil
	default:
		return errShape
	}
}

func joiningError(err error) error {
	if errors.Is(err, ErrRead) {
		return ErrJoinPending
	}
	return err
}

func (check *memberCheck) probe(ctx context.Context, r *memberReader, name string, registered node) (talosNode, string, error) {
	c := check.members.Expected(name)
	m := c.Machines[name]
	ip := c.NodeAddress(name)
	boot, err := memberBoot(ctx, r, ip)
	if err == nil && registered.Metadata.UID != "" && registered.Status.NodeInfo.BootID != boot {
		return talosNode{}, "", fmt.Errorf("%w, Kubernetes boot identity", errMembers)
	}
	if err == nil {
		err = memberVersion(ctx, r, ip, m.Arch, c.Cluster.Talos)
	}
	if name == check.joining {
		if err == nil {
			err = installedMember(ctx, r, ip, m.Arch, c.Cluster.Talos)
		}
		err = joiningError(err)
	}
	if err != nil {
		return talosNode{}, "", err
	}
	baseline := check.members.Current().Tunnel
	var routes map[string]networking.RouteStatus
	if check.networks != nil {
		routes, err = kernelRoutes(ctx, r, ip)
		if err != nil {
			return talosNode{}, "", err
		}
		// A node /32 has a different metric from an external peer or LAN.
		// This is a hint only. The full peer, route and stored config checks
		// below must independently agree before any edit.
		for worker, peer := range check.declared.Peers {
			if _, present := c.Machines[worker]; present {
				continue
			}
			if _, ok := routes["inet4//"+peer.Address+"/32/1024"]; !ok {
				continue
			}
			if err := check.members.Retain(name, worker, check.declared); err != nil {
				return talosNode{}, "", err
			}
			check.networks[name] = HostNetwork{Prepared: worker}
		}
		c = check.members.Expected(name)
		baseline = c.Tunnel
	}
	t, issue := probeWithRoutes(ctx, r, c, name, baseline, routes)
	a := t.machine
	if a.Phase == reconcile.Mismatch || a.Talos != "" && a.Talos != c.Cluster.Talos ||
		t.name != "" && (m.Hostname != "" && m.Hostname != t.name || registered.Metadata.UID != "" && registered.Metadata.Name != t.name) {
		return talosNode{}, "", errMembers
	}
	healthy := a.Healthy != nil && *a.Healthy
	if name == check.joining && (r.lostConnection || t.starting || a.Phase == reconcile.Installed && !healthy) {
		return talosNode{}, "", ErrJoinPending
	}
	if issue != "" || a.Phase != reconcile.Installed || !healthy || m.Role == "controlplane" && !t.etcdHealthy {
		return talosNode{}, "", errMembers
	}
	return t, boot, nil
}
