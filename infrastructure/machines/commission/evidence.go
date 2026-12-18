package commission

import (
	"fmt"
	"github.com/theking90000/chomage/infrastructure/machines/internal/clients"
)

const (
	boots    = "BootIDs.runtime.talos.dev"
	install  = "UnattendedInstallStatuses.runtime.talos.dev"
	status   = "MachineStatuses.runtime.talos.dev"
	clocks   = "TimeStatuses.v1alpha1.talos.dev"
	roles    = "MachineTypes.config.talos.dev"
	info     = "SystemInformations.hardware.talos.dev"
	links    = "LinkStatuses.net.talos.dev"
	addrs    = "AddressStatuses.net.talos.dev"
	routes   = "RouteStatuses.net.talos.dev"
	hosts    = "HostnameStatuses.net.talos.dev"
	system   = "SystemDisks.block.talos.dev"
	disks    = "Disks.block.talos.dev"
	volumes  = "VolumeStatuses.block.talos.dev"
	mounts   = "VolumeMountStatuses.block.talos.dev"
	specs    = "EtcdSpecs.etcd.talos.dev"
	members  = "EtcdMembers.etcd.talos.dev"
	services = "Services.v1alpha1.talos.dev"
)

func namespace(kind string) string {
	switch kind {
	case info:
		return "hardware"
	case links, addrs, hosts, routes:
		return "network"
	case roles:
		return "config"
	case specs, members:
		return "etcd"
	default:
		return "runtime"
	}
}

func decode(data []byte, out any) bool { return clients.Decode(data, out) }

// talosctl emits a stream of separate resource documents. Match the node,
// namespace, type, lifecycle and unique object ID on every record.
func list[T any](s *session, kind string) (map[string]T, error) {
	ns := namespace(kind)
	b, err := s.talos("get", kind, "--namespace", ns, "--output", "json")
	if err != nil {
		return nil, fmt.Errorf("%w, reading %s", err, kind)
	}
	out, ok := clients.Resources[T](b, s.m.clientIP, ns, kind)
	if !ok {
		return nil, fmt.Errorf("%w, invalid %s", ErrEvidence, kind)
	}
	return out, nil
}

func one[T any](s *session, kind, id string) (T, error) {
	var zero T
	items, err := list[T](s, kind)
	if err != nil {
		return zero, err
	}
	if len(items) == 0 {
		return zero, fmt.Errorf("%w, waiting for %s", ErrPending, kind)
	}
	v, ok := items[id]
	if !ok || len(items) != 1 {
		return zero, fmt.Errorf("%w, unexpected %s", ErrEvidence, kind)
	}
	return v, nil
}

func is(v *bool, want bool) bool { return v != nil && *v == want }
