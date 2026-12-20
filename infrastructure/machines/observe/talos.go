package observe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"

	machine "github.com/siderolabs/talos/pkg/machinery/api/machine"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/infrastructure/bootstrap/reconcile"
	"github.com/theking90000/chomage/infrastructure/internal/clients"
	"github.com/theking90000/chomage/infrastructure/networking"
)

type resource[T any] struct {
	Metadata struct {
		ID                     string `json:"id"`
		Namespace, Type, Phase string
	} `json:"metadata"`
	Node string `json:"node"`
	Spec T      `json:"spec"`
}

var errShape = errors.New("incomplete or unknown Talos response format")

// Decode the bounded COSI resource stream.
func get[T any](ctx context.Context, r reader, ip, kind string) ([]resource[T], error) {
	b, err := r.talos(ctx, ip, kind)
	if err != nil {
		return nil, err
	}
	// Reject duplicate fields before encoding/json can merge identities or
	// replace an earlier peer list. This covers both live and member checks.
	if !clients.UniqueStream(b) {
		return nil, errShape
	}
	d := json.NewDecoder(bytes.NewReader(b))
	var out []resource[T]
	ids := map[string]bool{}
	for {
		var item resource[T]
		err = d.Decode(&item)
		if err == io.EOF {
			break
		}
		if err != nil || item.Node != ip || item.Metadata.ID == "" || ids[item.Metadata.ID] {
			return nil, errShape
		}
		ids[item.Metadata.ID] = true
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, errShape
	}
	return out, nil
}
func one[T any](ctx context.Context, r reader, ip, kind string) (T, error) {
	var zero T
	list, err := get[T](ctx, r, ip, kind)
	if err != nil {
		return zero, err
	}
	if len(list) != 1 {
		return zero, errShape
	}
	return list[0].Spec, nil
}

type disk struct {
	Path     string `json:"dev_path"`
	Size     int64  `json:"size"`
	ReadOnly *bool  `json:"readonly"`
	CDROM    *bool  `json:"cdrom"`
}
type status struct {
	Stage  string
	Status struct {
		Ready           *bool
		UnmetConditions []json.RawMessage
	}
}
type service struct{ Healthy, Running, Unknown bool }
type talosNode struct {
	machine        reconcile.Machine
	etcdHealthy    bool
	name           string
	starting       bool
	previousPeers  bool
	previousRoutes bool
}

func firmware(ctx context.Context, r reader, ip string) (string, error) {
	fw, err := r.talos(ctx, ip, firmwareQuery)
	if err != nil {
		return "", err
	}
	var entries []string
	if json.Unmarshal(fw, &entries) != nil {
		return "", errShape
	}
	switch {
	case slices.Contains(entries, "efi"):
		return "uefi", nil
	case slices.Contains(entries, "dmi") && slices.Contains(entries, "acpi"):
		return "bios", nil
	default:
		return "", errShape
	}
}

func probeTalos(ctx context.Context, r reader, c intent.Config, name string) (talosNode, string) {
	return probeNetwork(ctx, r, c, name, nil)
}

// A spoke is selected by its private node IP through the hub in both
// Tunnel modes. The operator changes the hub address used by the client.
func talosTarget(c intent.Config, name string) string {
	if c.Tunnel != nil && name != c.Tunnel.Hub {
		return c.NodeAddress(name)
	}
	return c.ClientAddress(name)
}

// A baseline is supplied only during the strict member checks. Ordinary
// discovery reports role drift through the existing reconciliation plan.
func probeNetwork(ctx context.Context, r reader, c intent.Config, name string, baseline *intent.Tunnel) (talosNode, string) {
	return probeWithRoutes(ctx, r, c, name, baseline, nil)
}

func probeWithRoutes(ctx context.Context, r reader, c intent.Config, name string, baseline *intent.Tunnel, routes map[string]networking.RouteStatus) (talosNode, string) {
	m := c.Machines[name]
	ip := talosTarget(c, name)
	out := talosNode{machine: reconcile.Machine{Phase: reconcile.Partial}}
	a := &out.machine
	si, err := one[struct{ UUID string }](ctx, r, ip, "systeminformation")
	if err != nil {
		if errors.Is(err, ErrRead) {
			a.Phase = reconcile.Unreachable
		}
		return out, "cannot read Talos identity"
	}
	a.Identity.UUID = strings.ToLower(si.UUID)
	if a.Identity.UUID != m.Identity.UUID {
		a.Phase = reconcile.Mismatch
		return out, "unexpected hardware UUID"
	}
	links, err := get[networking.LinkStatus](ctx, r, ip, "links")
	if err != nil {
		return out, "no network interface evidence"
	}
	match := 0
	for _, iface := range links {
		if strings.ToLower(iface.Spec.HardwareAddr) == m.Identity.MAC && iface.Spec.OperationalState == "up" {
			match++
			a.Identity.MAC = m.Identity.MAC
		}
	}
	if match != 1 {
		a.Phase = reconcile.Mismatch
		return out, "the expected MAC must identify exactly one active interface"
	}
	if c.Tunnel != nil {
		if err = out.checkTunnel(ctx, r, ip, c, name, links, baseline, routes); err != nil {
			out.starting = errors.Is(err, networking.ErrLinkPending)
			if errors.Is(err, networking.ErrLinkMismatch) {
				a.Phase = reconcile.Mismatch
			}
			return out, "incomplete or conflicting WireGuard link, address, peer or route evidence"
		}
	}
	sd, err := one[struct{ DevPath string }](ctx, r, ip, "systemdisk")
	if err != nil {
		return out, "unknown system disk"
	}
	a.Identity.Disk = sd.DevPath
	disks, err := get[disk](ctx, r, ip, "disks")
	if err != nil {
		return out, "disk inventory unavailable"
	}
	matched := 0
	for _, d := range disks {
		if d.Spec.Path == sd.DevPath && d.Spec.ReadOnly != nil && !*d.Spec.ReadOnly && d.Spec.CDROM != nil && !*d.Spec.CDROM {
			a.Identity.Bytes = d.Spec.Size
			matched++
		}
	}
	if matched != 1 || a.Identity != m.Identity {
		a.Phase = reconcile.Mismatch
		return out, "unexpected, read-only or ambiguous system disk"
	}
	a.Firmware, err = firmware(ctx, r, ip)
	if err != nil {
		return out, "unverified boot mode"
	}
	if a.Firmware != m.Firmware {
		a.Phase = reconcile.Mismatch
		return out, "unexpected boot mode"
	}
	role, err := one[string](ctx, r, ip, "machinetype")
	if err != nil || (role != "controlplane" && role != "worker") {
		return out, "unknown Talos role"
	}
	a.Role = role
	if baseline != nil && role != m.Role {
		a.Phase = reconcile.Mismatch
		return out, "unexpected Talos role"
	}
	v, err := one[struct{ Name, Version string }](ctx, r, ip, "version")
	if err != nil || v.Name != "Talos" || !intent.Version(v.Version) {
		return out, "unknown Talos version"
	}
	a.Talos = v.Version
	host, err := one[struct{ Hostname string }](ctx, r, ip, "hostname")
	if err != nil || !intent.Name(host.Hostname) {
		return out, "unverified Talos hostname"
	}
	out.name = host.Hostname
	st, err := one[status](ctx, r, ip, "machinestatus")
	if err != nil {
		return out, "unknown Talos state"
	}
	volumes, err := get[struct{ Phase string }](ctx, r, ip, "volumestatus")
	if err != nil {
		return out, "volumes unavailable"
	}
	ready := map[string]bool{}
	for _, v := range volumes {
		ready[v.Metadata.ID] = v.Spec.Phase == "ready"
	}
	if st.Stage != "running" || !ready["STATE"] || !ready["EPHEMERAL"] {
		out.starting = st.Stage == "booting" || st.Stage == "running"
		for _, v := range volumes {
			if (v.Metadata.ID == "STATE" || v.Metadata.ID == "EPHEMERAL") && v.Spec.Phase == "failed" {
				out.starting = false
			}
		}
		return out, "Talos or system volumes starting"
	}
	a.Healthy = st.Status.Ready != nil && *st.Status.Ready
	if baseline != nil && (st.Status.Ready == nil || a.Healthy && len(st.Status.UnmetConditions) != 0) {
		return out, "inconsistent Talos health"
	}
	if role == "controlplane" {
		if c.Tunnel != nil && !checkListeners(ctx, r, ip, c.NodeAddress(name), out.name) {
			return out, "etcd is not bound to the approved tunnel address"
		}
		serviceList, err := get[service](ctx, r, ip, "services")
		if err != nil {
			return out, "unknown etcd state"
		}
		for _, s := range serviceList {
			if s.Metadata.ID == "etcd" {
				out.etcdHealthy = ready["ETCD"] && s.Spec.Running && s.Spec.Healthy && !s.Spec.Unknown
			}
		}
	}
	a.Phase = reconcile.Installed
	return out, ""
}

// A roster is evidence only when every ID, hostname and private URL is
// unambiguous. The new member alone may be absent or still a learner while
// waiting for a previously approved join. Neither state permits a write.
func voterIDs(ctx context.Context, r reader, ip string, expected map[string]string, joining string) (map[string]uint64, error) {
	b, err := r.talos(ctx, ip, membersQuery)
	var members []*machine.EtcdMember
	if err != nil || !clients.UniqueStream(b) || json.Unmarshal(b, &members) != nil {
		return nil, errMembers
	}
	return validateVoters(members, expected, joining)
}

func validateVoters(members []*machine.EtcdMember, expected map[string]string, joining string) (map[string]uint64, error) {
	if len(members) == 0 {
		return nil, errMembers
	}
	seen := map[uint64]bool{}
	ids := map[string]uint64{}
	learner := false
	for _, m := range members {
		if m == nil || m.Id == 0 || seen[m.Id] {
			return nil, errMembers
		}
		seen[m.Id] = true
		if m.IsLearner {
			if joining == "" || learner || m.Hostname != "" && m.Hostname != joining ||
				!slices.Equal(m.PeerUrls, []string{"https://" + expected[joining] + ":2380"}) ||
				len(m.ClientUrls) != 0 && !slices.Equal(m.ClientUrls, []string{"https://" + expected[joining] + ":2379"}) {
				return nil, errMembers
			}
			learner = true
			continue
		}
		if m.Hostname == "" || ids[m.Hostname] != 0 {
			return nil, errMembers
		}
		if len(expected) > 0 {
			addr, ok := expected[m.Hostname]
			if !ok || !slices.Equal(m.PeerUrls, []string{"https://" + addr + ":2380"}) || !slices.Equal(m.ClientUrls, []string{"https://" + addr + ":2379"}) {
				return nil, errMembers
			}
		}
		ids[m.Hostname] = m.Id
	}
	if joining != "" && ids[joining] == 0 && len(ids) == len(expected)-1 {
		return ids, ErrJoinPending
	}
	if learner || len(expected) > 0 && len(ids) != len(expected) {
		return nil, errMembers
	}
	return ids, nil
}
