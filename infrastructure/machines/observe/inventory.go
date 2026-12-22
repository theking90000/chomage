package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/networking"
)

// Only the first unsuccessful Talos read permits looking for a Debian guest.
// Losing a partially authenticated observation is never evidence of Debian.
var ErrTalosUnavailable = errors.New("no authenticated Talos response")
var ErrKubernetesUnavailable = errors.New("Kubernetes has not returned an authenticated identity")

// ReadMachines bounds independent probes through the management gateway.
// Collect in input order so the caller can verify and report results serially.
func ReadMachines[T any](names []string, read func(string) T) []T {
	results := make([]T, len(names))
	slots := make(chan struct{}, 4)
	var group sync.WaitGroup
	for i, name := range names {
		slots <- struct{}{}
		group.Go(func() {
			results[i] = read(name)
			<-slots
		})
	}
	group.Wait()
	return results
}

func inventoryReader(c intent.Config, dir string) (*liveReader, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || c.ValidateAccess() != nil {
		return nil, ErrProfile
	}
	access, err := readPair(c, filepath.Join(dir, "talosconfig"), filepath.Join(dir, "kubeconfig"))
	if err != nil {
		return nil, err
	}
	return access.reader(), nil
}

// InspectMachine resolves the machine from the private API on each run.
// The result is a short-lived input to the platform checks, never a YAML edit.
func InspectMachine(ctx context.Context, c intent.Config, dir, name string) (intent.Machine, error) {
	r, err := inventoryReader(c, dir)
	if err != nil {
		return intent.Machine{}, err
	}
	defer r.close()
	return inspectMachine(ctx, &memberReader{reader: r}, c, name)
}

func inspectMachine(ctx context.Context, r reader, c intent.Config, name string) (intent.Machine, error) {
	want, ok := c.Machines[name]
	ip := c.NodeAddress(name)
	if !ok || !intent.Address(ip) {
		return intent.Machine{}, errShape
	}
	boot, err := memberBoot(ctx, r, ip)
	if err != nil {
		if ctx.Err() != nil {
			return intent.Machine{}, ctx.Err()
		}
		if errors.Is(err, ErrRead) {
			return intent.Machine{}, ErrTalosUnavailable
		}
		return intent.Machine{}, err
	}
	m, err := machineFacts(ctx, r, ip, name, want)
	if err != nil {
		return intent.Machine{}, fmt.Errorf("cannot verify %s on its authenticated Talos boot, %w", name, err)
	}
	current, err := memberBoot(ctx, r, ip)
	if err != nil || current != boot {
		return intent.Machine{}, errors.New("Talos boot changed during hardware discovery")
	}
	return m, nil
}

func machineFacts(ctx context.Context, r reader, ip, name string, want intent.Machine) (intent.Machine, error) {
	m := want
	m.Hostname = m.NodeHostname(name)
	hostname, err := one[struct{ Hostname string }](ctx, r, ip, "hostname")
	if err != nil || hostname.Hostname != m.Hostname {
		return intent.Machine{}, errors.New("hostname differs from Machine")
	}
	role, err := one[string](ctx, r, ip, "machinetype")
	if err != nil || role != want.Role {
		return intent.Machine{}, errors.New("role differs from Machine")
	}
	// Verify the exact release before relying on its resource formats.
	v, err := one[struct{ Name, Version string }](ctx, r, ip, "version")
	if err != nil || v.Name != "Talos" || !intent.Version(v.Version) {
		return intent.Machine{}, errShape
	}
	m.Arch, err = platformArch(ctx, r, ip, v.Version)
	if err != nil || want.Arch != "" && want.Arch != m.Arch {
		return intent.Machine{}, errors.New("architecture unavailable or different")
	}
	m.Firmware, err = firmware(ctx, r, ip)
	if err != nil || want.Firmware != "" && want.Firmware != m.Firmware {
		return intent.Machine{}, errors.New("firmware unavailable or different")
	}
	info, err := one[struct{ UUID string }](ctx, r, ip, "systeminformation")
	if err != nil || !intent.UUID(strings.ToLower(info.UUID)) {
		return intent.Machine{}, errors.New("unverified system UUID")
	}
	identity := intent.Identity{UUID: strings.ToLower(info.UUID)}
	links, err := get[networking.LinkStatus](ctx, r, ip, "links")
	if err != nil {
		return intent.Machine{}, err
	}
	ifaces := make(map[string]networking.LinkStatus, len(links))
	for _, l := range links {
		ifaces[l.Metadata.ID] = l.Spec
	}
	link, err := installedUplink(ctx, r, ip, want, ifaces)
	if err != nil {
		return intent.Machine{}, err
	}
	identity.MAC = strings.ToLower(ifaces[link].HardwareAddr)
	addrs, err := get[networking.AddressStatus](ctx, r, ip, "AddressStatuses.net.talos.dev")
	if err != nil {
		return intent.Machine{}, err
	}
	var address string
	for _, a := range addrs {
		addr := a.Spec.Address
		if !addr.IsValid() || a.Spec.LinkName == "" {
			return intent.Machine{}, errShape
		}
		if a.Spec.LinkName != link || !addr.Addr().Is4() || !addr.Addr().IsGlobalUnicast() {
			continue
		}
		if address != "" || a.Metadata.ID != link+"/"+addr.String() || a.Spec.LinkIndex != 0 && a.Spec.LinkIndex != ifaces[link].Index {
			return intent.Machine{}, errors.New("ambiguous or inconsistent physical uplink IPv4 address")
		}
		address = addr.Addr().String()
	}
	if address == "" {
		return intent.Machine{}, errors.New("missing physical uplink IPv4 address")
	}
	m.Address = address
	sd, err := one[struct{ DevPath string }](ctx, r, ip, "systemdisk")
	if err != nil || sd.DevPath == "" {
		return intent.Machine{}, errors.New("no verified system disk")
	}
	disks, err := get[disk](ctx, r, ip, "disks")
	if err != nil {
		return intent.Machine{}, err
	}
	for _, d := range disks {
		if d.Spec.Path != sd.DevPath {
			continue
		}
		if identity.Disk != "" || d.Spec.ReadOnly == nil || *d.Spec.ReadOnly || d.Spec.CDROM == nil || *d.Spec.CDROM {
			return intent.Machine{}, errors.New("ambiguous or read-only system disk")
		}
		identity.Disk, identity.Bytes = d.Spec.Path, d.Spec.Size
	}
	if identity.Disk == "" || !want.NeedsDiscovery() && identity != want.Identity {
		return intent.Machine{}, errors.New("cannot establish the declared hardware identity")
	}
	m.Provisioning = nil
	m.ObservedLink = link
	m.Identity = identity
	return m, nil
}

// A hardware pin or installer alias takes precedence over route discovery.
// Never use a default route to bypass a conflicting identity.
func installedUplink(ctx context.Context, r reader, ip string, want intent.Machine, links map[string]networking.LinkStatus) (string, error) {
	mac := want.Identity.MAC
	if mac == "" {
		for _, l := range links {
			if l.Alias == networking.UplinkAlias {
				mac = strings.ToLower(l.HardwareAddr)
				break
			}
		}
	}
	if mac != "" {
		link, err := networking.PhysicalUplink(links, mac, want.Uplink())
		if err != nil {
			return "", errors.New("physical uplink conflicts with the declared MAC or uplink0 alias")
		}
		return link, nil
	}
	routes, err := kernelRoutes(ctx, r, ip)
	if err != nil {
		return "", fmt.Errorf("cannot read Talos routes for physical uplink discovery, %w", err)
	}
	return networking.DefaultUplink(links, routes)
}

// Membership is evidence for one invocation. The UID binds subsequent writes
// to this Kubernetes API. A missing or malformed list cannot authorize a join.
type Membership struct {
	UID                  string
	ServiceAccountIssuer string
	Nodes                map[string]string // Machine name to live system UUID
}

func InspectMembership(ctx context.Context, c intent.Config, dir string) (Membership, error) {
	r, err := inventoryReader(c, dir)
	if err != nil {
		return Membership{}, err
	}
	defer r.close()
	return membership(ctx, &memberReader{reader: r}, c)
}

func membership(ctx context.Context, r reader, c intent.Config) (Membership, error) {
	ns, err := systemNamespace(ctx, r)
	if err != nil {
		if ctx.Err() != nil {
			return Membership{}, ctx.Err()
		}
		if !errors.Is(err, ErrRead) {
			return Membership{}, errMembers
		}
		return Membership{}, ErrKubernetesUnavailable
	}
	if ns.Kind != "Namespace" || ns.APIVersion != "v1" || ns.Status.Phase != "Active" || ns.Metadata.DeletionTimestamp != "" || c.Cluster.Trust.SystemUID != "" && ns.Metadata.UID != c.Cluster.Trust.SystemUID {
		return Membership{}, errMembers
	}
	nodes, ok := readList[node](ctx, r, "/api/v1/nodes")
	if !ok || nodes.APIVersion != "v1" || nodes.Kind != "NodeList" || nodes.Metadata.RemainingItemCount != 0 {
		return Membership{}, errMembers
	}
	result := Membership{UID: ns.Metadata.UID, Nodes: map[string]string{}}
	if len(c.ControlPlanes()) > 1 {
		// Changing the private API endpoint must not change token identity.
		// The issuer URL is an identifier only. Never fetch anything from it.
		var discovery struct{ Issuer string }
		body, err := r.kube(ctx, "/.well-known/openid-configuration")
		if err != nil || json.Unmarshal(body, &discovery) != nil {
			return Membership{}, errors.New("cannot verify the Kubernetes service account issuer")
		}
		issuer, err := netip.ParseAddrPort(strings.TrimPrefix(discovery.Issuer, "https://"))
		if err != nil || issuer.Port() != 6443 || !issuer.Addr().Is4() || !issuer.Addr().IsPrivate() || discovery.Issuer != "https://"+issuer.String() {
			return Membership{}, errors.New("expected the original private control plane URL as service account issuer")
		}
		result.ServiceAccountIssuer = discovery.Issuer
	}
	byHost := map[string]string{}
	for name, m := range c.Machines {
		host := m.NodeHostname(name)
		if byHost[host] != "" {
			return Membership{}, errMembers
		}
		byHost[host] = name
	}
	seen := map[string]bool{}
	for _, n := range nodes.Items {
		id := strings.ToLower(n.Status.NodeInfo.SystemUUID)
		if f := reconcile.Retirement(c.Retired, n.Metadata.Name, id); f != nil {
			return Membership{}, fmt.Errorf("%s, %s", f.Target, f.Reason)
		}
		name := byHost[n.Metadata.Name]
		if name == "" || result.Nodes[name] != "" || !intent.UUID(n.Metadata.UID) || n.Metadata.DeletionTimestamp != "" || !intent.UUID(id) || seen[id] {
			return Membership{}, errMembers
		}
		seen[id] = true
		result.Nodes[name] = id
	}
	check, err := systemNamespace(ctx, r)
	if err != nil || check.Metadata.UID != result.UID || check.Metadata.DeletionTimestamp != "" || check.Status.Phase != "Active" {
		return Membership{}, errMembers
	}
	return result, nil
}
