package talosenrollment

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"time"

	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment/internal/debian"
)

// The management path is identical before and after installation. Only
// the declared management member may reach the maintenance API.
func (t *target) maintenanceConfig(ctx context.Context, f debian.Facts) ([]byte, error) {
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

func (a *attempt) maintenance(o *talos.Observation) error {
	f := a.facts
	if err := platform(o); err != nil {
		return err
	}
	if o.Stage != "maintenance" || o.BootID == f.BootID || a.maintenanceID != "" && a.maintenanceID != o.BootID ||
		o.Arch != f.Arch || !strings.EqualFold(o.UUID, f.Identity.UUID) || !uplinkMatches(o, f) {
		return blocked("maintenance boot does not match the inspected Debian guest")
	}
	found := false
	for _, d := range o.Disks {
		if d.Path == f.Identity.Disk {
			if found || !d.Writable || d.Layered || d.Size != uint64(f.Identity.Bytes) {
				return blocked("maintenance disk changed")
			}
			found = true
		} else if d.Writable {
			return blocked("unexpected writable disk in maintenance")
		}
	}
	if !found {
		return blocked("missing Debian root disk in maintenance")
	}
	want := map[string]debian.Partition{}
	for _, p := range f.Partitions {
		want[p.Path] = p
	}
	for _, p := range o.Partitions {
		if p.Parent != f.Identity.Disk {
			continue
		}
		old, ok := want[p.Path]
		if !ok || p.Offset != uint64(old.StartBytes) || p.Size != uint64(old.Bytes) ||
			strings.EqualFold(p.Label, "STATE") || f.PartitionTable == "gpt" && !strings.EqualFold(old.UUID, p.UUID) {
			return blocked("partition layout changed in maintenance")
		}
		delete(want, p.Path)
	}
	if len(want) != 0 {
		return blocked("incomplete Debian partition inventory in maintenance")
	}
	a.maintenanceID = o.BootID
	return nil
}

func (r *reconciler) installMaintenance(ctx context.Context, t *target, client *talos.Client, o *talos.Observation, boot *attempt) error {
	a, err := t.recoverInspection(ctx, o.EmbeddedInfo)
	if err != nil {
		return err
	}
	if boot != nil && (boot.submitted || boot.facts.BootID != a.facts.BootID || boot.installHash != a.installHash) {
		return blocked("unexpected maintenance handoff")
	}
	if err = a.maintenance(o); err != nil {
		return err
	}
	if o.Links["wg0"].PublicKey != t.node.PublicKey {
		return blocked("maintenance WireGuard identity changed")
	}
	if err = t.checkUplink(a.facts); err != nil {
		return err
	}
	initial, err := a.check(ctx, t)
	clear(initial)
	if err != nil {
		return err
	}
	if err = t.approveBoot(ctx, a.facts, a.maintenanceID); err != nil {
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
	if latest.EmbeddedInfo != o.EmbeddedInfo || latest.Links["wg0"].PublicKey != t.node.PublicKey {
		return blocked("maintenance identity changed during approval")
	}
	if err = a.maintenance(latest); err != nil {
		return err
	}
	payload, err := a.check(ctx, t)
	defer clear(payload)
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
