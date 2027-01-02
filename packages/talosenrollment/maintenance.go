package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/linuxhost"
)

// The management path is identical before and after installation. Only
// the declared management member may reach the maintenance API.
func (t *target) maintenanceConfig(ctx context.Context, f linuxhost.Facts) ([]byte, error) {
	key, err := privateKey(ctx, t.node)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	docs, err := wireguardDocs(t.node, string(bytes.TrimSpace(key)), t.from.Topology.Address)
	if err != nil {
		return nil, err
	}
	return append(uplink(f.Link), docs...).build()
}

// Derive the installation target anew on both sides of the erase prompt.
// No Linux session or prior approval is required to observe maintenance.
func (t *target) maintenanceFacts(o *talos.Observation) (linuxhost.Facts, error) {
	var f linuxhost.Facts
	if err := platform(o); err != nil {
		return f, err
	}
	if o.Stage != "maintenance" {
		return f, blocked("expected Talos maintenance mode")
	}
	if err := checkLink(o, t.node, false); err != nil {
		return f, err
	}
	f.Arch, f.BootID, f.Identity.UUID = o.Arch, o.BootID, o.UUID
	for _, d := range o.Disks {
		if !d.Writable {
			continue
		}
		if f.Identity.Disk != "" || d.Layered || d.Size == 0 || d.Size > math.MaxInt64 || !strings.HasPrefix(d.Path, "/dev/") {
			return f, blocked("maintenance requires exactly one writable, unlayered disk")
		}
		f.Identity.Disk, f.Identity.Bytes = d.Path, int64(d.Size)
	}
	if f.Identity.Disk == "" {
		return f, blocked("no writable installation disk")
	}
	for _, p := range o.Partitions {
		if strings.EqualFold(p.Label, "STATE") {
			return f, blocked("existing Talos STATE partition in maintenance")
		}
	}
	name, link, ok := physicalUplink(o)
	if !ok {
		return f, blocked("expected one active physical uplink in maintenance")
	}
	f.Identity.MAC, f.Link.MAC = link.MAC, link.MAC
	for _, a := range o.Addresses {
		if a.Link != name || a.Index != link.Index || !a.Prefix.Addr().Is4() || a.Scope != "global" {
			continue
		}
		if f.GuestAddress != "" {
			return f, unknown("multiple global IPv4 addresses on uplink %s", name)
		}
		if a.Method != "dhcp" && a.Method != "static" {
			return f, unknown("waiting for DHCP or static address configuration on uplink %s (alias %s)", name, link.Alias)
		}
		f.GuestAddress = a.Prefix.Addr().String()
		f.Link.Address, f.Link.PrefixLength, f.Link.StaticIPv4 = f.GuestAddress, a.Prefix.Bits(), a.Method == "static"
	}
	for _, route := range o.Routes {
		if route.Link != name || route.Table != "main" || route.Destination.Bits() > 0 || !route.Gateway.Is4() {
			continue
		}
		if f.Link.Gateway != "" {
			return f, blocked("ambiguous maintenance default route")
		}
		f.Link.Gateway = route.Gateway.String()
	}
	if f.GuestAddress == "" || f.Link.Gateway == "" {
		return f, unknown("waiting for maintenance uplink and default gateway")
	}
	if f.Link.StaticIPv4 {
		if len(o.Resolvers) == 0 {
			return f, unknown("waiting for static uplink resolvers")
		}
		f.Link.Resolvers = o.Resolvers
	}
	return f, t.checkUplink(f)
}

// DHCP leases and disk names can change across kernels. Check the physical
// identity and capacity before asking the operator to confirm the live path.
func (a *attempt) matchesMaintenance(f linuxhost.Facts) bool {
	prev := a.facts
	return prev.BootID != f.BootID && strings.EqualFold(prev.Identity.UUID, f.Identity.UUID) &&
		prev.Arch == f.Arch && prev.Identity.MAC == f.Identity.MAC && prev.Identity.Bytes == f.Identity.Bytes
}

func (r *reconciler) installMaintenance(ctx context.Context, t *target, client *talos.Client, o *talos.Observation) error {
	f, err := t.maintenanceFacts(o)
	if err != nil {
		return err
	}
	if boot := r.boots[t.name]; boot != nil && !boot.matchesMaintenance(f) {
		return blocked("maintenance machine or disk differs from the approved Linux host")
	}
	payload, err := t.installConfig(ctx, f)
	if err != nil {
		return err
	}
	defer clear(payload)
	a := t.attempt(f, payload)
	if err = t.recheck(ctx); err != nil {
		return err
	}
	what := fmt.Sprintf("Machine/%s at %s, Talos %s %s, configuration %s\nMaintenance boot %s, hardware UUID %s, uplink %s\nDisk %s (%d bytes)", t.Machine, t.node.Address, linuxhost.Version, f.Arch, t.Configuration, f.BootID, f.Identity.UUID, f.Identity.MAC, f.Identity.Disk, f.Identity.Bytes)
	if err = approveErase(ctx, t.Machine, what, f); err != nil {
		return err
	}
	read, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	latest, err := observe(read, client)
	if err != nil {
		return err
	}
	defer clear(latest.Active)
	defer clear(latest.Persistent)
	current, err := t.maintenanceFacts(latest)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(f, current) || !slices.Equal(o.Partitions, latest.Partitions) {
		return blocked("boot, disk layout or uplink changed during erase approval")
	}
	checked, err := a.check(ctx, t)
	defer clear(checked)
	if err != nil {
		return err
	}
	// Consume the approval before dispatch, including on a lost reply.
	a.submitted = true
	r.boots[t.name] = a
	send, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if err = client.Apply(send, payload, talos.Auto, false); err != nil {
		if denied(err) {
			return blocked("apply installation configuration: access denied")
		}
		if errors.Is(err, fs.ErrInvalid) {
			return blocked("Talos rejected the installation configuration, inspect the maintenance console")
		}
		return pending("installation response unconfirmed, verify the installed boot without replay")
	}
	return pending("installation submitted, verify the installed boot")
}
